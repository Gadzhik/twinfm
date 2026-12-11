// Package zipcrypt reads and writes password-protected zip entries:
// WinZip AES (AE-1 and AE-2, 128/192/256 bits) both ways, and the old
// "traditional PKWARE" encryption (ZipCrypto) for reading. It works over
// archive/zip's raw entries.
package zipcrypt

import (
	"archive/zip"
	"bytes"
	"compress/flate"
	"crypto/aes"
	"crypto/cipher"
	"crypto/hmac"
	"crypto/pbkdf2"
	"crypto/rand"
	"crypto/sha1"
	"encoding/binary"
	"errors"
	"hash"
	"hash/crc32"
	"io"
	"time"
)

// MethodAES is the method number of WinZip AES entries.
const MethodAES = 99

// ErrPassword is returned for a missing or wrong password.
var ErrPassword = errors.New("wrong password")

// ErrAuth is returned when an AES entry's data was changed (its check
// sum does not match).
var ErrAuth = errors.New("the encrypted data is damaged")

// Encrypted tells whether the entry needs a password.
func Encrypted(f *zip.File) bool { return f.Flags&1 != 0 }

// aesInfo reads an entry's AES extra field (0x9901).
func aesInfo(f *zip.File) (version, strength int, method uint16, ok bool) {
	ex := f.Extra
	for len(ex) >= 4 {
		id, n := binary.LittleEndian.Uint16(ex), int(binary.LittleEndian.Uint16(ex[2:]))
		if 4+n > len(ex) {
			break
		}
		if id == 0x9901 && n >= 7 {
			d := ex[4 : 4+n]
			return int(binary.LittleEndian.Uint16(d)), int(d[4]), binary.LittleEndian.Uint16(d[5:]), true
		}
		ex = ex[4+n:]
	}
	return 0, 0, 0, false
}

func keyLen(strength int) int { return []int{0, 16, 24, 32}[min(max(strength, 0), 3)] }

func deriveKeys(password string, salt []byte, kl int) (enc, mac, verify []byte, err error) {
	dk, err := pbkdf2.Key(sha1.New, password, salt, 1000, 2*kl+2)
	if err != nil {
		return nil, nil, nil, err
	}
	return dk[:kl], dk[kl : 2*kl], dk[2*kl:], nil
}

// ctr is AES in WinZip's counter mode: a little-endian counter from 1.
type ctr struct {
	b       cipher.Block
	counter [16]byte
	stream  [16]byte
	pos     int
}

func newCTR(key []byte) (*ctr, error) {
	b, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	return &ctr{b: b, pos: 16}, nil
}

func (c *ctr) xor(dst, src []byte) {
	for i := range src {
		if c.pos == 16 {
			for j := 0; j < 16; j++ { // increment, little-endian
				c.counter[j]++
				if c.counter[j] != 0 {
					break
				}
			}
			c.b.Encrypt(c.stream[:], c.counter[:])
			c.pos = 0
		}
		dst[i] = src[i] ^ c.stream[c.pos]
		c.pos++
	}
}

// Check tells whether password opens the entry, without reading its
// data (AES: the 2-byte check; ZipCrypto: the header's check byte). A
// wrong password passes the check about once in 65536 (AES) or 256 tries.
func Check(f *zip.File, password string) (bool, error) {
	if !Encrypted(f) {
		return true, nil
	}
	r, err := f.OpenRaw()
	if err != nil {
		return false, err
	}
	if f.Method == MethodAES {
		_, strength, _, ok := aesInfo(f)
		if !ok {
			return false, errors.New("a damaged AES entry")
		}
		kl := keyLen(strength)
		head := make([]byte, kl/2+2)
		if _, err := io.ReadFull(r, head); err != nil {
			return false, err
		}
		_, _, verify, err := deriveKeys(password, head[:kl/2], kl)
		return err == nil && bytes.Equal(verify, head[kl/2:]), err
	}
	head := make([]byte, 12)
	if _, err := io.ReadFull(r, head); err != nil {
		return false, err
	}
	k := newZipKeys(password)
	k.decrypt(head)
	return head[11] == checkByte(f), nil
}

// Open returns the entry's data, decrypted with password and
// decompressed. A plain entry is opened as it is.
func Open(f *zip.File, password string) (io.ReadCloser, error) {
	if !Encrypted(f) {
		return f.Open()
	}
	if ok, err := Check(f, password); err != nil {
		return nil, err
	} else if !ok {
		return nil, ErrPassword
	}
	raw, err := f.OpenRaw()
	if err != nil {
		return nil, err
	}
	method := f.Method
	var plain io.Reader
	checkCRC := true
	if f.Method == MethodAES {
		version, strength, m, _ := aesInfo(f)
		method, checkCRC = m, version == 1
		kl := keyLen(strength)
		head := make([]byte, kl/2+2)
		io.ReadFull(raw, head)
		enc, mac, _, _ := deriveKeys(password, head[:kl/2], kl)
		n := int64(f.CompressedSize64) - int64(len(head)) - 10
		if n < 0 {
			return nil, ErrAuth
		}
		c, err := newCTR(enc)
		if err != nil {
			return nil, err
		}
		plain = &aesReader{r: io.LimitReader(raw, n), tail: raw, c: c, mac: hmac.New(sha1.New, mac)}
	} else {
		head := make([]byte, 12)
		io.ReadFull(raw, head)
		k := newZipKeys(password)
		k.decrypt(head)
		plain = &zipCryptoReader{r: io.LimitReader(raw, int64(f.CompressedSize64)-12), k: k}
	}
	var rc io.ReadCloser
	switch method {
	case zip.Store:
		rc = io.NopCloser(plain)
	case zip.Deflate:
		rc = flate.NewReader(plain)
	default:
		return nil, zip.ErrAlgorithm
	}
	if !checkCRC {
		return rc, nil
	}
	return &crcReader{rc: rc, want: f.CRC32, h: crc32.NewIEEE()}, nil
}

type aesReader struct {
	r    io.Reader // the encrypted data
	tail io.Reader // the 10-byte check sum after it
	c    *ctr
	mac  hash.Hash
	done bool
}

func (a *aesReader) Read(p []byte) (int, error) {
	n, err := a.r.Read(p)
	if n > 0 {
		a.mac.Write(p[:n])
		a.c.xor(p[:n], p[:n])
	}
	if err == io.EOF && !a.done {
		a.done = true
		code := make([]byte, 10)
		if _, e := io.ReadFull(a.tail, code); e != nil || !hmac.Equal(code, a.mac.Sum(nil)[:10]) {
			return n, ErrAuth
		}
	}
	return n, err
}

type crcReader struct {
	rc   io.ReadCloser
	want uint32
	h    hash.Hash32
}

func (c *crcReader) Read(p []byte) (int, error) {
	n, err := c.rc.Read(p)
	c.h.Write(p[:n])
	if err == io.EOF && c.h.Sum32() != c.want {
		return n, zip.ErrChecksum
	}
	return n, err
}

func (c *crcReader) Close() error { return c.rc.Close() }

// ---------------------------------------------------------------- ZipCrypto

type zipKeys [3]uint32

func newZipKeys(password string) *zipKeys {
	k := &zipKeys{0x12345678, 0x23456789, 0x34567890}
	for i := 0; i < len(password); i++ {
		k.update(password[i])
	}
	return k
}

func crc32Byte(crc uint32, b byte) uint32 {
	return crc32.IEEETable[byte(crc)^b] ^ (crc >> 8)
}

func (k *zipKeys) update(b byte) {
	k[0] = crc32Byte(k[0], b)
	k[1] = (k[1]+(k[0]&0xff))*134775813 + 1
	k[2] = crc32Byte(k[2], byte(k[1]>>24))
}

func (k *zipKeys) streamByte() byte {
	t := uint16(k[2] | 2)
	return byte((uint32(t) * uint32(t^1)) >> 8)
}

func (k *zipKeys) decrypt(b []byte) {
	for i := range b {
		b[i] ^= k.streamByte()
		k.update(b[i])
	}
}

func (k *zipKeys) encrypt(b []byte) {
	for i := range b {
		c := b[i]
		b[i] ^= k.streamByte()
		k.update(c)
	}
}

// checkByte is what the last header byte must be: the CRC's high byte,
// or the time's when the sizes come after the data.
func checkByte(f *zip.File) byte {
	if f.Flags&0x8 != 0 {
		return byte(f.ModifiedTime >> 8)
	}
	return byte(f.CRC32 >> 24)
}

type zipCryptoReader struct {
	r io.Reader
	k *zipKeys
}

func (z *zipCryptoReader) Read(p []byte) (int, error) {
	n, err := z.r.Read(p)
	z.k.decrypt(p[:n])
	return n, err
}

// ---------------------------------------------------------------- writing

// Create adds an entry encrypted with AES-256 (AE-2) to zw, compressed
// with h.Method (Store or Deflate). Close the writer before the next
// entry: it fills in the sizes.
func Create(zw *zip.Writer, h *zip.FileHeader, password string) (io.WriteCloser, error) {
	method := h.Method
	if method != zip.Store && method != zip.Deflate {
		return nil, zip.ErrAlgorithm
	}
	salt := make([]byte, 16)
	if _, err := rand.Read(salt); err != nil {
		return nil, err
	}
	enc, mac, verify, err := deriveKeys(password, salt, 32)
	if err != nil {
		return nil, err
	}
	c, err := newCTR(enc)
	if err != nil {
		return nil, err
	}
	extra := make([]byte, 11)
	binary.LittleEndian.PutUint16(extra, 0x9901)
	binary.LittleEndian.PutUint16(extra[2:], 7)
	binary.LittleEndian.PutUint16(extra[4:], 2) // AE-2: no CRC
	copy(extra[6:], "AE")
	extra[8] = 3 // 256 bits
	binary.LittleEndian.PutUint16(extra[9:], method)
	h.Extra = append(h.Extra, extra...)
	if !h.Modified.IsZero() {
		// CreateRaw, unlike CreateHeader, leaves the time to the caller
		h.ModifiedDate, h.ModifiedTime = msDosTime(h.Modified) //nolint:staticcheck
		ts := make([]byte, 9)
		binary.LittleEndian.PutUint16(ts, 0x5455) // extended timestamp
		binary.LittleEndian.PutUint16(ts[2:], 5)
		ts[4] = 1 // the modification time follows
		binary.LittleEndian.PutUint32(ts[5:], uint32(h.Modified.Unix()))
		h.Extra = append(h.Extra, ts...)
	}
	h.Method = MethodAES
	h.Flags |= 0x1 | 0x8 // encrypted; sizes after the data
	h.CRC32 = 0
	raw, err := zw.CreateRaw(h)
	if err != nil {
		return nil, err
	}
	if _, err := raw.Write(append(salt, verify...)); err != nil {
		return nil, err
	}
	w := &aesWriter{h: h, raw: raw, c: c, mac: hmac.New(sha1.New, mac), size: int64(len(salt) + 2)}
	if method == zip.Deflate {
		w.fw, _ = flate.NewWriter(cipherSink{w}, flate.DefaultCompression)
	}
	return w, nil
}

// msDosTime is t in the zip header's local date and time fields.
func msDosTime(t time.Time) (date, tm uint16) {
	if t.Year() < 1980 {
		t = time.Date(1980, 1, 1, 0, 0, 0, 0, time.Local)
	}
	date = uint16(t.Day() + int(t.Month())<<5 + (t.Year()-1980)<<9)
	tm = uint16(t.Second()/2 + t.Minute()<<5 + t.Hour()<<11)
	return
}

type aesWriter struct {
	h    *zip.FileHeader
	raw  io.Writer
	c    *ctr
	mac  hash.Hash
	fw   *flate.Writer // nil for Store
	size int64         // bytes written to raw
	n    int64         // bytes given
}

// cipherSink encrypts what the compressor writes.
type cipherSink struct{ w *aesWriter }

func (s cipherSink) Write(p []byte) (int, error) {
	buf := make([]byte, len(p))
	s.w.c.xor(buf, p)
	s.w.mac.Write(buf)
	n, err := s.w.raw.Write(buf)
	s.w.size += int64(n)
	return len(p), err
}

func (w *aesWriter) Write(p []byte) (int, error) {
	w.n += int64(len(p))
	if w.fw != nil {
		return w.fw.Write(p)
	}
	return cipherSink{w}.Write(p)
}

func (w *aesWriter) Close() error {
	if w.fw != nil {
		if err := w.fw.Close(); err != nil {
			return err
		}
	}
	code := w.mac.Sum(nil)[:10]
	if _, err := w.raw.Write(code); err != nil {
		return err
	}
	w.size += 10
	w.h.CompressedSize64 = uint64(w.size)
	w.h.UncompressedSize64 = uint64(w.n)
	// archive/zip writes the 32-bit fields into the central directory
	// of a raw entry that is not zip64
	w.h.CompressedSize = uint32(min(w.size, 0xffffffff)) //nolint:staticcheck
	w.h.UncompressedSize = uint32(min(w.n, 0xffffffff))  //nolint:staticcheck
	return nil
}

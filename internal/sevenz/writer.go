// Package sevenz writes 7z archives: one solid LZMA2 block, optionally
// encrypted with AES-256 as 7-Zip does (names stay readable).
package sevenz

import (
	"bufio"
	"bytes"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"hash"
	"hash/crc32"
	"io"
	"io/fs"
	"os"
	"strings"
	"time"
	"unicode/utf16"

	"github.com/ulikunitz/xz/lzma"
)

const (
	dictSize   = 16 << 20
	dictProp   = 24 // LZMA2's code for 16 MiB
	aesCycles  = 19 // 2^19 SHA-256 rounds, as 7-Zip
	unixAttrib = 0x8000
	dirAttrib  = 0x10
)

type entry struct {
	name  string
	dir   bool
	mode  fs.FileMode
	mtime time.Time
	size  uint64
	crc   uint32
}

// Writer writes a 7z archive to out. The compressed data waits in a
// temporary file until Close, which writes the whole archive.
type Writer struct {
	out      io.Writer
	password string
	tmp      *os.File
	tmpBuf   *bufio.Writer
	packed   *counter // what goes to tmp (after AES)
	lz       *lzma.Writer2
	lzOut    *counter // LZMA2 output (before AES)
	enc      *cbcWriter
	aesProps []byte
	files    []*entry
	cur      *entry
	curCRC   hash.Hash32
	total    uint64
	closed   bool
}

type counter struct {
	w io.Writer
	n uint64
}

func (c *counter) Write(p []byte) (int, error) {
	n, err := c.w.Write(p)
	c.n += uint64(n)
	return n, err
}

// NewWriter starts an archive; with a password the data is encrypted.
func NewWriter(out io.Writer, password string) (*Writer, error) {
	tmp, err := os.CreateTemp("", "twinfm-7z-*")
	if err != nil {
		return nil, err
	}
	w := &Writer{out: out, password: password, tmp: tmp}
	w.tmpBuf = bufio.NewWriterSize(tmp, 1<<20)
	w.packed = &counter{w: w.tmpBuf}
	var lzDst io.Writer = w.packed
	if password != "" {
		iv := make([]byte, 16)
		if _, err := rand.Read(iv); err != nil {
			w.abort()
			return nil, err
		}
		key := deriveKey(password, nil, aesCycles)
		b, _ := aes.NewCipher(key)
		w.enc = &cbcWriter{w: w.packed, m: cipher.NewCBCEncrypter(b, iv)}
		w.aesProps = append([]byte{aesCycles | 0x40, 0x0F}, iv...)
		lzDst = w.enc
	}
	w.lzOut = &counter{w: lzDst}
	w.lz, err = lzma.Writer2Config{DictCap: dictSize}.NewWriter2(w.lzOut)
	if err != nil {
		w.abort()
		return nil, err
	}
	return w, nil
}

func (w *Writer) abort() {
	w.tmp.Close()
	os.Remove(w.tmp.Name())
}

func clean(name string) string {
	return strings.Trim(strings.ReplaceAll(name, "\\", "/"), "/")
}

func (w *Writer) endFile() {
	if w.cur != nil {
		w.cur.crc = w.curCRC.Sum32()
		w.cur = nil
	}
}

// Create adds a file; write its contents before the next call.
func (w *Writer) Create(name string, mode fs.FileMode, mtime time.Time) (io.Writer, error) {
	if w.closed {
		return nil, errors.New("sevenz: closed")
	}
	w.endFile()
	e := &entry{name: clean(name), mode: mode, mtime: mtime}
	w.files = append(w.files, e)
	w.cur, w.curCRC = e, crc32.NewIEEE()
	return fileWriter{w}, nil
}

// Mkdir adds a folder.
func (w *Writer) Mkdir(name string, mode fs.FileMode, mtime time.Time) error {
	w.endFile()
	w.files = append(w.files, &entry{name: clean(name), dir: true, mode: mode | fs.ModeDir, mtime: mtime})
	return nil
}

type fileWriter struct{ w *Writer }

func (f fileWriter) Write(p []byte) (int, error) {
	w := f.w
	if w.cur == nil {
		return 0, errors.New("sevenz: write after the next entry was started")
	}
	n, err := w.lz.Write(p)
	w.cur.size += uint64(n)
	w.total += uint64(n)
	w.curCRC.Write(p[:n])
	return n, err
}

// Close finishes the archive and writes it out (it does not close out).
func (w *Writer) Close() error {
	if w.closed {
		return nil
	}
	w.closed = true
	w.endFile()
	defer w.abort()
	if err := w.lz.Close(); err != nil {
		return err
	}
	if w.enc != nil {
		if err := w.enc.Close(); err != nil {
			return err
		}
	}
	if err := w.tmpBuf.Flush(); err != nil {
		return err
	}
	header := w.header()
	var sh [32]byte
	copy(sh[:], "7z\xbc\xaf\x27\x1c\x00\x04")
	packed := w.packed.n
	if w.total == 0 {
		packed = 0 // no file has data: nothing is stored
	}
	binary.LittleEndian.PutUint64(sh[12:], packed)
	binary.LittleEndian.PutUint64(sh[20:], uint64(len(header)))
	binary.LittleEndian.PutUint32(sh[28:], crc32.ChecksumIEEE(header))
	binary.LittleEndian.PutUint32(sh[8:], crc32.ChecksumIEEE(sh[12:32]))
	if _, err := w.out.Write(sh[:]); err != nil {
		return err
	}
	if w.total > 0 {
		if _, err := w.tmp.Seek(0, io.SeekStart); err != nil {
			return err
		}
		if _, err := io.CopyN(w.out, w.tmp, int64(w.packed.n)); err != nil {
			return err
		}
	}
	_, err := w.out.Write(header)
	return err
}

// ---------------------------------------------------------------- header

type buf struct{ bytes.Buffer }

func (b *buf) num(v uint64) {
	if v < 0x80 {
		b.WriteByte(byte(v))
		return
	}
	for n := 1; n < 8; n++ {
		if v < 1<<(7*(n+1)) {
			b.WriteByte(byte(0xFF<<(8-n)) | byte(v>>(8*n)))
			for i := 0; i < n; i++ {
				b.WriteByte(byte(v >> (8 * i)))
			}
			return
		}
	}
	b.WriteByte(0xFF)
	binary.Write(b, binary.LittleEndian, v)
}

func (b *buf) bits(v []bool) {
	var cur byte
	for i, x := range v {
		if x {
			cur |= 0x80 >> (i % 8)
		}
		if i%8 == 7 {
			b.WriteByte(cur)
			cur = 0
		}
	}
	if len(v)%8 != 0 {
		b.WriteByte(cur)
	}
}

// prop writes a file property: its id, its size, its data.
func (b *buf) prop(id byte, data []byte) {
	b.WriteByte(id)
	b.num(uint64(len(data)))
	b.Write(data)
}

const (
	kEnd, kHeader, kMainStreams, kFilesInfo = 0x00, 0x01, 0x04, 0x05
	kPackInfo, kUnpackInfo, kSubStreams     = 0x06, 0x07, 0x08
	kSize, kCRC, kFolder, kCodersUnpackSize = 0x09, 0x0A, 0x0B, 0x0C
	kNumUnpackStream, kEmptyStream          = 0x0D, 0x0E
	kEmptyFile, kName, kMTime, kAttributes  = 0x0F, 0x11, 0x14, 0x15
)

func (w *Writer) header() []byte {
	var h buf
	h.WriteByte(kHeader)
	var withData []*entry
	for _, e := range w.files {
		if !e.dir && e.size > 0 {
			withData = append(withData, e)
		}
	}
	if len(withData) > 0 {
		h.WriteByte(kMainStreams)
		h.WriteByte(kPackInfo)
		h.num(0) // pack position
		h.num(1)
		h.WriteByte(kSize)
		h.num(w.packed.n)
		h.WriteByte(kEnd)

		h.WriteByte(kUnpackInfo)
		h.WriteByte(kFolder)
		h.num(1) // folders
		h.WriteByte(0)
		if w.enc == nil {
			h.num(1) // coders
			h.WriteByte(0x21)
			h.WriteByte(0x21) // LZMA2
			h.num(1)
			h.WriteByte(dictProp)
		} else {
			// the decoder that reads the packed data first
			h.num(2)
			h.WriteByte(0x24)
			h.Write([]byte{0x06, 0xF1, 0x07, 0x01}) // AES-256 + SHA-256
			h.num(uint64(len(w.aesProps)))
			h.Write(w.aesProps)
			h.WriteByte(0x21)
			h.WriteByte(0x21) // LZMA2
			h.num(1)
			h.WriteByte(dictProp)
			h.num(1) // bind pair: LZMA2's input ...
			h.num(0) // ... is AES's output
		}
		h.WriteByte(kCodersUnpackSize)
		if w.enc != nil {
			h.num(w.lzOut.n)
		}
		h.num(w.total)
		h.WriteByte(kEnd)

		h.WriteByte(kSubStreams)
		h.WriteByte(kNumUnpackStream)
		h.num(uint64(len(withData)))
		if len(withData) > 1 {
			h.WriteByte(kSize)
			for _, e := range withData[:len(withData)-1] {
				h.num(e.size)
			}
		}
		h.WriteByte(kCRC)
		h.WriteByte(1) // all defined
		for _, e := range withData {
			binary.Write(&h, binary.LittleEndian, e.crc)
		}
		h.WriteByte(kEnd)
		h.WriteByte(kEnd)
	}

	h.WriteByte(kFilesInfo)
	h.num(uint64(len(w.files)))
	empty := make([]bool, len(w.files))
	var emptyFile []bool
	anyEmpty := false
	for i, e := range w.files {
		if e.dir || e.size == 0 {
			empty[i], anyEmpty = true, true
			emptyFile = append(emptyFile, !e.dir)
		}
	}
	if anyEmpty {
		var b buf
		b.bits(empty)
		h.prop(kEmptyStream, b.Bytes())
		b.Reset()
		b.bits(emptyFile)
		h.prop(kEmptyFile, b.Bytes())
	}
	var names buf
	names.WriteByte(0) // not external
	for _, e := range w.files {
		for _, u := range utf16.Encode([]rune(e.name)) {
			binary.Write(&names, binary.LittleEndian, u)
		}
		names.Write([]byte{0, 0})
	}
	h.prop(kName, names.Bytes())
	var times buf
	times.Write([]byte{1, 0}) // all defined, not external
	for _, e := range w.files {
		binary.Write(&times, binary.LittleEndian, fileTime(e.mtime))
	}
	h.prop(kMTime, times.Bytes())
	var attrs buf
	attrs.Write([]byte{1, 0})
	for _, e := range w.files {
		a := uint32(unixAttrib) | uint32(unixMode(e.mode))<<16
		if e.dir {
			a |= dirAttrib
		}
		binary.Write(&attrs, binary.LittleEndian, a)
	}
	h.prop(kAttributes, attrs.Bytes())
	h.WriteByte(kEnd)
	h.WriteByte(kEnd)
	return h.Bytes()
}

func fileTime(t time.Time) uint64 {
	if t.IsZero() {
		t = time.Now()
	}
	return uint64(t.UnixNano()/100 + 116444736000000000)
}

// unixMode is the st_mode of mode.
func unixMode(m fs.FileMode) uint32 {
	mode := uint32(m.Perm())
	switch {
	case m.IsDir():
		mode |= 0o040000
	case m&fs.ModeSymlink != 0:
		mode |= 0o120000
	default:
		mode |= 0o100000
	}
	if mode&0o777 == 0 {
		if m.IsDir() {
			mode |= 0o755
		} else {
			mode |= 0o644
		}
	}
	return mode
}

// ---------------------------------------------------------------- AES

// deriveKey is 7-Zip's key: SHA-256 over 2^cycles rounds of the salt,
// the UTF-16LE password and a counter.
func deriveKey(password string, salt []byte, cycles int) []byte {
	var pw []byte
	for _, u := range utf16.Encode([]rune(password)) {
		pw = binary.LittleEndian.AppendUint16(pw, u)
	}
	h := sha256.New()
	var ctr [8]byte
	block := make([]byte, 0, len(salt)+len(pw)+8)
	for i := uint64(0); i < 1<<cycles; i++ {
		binary.LittleEndian.PutUint64(ctr[:], i)
		block = append(append(append(block[:0], salt...), pw...), ctr[:]...)
		h.Write(block)
	}
	return h.Sum(nil)
}

type cbcWriter struct {
	w   io.Writer
	m   cipher.BlockMode
	buf []byte
}

func (c *cbcWriter) Write(p []byte) (int, error) {
	c.buf = append(c.buf, p...)
	if n := len(c.buf) / 16 * 16; n >= 64<<10 {
		out := make([]byte, n)
		c.m.CryptBlocks(out, c.buf[:n])
		c.buf = append(c.buf[:0], c.buf[n:]...)
		if _, err := c.w.Write(out); err != nil {
			return 0, err
		}
	}
	return len(p), nil
}

// Close pads the last block with zeros, as 7-Zip does.
func (c *cbcWriter) Close() error {
	if r := len(c.buf) % 16; r != 0 {
		c.buf = append(c.buf, make([]byte, 16-r)...)
	}
	if len(c.buf) == 0 {
		return nil
	}
	out := make([]byte, len(c.buf))
	c.m.CryptBlocks(out, c.buf)
	c.buf = nil
	_, err := c.w.Write(out)
	return err
}

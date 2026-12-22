// Package carve looks inside a file for other files (as binwalk does):
// known signatures at any offset, data after the end of a picture or an
// archive, and the entropy of each part (compressed or encrypted data is
// near 8 bits a byte, text near 4–5, empty space 0).
package carve

import (
	"bytes"
	"encoding/binary"
	"hash/crc32"
	"io"
	"math"
	"os"
	"sort"
)

// Found is one embedded thing.
type Found struct {
	Offset int64
	Kind   string
	End    int64 // where it ends, when its format says so; 0: not known
	Note   string
}

type sig struct {
	magic []byte
	kind  string
	// check tells a real start from a chance match and gives the end
	check func(data []byte, off int) (end int, ok bool)
}

func anyEnd(_ []byte, _ int) (int, bool) { return 0, true }

// pngEnd: chunks up to IEND.
func pngEnd(d []byte, off int) (int, bool) {
	p := off + 8
	for p+12 <= len(d) {
		n := int(binary.BigEndian.Uint32(d[p:]))
		typ := string(d[p+4 : p+8])
		if n < 0 || p+12+n > len(d) {
			return 0, p == off+8 // a truncated first chunk is no PNG
		}
		if p == off+8 && typ != "IHDR" {
			return 0, false
		}
		p += 12 + n
		if typ == "IEND" {
			return p, true
		}
	}
	return 0, true
}

// jpegEnd: segments up to the scan, then the EOI marker after it.
func jpegEnd(d []byte, off int) (int, bool) {
	p := off + 2
	for p+4 <= len(d) {
		if d[p] != 0xFF {
			return 0, p > off+2
		}
		m := d[p+1]
		if m == 0xD8 || (m >= 0xD0 && m <= 0xD7) || m == 0x01 || m == 0xFF {
			p += 2
			continue
		}
		n := int(binary.BigEndian.Uint16(d[p+2:]))
		if n < 2 {
			return 0, false
		}
		p += 2 + n
		if m == 0xDA { // start of scan: the data runs to FFD9
			for q := p; q+1 < len(d); q++ {
				if d[q] == 0xFF && d[q+1] == 0xD9 {
					return q + 2, true
				}
			}
			return 0, true
		}
	}
	return 0, true
}

// zipEnd: the end-of-central-directory record after this local header.
func zipEnd(d []byte, off int) (int, bool) {
	if off+30 > len(d) {
		return 0, false
	}
	if v := binary.LittleEndian.Uint16(d[off+4:]); v > 63 { // "version needed"
		return 0, false
	}
	i := bytes.Index(d[off:], []byte("PK\x05\x06"))
	if i < 0 || off+i+22 > len(d) {
		return 0, true
	}
	e := off + i
	return e + 22 + int(binary.LittleEndian.Uint16(d[e+20:])), true
}

func gifEnd(d []byte, off int) (int, bool) {
	if off+6 > len(d) || (string(d[off:off+6]) != "GIF87a" && string(d[off:off+6]) != "GIF89a") {
		return 0, false
	}
	return 0, true
}

func peCheck(d []byte, off int) (int, bool) {
	if off+0x40 > len(d) {
		return 0, false
	}
	pe := int(binary.LittleEndian.Uint32(d[off+0x3c:]))
	return 0, pe > 0 && off+pe+4 <= len(d) && string(d[off+pe:off+pe+4]) == "PE\x00\x00"
}

func elfCheck(d []byte, off int) (int, bool) {
	return 0, off+6 <= len(d) && (d[off+4] == 1 || d[off+4] == 2) && (d[off+5] == 1 || d[off+5] == 2)
}

func gzipCheck(d []byte, off int) (int, bool) {
	return 0, off+10 <= len(d) && d[off+3]&0xE0 == 0 // reserved flag bits are zero
}

func pdfEnd(d []byte, off int) (int, bool) {
	i := bytes.LastIndex(d[off:], []byte("%%EOF"))
	if i < 0 {
		return 0, true
	}
	e := off + i + 5
	for e < len(d) && (d[e] == '\r' || d[e] == '\n') {
		e++
	}
	return e, true
}

var sigs = []sig{
	{[]byte("\x89PNG\r\n\x1a\n"), "PNG picture", pngEnd},
	{[]byte{0xFF, 0xD8, 0xFF}, "JPEG picture", jpegEnd},
	{[]byte("GIF8"), "GIF picture", gifEnd},
	{[]byte("PK\x03\x04"), "ZIP archive (also docx, xlsx, jar, apk)", zipEnd},
	{[]byte{0x1F, 0x8B, 0x08}, "gzip data", gzipCheck},
	{[]byte("7z\xBC\xAF\x27\x1C"), "7-Zip archive", anyEnd},
	{[]byte("Rar!\x1A\x07"), "RAR archive", anyEnd},
	{[]byte{0xFD, '7', 'z', 'X', 'Z', 0x00}, "xz data", func(d []byte, off int) (int, bool) {
		// the stream flags and their CRC32 follow the magic
		return 0, off+12 <= len(d) && d[off+6] == 0 && d[off+7] <= 0x0F && crc32.ChecksumIEEE(d[off+6:off+8]) == binary.LittleEndian.Uint32(d[off+8:])
	}},
	{[]byte("BZh"), "bzip2 data", func(d []byte, off int) (int, bool) {
		return 0, off+10 <= len(d) && d[off+3] >= '1' && d[off+3] <= '9' && string(d[off+4:off+10]) == "1AY&SY"
	}},
	{[]byte("%PDF-"), "PDF document", pdfEnd},
	{[]byte("\x7fELF"), "ELF program", elfCheck},
	{[]byte("MZ"), "Windows program (PE)", peCheck},
	{[]byte("SQLite format 3\x00"), "SQLite database", anyEnd},
	{[]byte("OggS\x00"), "Ogg audio/video", anyEnd},
	{[]byte("-----BEGIN "), "PEM block (a key or certificate)", anyEnd},
	{[]byte("ustar"), "tar archive", func(d []byte, off int) (int, bool) { return 0, off >= 257 }},
}

// Scan reads a file (up to limit bytes) for embedded things.
func Scan(p string, limit int64) ([]Found, error) {
	f, err := os.Open(p)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	d, err := io.ReadAll(io.LimitReader(f, limit))
	if err != nil {
		return nil, err
	}
	return ScanBytes(d), nil
}

// ScanBytes is Scan on data in memory.
func ScanBytes(d []byte) []Found {
	var out []Found
	for _, s := range sigs {
		for i := 0; ; {
			j := bytes.Index(d[i:], s.magic)
			if j < 0 {
				break
			}
			off := i + j
			i = off + 1
			end, ok := s.check(d, off)
			if !ok {
				continue
			}
			kind := s.kind
			at := int64(off)
			if s.kind == "tar archive" {
				at -= 257 // the magic is inside the first header
			}
			out = append(out, Found{Offset: at, Kind: kind, End: int64(end)})
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].Offset < out[j].Offset })
	// a later entry of the same archive (a ZIP's second file header) ends
	// where the archive ends: it is that archive, not another one
	kept := out[:0]
	for _, f := range out {
		same := false
		for _, k := range kept {
			if k.Kind == f.Kind && k.End > 0 && f.End == k.End && f.Offset > k.Offset {
				same = true
				break
			}
		}
		if !same {
			kept = append(kept, f)
		}
	}
	out = kept
	// things inside a found thing that ends are its own parts, except at
	// offset 0 the file itself; data after the end of the first one is a
	// classic way to hide something
	if len(out) > 0 && out[0].Offset == 0 && out[0].End > 0 && out[0].End < int64(len(d)) {
		rest := d[out[0].End:]
		if len(bytes.Trim(rest, "\x00\r\n ")) > 0 {
			out = append(out, Found{Offset: out[0].End, Kind: "data after the end", End: int64(len(d)),
				Note: "bytes after where the " + out[0].Kind + " ends: viewers ignore them"})
			// at one offset the note first, then what was found there
			sort.SliceStable(out, func(i, j int) bool {
				if out[i].Offset != out[j].Offset {
					return out[i].Offset < out[j].Offset
				}
				return out[i].Kind == "data after the end" && out[j].Kind != "data after the end"
			})
		}
	}
	return out
}

// Entropy gives the bits a byte (0..8) of each block of the file.
func Entropy(p string, blocks int, limit int64) ([]float64, int64, error) {
	f, err := os.Open(p)
	if err != nil {
		return nil, 0, err
	}
	defer f.Close()
	d, err := io.ReadAll(io.LimitReader(f, limit))
	if err != nil {
		return nil, 0, err
	}
	return EntropyBytes(d, blocks), int64(len(d)), nil
}

// EntropyBytes is Entropy on data in memory.
func EntropyBytes(d []byte, blocks int) []float64 {
	if len(d) == 0 || blocks <= 0 {
		return nil
	}
	size := (len(d) + blocks - 1) / blocks
	size = max(size, 256)
	var out []float64
	for off := 0; off < len(d); off += size {
		out = append(out, entropy(d[off:min(off+size, len(d))]))
	}
	return out
}

func entropy(b []byte) float64 {
	var c [256]int
	for _, x := range b {
		c[x]++
	}
	h := 0.0
	n := float64(len(b))
	for _, k := range c {
		if k > 0 {
			p := float64(k) / n
			h -= p * math.Log2(p)
		}
	}
	return h
}

// Extract copies the bytes from off to end (0: the file's end) into dst,
// never over an existing file.
func Extract(src string, off, end int64, dst string) (int64, error) {
	in, err := os.Open(src)
	if err != nil {
		return 0, err
	}
	defer in.Close()
	if _, err := in.Seek(off, io.SeekStart); err != nil {
		return 0, err
	}
	var r io.Reader = in
	if end > off {
		r = io.LimitReader(in, end-off)
	}
	out, err := os.OpenFile(dst, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o644)
	if err != nil {
		return 0, err
	}
	n, err := io.Copy(out, r)
	if cerr := out.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		os.Remove(dst)
	}
	return n, err
}

package maldoc

import (
	"bytes"
	"encoding/binary"
	"errors"
	"strings"
	"unicode/utf16"
)

// A reader of the Compound File Binary format (MS-CFB): the container of
// .doc, .xls, .ppt, .msg and of the VBA project inside an OOXML file.

var cfbMagic = []byte{0xD0, 0xCF, 0x11, 0xE0, 0xA1, 0xB1, 0x1A, 0xE1}

const (
	cfbFree    = 0xFFFFFFFF
	cfbEnd     = 0xFFFFFFFE
	cfbMaxRead = 512 << 20
)

type cfbEntry struct {
	name               string
	kind               byte // 1 storage, 2 stream, 5 root
	left, right, child uint32
	start              uint32
	size               uint64
}

type cfb struct {
	data     []byte
	ssize    int
	fat      []uint32
	minifat  []uint32
	entries  []cfbEntry
	ministrm []byte
	cutoff   uint64
	streams  map[string]int // full path ("Macros/VBA/dir") → entry
	storages map[string]bool
}

func isCFB(b []byte) bool { return len(b) >= 512 && bytes.Equal(b[:8], cfbMagic) }

func (c *cfb) sector(n uint32) []byte {
	off := (int(n) + 1) * c.ssize
	if n >= cfbEnd-0x10 || off < 0 || off+c.ssize > len(c.data) {
		return nil
	}
	return c.data[off : off+c.ssize]
}

// chain reads the sectors from start, following table, up to max bytes.
func (c *cfb) chain(start uint32, table []uint32, read func(uint32) []byte, unit int, max uint64) ([]byte, error) {
	var out []byte
	seen := map[uint32]bool{}
	for n := start; n != cfbEnd; {
		if n == cfbFree || seen[n] || int(n) >= len(table) && table != nil {
			if n == cfbFree && len(out) > 0 {
				break
			}
			return out, errors.New("broken sector chain")
		}
		seen[n] = true
		s := read(n)
		if s == nil {
			return out, errors.New("sector out of the file")
		}
		out = append(out, s...)
		if uint64(len(out)) >= max || len(out) > cfbMaxRead {
			break
		}
		if table == nil {
			break
		}
		n = table[n]
	}
	if uint64(len(out)) > max {
		out = out[:max]
	}
	_ = unit
	return out, nil
}

func u32s(b []byte) []uint32 {
	out := make([]uint32, len(b)/4)
	for i := range out {
		out[i] = binary.LittleEndian.Uint32(b[i*4:])
	}
	return out
}

func openCFB(b []byte) (*cfb, error) {
	if !isCFB(b) {
		return nil, errors.New("not a compound file")
	}
	shift := binary.LittleEndian.Uint16(b[0x1E:])
	if shift != 9 && shift != 12 {
		return nil, errors.New("bad sector size")
	}
	c := &cfb{data: b, ssize: 1 << shift, cutoff: uint64(binary.LittleEndian.Uint32(b[0x38:]))}
	if c.cutoff == 0 || c.cutoff > 1<<20 {
		c.cutoff = 4096
	}
	nfat := binary.LittleEndian.Uint32(b[0x2C:])
	firstDir := binary.LittleEndian.Uint32(b[0x30:])
	firstMini := binary.LittleEndian.Uint32(b[0x3C:])
	difat := u32s(b[0x4C:0x200])
	next := binary.LittleEndian.Uint32(b[0x44:])
	for i := 0; next != cfbEnd && next != cfbFree && i < 1<<16; i++ {
		s := c.sector(next)
		if s == nil {
			break
		}
		v := u32s(s)
		difat = append(difat, v[:len(v)-1]...)
		next = v[len(v)-1]
	}
	for _, n := range difat {
		if uint32(len(c.fat)) >= nfat*uint32(c.ssize/4) || n == cfbFree {
			continue
		}
		s := c.sector(n)
		if s == nil {
			return nil, errors.New("FAT sector out of the file")
		}
		c.fat = append(c.fat, u32s(s)...)
	}
	dir, err := c.chain(firstDir, c.fat, c.sector, c.ssize, cfbMaxRead)
	if err != nil && len(dir) == 0 {
		return nil, err
	}
	for i := 0; i+128 <= len(dir); i += 128 {
		e := dir[i : i+128]
		nl := int(binary.LittleEndian.Uint16(e[0x40:]))
		if nl > 64 {
			nl = 64
		}
		u := make([]uint16, 0, 32)
		for j := 0; j+1 < nl; j += 2 {
			if v := binary.LittleEndian.Uint16(e[j:]); v != 0 {
				u = append(u, v)
			}
		}
		size := binary.LittleEndian.Uint64(e[0x78:])
		if shift == 9 {
			size &= 0xFFFFFFFF
		}
		c.entries = append(c.entries, cfbEntry{name: string(utf16.Decode(u)), kind: e[0x42],
			left: binary.LittleEndian.Uint32(e[0x44:]), right: binary.LittleEndian.Uint32(e[0x48:]),
			child: binary.LittleEndian.Uint32(e[0x4C:]), start: binary.LittleEndian.Uint32(e[0x74:]), size: size})
	}
	if len(c.entries) == 0 || c.entries[0].kind != 5 {
		return nil, errors.New("no root entry")
	}
	if firstMini != cfbEnd && firstMini != cfbFree {
		m, _ := c.chain(firstMini, c.fat, c.sector, c.ssize, cfbMaxRead)
		c.minifat = u32s(m)
	}
	root := c.entries[0]
	c.ministrm, _ = c.chain(root.start, c.fat, c.sector, c.ssize, root.size)
	c.streams, c.storages = map[string]int{}, map[string]bool{}
	c.walk(root.child, "", map[uint32]bool{})
	return c, nil
}

// walk visits the red-black tree of a storage's children.
func (c *cfb) walk(i uint32, prefix string, seen map[uint32]bool) {
	if i == cfbFree || int(i) >= len(c.entries) || seen[i] || len(seen) > 100000 {
		return
	}
	seen[i] = true
	e := c.entries[i]
	c.walk(e.left, prefix, seen)
	c.walk(e.right, prefix, seen)
	p := prefix + e.name
	switch e.kind {
	case 1:
		c.storages[p] = true
		c.walk(e.child, p+"/", seen)
	case 2:
		c.streams[p] = int(i)
	}
}

func (c *cfb) mini(n uint32) []byte {
	off := int(n) * 64
	if off < 0 || off+64 > len(c.ministrm) {
		return nil
	}
	return c.ministrm[off : off+64]
}

// stream reads a stream by its path; names are compared without case.
func (c *cfb) stream(path string) ([]byte, bool) {
	i, ok := c.streams[path]
	if !ok {
		for p, j := range c.streams {
			if strings.EqualFold(p, path) {
				i, ok = j, true
				break
			}
		}
	}
	if !ok {
		return nil, false
	}
	e := c.entries[i]
	if e.size == 0 {
		return nil, true
	}
	var b []byte
	if e.size < c.cutoff {
		b, _ = c.chain(e.start, c.minifat, c.mini, 64, e.size)
	} else {
		b, _ = c.chain(e.start, c.fat, c.sector, c.ssize, e.size)
	}
	return b, true
}

// find gives the stream paths ending in name (without case).
func (c *cfb) find(name string) []string {
	var out []string
	for p := range c.streams {
		if strings.EqualFold(p, name) || strings.HasSuffix(strings.ToLower(p), "/"+strings.ToLower(name)) {
			out = append(out, p)
		}
	}
	return out
}

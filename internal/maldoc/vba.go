package maldoc

import (
	"encoding/binary"
	"errors"
	"strings"

	"golang.org/x/text/encoding/charmap"
)

// VBA projects (MS-OVBA): the module sources, compressed in the module
// streams after their p-code.

// decompress undoes the VBA compression (MS-OVBA 2.4.1).
func decompress(in []byte) ([]byte, error) {
	if len(in) == 0 || in[0] != 1 {
		return nil, errors.New("not a VBA compressed container")
	}
	var out []byte
	pos := 1
	for pos+2 <= len(in) {
		hdr := binary.LittleEndian.Uint16(in[pos:])
		size := int(hdr&0x0FFF) + 3 // the chunk with its header
		if hdr>>12&7 != 3 {
			return out, errors.New("bad chunk signature")
		}
		end := pos + size
		if end > len(in) {
			end = len(in)
		}
		start := len(out)
		pos += 2
		if hdr&0x8000 == 0 { // raw: 4096 bytes as they are
			n := min(4096, end-pos)
			out = append(out, in[pos:pos+n]...)
			pos = end
			continue
		}
		for pos < end {
			flags := in[pos]
			pos++
			for bit := 0; bit < 8 && pos < end; bit++ {
				if flags&(1<<bit) == 0 {
					out = append(out, in[pos])
					pos++
					continue
				}
				if pos+2 > end {
					return out, errors.New("cut copy token")
				}
				tok := binary.LittleEndian.Uint16(in[pos:])
				pos += 2
				// CopyToken help: bit count from the decompressed position
				d := len(out) - start
				bits := 4
				for (1 << bits) < d {
					bits++
				}
				bits = max(bits, 4)
				bits = min(bits, 12)
				lenMask := uint16(0xFFFF) >> bits
				length := int(tok&lenMask) + 3
				offset := int(tok>>(16-bits)) + 1
				if offset > d {
					return out, errors.New("copy token before the chunk")
				}
				from := len(out) - offset
				for k := 0; k < length; k++ {
					out = append(out, out[from+k])
				}
			}
		}
		if len(out) > 64<<20 {
			return out, errors.New("too big")
		}
	}
	return out, nil
}

// Module is one VBA module's source.
type Module struct {
	Name string
	Code string
}

func decodeCP(b []byte, cp uint16) string {
	var cm *charmap.Charmap
	switch cp {
	case 1250:
		cm = charmap.Windows1250
	case 1251:
		cm = charmap.Windows1251
	case 1252:
		cm = charmap.Windows1252
	case 1253:
		cm = charmap.Windows1253
	case 1254:
		cm = charmap.Windows1254
	case 1257:
		cm = charmap.Windows1257
	case 65001:
		return strings.ToValidUTF8(string(b), "?")
	}
	if cm == nil {
		cm = charmap.Windows1252
	}
	s, err := cm.NewDecoder().Bytes(b)
	if err != nil {
		return strings.ToValidUTF8(string(b), "?")
	}
	return string(s)
}

// vbaModules reads the modules of the VBA project whose dir stream is at
// dirPath ("…/VBA/dir").
func vbaModules(c *cfb, dirPath string) ([]Module, error) {
	raw, ok := c.stream(dirPath)
	if !ok {
		return nil, errors.New("no dir stream")
	}
	dir, err := decompress(raw)
	if err != nil && len(dir) == 0 {
		return nil, err
	}
	base := strings.TrimSuffix(dirPath, "dir")
	var mods []Module
	cp := uint16(1252)
	var name, stream string
	var offset uint32
	have := false
	flush := func() {
		if !have {
			return
		}
		have = false
		src, ok := c.stream(base + stream)
		if !ok || int(offset) > len(src) {
			mods = append(mods, Module{Name: name})
			return
		}
		code, _ := decompress(src[offset:])
		mods = append(mods, Module{Name: name, Code: strings.ReplaceAll(decodeCP(code, cp), "\r\n", "\n")})
	}
	for p := 0; p+6 <= len(dir); {
		id := binary.LittleEndian.Uint16(dir[p:])
		size := int(binary.LittleEndian.Uint32(dir[p+2:]))
		p += 6
		if id == 0x0009 { // PROJECTVERSION: Reserved(4)=4, then 4+2 bytes
			size = 6
		}
		if size < 0 || p+size > len(dir) {
			break
		}
		d := dir[p : p+size]
		p += size
		switch id {
		case 0x0003: // PROJECTCODEPAGE
			if len(d) >= 2 {
				cp = binary.LittleEndian.Uint16(d)
			}
		case 0x0019: // MODULENAME
			flush()
			name, stream, offset, have = decodeCP(d, cp), decodeCP(d, cp), 0, true
		case 0x001A: // MODULESTREAMNAME
			stream = decodeCP(d, cp)
		case 0x0031: // MODULEOFFSET
			if len(d) >= 4 {
				offset = binary.LittleEndian.Uint32(d)
			}
		case 0x002B: // the module's end
			flush()
		case 0x0010: // the dir stream's end
			flush()
			return mods, nil
		}
	}
	flush()
	return mods, nil
}

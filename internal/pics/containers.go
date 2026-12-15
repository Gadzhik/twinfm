package pics

import (
	"bytes"
	"encoding/binary"
	"strings"
)

// otherExif reads EXIF and XMP from the pictures that are not JPEG: HEIC,
// HEIF and AVIF (an ISO media file: phones since the iPhone 7), WebP and
// PNG.
func otherExif(b []byte) (*Exif, error) {
	var tiffData []byte
	var xmp string
	switch {
	case IsHEIF(b):
		tiffData, xmp = heifMeta(b)
	case len(b) >= 12 && string(b[:4]) == "RIFF" && string(b[8:12]) == "WEBP":
		tiffData, xmp = webpMeta(b)
	case len(b) >= 8 && string(b[:8]) == "\x89PNG\r\n\x1a\n":
		tiffData, xmp = pngMeta(b)
	default:
		return nil, ErrNoExif
	}
	var e *Exif
	if t := tiffStart(tiffData); t != nil {
		if x, err := parseTIFF(t); err == nil {
			e = x
		}
	}
	var place Written
	if xmp != "" {
		place = xmpPlace(xmp)
	}
	return finish(e, place, Written{})
}

// tiffStart skips what may come before the TIFF header: "Exif\0\0", or
// anything up to "II*\0" / "MM\0*".
func tiffStart(b []byte) []byte {
	b = bytes.TrimPrefix(b, []byte("Exif\x00\x00"))
	for i := 0; i+4 <= len(b) && i < 64; i++ {
		if s := string(b[i : i+4]); s == "II*\x00" || s == "MM\x00*" {
			return b[i:]
		}
	}
	return nil
}

// heifBrands are the ftyp brands of HEIC, HEIF and AVIF.
var heifBrands = map[string]bool{"heic": true, "heix": true, "hevc": true, "hevx": true, "heim": true, "heis": true, "hevm": true, "hevs": true, "mif1": true, "msf1": true, "avif": true, "avis": true}

// IsHEIF tells a HEIC, HEIF or AVIF file by its first bytes.
func IsHEIF(b []byte) bool {
	if len(b) < 12 || string(b[4:8]) != "ftyp" {
		return false
	}
	if heifBrands[string(b[8:12])] {
		return true
	}
	size := int(binary.BigEndian.Uint32(b))
	for i := 16; i+4 <= size && i+4 <= len(b); i += 4 { // the compatible brands
		if heifBrands[string(b[i:i+4])] {
			return true
		}
	}
	return false
}

type box struct {
	kind string
	body []byte
}

// boxes splits b into ISO media boxes.
func boxes(b []byte) []box {
	var out []box
	for len(b) >= 8 {
		size := uint64(binary.BigEndian.Uint32(b))
		kind := string(b[4:8])
		head := uint64(8)
		switch size {
		case 1:
			if len(b) < 16 {
				return out
			}
			size, head = binary.BigEndian.Uint64(b[8:]), 16
		case 0:
			size = uint64(len(b))
		}
		if size < head || size > uint64(len(b)) {
			return out
		}
		out = append(out, box{kind, b[head:size]})
		b = b[size:]
	}
	return out
}

// heifMeta finds the Exif item and the XMP item of a HEIF file through
// its meta box: iinf names the items, iloc says where their bytes are.
func heifMeta(b []byte) (tiffData []byte, xmp string) {
	var meta []byte
	for _, x := range boxes(b) {
		if x.kind == "meta" && len(x.body) > 4 {
			meta = x.body[4:] // a full box: version and flags
		}
	}
	if meta == nil {
		return nil, ""
	}
	kinds := map[uint32]string{}
	type extent struct{ off, n uint64 }
	where := map[uint32][]extent{}
	method := map[uint32]uint16{}
	var idat []byte
	for _, x := range boxes(meta) {
		switch x.kind {
		case "idat":
			idat = x.body
		case "iinf":
			if len(x.body) < 6 {
				continue
			}
			skip := 6 // version, flags, a 16-bit count
			if x.body[0] != 0 {
				skip = 8
			}
			if len(x.body) < skip {
				continue
			}
			for _, e := range boxes(x.body[skip:]) {
				d := e.body
				if e.kind != "infe" || len(d) < 4 || d[0] < 2 {
					continue
				}
				var id uint32
				if d[0] == 2 {
					if len(d) < 12 {
						continue
					}
					id, d = uint32(binary.BigEndian.Uint16(d[4:])), d[8:]
				} else {
					if len(d) < 14 {
						continue
					}
					id, d = binary.BigEndian.Uint32(d[4:]), d[10:]
				}
				kind := string(d[:4])
				if kind == "mime" {
					name, rest, _ := bytes.Cut(d[4:], []byte{0}) // the item name
					_ = name
					ct, _, _ := bytes.Cut(rest, []byte{0})
					kind = "mime:" + string(ct)
				}
				kinds[id] = kind
			}
		case "iloc":
			d := x.body
			if len(d) < 8 {
				continue
			}
			v := d[0]
			offSize, lenSize := int(d[4]>>4), int(d[4]&15)
			baseSize, indexSize := int(d[5]>>4), int(d[5]&15)
			if v != 1 && v != 2 {
				indexSize = 0
			}
			d = d[6:]
			read := func(n int) (uint64, bool) {
				if n > len(d) || (n != 0 && n != 2 && n != 4 && n != 8) {
					return 0, false
				}
				var u uint64
				for _, c := range d[:n] {
					u = u<<8 | uint64(c)
				}
				d = d[n:]
				return u, true
			}
			idSize := 2
			if v == 2 {
				idSize = 4
			}
			count, ok := read(idSize)
			for i := uint64(0); ok && i < count; i++ {
				var id64, cm, base, n uint64
				if id64, ok = read(idSize); !ok {
					break
				}
				if v == 1 || v == 2 {
					if cm, ok = read(2); !ok {
						break
					}
				}
				if _, ok = read(2); !ok { // the data reference
					break
				}
				if base, ok = read(baseSize); !ok {
					break
				}
				if n, ok = read(2); !ok {
					break
				}
				id := uint32(id64)
				method[id] = uint16(cm & 15)
				for j := uint64(0); ok && j < n; j++ {
					var off, size uint64
					if _, ok = read(indexSize); !ok {
						break
					}
					if off, ok = read(offSize); !ok {
						break
					}
					if size, ok = read(lenSize); !ok {
						break
					}
					where[id] = append(where[id], extent{base + off, size})
				}
			}
		}
	}
	data := func(id uint32) []byte {
		src := b
		if method[id] == 1 {
			src = idat
		} else if method[id] != 0 {
			return nil
		}
		var out []byte
		for _, e := range where[id] {
			if e.n == 0 {
				e.n = uint64(len(src)) - e.off
			}
			if e.off > uint64(len(src)) || e.n > uint64(len(src))-e.off {
				return nil
			}
			out = append(out, src[e.off:e.off+e.n]...)
		}
		return out
	}
	for id, k := range kinds {
		switch {
		case k == "Exif" && tiffData == nil:
			if d := data(id); len(d) > 4 {
				skip := uint64(binary.BigEndian.Uint32(d)) // to the TIFF header
				if 4+skip <= uint64(len(d)) {
					tiffData = d[4+skip:]
				}
				if tiffStart(tiffData) == nil {
					tiffData = d[4:]
				}
			}
		case strings.HasPrefix(k, "mime:") && strings.Contains(k, "rdf+xml") && xmp == "":
			xmp = string(data(id))
		}
	}
	return tiffData, xmp
}

// webpMeta reads the EXIF and XMP chunks of a WebP file.
func webpMeta(b []byte) (tiffData []byte, xmp string) {
	b = b[12:]
	for len(b) >= 8 {
		n := uint64(binary.LittleEndian.Uint32(b[4:]))
		if n > uint64(len(b)-8) {
			break
		}
		switch string(b[:4]) {
		case "EXIF":
			tiffData = b[8 : 8+n]
		case "XMP ":
			xmp = string(b[8 : 8+n])
		}
		n += n & 1 // chunks are padded to an even length
		if 8+n > uint64(len(b)) {
			break
		}
		b = b[8+n:]
	}
	return tiffData, xmp
}

// pngMeta reads a PNG's eXIf chunk and its XMP (an uncompressed iTXt
// with the keyword XML:com.adobe.xmp).
func pngMeta(b []byte) (tiffData []byte, xmp string) {
	b = b[8:]
	for len(b) >= 12 {
		n := uint64(binary.BigEndian.Uint32(b))
		if n > uint64(len(b)-12) {
			break
		}
		d := b[8 : 8+n]
		switch string(b[4:8]) {
		case "eXIf":
			tiffData = d
		case "iTXt":
			if k, rest, ok := bytes.Cut(d, []byte{0}); ok && string(k) == "XML:com.adobe.xmp" && len(rest) > 2 && rest[0] == 0 {
				// compression flag 0, method, then the language and the
				// translated keyword, each ended by a zero
				parts := bytes.SplitN(rest[2:], []byte{0}, 3)
				if len(parts) == 3 {
					xmp = string(parts[2])
				}
			}
		case "IDAT":
			if tiffData != nil {
				return tiffData, xmp
			}
		}
		b = b[12+n:]
	}
	return tiffData, xmp
}

package maldoc

import (
	"bytes"
	"compress/zlib"
	"encoding/binary"
	"io"
	"regexp"
	"sort"
	"strings"
)

// Compound files: .doc, .xls, .ppt, an encrypted OOXML, the VBA project
// of an OOXML file, embedded OLE objects.

func vbaProject(r *Report, b []byte, where string) {
	c, err := openCFB(b)
	if err != nil {
		r.add(Warn, where, err.Error(), "macros that could not be read")
		return
	}
	vbaIn(r, c, where)
}

func vbaIn(r *Report, c *cfb, where string) bool {
	dirs := c.find("VBA/dir")
	sort.Strings(dirs)
	for _, d := range dirs {
		mods, err := vbaModules(c, d)
		if err != nil {
			r.add(Warn, where, err.Error(), "macros that could not be read")
			continue
		}
		n := 0
		for _, m := range mods {
			if strings.TrimSpace(stripAttrs(m.Code)) == "" {
				continue
			}
			n++
			r.Modules = append(r.Modules, m)
			analyzeCode(r, m.Code, join(where, m.Name), VBA)
		}
		if n > 0 {
			r.add(Warn, where, "", "macros (VBA): %d modules with code", n)
		} else {
			r.add(Info, where, "", "a macro project with no code in it")
		}
	}
	return len(dirs) > 0
}

func stripAttrs(s string) string {
	var b strings.Builder
	for _, l := range strings.Split(s, "\n") {
		if !strings.HasPrefix(strings.TrimSpace(l), "Attribute VB_") {
			b.WriteString(l + "\n")
		}
	}
	return b.String()
}

func ole(r *Report, name string, data []byte, where string, depth int) string {
	c, err := openCFB(data)
	if err != nil {
		r.add(Info, where, err.Error(), "a damaged compound file")
		return "Compound file (OLE)"
	}
	kind := "Compound file (OLE)"
	has := func(p string) bool { _, ok := c.streams[p]; return ok }
	switch {
	case has("EncryptedPackage"):
		r.add(Warn, where, "", "a password-protected Office file: its contents cannot be checked, and a password sent with it is a common trick")
		return "Encrypted Office document"
	case has("WordDocument"):
		kind = "Word document (.doc)"
		wd, _ := c.stream("WordDocument")
		if f := docDDE(wd); f != "" {
			r.add(Bad, where, f, "a DDE field: it asks to start a program when the document opens")
		}
	case has("Workbook") || has("Book"):
		kind = "Excel workbook (.xls)"
		wb, ok := c.stream("Workbook")
		if !ok {
			wb, _ = c.stream("Book")
		}
		biff(r, wb, where)
	case has("PowerPoint Document"):
		kind = "PowerPoint presentation (.ppt)"
	case len(c.find("__properties_version1.0")) > 0:
		kind = "Outlook message (.msg)"
	case has("\x05SummaryInformation") && strings.HasSuffix(strings.ToLower(name), ".msi"):
		kind = "Windows installer (.msi)"
	}
	vbaIn(r, c, where)
	if kind == "PowerPoint presentation (.ppt)" {
		pd, _ := c.stream("PowerPoint Document")
		if !pptObjects(r, pd, where) && c.storages["_VBA_PROJECT_CUR"] == false && bytes.Contains(data, []byte("_VBA_PROJECT")) {
			r.add(Warn, where, "", "macros inside the presentation (not read here)")
		}
	}
	paths := make([]string, 0, len(c.streams))
	for p := range c.streams {
		paths = append(paths, p)
	}
	sort.Strings(paths)
	for _, p := range paths {
		base := p[strings.LastIndex(p, "/")+1:]
		switch {
		case strings.EqualFold(base, "Equation Native"):
			r.add(Bad, join(where, p), "", "an Equation Editor object: the old editor's holes (CVE-2017-11882) are a common attack")
		case base == "\x01Ole10Native":
			b, _ := c.stream(p)
			label := ole10Name(b)
			r.add(Warn, join(where, p), label, "an embedded file (%s)", label)
			if inner := ole10Data(b); inner != nil && depth < 3 {
				scanData(r, label, inner, join(where, label), depth+1)
			}
		case base == "\x01Ole" && bytes.Contains(mustStream(c, p), []byte{'h', 0, 't', 0, 't', 0, 'p', 0}):
			r.add(Bad, join(where, p), "", "an object linked to the web (CVE-2017-0199 kind)")
		}
	}
	for s := range c.storages {
		if strings.HasPrefix(s, "ObjectPool/") && !strings.Contains(s[len("ObjectPool/"):], "/") {
			r.add(Info, join(where, s), "", "an embedded object or file")
		}
	}
	return kind
}

func mustStream(c *cfb, p string) []byte { b, _ := c.stream(p); return b }

var (
	ddeNarrow = regexp.MustCompile(`(?i)\x13\s*(DDE(AUTO)?)\b[^\x14\x15]{0,300}`)
	ddeWide   = regexp.MustCompile(`(?i)\x13\x00(\s\x00)*D\x00D\x00E\x00((?:[^\x14\x15]\x00){0,300})`)
)

// docDDE finds a DDE field in a .doc's text: a field starts with 0x13,
// its code follows, 0x14 or 0x15 ends it. The text is 8-bit or UTF-16.
func docDDE(b []byte) string {
	if m := ddeNarrow.Find(b); m != nil {
		return strings.TrimSpace(decodeCP(m[1:], 1252))
	}
	if m := ddeWide.Find(b); m != nil {
		return strings.TrimSpace(wstr(append(m[2:], 0, 0)))
	}
	return ""
}

// Ole10Native: size(4) flags(2) label\0 path\0 …: the OLE Package's file.
func ole10Name(b []byte) string {
	if len(b) < 7 {
		return "?"
	}
	rest := b[6:]
	if i := bytes.IndexByte(rest, 0); i > 0 {
		return string(rest[:i])
	}
	return "?"
}

func ole10Data(b []byte) []byte {
	if len(b) < 7 {
		return nil
	}
	p := 6
	str := func() bool { // a string ending in 0
		i := bytes.IndexByte(b[p:], 0)
		if i < 0 {
			return false
		}
		p += i + 1
		return true
	}
	if !str() || !str() { // label, source path
		return nil
	}
	p += 8                    // two numbers
	if p > len(b) || !str() { // the temp path
		return nil
	}
	if p+4 > len(b) {
		return nil
	}
	size := int(binary.LittleEndian.Uint32(b[p:]))
	p += 4
	if size <= 0 || size > len(b)-p {
		return nil
	}
	return b[p : p+size]
}

// biff looks at an .xls Workbook stream: macro sheets, hidden sheets,
// encryption.
func biff(r *Report, b []byte, where string) {
	for p := 0; p+4 <= len(b); {
		typ := binary.LittleEndian.Uint16(b[p:])
		n := int(binary.LittleEndian.Uint16(b[p+2:]))
		p += 4
		if p+n > len(b) {
			break
		}
		d := b[p : p+n]
		p += n
		switch typ {
		case 0x002F: // FILEPASS
			r.add(Warn, where, "", "a password-protected Office file: its contents cannot be checked, and a password sent with it is a common trick")
			return
		case 0x0085: // BOUNDSHEET8: lbPlyPos(4) hsState(1) dt(1) name
			if len(d) < 8 {
				continue
			}
			state, dt := d[4]&3, d[5]
			name := biffString(d[6:])
			if dt == 1 {
				r.add(Bad, where, name, "an Excel 4.0 (XLM) macro sheet: old macros that malware uses because they are checked less")
			}
			switch state {
			case 1:
				r.add(Info, where, name, "a hidden sheet")
			case 2:
				r.add(Warn, where, name, "a sheet hidden so it cannot be shown from Excel's menu (very hidden)")
			}
		}
	}
}

// ShortXLUnicodeString: cch(1) fHighByte(1) chars.
func biffString(b []byte) string {
	if len(b) < 2 {
		return ""
	}
	n, wide := int(b[0]), b[1]&1 == 1
	b = b[2:]
	if wide {
		var s []rune
		for i := 0; i+1 < len(b) && len(s) < n; i += 2 {
			s = append(s, rune(binary.LittleEndian.Uint16(b[i:])))
		}
		return string(s)
	}
	if n > len(b) {
		n = len(b)
	}
	return decodeCP(b[:n], 1252)
}

// pptObjects reads the storages a .ppt keeps in its records (MS-PPT
// ExOleObjStg, type 0x1011, zlib-packed when its instance is 1): the VBA
// project of the presentation is one of them. It tells whether macros
// were found.
func pptObjects(r *Report, b []byte, where string) bool {
	found := false
	for off, n := 0, 0; off+8 <= len(b) && n < 100000; n++ {
		verInst := binary.LittleEndian.Uint16(b[off:])
		typ := binary.LittleEndian.Uint16(b[off+2:])
		size := int(binary.LittleEndian.Uint32(b[off+4:]))
		if verInst&0xF == 0xF { // a container: its records follow
			off += 8
			continue
		}
		end := off + 8 + size
		if size < 0 || end > len(b) || end < off {
			break
		}
		if typ == 0x1011 {
			data := b[off+8 : end]
			if verInst>>4 == 1 && len(data) > 4 { // packed: its size, then zlib
				want := binary.LittleEndian.Uint32(data)
				if zr, err := zlib.NewReader(bytes.NewReader(data[4:])); err == nil {
					if want > 64<<20 {
						want = 64 << 20
					}
					un, _ := io.ReadAll(io.LimitReader(zr, int64(want)))
					data = un
				}
			}
			if isCFB(data) {
				if c, err := openCFB(data); err == nil && vbaIn(r, c, where) {
					found = true
				}
			}
		}
		off = end
	}
	return found
}

package maldoc

import (
	"bytes"
	"encoding/hex"
	"regexp"
)

// RTF: embedded OLE objects, which carry the classic RTF exploits.

var objdataRe = regexp.MustCompile(`\\objdata\b`)

func rtf(r *Report, data []byte, where string) {
	objects := bytes.Count(data, []byte(`\object`))
	if objects == 0 && !objdataRe.Match(data) {
		return
	}
	r.add(Warn, where, "", "embedded objects (%d)", max(objects, 1))
	if bytes.Contains(data, []byte(`\objupdate`)) {
		r.add(Bad, where, "", "an object that updates itself when the document opens (\\objupdate)")
	}
	for _, m := range objdataRe.FindAllIndex(data, 50) {
		// the hex digits that follow, up to the group's end
		var h []byte
		for i := m[1]; i < len(data) && data[i] != '}' && len(h) < 1<<20; i++ {
			c := data[i]
			if c >= '0' && c <= '9' || c >= 'a' && c <= 'f' || c >= 'A' && c <= 'F' {
				h = append(h, c)
			}
		}
		b, _ := hex.DecodeString(string(h[:len(h)&^1]))
		low := bytes.ToLower(b)
		switch {
		case bytes.Contains(low, []byte("equation.3")) || bytes.Contains(low, []byte("equation native")):
			r.add(Bad, where, "", "an Equation Editor object: the old editor's holes (CVE-2017-11882) are a common attack")
		case bytes.Contains(low, []byte("ole2link")):
			r.add(Bad, where, "", "an object linked to the web (CVE-2017-0199 kind)")
		case bytes.Contains(low, []byte("package")):
			r.add(Warn, where, "", "an embedded file (%s)", "Package")
		}
		if isCFB(b) {
			ole(r, "object", b, join(where, "object"), 2)
		} else if i := bytes.Index(b, cfbMagic); i >= 0 {
			ole(r, "object", b[i:], join(where, "object"), 2)
		}
		r.urls(string(b))
	}
}

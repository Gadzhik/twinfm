package maldoc

import (
	"bytes"
	"compress/zlib"
	"io"
	"regexp"
	"strconv"
	"strings"
)

// PDF: the names that make a PDF act (as pdfid counts them), also inside
// compressed streams and object streams, and with #xx escapes undone.

var (
	pdfName   = regexp.MustCompile(`/[A-Za-z0-9#_.\-]+`)
	pdfStream = regexp.MustCompile(`stream\r?\n`)
	pdfURI    = regexp.MustCompile(`/URI\s*\(((?:[^()\\]|\\.)*)\)`)
	pdfJS     = regexp.MustCompile(`(?s)/JS\s*\(((?:[^()\\]|\\.)*)\)`)
)

func unhexName(n string) (string, bool) {
	if !strings.Contains(n, "#") {
		return n, false
	}
	var b strings.Builder
	for i := 0; i < len(n); i++ {
		if n[i] == '#' && i+2 < len(n) {
			if v, err := strconv.ParseUint(n[i+1:i+3], 16, 8); err == nil {
				b.WriteByte(byte(v))
				i += 2
				continue
			}
		}
		b.WriteByte(n[i])
	}
	return b.String(), true
}

// inflate gives the FlateDecode streams' contents (up to a total).
func inflate(data []byte, total int) [][]byte {
	var out [][]byte
	used := 0
	for _, m := range pdfStream.FindAllIndex(data, 100000) {
		start := m[1]
		end := bytes.Index(data[start:], []byte("endstream"))
		if end < 0 {
			break
		}
		zr, err := zlib.NewReader(bytes.NewReader(data[start : start+end]))
		if err != nil {
			continue
		}
		b, _ := io.ReadAll(io.LimitReader(zr, int64(total-used)))
		zr.Close()
		if len(b) > 0 {
			out = append(out, b)
			used += len(b)
		}
		if used >= total {
			break
		}
	}
	return out
}

// bodiless gives data without its streams' contents (binary data in
// which a name could appear by chance).
func bodiless(data []byte) []byte {
	var out []byte
	last := 0
	for _, m := range pdfStream.FindAllIndex(data, 100000) {
		if m[0] < last {
			continue
		}
		end := bytes.Index(data[m[1]:], []byte("endstream"))
		if end < 0 {
			break
		}
		out = append(out, data[last:m[1]]...)
		last = m[1] + end
	}
	return append(out, data[last:]...)
}

// texty: mostly printable, as an object stream or a script is; not a
// picture's pixels.
func texty(b []byte) bool {
	n := 0
	for _, c := range b[:min(len(b), 4096)] {
		if c >= 0x20 && c < 0x7F || c == '\n' || c == '\r' || c == '\t' {
			n++
		}
	}
	return n*10 >= min(len(b), 4096)*9
}

// PDFNames counts the names in data and in its compressed streams.
func pdfNames(data []byte) (map[string]int, bool, [][]byte) {
	parts := [][]byte{bodiless(data)}
	for _, p := range inflate(data, 256<<20) {
		if texty(p) {
			parts = append(parts, p)
		}
	}
	count := map[string]int{}
	hexed := false
	for _, p := range parts {
		for _, ix := range pdfName.FindAllIndex(p, -1) {
			// a name ends at white space, a delimiter or the end
			if ix[1] < len(p) && bytes.IndexByte([]byte(" \t\r\n\f\x00<>[]()/{}%"), p[ix[1]]) < 0 {
				continue
			}
			m := p[ix[0]:ix[1]]
			n, h := unhexName(string(m))
			if h && n != string(m) {
				switch n {
				case "/JS", "/JavaScript", "/OpenAction", "/AA", "/Launch", "/EmbeddedFile", "/URI", "/SubmitForm":
					hexed = true
				}
			}
			count[n]++
		}
	}
	return count, hexed, parts
}

func pdf(r *Report, data []byte, where string) {
	c, hexed, parts := pdfNames(data)
	js := c["/JS"] + c["/JavaScript"]
	auto := c["/OpenAction"] + c["/AA"]
	if c["/Encrypt"] > 0 {
		r.add(Info, where, "", "encrypted: compressed parts may not be readable here")
	}
	if hexed {
		r.add(Bad, where, "", "action names written in #hex codes, a way to hide them from scanners")
	}
	switch {
	case js > 0 && auto > 0:
		r.add(Bad, where, "", "JavaScript that runs when the PDF is opened (/OpenAction or /AA with /JavaScript)")
	case js > 0:
		r.add(Warn, where, "", "JavaScript (%d)", js)
	case auto > 0:
		r.add(Info, where, "", "an action when the PDF opens or a page shows (%d)", auto)
	}
	if c["/Launch"] > 0 {
		r.add(Bad, where, "", "a Launch action: it asks to start a program or open a file")
	}
	if n := c["/EmbeddedFile"] + c["/EmbeddedFiles"]; n > 0 {
		r.add(Warn, where, "", "files carried inside the PDF (%d)", n)
	}
	if c["/XFA"] > 0 {
		r.add(Warn, where, "", "an XFA form: it can hold scripts")
	}
	if c["/RichMedia"] > 0 {
		r.add(Warn, where, "", "rich media (Flash or video players)")
	}
	if c["/SubmitForm"] > 0 {
		r.add(Warn, where, "", "a form that sends what is typed in to a server")
	}
	if c["/GoToR"]+c["/GoToE"] > 0 {
		r.add(Info, where, "", "links that open other files")
	}
	for _, p := range parts {
		for _, m := range pdfURI.FindAllSubmatch(p, 200) {
			r.urls(string(m[1]))
		}
		for _, m := range pdfJS.FindAllSubmatch(p, 50) {
			analyzeCode(r, string(m[1]), join(where, "JavaScript"), BrowserJS)
		}
	}
}

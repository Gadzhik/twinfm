package osint

import (
	"archive/zip"
	"bytes"
	"compress/zlib"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"maps"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode/utf16"
)

// DocField is one piece of a document's metadata.
type DocField struct {
	Name, Value string
	Private     bool // it may name a person, a company or a computer
}

// IsDocument tells a file whose metadata DocMeta reads, by its name.
func IsDocument(name string) bool {
	switch docExt(name) {
	case ".pdf", ".docx", ".xlsx", ".pptx", ".docm", ".xlsm", ".pptm", ".odt", ".ods", ".odp":
		return true
	}
	return false
}

func docExt(name string) string {
	if i := strings.LastIndex(name, "."); i >= 0 {
		return strings.ToLower(name[i:])
	}
	return ""
}

// DocMeta reads the metadata a document carries: who wrote and changed it,
// with what program, when, and the company. Nothing is sent anywhere.
func DocMeta(name string, data []byte) ([]DocField, error) {
	switch docExt(name) {
	case ".pdf":
		return pdfMeta(data)
	case ".odt", ".ods", ".odp":
		return odfMeta(data)
	default:
		return ooxmlMeta(data)
	}
}

// DocSection is DocMeta as a report section.
func DocSection(name string, data []byte) Section {
	sec := Section{Title: "Document metadata", Source: "read on this computer from the file itself"}
	fs, err := DocMeta(name, data)
	if err != nil {
		sec.Err = err.Error()
		return sec
	}
	if len(fs) == 0 {
		sec.Lines = []string{"no metadata"}
		return sec
	}
	for _, f := range fs {
		sec.Lines = append(sec.Lines, f.Name+": "+f.Value)
	}
	return sec
}

// --- Office Open XML (docx, xlsx, pptx) ---

var ooxmlFields = []struct {
	file, tag, name string
	private         bool
}{
	{"docProps/core.xml", "title", "Title", false},
	{"docProps/core.xml", "subject", "Subject", false},
	{"docProps/core.xml", "creator", "Author", true},
	{"docProps/core.xml", "lastModifiedBy", "Last saved by", true},
	{"docProps/core.xml", "created", "Created", false},
	{"docProps/core.xml", "modified", "Modified", false},
	{"docProps/core.xml", "lastPrinted", "Last printed", false},
	{"docProps/core.xml", "revision", "Revision", false},
	{"docProps/core.xml", "keywords", "Keywords", false},
	{"docProps/core.xml", "description", "Comments", true},
	{"docProps/app.xml", "Application", "Program", false},
	{"docProps/app.xml", "AppVersion", "Program version", false},
	{"docProps/app.xml", "Company", "Company", true},
	{"docProps/app.xml", "Manager", "Manager", true},
	{"docProps/app.xml", "Template", "Template", false},
	{"docProps/app.xml", "TotalTime", "Editing time, minutes", false},
}

func ooxmlMeta(data []byte) ([]DocField, error) {
	zr, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		return nil, errors.New("not an Office document (not a zip)")
	}
	files := map[string]map[string]string{}
	var out []DocField
	for _, f := range zr.File {
		switch {
		case f.Name == "docProps/core.xml" || f.Name == "docProps/app.xml":
			files[f.Name] = xmlLeaves(f)
		case f.Name == "docProps/custom.xml":
			out = customFields(xmlLeaves(f))
		}
	}
	var head []DocField
	for _, fd := range ooxmlFields {
		if v := strings.TrimSpace(files[fd.file][fd.tag]); v != "" {
			head = append(head, DocField{fd.name, v, fd.private})
		}
	}
	head = append(head, ooxmlPeople(zr)...)
	return append(head, out...), nil
}

// ooxmlPeople names the authors of tracked changes and comments in a
// Word document: they stay in the file after the text is accepted.
func ooxmlPeople(zr *zip.Reader) []DocField {
	seen := map[string]bool{}
	var names []string
	authorRe := regexp.MustCompile(`w:author="([^"]+)"`)
	for _, f := range zr.File {
		if f.Name != "word/document.xml" && f.Name != "word/comments.xml" && f.Name != "word/people.xml" {
			continue
		}
		rc, err := f.Open()
		if err != nil {
			continue
		}
		b, _ := io.ReadAll(io.LimitReader(rc, 64<<20))
		rc.Close()
		for _, m := range authorRe.FindAllSubmatch(b, -1) {
			if n := xmlUnescape(string(m[1])); !seen[n] {
				seen[n] = true
				names = append(names, n)
			}
		}
	}
	if len(names) == 0 {
		return nil
	}
	return []DocField{{"Authors of changes and comments", strings.Join(names, ", "), true}}
}

// xmlLeaves reads the text of an XML file's leaf elements by local name;
// a custom property's value is keyed by its name attribute.
func xmlLeaves(f *zip.File) map[string]string {
	out := map[string]string{}
	rc, err := f.Open()
	if err != nil {
		return out
	}
	defer rc.Close()
	d := xml.NewDecoder(io.LimitReader(rc, 4<<20))
	var cur, prop string
	var text strings.Builder
	for {
		t, err := d.Token()
		if err != nil {
			return out
		}
		switch e := t.(type) {
		case xml.StartElement:
			cur = e.Name.Local
			text.Reset()
			if cur == "property" || cur == "user-defined" {
				for _, a := range e.Attr {
					if a.Name.Local == "name" {
						prop = a.Value
					}
				}
			}
		case xml.CharData:
			text.Write(e)
		case xml.EndElement:
			if e.Name.Local == cur {
				if v := strings.TrimSpace(text.String()); v != "" {
					if prop != "" {
						out["custom:"+prop] = v
					} else {
						out[cur] = v
					}
				}
			}
			if e.Name.Local == "property" || e.Name.Local == "user-defined" {
				prop = ""
			}
			cur = ""
		}
	}
}

// customFields are the custom properties xmlLeaves found, by name.
func customFields(m map[string]string) []DocField {
	var out []DocField
	for _, k := range slices.Sorted(maps.Keys(m)) {
		if name, ok := strings.CutPrefix(k, "custom:"); ok {
			out = append(out, DocField{"Custom property", name + " = " + m[k], true})
		}
	}
	return out
}

func xmlUnescape(s string) string {
	var v string
	if xml.Unmarshal([]byte("<a>"+s+"</a>"), &v) == nil {
		return v
	}
	return s
}

// --- OpenDocument (odt, ods, odp) ---

var odfFields = []struct {
	tag, name string
	private   bool
}{
	{"title", "Title", false}, {"subject", "Subject", false},
	{"initial-creator", "Author", true}, {"creator", "Last saved by", true},
	{"creation-date", "Created", false}, {"date", "Modified", false},
	{"printed-by", "Last printed by", true}, {"print-date", "Last printed", false},
	{"generator", "Program", false}, {"editing-cycles", "Revision", false},
	{"editing-duration", "Editing time", false}, {"keyword", "Keywords", false},
	{"description", "Comments", true},
}

func odfMeta(data []byte) ([]DocField, error) {
	zr, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		return nil, errors.New("not an OpenDocument file (not a zip)")
	}
	for _, f := range zr.File {
		if f.Name != "meta.xml" {
			continue
		}
		m := xmlLeaves(f)
		var out []DocField
		for _, fd := range odfFields {
			if v := m[fd.tag]; v != "" {
				out = append(out, DocField{fd.name, v, fd.private})
			}
		}
		return append(out, customFields(m)...), nil
	}
	return nil, nil
}

// --- PDF ---

var (
	pdfKeyRe    = regexp.MustCompile(`/(Title|Author|Subject|Keywords|Creator|Producer|CreationDate|ModDate)\s*[(<]`)
	pdfStreamRe = regexp.MustCompile(`(?s)<<((?:[^<>]|<<[^<>]*>>|<[^<>]*>)*?)>>\s*stream\r?\n`)
	xmpTagRe    = regexp.MustCompile(`(?s)<(dc:creator|dc:title|xmp:CreatorTool|pdf:Producer|xmp:CreateDate|xmp:ModifyDate|xmp:MetadataDate|pdf:Author|photoshop:AuthorsPosition|xmpMM:DocumentID|xmpMM:InstanceID)>(.*?)</(?:dc:creator|dc:title|xmp:CreatorTool|pdf:Producer|xmp:CreateDate|xmp:ModifyDate|xmp:MetadataDate|pdf:Author|photoshop:AuthorsPosition|xmpMM:DocumentID|xmpMM:InstanceID)>`)
	xmpAttrRe   = regexp.MustCompile(`\s(xmp:CreatorTool|pdf:Producer|xmp:CreateDate|xmp:ModifyDate|xmpMM:DocumentID)="([^"]*)"`)
	xmlTagRe    = regexp.MustCompile(`<[^>]+>`)
)

var pdfNames = map[string]string{"Title": "Title", "Author": "Author", "Subject": "Subject", "Keywords": "Keywords",
	"Creator": "Program that made it", "Producer": "Program that wrote the PDF", "CreationDate": "Created", "ModDate": "Modified"}

var xmpNames = map[string]string{"dc:creator": "Author (XMP)", "dc:title": "Title (XMP)", "xmp:CreatorTool": "Program that made it (XMP)",
	"pdf:Producer": "Program that wrote the PDF (XMP)", "xmp:CreateDate": "Created (XMP)", "xmp:ModifyDate": "Modified (XMP)",
	"xmp:MetadataDate": "Metadata changed (XMP)", "pdf:Author": "Author (XMP)", "photoshop:AuthorsPosition": "Author's position (XMP)",
	"xmpMM:DocumentID": "Document ID (XMP)", "xmpMM:InstanceID": "Version ID (XMP)"}

// pdfMeta reads the Info dictionaries and the XMP packets of a PDF, in the
// file and in its compressed streams (object streams hold the Info of
// newer PDFs). An edited PDF keeps its old Info too: all are shown.
func pdfMeta(data []byte) ([]DocField, error) {
	if !bytes.HasPrefix(bytes.TrimLeft(data[:min(len(data), 1024)], "\x00\r\n\t "), []byte("%PDF")) {
		return nil, errors.New("not a PDF")
	}
	parts := [][]byte{data}
	budget := 64 << 20 // decompressed bytes read at most
	for _, m := range pdfStreamRe.FindAllSubmatchIndex(data, -1) {
		dict := bytes.ReplaceAll(data[m[2]:m[3]], []byte(" "), nil)
		if !bytes.Contains(dict, []byte("/FlateDecode")) || bytes.Contains(dict, []byte("/Subtype/Image")) || bytes.Contains(dict, []byte("/Length1")) || bytes.Contains(dict, []byte("/Subtype/Type1C")) || bytes.Contains(dict, []byte("/Subtype/CIDFontType0C")) || bytes.Contains(dict, []byte("/Subtype/OpenType")) {
			continue // images and fonts hold no metadata
		}
		if budget <= 0 {
			break
		}
		zr, err := zlib.NewReader(bytes.NewReader(data[m[1]:]))
		if err != nil {
			continue
		}
		b, _ := io.ReadAll(io.LimitReader(zr, int64(min(budget, 8<<20))))
		zr.Close()
		budget -= len(b)
		if pdfKeyRe.Match(b) || bytes.Contains(b, []byte("<x:xmpmeta")) || bytes.Contains(b, []byte("<rdf:RDF")) {
			parts = append(parts, b)
		}
	}
	seen := map[string]bool{}
	var out []DocField
	addf := func(name, v string, private bool) {
		v = strings.TrimSpace(v)
		if v == "" || seen[name+"\x00"+v] {
			return
		}
		seen[name+"\x00"+v] = true
		out = append(out, DocField{name, v, private})
	}
	for _, b := range parts {
		for _, m := range pdfKeyRe.FindAllSubmatchIndex(b, -1) {
			key := string(b[m[2]:m[3]])
			s, ok := pdfString(b, m[1]-1)
			if !ok {
				continue
			}
			if key == "CreationDate" || key == "ModDate" {
				s = pdfDate(s)
			}
			addf(pdfNames[key], s, key == "Author" || key == "Keywords" || key == "Subject")
		}
		for _, m := range xmpTagRe.FindAllSubmatch(b, -1) {
			v := strings.Join(strings.Fields(xmlUnescape(xmlTagRe.ReplaceAllString(string(m[2]), " "))), " ")
			tag := string(m[1])
			addf(xmpNames[tag], v, tag == "dc:creator" || tag == "pdf:Author" || tag == "photoshop:AuthorsPosition")
		}
		for _, m := range xmpAttrRe.FindAllSubmatch(b, -1) {
			tag := string(m[1])
			addf(xmpNames[tag], xmlUnescape(string(m[2])), false)
		}
	}
	if n := bytes.Count(data, []byte("%%EOF")); n > 1 {
		out = append(out, DocField{"Saved", fmt.Sprintf("%d times (incremental updates: earlier versions may still be inside)", n), false})
	}
	if bytes.Contains(data, []byte("/Encrypt")) {
		out = append(out, DocField{"Encrypted", "yes: the Info strings may be unreadable", false})
	}
	return out, nil
}

// pdfString reads a PDF string at b[i]: a literal (…) or a hex <…>.
func pdfString(b []byte, i int) (string, bool) {
	var raw []byte
	switch b[i] {
	case '(':
		depth := 0
		for j := i; j < len(b) && j < i+64<<10; j++ {
			c := b[j]
			switch {
			case c == '\\' && j+1 < len(b):
				j++
				switch e := b[j]; e {
				case 'n':
					raw = append(raw, '\n')
				case 'r':
					raw = append(raw, '\r')
				case 't':
					raw = append(raw, '\t')
				case 'b':
					raw = append(raw, '\b')
				case 'f':
					raw = append(raw, '\f')
				case '\r', '\n':
					if e == '\r' && j+1 < len(b) && b[j+1] == '\n' {
						j++
					}
				default:
					if e >= '0' && e <= '7' {
						k := j
						for k < len(b) && k < j+3 && b[k] >= '0' && b[k] <= '7' {
							k++
						}
						n, _ := strconv.ParseUint(string(b[j:k]), 8, 16)
						raw = append(raw, byte(n))
						j = k - 1
					} else {
						raw = append(raw, e)
					}
				}
			case c == '(':
				if depth > 0 {
					raw = append(raw, c)
				}
				depth++
			case c == ')':
				depth--
				if depth == 0 {
					return pdfText(raw), true
				}
				raw = append(raw, c)
			default:
				raw = append(raw, c)
			}
		}
		return "", false
	case '<':
		j := bytes.IndexByte(b[i:], '>')
		if j < 0 || j > 64<<10 {
			return "", false
		}
		h := strings.Map(func(r rune) rune {
			if strings.ContainsRune("0123456789abcdefABCDEF", r) {
				return r
			}
			return -1
		}, string(b[i+1:i+j]))
		if len(h)%2 == 1 {
			h += "0"
		}
		for k := 0; k+1 < len(h); k += 2 {
			n, _ := strconv.ParseUint(h[k:k+2], 16, 8)
			raw = append(raw, byte(n))
		}
		return pdfText(raw), true
	}
	return "", false
}

// pdfText decodes a PDF text string: UTF-16 with a byte order mark, UTF-8
// with one, or PDFDocEncoding (taken as Latin-1).
func pdfText(b []byte) string {
	switch {
	case len(b) >= 2 && b[0] == 0xFE && b[1] == 0xFF, len(b) >= 2 && b[0] == 0xFF && b[1] == 0xFE:
		be := b[0] == 0xFE
		u := make([]uint16, 0, len(b)/2)
		for k := 2; k+1 < len(b); k += 2 {
			if be {
				u = append(u, uint16(b[k])<<8|uint16(b[k+1]))
			} else {
				u = append(u, uint16(b[k+1])<<8|uint16(b[k]))
			}
		}
		return string(utf16.Decode(u))
	case bytes.HasPrefix(b, []byte("\xEF\xBB\xBF")):
		return string(b[3:])
	}
	r := make([]rune, len(b))
	for k, c := range b {
		r[k] = rune(c)
	}
	return string(r)
}

var pdfDateRe = regexp.MustCompile(`^D?:?(\d{4})(\d{2})?(\d{2})?(\d{2})?(\d{2})?(\d{2})?([Zz+\-])?(\d{2})?'?(\d{2})?'?`)

// pdfDate shows D:20240102030405+03'00' as 2024-01-02 03:04:05 +03:00.
func pdfDate(s string) string {
	m := pdfDateRe.FindStringSubmatch(strings.TrimSpace(s))
	if m == nil {
		return s
	}
	or := func(v, d string) string {
		if v == "" {
			return d
		}
		return v
	}
	out := fmt.Sprintf("%s-%s-%s %s:%s:%s", m[1], or(m[2], "01"), or(m[3], "01"), or(m[4], "00"), or(m[5], "00"), or(m[6], "00"))
	switch m[7] {
	case "Z", "z":
		out += " UTC"
	case "+", "-":
		out += " " + m[7] + or(m[8], "00") + ":" + or(m[9], "00")
	}
	return out
}

// CanClean tells a document CleanDoc can make a clean copy of: Office and
// OpenDocument files. A PDF cannot be cleaned here (its old versions can
// stay inside); ExifTool or qpdf can.
func CanClean(name string) bool { return IsDocument(name) && docExt(name) != ".pdf" }

// cleaned are the elements CleanDoc empties, by local name, per file.
var cleaned = map[string][]string{
	"docProps/core.xml": {"creator", "lastModifiedBy", "lastPrinted", "description", "keywords", "subject", "title", "category", "contentStatus"},
	"docProps/app.xml":  {"Company", "Manager", "HyperlinkBase", "Template"},
	"meta.xml":          {"initial-creator", "creator", "printed-by", "print-date", "description", "keyword", "subject", "title", "user-defined"},
}

// CleanDoc gives a copy of an Office or OpenDocument file without the
// people, company, comments and custom properties in its metadata. The
// text is not touched: the authors of tracked changes and of comments
// stay, and say so in the report.
func CleanDoc(name string, data []byte) ([]byte, error) {
	if !CanClean(name) {
		return nil, errors.New("cannot clean this kind of file")
	}
	zr, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		return nil, errors.New("not an Office or OpenDocument file (not a zip)")
	}
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for _, f := range zr.File {
		tags, clean := cleaned[f.Name]
		if f.Name == "docProps/custom.xml" {
			clean = true
		}
		if !clean {
			if err := zw.Copy(f); err != nil {
				return nil, err
			}
			continue
		}
		rc, err := f.Open()
		if err != nil {
			return nil, err
		}
		b, err := io.ReadAll(io.LimitReader(rc, 16<<20))
		rc.Close()
		if err != nil {
			return nil, err
		}
		if f.Name == "docProps/custom.xml" {
			b = []byte(`<?xml version="1.0" encoding="UTF-8" standalone="yes"?>` + "\n" +
				`<Properties xmlns="http://schemas.openxmlformats.org/officeDocument/2006/custom-properties" xmlns:vt="http://schemas.openxmlformats.org/officeDocument/2006/docPropsVTypes"/>`)
		}
		for _, t := range tags {
			re := regexp.MustCompile(`(?s)<((?:[A-Za-z0-9]+:)?` + t + `)((?:\s[^>]*)?)>.*?</(?:[A-Za-z0-9]+:)?` + t + `>`)
			if t == "user-defined" { // its name may say as much as its value
				b = re.ReplaceAll(b, nil)
			} else {
				b = re.ReplaceAll(b, []byte("<$1$2/>"))
			}
		}
		h := f.FileHeader
		w, err := zw.CreateHeader(&zip.FileHeader{Name: h.Name, Method: h.Method, Modified: h.Modified, Comment: h.Comment})
		if err != nil {
			return nil, err
		}
		if _, err := w.Write(b); err != nil {
			return nil, err
		}
	}
	if err := zw.Close(); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

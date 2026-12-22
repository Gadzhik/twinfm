package maldoc

import (
	"archive/zip"
	"bytes"
	"encoding/xml"
	"html"
	"io"
	"path"
	"regexp"
	"strings"
)

// Office Open XML (.docx, .xlsx, .pptx and their macro kinds) and plain
// zip archives.

func readZip(f *zip.File, max int64) []byte {
	if f.UncompressedSize64 > uint64(max) {
		return nil
	}
	rc, err := f.Open()
	if err != nil {
		return nil
	}
	defer rc.Close()
	b, _ := io.ReadAll(io.LimitReader(rc, max))
	return b
}

type rel struct {
	Type   string `xml:"Type,attr"`
	Target string `xml:"Target,attr"`
	Mode   string `xml:"TargetMode,attr"`
}

var (
	// a field: fldChar begin, instrText pieces (in runs), separate or end;
	// or a fldSimple with its instr
	fieldRe   = regexp.MustCompile(`(?s)<w:fldChar\b[^>]*w:fldCharType="(begin|separate|end)"|<w:instrText\b[^>]*>(.*?)</w:instrText>|<w:fldSimple\b[^>]*w:instr="([^"]*)"`)
	ddeRe     = regexp.MustCompile(`(?i)^\s*(DDE|DDEAUTO)\b`)
	includeRe = regexp.MustCompile(`(?i)^\s*(INCLUDETEXT|INCLUDEPICTURE|IMPORT|LINK)\b.*(https?:|\\\\)`)
	stateRe   = regexp.MustCompile(`<sheet\b[^>]*\bstate="(hidden|veryHidden)"`)
	autoName  = regexp.MustCompile(`(?i)<definedName[^>]*name="_xlnm\.Auto_(Open|Close|Activate|Deactivate)\w*"`)
)

func zipFile(r *Report, name string, data []byte, where string, depth int) string {
	zr, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		r.add(Info, where, err.Error(), "a damaged zip archive")
		return "Zip archive"
	}
	files := map[string]*zip.File{}
	for _, f := range zr.File {
		files[f.Name] = f
	}
	if _, ok := files["[Content_Types].xml"]; ok {
		return ooxml(r, zr, files, where, depth)
	}
	if f, ok := files["mimetype"]; ok && bytes.HasPrefix(readZip(f, 200), []byte("application/vnd.oasis.opendocument")) {
		odf(r, zr, where)
		return "OpenDocument"
	}
	// an archive: what is in it
	for _, f := range zr.File {
		if f.FileInfo().IsDir() {
			continue
		}
		in := join(where, f.Name)
		if f.Flags&1 != 0 {
			r.add(Warn, in, "", "encrypted in the archive: it cannot be checked, and a password sent with it is a common trick")
			continue
		}
		if depth >= 3 {
			continue
		}
		b := readZip(f, MaxSize)
		if b == nil {
			continue
		}
		scanData(r, path.Base(f.Name), b, in, depth+1)
	}
	return "Zip archive"
}

func join(where, name string) string {
	if where == "" {
		return name
	}
	return where + " › " + name
}

func ooxml(r *Report, zr *zip.Reader, files map[string]*zip.File, where string, depth int) string {
	kind := "Office document (OOXML)"
	ct := string(readZip(files["[Content_Types].xml"], 1<<20))
	switch {
	case strings.Contains(ct, "wordprocessingml"):
		kind = "Word document (OOXML)"
	case strings.Contains(ct, "spreadsheetml") || strings.Contains(ct, "ms-excel"):
		kind = "Excel workbook (OOXML)"
	case strings.Contains(ct, "presentationml"):
		kind = "PowerPoint presentation (OOXML)"
	}
	if strings.Contains(strings.ToLower(ct), "macroenabled") {
		r.add(Info, where, "", "the file says it is the macro kind (.docm, .xlsm, .pptm)")
	}
	var instr strings.Builder
	for _, f := range zr.File {
		n := f.Name
		low := strings.ToLower(n)
		in := join(where, n)
		switch {
		case strings.HasSuffix(low, "vbaproject.bin"):
			if b := readZip(f, MaxSize); b != nil {
				vbaProject(r, b, in)
			}
		case strings.HasSuffix(low, "vbaprojectsignature.bin"):
			r.add(Info, in, "", "the macros are signed (a signature says who made them, not that they are safe)")
		case strings.Contains(low, "macrosheets/"):
			r.add(Bad, in, "", "an Excel 4.0 (XLM) macro sheet: old macros that malware uses because they are checked less")
		case strings.Contains(low, "activex/") && strings.HasSuffix(low, ".xml"):
			r.add(Warn, in, "", "ActiveX controls: they can run code")
		case strings.Contains(low, "externallinks/"):
			if b := readZip(f, 4<<20); bytes.Contains(b, []byte("<ddeLink")) {
				r.add(Bad, in, "", "a DDE link: it asks to start a program to fetch data")
			}
		case strings.HasSuffix(low, ".rels"):
			rels(r, readZip(f, 4<<20), in)
		case strings.Contains(low, "embeddings/"):
			b := readZip(f, MaxSize)
			if b == nil {
				continue
			}
			r.add(Info, in, "", "an embedded object or file")
			if depth < 3 {
				scanData(r, path.Base(n), b, in, depth+1)
			}
		case low == "xl/workbook.xml":
			b := readZip(f, 16<<20)
			if m := autoName.FindSubmatch(b); m != nil {
				r.add(Bad, in, "", "a name that runs macros when the workbook opens (Auto_%s)", string(m[1]))
			}
			for _, m := range stateRe.FindAllSubmatch(b, 50) {
				if string(m[1]) == "veryHidden" {
					r.add(Warn, in, "", "a sheet hidden so it cannot be shown from Excel's menu (very hidden)")
				} else {
					r.add(Info, in, "", "a hidden sheet")
				}
			}
		case strings.HasPrefix(low, "word/") && strings.HasSuffix(low, ".xml"):
			b := readZip(f, 64<<20)
			open := false
			for _, m := range fieldRe.FindAllSubmatch(b, -1) {
				switch {
				case len(m[1]) > 0:
					if string(m[1]) == "begin" {
						open = true
						instr.WriteByte('\x00')
					} else {
						open = false
					}
				case m[2] != nil:
					if !open { // no begin seen: take it as its own field
						instr.WriteByte('\x00')
					}
					instr.Write(m[2])
				case m[3] != nil:
					instr.WriteByte('\x00')
					instr.Write(m[3])
					instr.WriteByte('\x00')
				}
			}
		}
	}
	// field codes: split over runs, so joined
	codes := instr.String()
	for _, line := range strings.Split(codes, "\x00") {
		line = html.UnescapeString(line)
		if ddeRe.MatchString(line) {
			r.add(Bad, where, clip(strings.TrimSpace(line), 200), "a DDE field: it asks to start a program when the document opens")
		}
		if includeRe.MatchString(line) {
			r.add(Warn, where, clip(strings.TrimSpace(line), 200), "a field that fetches content from the web or a network share")
		}
	}
	r.urls(html.UnescapeString(codes))
	return kind
}

func xmlText(s string) string {
	var b strings.Builder
	d := xml.NewDecoder(strings.NewReader("<x>" + s + "</x>"))
	for {
		t, err := d.Token()
		if err != nil {
			break
		}
		if c, ok := t.(xml.CharData); ok {
			b.Write(c)
		}
	}
	if b.Len() == 0 {
		return s
	}
	return b.String()
}

func rels(r *Report, b []byte, where string) {
	var doc struct {
		Rels []rel `xml:"Relationship"`
	}
	if xml.Unmarshal(b, &doc) != nil {
		return
	}
	for _, x := range doc.Rels {
		if !strings.EqualFold(x.Mode, "External") {
			continue
		}
		t := x.Type[strings.LastIndex(x.Type, "/")+1:]
		low := strings.ToLower(x.Target)
		switch t {
		case "attachedTemplate":
			r.add(Bad, where, x.Target, "loads its template from outside: a known way to fetch macros after the file is checked")
		case "oleObject":
			if strings.HasPrefix(low, "mhtml:") || strings.Contains(low, "ms-msdt:") || strings.Contains(low, "!x-usc:") {
				r.add(Bad, where, x.Target, "an object link of the Follina kind (CVE-2022-30190): it starts a Windows tool")
			} else {
				r.add(Bad, where, x.Target, "an object fetched from outside when the document opens")
			}
		case "frame", "subDocument", "package":
			r.add(Warn, where, x.Target, "content fetched from outside (%s)", t)
		case "image":
			r.add(Warn, where, x.Target, "a picture fetched from the web: it tells the sender the file was opened")
		case "hyperlink":
			if strings.HasPrefix(low, "file:") || strings.HasPrefix(low, `\\`) || strings.Contains(low, "search-ms:") || strings.Contains(low, "ms-msdt:") {
				r.add(Warn, where, x.Target, "a link to a network share or a Windows handler")
			}
			r.urls(x.Target)
			continue
		default:
			r.add(Info, where, x.Target, "a link to outside (%s)", t)
		}
		r.urls(x.Target)
	}
}

func odf(r *Report, zr *zip.Reader, where string) {
	for _, f := range zr.File {
		low := strings.ToLower(f.Name)
		in := join(where, f.Name)
		switch {
		case strings.HasPrefix(low, "basic/") && strings.HasSuffix(low, ".xml") && !strings.HasSuffix(low, "script-lb.xml") && !strings.HasSuffix(low, "script-lc.xml"):
			code := xmlText(string(readZip(f, 16<<20)))
			name := strings.TrimSuffix(path.Base(f.Name), ".xml")
			r.Modules = append(r.Modules, Module{Name: name, Code: code})
			r.add(Warn, in, "", "macros (LibreOffice Basic)")
			analyzeCode(r, code, in, VBA)
		case strings.HasPrefix(low, "scripts/"):
			r.add(Warn, in, "", "scripts inside the document")
		case low == "content.xml":
			if b := readZip(f, 64<<20); bytes.Contains(b, []byte("script:event-listener")) || bytes.Contains(b, []byte("office:event-listeners")) {
				r.add(Warn, in, "", "events that start macros")
			}
		}
	}
}

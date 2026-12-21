package osint

import (
	"archive/zip"
	"bytes"
	"compress/zlib"
	"fmt"
	"io"
	"path"
	"regexp"
	"slices"
	"strings"
)

// Dangerous content in a document, read from its bytes on this computer:
// nothing is opened, run or sent. Each finding says what the content can
// do; that a document has it does not make it malicious (forms use
// JavaScript, reports embed spreadsheets), and a document without any can
// still exploit a reader's bug.

// IsRiskDoc tells a file DocRisks reads, by its name: the documents
// DocMeta reads, and the old binary Office formats and RTF.
func IsRiskDoc(name string) bool {
	switch docExt(name) {
	case ".doc", ".xls", ".ppt", ".dot", ".xlt", ".rtf", ".dotm", ".xltm", ".potm", ".ppsm", ".xlam", ".ppam", ".dotx", ".xltx", ".potx":
		return true
	}
	return IsDocument(name)
}

// DocRisks lists what in a document can act when it is opened.
func DocRisks(name string, data []byte) []string {
	switch {
	case bytes.HasPrefix(bytes.TrimLeft(data[:min(len(data), 1024)], "\x00\r\n\t "), []byte("%PDF")):
		return pdfRisks(data)
	case bytes.HasPrefix(data, []byte("PK\x03\x04")):
		return zipDocRisks(data)
	case bytes.HasPrefix(data, []byte("\xD0\xCF\x11\xE0\xA1\xB1\x1A\xE1")):
		return oleRisks(data)
	case bytes.HasPrefix(data, []byte("{\\rt")):
		return rtfRisks(data)
	}
	return nil
}

// DocRiskSection is DocRisks as a report section.
func DocRiskSection(name string, data []byte) Section {
	sec := Section{Title: "Active content (macros, scripts, embedded files)", Source: "read on this computer from the file's bytes: nothing was opened or run"}
	rs := DocRisks(name, data)
	if len(rs) == 0 {
		sec.Lines = []string{"none found: no macros, scripts, embedded files or links that load something when it is opened (a document can still attack a reader's bug: open unknown files in a viewer that is up to date)"}
		return sec
	}
	sec.Lines = append(rs, "Having such content does not make a document malicious (forms use scripts, reports embed spreadsheets); from an unknown sender, do not enable macros or editing, and check the file's hash on VirusTotal.")
	return sec
}

// --- PDF ---

// pdfNameEsc: a PDF name may write any byte as #xx (/J#61vaScript is
// /JavaScript), which hides it from a plain search.
var pdfNameEsc = regexp.MustCompile(`#([0-9A-Fa-f]{2})`)

var pdfRiskKeys = []struct {
	re   *regexp.Regexp
	what string
}{
	{regexp.MustCompile(`/(JavaScript|JS)\b`), "JavaScript: a reader may run it when the document is opened or a field is used"},
	{regexp.MustCompile(`/Launch\b`), "a Launch action: it can ask the reader to start a program or open a file"},
	{regexp.MustCompile(`/EmbeddedFiles?\b`), "embedded files: other files are carried inside"},
	{regexp.MustCompile(`/RichMedia\b`), "rich media (Flash or video players), a past way of attacks"},
	{regexp.MustCompile(`/XFA\b`), "an XFA form: XML forms that can hold scripts"},
	{regexp.MustCompile(`/SubmitForm\b`), "a SubmitForm action: it can send what is typed into the form to an address"},
	{regexp.MustCompile(`/(GoToR|GoToE)\b`), "an action that opens another file (GoToR, GoToE)"},
	{regexp.MustCompile(`/ImportData\b`), "an ImportData action: it loads data from another file"},
}

var (
	pdfOpenRe   = regexp.MustCompile(`/(OpenAction|AA)\b`)
	pdfFileName = regexp.MustCompile(`/Type\s*/Filespec[^>]*?/(?:UF|F)\s*\(([^)]{1,120})\)`)
)

func pdfRisks(data []byte) []string {
	parts := [][]byte{pdfNoStreams(data)}
	budget := 64 << 20
	for _, m := range pdfStreamRe.FindAllSubmatchIndex(data, -1) {
		dict := bytes.ReplaceAll(data[m[2]:m[3]], []byte(" "), nil)
		if !bytes.Contains(dict, []byte("/FlateDecode")) || bytes.Contains(dict, []byte("/Subtype/Image")) || bytes.Contains(dict, []byte("/Length1")) {
			continue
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
		// object streams hold dictionaries, where actions are; page
		// contents and other streams do not
		if bytes.Contains(dict, []byte("/Type/ObjStm")) {
			parts = append(parts, b)
		}
	}
	var out []string
	found := map[string]int{}
	var order []string
	opens := false
	var files []string
	for _, p := range parts {
		p = pdfNameEsc.ReplaceAllFunc(p, func(m []byte) []byte {
			var c byte
			fmt.Sscanf(string(m[1:]), "%02x", &c)
			return []byte{c}
		})
		for _, k := range pdfRiskKeys {
			n := len(k.re.FindAllIndex(p, -1))
			if n > 0 && found[k.what] == 0 {
				order = append(order, k.what)
			}
			found[k.what] += n
		}
		opens = opens || pdfOpenRe.Match(p)
		for _, m := range pdfFileName.FindAllSubmatch(p, -1) {
			if f := string(m[1]); !slices.Contains(files, f) && len(files) < 10 {
				files = append(files, f)
			}
		}
	}
	for _, w := range order {
		out = append(out, w)
	}
	if len(order) > 0 && opens {
		out = append(out, "it acts by itself when opened or when a page is shown (OpenAction, AA): the content above may run without a click")
	}
	if len(files) > 0 {
		out = append(out, "names of the embedded files: "+strings.Join(files, ", "))
	}
	return out
}

// pdfNoStreams is a PDF without its streams' bytes: pictures and
// compressed data hold any bytes, "/JS" among them; dictionaries, where
// actions are, stay.
func pdfNoStreams(data []byte) []byte {
	var out []byte
	for at := 0; ; {
		i := bytes.Index(data[at:], []byte("stream"))
		if i < 0 {
			return append(out, data[at:]...)
		}
		s := at + i + len("stream")
		if s < len(data) && (data[s] == '\r' || data[s] == '\n') && (at+i == 0 || data[at+i-1] != 'd') {
			out = append(out, data[at:s]...)
			e := bytes.Index(data[s:], []byte("endstream"))
			if e < 0 {
				return out
			}
			at = s + e
			continue
		}
		out = append(out, data[at:s]...)
		at = s
	}
}

// --- Office Open XML and OpenDocument (zip) ---

var (
	relExternalRe = regexp.MustCompile(`<Relationship\b[^>]*>`)
	relAttrRe     = regexp.MustCompile(`(\w+)="([^"]*)"`)
	ddeRe         = regexp.MustCompile(`(?i)\bDDE(AUTO)?\b`)
	wordFieldRe   = regexp.MustCompile(`<w:instrText[^>]*>([^<]*)<|w:instr="([^"]*)"`)
	ddeLinkRe     = regexp.MustCompile(`<ddeLink\b[^>]*?ddeService="([^"]*)"[^>]*?ddeTopic="([^"]*)"`)
	odfScriptRe   = regexp.MustCompile(`script:event-listener[^>]*script:language="ooo:script"|xlink:href="vnd\.sun\.star\.script:`)
)

func zipDocRisks(data []byte) []string {
	zr, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		return nil
	}
	var out []string
	var macros, xlm, activeX, embeds, basic []string
	external := map[string][]string{}
	dde := false
	var ddeLinks []string
	odfEvents, odfOLE := false, false
	read := func(f *zip.File) []byte {
		if f.UncompressedSize64 > 32<<20 {
			return nil
		}
		r, err := f.Open()
		if err != nil {
			return nil
		}
		defer r.Close()
		b, _ := io.ReadAll(io.LimitReader(r, 32<<20))
		return b
	}
	for _, f := range zr.File {
		n := f.Name
		low := strings.ToLower(n)
		base := path.Base(low)
		switch {
		case base == "vbaproject.bin":
			macros = append(macros, n)
		case strings.Contains(low, "/macrosheets/"):
			xlm = append(xlm, n)
		case strings.Contains(low, "/activex/") && strings.HasSuffix(low, ".bin"):
			activeX = append(activeX, n)
		case strings.Contains(low, "/embeddings/"):
			embeds = append(embeds, path.Base(n))
		case strings.HasPrefix(low, "basic/") && strings.HasSuffix(low, ".xml") && base != "script-lc.xml" && base != "script-lb.xml" && base != "dialog-lc.xml":
			basic = append(basic, n) // OpenDocument's Basic macros
		case strings.HasPrefix(low, "object ") || (strings.HasPrefix(low, "objectreplacements/")):
			// OpenDocument's embedded objects and their pictures: charts mostly
		case strings.HasSuffix(low, ".rels"):
			b := read(f)
			for _, m := range relExternalRe.FindAll(b, -1) {
				a := map[string]string{}
				for _, kv := range relAttrRe.FindAllSubmatch(m, -1) {
					a[string(kv[1])] = string(kv[2])
				}
				if a["TargetMode"] != "External" {
					continue
				}
				typ := a["Type"][strings.LastIndex(a["Type"], "/")+1:]
				if typ == "hyperlink" {
					continue // a link opens only when clicked
				}
				t := xmlUnescape(a["Target"])
				if !slices.Contains(external[typ], t) && len(external[typ]) < 5 {
					external[typ] = append(external[typ], t)
				}
			}
		case strings.HasPrefix(low, "xl/externallinks/") && strings.HasSuffix(low, ".xml"):
			for _, m := range ddeLinkRe.FindAllSubmatch(read(f), -1) {
				if len(ddeLinks) < 5 {
					ddeLinks = append(ddeLinks, xmlUnescape(string(m[1]))+" "+xmlUnescape(string(m[2])))
				}
			}
		case low == "word/document.xml" || strings.HasPrefix(low, "xl/worksheets/") || low == "content.xml":
			b := read(f)
			if low != "content.xml" {
				// a field's code: <w:instrText> DDEAUTO …</w:instrText>, or fldSimple's w:instr
				for _, m := range wordFieldRe.FindAllSubmatch(b, -1) {
					dde = dde || ddeRe.Match(m[1]) || ddeRe.Match(m[2])
				}
				if bytes.Contains(b, []byte("<ddeLink")) {
					dde = true
				}
			}
			odfEvents = odfEvents || odfScriptRe.Match(b)
			odfOLE = odfOLE || (low == "content.xml" && bytes.Contains(b, []byte("<draw:object-ole")))
		}
	}
	if len(macros) > 0 {
		out = append(out, "VBA macros ("+strings.Join(macros, ", ")+"): programs that run if macros are enabled, the most common way documents carry malware")
	}
	if len(xlm) > 0 {
		out = append(out, fmt.Sprintf("Excel 4.0 macro sheets (%d): old macros that antivirus programs often miss", len(xlm)))
	}
	if len(basic) > 0 || odfEvents {
		out = append(out, "OpenDocument macros (Basic, or scripts bound to events such as opening the document)")
	}
	if len(activeX) > 0 {
		out = append(out, fmt.Sprintf("ActiveX controls (%d): components that may run code when the document is opened", len(activeX)))
	}
	if dde {
		out = append(out, "a DDE field: when the document is updated it can start a program (Office asks first)")
	}
	if len(ddeLinks) > 0 {
		out = append(out, "a DDE link that starts a program when the workbook updates its links (Excel asks first): "+strings.Join(ddeLinks, "; "))
	}
	if odfOLE {
		out = append(out, "an embedded OLE object: it opens with its own program on a double click")
	}
	types := make([]string, 0, len(external))
	for t := range external {
		types = append(types, t)
	}
	slices.Sort(types)
	for _, t := range types {
		what := map[string]string{
			"attachedTemplate": "a template loaded from outside when the document is opened (a known way to fetch macros or an exploit)",
			"oleObject":        "an object loaded from outside (the Follina attack, CVE-2022-30190, used this)",
			"frame":            "a frame loaded from outside",
			"subDocument":      "a part of the document loaded from outside",
			"externalLink":     "a link to another workbook's data",
			"image":            "a picture loaded from outside when the document is opened: the source learns that it was opened, and from where",
		}[t]
		if what == "" {
			what = "something loaded from outside (" + t + ")"
		}
		out = append(out, what+": "+strings.Join(external[t], ", "))
	}
	if len(embeds) > 0 {
		shown := embeds
		if len(shown) > 10 {
			shown = append(shown[:10:10], fmt.Sprintf("and %d more", len(embeds)-10))
		}
		out = append(out, "embedded objects or files ("+strings.Join(shown, ", ")+"): they open with their own programs on a double click")
	}
	return out
}

// --- old binary Office (OLE) and RTF ---

func utf16le(s string) []byte {
	var b []byte
	for _, r := range s {
		b = append(b, byte(r), 0)
	}
	return b
}

// oleRisks reads the names in an OLE file's directory: a macro project
// is a storage named VBA (with _VBA_PROJECT in it), Word's is under
// Macros, Excel 5's under _VBA_PROJECT_CUR; an embedded object is an
// Ole10Native or ObjectPool stream.
func oleRisks(data []byte) []string {
	var out []string
	// PowerPoint keeps its macro project compressed: what tells it is the
	// VBAInfoContainer record ([MS-PPT] 2.10.36: recVer 0xF, recInstance 1,
	// RT_VbaInfo 0x03FF, length 0x14) with its VBAInfoAtom (0x0400, 0x0C)
	pptVBA := bytes.Contains(data, []byte("\x1F\x00\xFF\x03\x14\x00\x00\x00\x02\x00\x00\x04\x0C\x00\x00\x00"))
	if bytes.Contains(data, utf16le("_VBA_PROJECT")) || pptVBA {
		out = append(out, "VBA macros: programs that run if macros are enabled, the most common way documents carry malware")
	}
	if n := xlmSheets(data); n > 0 {
		out = append(out, fmt.Sprintf("Excel 4.0 macro sheets (%d): old macros that antivirus programs often miss", n))
	}
	if bytes.Contains(data, utf16le("\x01Ole10Native")) || bytes.Contains(data, utf16le("ObjectPool")) {
		out = append(out, "embedded objects or files: they open with their own programs on a double click")
	}
	return out
}

// xlmSheets counts an Excel workbook's macro sheets: BOUNDSHEET records
// (0x0085) whose sheet type is 1 (an Excel 4.0 macro sheet). A record's
// length must fit its name's (BIFF8: 8 + characters × 1 or 2; BIFF5:
// 7 + characters), so stray bytes are not taken for one.
func xlmSheets(data []byte) int {
	if !bytes.Contains(data, utf16le("Workbook")) && !bytes.Contains(data, utf16le("Book")) {
		return 0
	}
	n := 0
	for at := 0; ; {
		i := bytes.Index(data[at:], []byte{0x85, 0x00})
		if i < 0 {
			return n
		}
		p := at + i
		at = p + 2
		if p+12 > len(data) {
			return n
		}
		ln := int(data[p+2]) | int(data[p+3])<<8
		hs, dt, cch := data[p+8], data[p+9], int(data[p+10])
		if dt != 0x01 || hs > 2 || cch == 0 {
			continue
		}
		w := 1
		if p+11 < len(data) && data[p+11] == 1 {
			w = 2
		}
		if ln == 8+cch*w || ln == 7+cch {
			n++
		}
	}
}

var rtfObjRe = regexp.MustCompile(`\\objdata\b|\\objupdate\b|\\object\b`)

// rtfRisks: RTF holds no macros, but embedded OLE objects (\object with
// \objdata), and \objupdate opens them by itself: old Office exploits
// came this way.
func rtfRisks(data []byte) []string {
	var out []string
	if rtfObjRe.Match(data) {
		s := "embedded OLE objects (\\object, \\objdata): they open with their own programs"
		if bytes.Contains(data, []byte(`\objupdate`)) {
			s += "; \\objupdate makes Word load them by itself, as old Office exploits did"
		}
		out = append(out, s)
	}
	return out
}

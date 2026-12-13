package osint

import (
	"archive/zip"
	"bytes"
	"compress/zlib"
	"fmt"
	"strings"
	"testing"
)

func zipOf(t *testing.T, files ...string) []byte {
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for i := 0; i+1 < len(files); i += 2 {
		w, err := zw.Create(files[i])
		if err != nil {
			t.Fatal(err)
		}
		w.Write([]byte(files[i+1]))
	}
	zw.Close()
	return buf.Bytes()
}

func fieldsText(fs []DocField) string {
	var b strings.Builder
	for _, f := range fs {
		fmt.Fprintf(&b, "%s: %s|%v\n", f.Name, f.Value, f.Private)
	}
	return b.String()
}

const testCore = `<?xml version="1.0" encoding="UTF-8" standalone="yes"?>
<cp:coreProperties xmlns:cp="http://schemas.openxmlformats.org/package/2006/metadata/core-properties" xmlns:dc="http://purl.org/dc/elements/1.1/" xmlns:dcterms="http://purl.org/dc/terms/" xmlns:xsi="http://www.w3.org/2001/XMLSchema-instance"><dc:title>Plan</dc:title><dc:creator>Ivan Example</dc:creator><cp:lastModifiedBy>Anna Example</cp:lastModifiedBy><cp:revision>7</cp:revision><dcterms:created xsi:type="dcterms:W3CDTF">2025-03-01T10:00:00Z</dcterms:created><dcterms:modified xsi:type="dcterms:W3CDTF">2025-03-02T11:00:00Z</dcterms:modified></cp:coreProperties>`

const testApp = `<?xml version="1.0" encoding="UTF-8" standalone="yes"?>
<Properties xmlns="http://schemas.openxmlformats.org/officeDocument/2006/extended-properties"><Template>Normal.dotm</Template><TotalTime>42</TotalTime><Application>Microsoft Office Word</Application><Company>Example LLC</Company><AppVersion>16.0000</AppVersion></Properties>`

const testCustom = `<?xml version="1.0" encoding="UTF-8" standalone="yes"?>
<Properties xmlns="http://schemas.openxmlformats.org/officeDocument/2006/custom-properties" xmlns:vt="http://schemas.openxmlformats.org/officeDocument/2006/docPropsVTypes"><property fmtid="{D5CDD505-2E9C-101B-9397-08002B2CF9AE}" pid="2" name="Client"><vt:lpwstr>Example Bank</vt:lpwstr></property></Properties>`

const testDoc = `<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:body><w:ins w:id="1" w:author="Petr Example" w:date="2025-03-02T10:00:00Z"><w:r><w:t>x</w:t></w:r></w:ins></w:body></w:document>`

func TestDocMetaOOXML(t *testing.T) {
	data := zipOf(t, "[Content_Types].xml", "<Types/>", "docProps/core.xml", testCore, "docProps/app.xml", testApp, "docProps/custom.xml", testCustom, "word/document.xml", testDoc)
	fs, err := DocMeta("a.docx", data)
	if err != nil {
		t.Fatal(err)
	}
	got := fieldsText(fs)
	for _, w := range []string{"Title: Plan|false", "Author: Ivan Example|true", "Last saved by: Anna Example|true", "Created: 2025-03-01T10:00:00Z|false",
		"Revision: 7|", "Program: Microsoft Office Word|", "Company: Example LLC|true", "Template: Normal.dotm|", "Editing time, minutes: 42|",
		"Authors of changes and comments: Petr Example|true", "Custom property: Client = Example Bank|true"} {
		if !strings.Contains(got, w) {
			t.Errorf("no %q in\n%s", w, got)
		}
	}
	clean, err := CleanDoc("a.docx", data)
	if err != nil {
		t.Fatal(err)
	}
	fs, _ = DocMeta("a.docx", clean)
	got = fieldsText(fs)
	for _, gone := range []string{"Ivan", "Anna", "Example LLC", "Example Bank", "Plan", "Normal.dotm"} {
		if strings.Contains(got, gone) {
			t.Errorf("%q left in\n%s", gone, got)
		}
	}
	for _, kept := range []string{"Created: 2025-03-01", "Program: Microsoft Office Word", "Petr Example"} {
		if !strings.Contains(got, kept) {
			t.Errorf("%q lost from\n%s", kept, got)
		}
	}
	zr, _ := zip.NewReader(bytes.NewReader(clean), int64(len(clean)))
	if len(zr.File) != 5 || zr.File[0].Name != "[Content_Types].xml" {
		t.Error("the parts or their order changed")
	}
	if CanClean("a.pdf") || !CanClean("b.xlsx") || IsDocument("c.txt") {
		t.Error("CanClean / IsDocument")
	}
}

func TestDocMetaODF(t *testing.T) {
	meta := `<?xml version="1.0" encoding="UTF-8"?><office:document-meta xmlns:office="urn:oasis:names:tc:opendocument:xmlns:office:1.0" xmlns:meta="urn:oasis:names:tc:opendocument:xmlns:meta:1.0" xmlns:dc="http://purl.org/dc/elements/1.1/"><office:meta><meta:initial-creator>Ivan Example</meta:initial-creator><dc:creator>Anna Example</dc:creator><meta:creation-date>2025-01-01T09:00:00</meta:creation-date><meta:generator>LibreOffice/24.8</meta:generator><meta:user-defined meta:name="Client">Example Bank</meta:user-defined></office:meta></office:document-meta>`
	data := zipOf(t, "mimetype", "application/vnd.oasis.opendocument.text", "meta.xml", meta)
	fs, err := DocMeta("a.odt", data)
	if err != nil {
		t.Fatal(err)
	}
	got := fieldsText(fs)
	for _, w := range []string{"Author: Ivan Example|true", "Last saved by: Anna Example|true", "Created: 2025-01-01T09:00:00|", "Program: LibreOffice/24.8|", "Custom property: Client = Example Bank|true"} {
		if !strings.Contains(got, w) {
			t.Errorf("no %q in\n%s", w, got)
		}
	}
	clean, _ := CleanDoc("a.odt", data)
	if s := string(clean); strings.Contains(s, "Example") {
		t.Error("left in the clean copy")
	}
}

func TestDocMetaPDF(t *testing.T) {
	var zbuf bytes.Buffer
	zw := zlib.NewWriter(&zbuf)
	// an object stream: the Info of a newer PDF, the author in UTF-16
	zw.Write([]byte("5 0 << /Author <FEFF041804320430043D0020004500780061006D0070006C0065> /Creator (Writer) /ModDate (D:20250302110000+03'00') >>"))
	zw.Close()
	pdf := "%PDF-1.7\n1 0 obj << /Title (Plan \\(draft\\)) /Producer (LibreOffice 24.8) /CreationDate (D:20250301100000Z) >> endobj\n" +
		"2 0 obj << /Type /Metadata /Subtype /XML >> stream\n<x:xmpmeta xmlns:x=\"adobe:ns:meta/\"><rdf:RDF><rdf:Description xmp:CreatorTool=\"Writer\"><dc:creator><rdf:Seq><rdf:li>Ivan Example</rdf:li></rdf:Seq></dc:creator></rdf:Description></rdf:RDF></x:xmpmeta>\nendstream endobj\n" +
		"3 0 obj << /Type /ObjStm /N 1 /First 4 /Filter /FlateDecode /Length " + fmt.Sprint(zbuf.Len()) + " >> stream\n" + zbuf.String() + "\nendstream endobj\n%%EOF\n" +
		"4 0 obj << /Producer (Edited) >> endobj\n%%EOF\n"
	fs, err := DocMeta("a.pdf", []byte(pdf))
	if err != nil {
		t.Fatal(err)
	}
	got := fieldsText(fs)
	for _, w := range []string{"Title: Plan (draft)|false", "Program that wrote the PDF: LibreOffice 24.8|", "Program that wrote the PDF: Edited|",
		"Created: 2025-03-01 10:00:00 UTC|", "Author: Иван Example|true", "Modified: 2025-03-02 11:00:00 +03:00|", "Author (XMP): Ivan Example|true",
		"Program that made it (XMP): Writer|false", "Program that made it: Writer|false", "Saved: 2 times"} {
		if !strings.Contains(got, w) {
			t.Errorf("no %q in\n%s", w, got)
		}
	}
	if _, err := DocMeta("b.pdf", []byte("hello")); err == nil {
		t.Error("not a PDF taken")
	}
}

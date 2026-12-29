package semindex

import (
	"archive/zip"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func writeZip(t *testing.T, path string, files map[string]string) {
	t.Helper()
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	w := zip.NewWriter(f)
	for n, c := range files {
		x, _ := w.Create(n)
		x.Write([]byte(c))
	}
	w.Close()
	f.Close()
}

func TestOfficeText(t *testing.T) {
	dir := t.TempDir()
	cases := map[string]struct {
		files map[string]string
		want  []string
	}{
		"a.docx": {map[string]string{"word/document.xml": `<w:p><w:r><w:t>Договор поставки</w:t></w:r></w:p><w:p><w:t>R&amp;D</w:t></w:p>`}, []string{"Договор поставки", "R&D"}},
		"b.xlsx": {map[string]string{"xl/sharedStrings.xml": `<sst><si><t>Выручка</t></si><si><t>Квартал</t></si></sst>`}, []string{"Выручка", "Квартал"}},
		"c.pptx": {map[string]string{"ppt/slides/slide10.xml": `<a:p><a:t>last</a:t></a:p>`, "ppt/slides/slide2.xml": `<a:p><a:t>first</a:t></a:p>`, "ppt/slides/_rels/slide2.xml.rels": `<x>rels</x>`}, []string{"first", "last"}},
		"d.ods":  {map[string]string{"content.xml": `<table:table-cell><text:p>Склад</text:p></table:table-cell>`}, []string{"Склад"}},
	}
	for name, c := range cases {
		p := filepath.Join(dir, name)
		writeZip(t, p, c.files)
		if !Readable(name, nil) {
			t.Errorf("%s not readable", name)
		}
		got := FileText(p, nil)
		for _, w := range c.want {
			if !strings.Contains(got, w) {
				t.Errorf("%s: %q has no %q", name, got, w)
			}
		}
		if name == "c.pptx" && (strings.Index(got, "first") > strings.Index(got, "last") || strings.Contains(got, "rels")) {
			t.Errorf("slides: %q", got)
		}
	}
}

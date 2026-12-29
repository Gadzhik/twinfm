package docconv

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"twinfm/internal/guide"
)

func TestMarkdownHTML(t *testing.T) {
	dir := t.TempDir()
	md := filepath.Join(dir, "notes.md")
	os.WriteFile(md, []byte("# Trip plan\n\n| a | b |\n|---|---|\n| 1 | 2 |\n\n<script>alert(1)</script>\n"), 0o644)
	os.WriteFile(filepath.Join(dir, "notes.html"), []byte("mine"), 0o644)
	out, err := MarkdownHTML(md)
	if err != nil || filepath.Base(out) != "notes (2).html" {
		t.Fatal(out, err)
	}
	b, _ := os.ReadFile(out)
	s := string(b)
	if !strings.Contains(s, "<title>Trip plan</title>") || !strings.Contains(s, "<table>") || strings.Contains(s, "<script>") {
		t.Fatal(s)
	}
	if b, _ := os.ReadFile(filepath.Join(dir, "notes.html")); string(b) != "mine" {
		t.Fatal("written over")
	}
	if !CanPDF("a.DOCX") || !CanPDF("b.md") || CanPDF("c.pdf") {
		t.Error("CanPDF")
	}
}

func TestOfficePDF(t *testing.T) {
	if FindOffice() == "" || testing.Short() {
		t.Skip("no LibreOffice")
	}
	dir := t.TempDir()
	in := filepath.Join(dir, "table.csv")
	os.WriteFile(in, []byte("name,qty\napples,3\npears,5\n"), 0o644)
	out, err := ToPDF(context.Background(), in)
	if err != nil || filepath.Base(out) != "table.pdf" {
		t.Fatal(out, err)
	}
	if b, _ := os.ReadFile(out); !strings.HasPrefix(string(b), "%PDF") {
		t.Fatal("not a PDF")
	}
	os.WriteFile(filepath.Join(dir, "x.txt"), nil, 0o644)
	if _, err := ToPDF(context.Background(), filepath.Join(dir, "x.txt")); err == nil {
		t.Error("a .txt")
	}
}

func TestMarkdownPDF(t *testing.T) {
	if os.Getenv("TWINFM_TEST_PDF") == "" {
		t.Skip("set TWINFM_TEST_PDF=1 to print with the browser") // as the guide's test: a CI runner's browser may have no sandbox
	}
	if guide.FindBrowser() == "" {
		t.Skip("no browser")
	}
	dir := t.TempDir()
	md := filepath.Join(dir, "readme.md")
	os.WriteFile(md, []byte("# Hello\n\nSome *text*.\n"), 0o644)
	out, err := ToPDF(context.Background(), md)
	if err != nil || filepath.Base(out) != "readme.pdf" {
		t.Fatal(out, err)
	}
	if b, _ := os.ReadFile(out); !strings.HasPrefix(string(b), "%PDF") {
		t.Fatal("not a PDF")
	}
	if m, _ := filepath.Glob(filepath.Join(dir, ".print*")); len(m) != 0 {
		t.Fatal("left behind:", m)
	}
}

// With no browser that can print, Markdown goes through LibreOffice; the
// page written next to it for a moment is gone after.
func TestMarkdownOffice(t *testing.T) {
	if FindOffice() == "" || testing.Short() {
		t.Skip("no LibreOffice")
	}
	dir := t.TempDir()
	md := filepath.Join(dir, "plan.md")
	os.WriteFile(md, []byte("# План\n\n- первый пункт\n"), 0o644)
	pg, _ := page(md)
	out, err := markdownOffice(context.Background(), md, pg, nil)
	if err != nil || filepath.Base(out) != "plan.pdf" {
		t.Fatal(out, err)
	}
	if b, _ := os.ReadFile(out); !strings.HasPrefix(string(b), "%PDF") {
		t.Fatal("not a PDF")
	}
	if m, _ := filepath.Glob(filepath.Join(dir, ".twinfm-md-*")); len(m) != 0 {
		t.Fatal("left behind:", m)
	}
	h := filepath.Join(dir, "page.html")
	os.WriteFile(h, []byte("<h1>Hi</h1>"), 0o644)
	if out, err := ToPDF(context.Background(), h); err != nil || filepath.Base(out) != "page.pdf" {
		t.Fatal("html:", out, err)
	}
}

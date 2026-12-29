package ui

import (
	"context"
	"image"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"twinfm/internal/pdftools"
)

func testPDF(t *testing.T, path string, pages int) {
	t.Helper()
	var pics []string
	for i := 0; i < pages; i++ {
		p := filepath.Join(t.TempDir(), "p.png")
		f, _ := os.Create(p)
		png.Encode(f, image.NewRGBA(image.Rect(0, 0, 30, 20)))
		f.Close()
		pics = append(pics, p)
	}
	out, err := pdftools.FromPictures(context.Background(), pics, path)
	if err != nil || out != path {
		t.Fatal(out, err)
	}
}

// The dialog offers what fits the selection; joining two PDFs makes
// "a and 1 more.pdf" next to them with the cursor on it.
func TestPDFTools(t *testing.T) {
	dir := t.TempDir()
	testPDF(t, filepath.Join(dir, "a.pdf"), 2)
	testPDF(t, filepath.Join(dir, "b.pdf"), 1)
	a := duApp(t, dir)
	p := a.panels[0]
	uiDoWait(func() {
		p.reload()
	})
	waitLoaded(t, p)
	uiDoWait(func() { p.tab().sel = map[string]bool{"a.pdf": true, "b.pdf": true} })
	var files []string
	uiDoWait(func() { _, files, _ = a.pdfFiles() })
	if len(files) != 2 || filepath.Base(files[0]) != "a.pdf" {
		t.Fatal(files)
	}
	uiDoWait(func() { a.runPDF(p, pdfOps[0], files, "", 0, "") })
	want := filepath.Join(dir, "a and 1 more.pdf")
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if _, err := os.Stat(want); err == nil {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if n, err := pdftools.Pages(context.Background(), want); err != nil || n != 3 {
		t.Fatal("joined:", n, err)
	}
	waitFor(t, func() bool {
		ok := false
		uiDoWait(func() {
			e, has := p.tab().current()
			ok = has && e.Name == "a and 1 more.pdf"
		})
		return ok
	})
	// a page list that makes no sense is refused before anything runs
	if _, err := pdftools.Selection("1-3,x"); err == nil {
		t.Error("1-3,x")
	}
	var note string
	uiDoWait(func() { note = p.status.Text })
	if !strings.Contains(note, "a and 1 more.pdf") {
		t.Error("status:", note)
	}
}

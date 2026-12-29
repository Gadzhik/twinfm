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

	"fyne.io/fyne/v2"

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

// Down to a choice that needs pages or a password puts the keys in that
// field, so they can be typed at once; Up there goes back to the list.
func TestPDFToolsKeysGoToTheField(t *testing.T) {
	dir := t.TempDir()
	testPDF(t, filepath.Join(dir, "a.pdf"), 2)
	a := duApp(t, dir)
	p := a.panels[0]
	uiDoWait(func() { p.reload() })
	waitLoaded(t, p)
	cursorOn(t, p, "a.pdf")
	uiDoWait(func() { a.setActive(p); a.showPDFTools() })
	focused := func() fyne.Focusable {
		var f fyne.Focusable
		uiDoWait(func() { f = a.win.Canvas().Focused() })
		return f
	}
	if _, ok := focused().(*dlgEntry); ok {
		t.Fatal("Split needs no field, yet one has the keys")
	}
	key(a, fyne.KeyDown) // take out pages
	e, ok := focused().(*dlgEntry)
	if !ok || e.Password {
		t.Fatalf("take out pages: the keys are on %T", focused())
	}
	uiDoWait(func() { e.TypedRune('2') })
	var txt string
	uiDoWait(func() { txt = e.Text })
	if txt != "2" {
		t.Fatalf("typed into the pages field: %q", txt)
	}
	for range 4 { // remove, turn, smaller, lock
		key(a, fyne.KeyDown)
	}
	if e, ok := focused().(*dlgEntry); !ok || !e.Password {
		t.Fatalf("lock: the keys are on %T", focused())
	}
}

// "Make it smaller" on a PDF it cannot shrink leaves no copy named
// "smaller" and says so in the status line.
func TestPDFSmallerKeepsNoSameCopy(t *testing.T) {
	dir := t.TempDir()
	raw := filepath.Join(dir, "raw.pdf")
	testPDF(t, raw, 2)
	done, _, _, err := pdftools.Smaller(context.Background(), raw, filepath.Join(dir, "a.pdf"))
	if err != nil {
		t.Fatal(err)
	}
	os.Remove(raw)
	a := duApp(t, dir)
	p := a.panels[0]
	uiDoWait(func() { p.reload() })
	waitLoaded(t, p)
	var op pdfOp
	for _, o := range pdfOps {
		if o.id == "smaller" {
			op = o
		}
	}
	uiDoWait(func() { a.runPDF(p, op, []string{done}, "", 0, "") })
	waitFor(t, func() bool {
		s := ""
		uiDoWait(func() { s = p.status.Text })
		return strings.Contains(s, "could not be made smaller")
	})
	if _, err := os.Stat(filepath.Join(dir, "a smaller.pdf")); err == nil {
		t.Fatal("a smaller.pdf kept, as big as a.pdf")
	}
}

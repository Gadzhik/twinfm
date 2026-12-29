package ui

import (
	"archive/zip"
	"os"
	"path/filepath"
	"testing"
	"time"

	"fyne.io/fyne/v2"
)

// Enter on a .docx opens it in its program (it is a zip, but a document
// first); → looks inside it like an archive. A .zip still opens on Enter.
func TestEnterOpensZipDocument(t *testing.T) {
	dir := t.TempDir()
	for _, n := range []string{"report.docx", "pack.zip"} {
		f, _ := os.Create(filepath.Join(dir, n))
		w := zip.NewWriter(f)
		x, _ := w.Create("word/document.xml")
		x.Write([]byte("<w/>"))
		w.Close()
		f.Close()
	}
	opened := make(chan string, 4)
	old := openDefault
	openDefault = func(p string) error { opened <- p; return nil }
	t.Cleanup(func() { openDefault = old })
	a := duApp(t, dir)
	t.Cleanup(func() { // the panels keep the archives open: Windows cannot delete them
		uiDoWait(func() {
			for _, ar := range a.archs.m {
				a.closeArchive(ar)
			}
		})
	})
	p := a.panels[0]
	uiDoWait(func() { p.reload() })
	waitLoaded(t, p)
	cursorOn(t, p, "report.docx")
	key(a, fyne.KeyReturn)
	select {
	case got := <-opened:
		if filepath.Base(got) != "report.docx" {
			t.Fatal("opened", got)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("Enter did not open report.docx in its program")
	}
	inside := func() bool {
		ok := false
		uiDoWait(func() { ok = len(p.tab().stack) > 0 })
		return ok
	}
	if inside() {
		t.Fatal("Enter went into the .docx")
	}
	key(a, fyne.KeyRight)
	waitFor(t, inside)
	uiDoWait(func() { p.goUp() })
	waitFor(t, func() bool { return !inside() })
	waitLoaded(t, p)
	cursorOn(t, p, "pack.zip")
	key(a, fyne.KeyReturn)
	waitFor(t, inside)
}

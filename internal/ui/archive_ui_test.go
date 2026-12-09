package ui

import (
	"archive/zip"
	"io"
	"os"
	"path/filepath"
	"testing"
	"time"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/test"

	"twinfm/internal/config"
	"twinfm/internal/vfs"
)

func zipNames(t *testing.T, p string) map[string]string {
	t.Helper()
	// the app may be replacing the file right now (Windows: busy for a moment)
	var zr *zip.ReadCloser
	var err error
	for i := 0; i < 50; i++ {
		if zr, err = zip.OpenReader(p); err == nil {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if err != nil {
		t.Fatal(err)
	}
	defer zr.Close()
	out := map[string]string{}
	for _, f := range zr.File {
		r, _ := f.Open()
		b, _ := io.ReadAll(r)
		r.Close()
		out[f.Name] = string(b)
	}
	return out
}

func TestArchiveEditingInPanels(t *testing.T) {
	fa := test.NewTempApp(t)
	dir := t.TempDir()
	arch := filepath.Join(dir, "a.zip")
	{
		f, _ := os.Create(arch)
		zw := zip.NewWriter(f)
		w, _ := zw.Create("old.txt")
		w.Write([]byte("old"))
		zw.Close()
		f.Close()
	}
	os.WriteFile(filepath.Join(dir, "new.txt"), []byte("new"), 0o644)
	cfg := config.LoadFrom(filepath.Join(t.TempDir(), "c.json"))
	cfg.ConfirmDelete = false
	cfg.Left = config.PanelState{Tabs: []config.TabState{{Path: vfs.FromOS(dir)}}}
	cfg.Right = cfg.Left
	var a *App
	fyne.DoAndWait(func() { a = newApp(fa, cfg); a.win.Show(); a.panels[0].focus() })
	// The panel keeps a.zip open; close it before t.TempDir is removed
	// (Windows cannot delete an open file).
	t.Cleanup(func() {
		fyne.DoAndWait(func() {
			for _, ar := range a.archs.m {
				a.closeArchive(ar)
			}
		})
	})
	l, r := a.panels[0], a.panels[1]
	waitLoaded(t, l)
	waitLoaded(t, r)
	cursor := func(p *Panel, name string) {
		t.Helper()
		found := false
		fyne.DoAndWait(func() {
			for i, it := range p.tab().items {
				if it.Name == name {
					p.setCursor(i)
					found = true
				}
			}
		})
		if !found {
			t.Fatalf("%s not in panel", name)
		}
	}
	// enter the archive in the left panel
	cursor(l, "a.zip")
	key(a, fyne.KeyReturn)
	waitFor(t, func() bool {
		var ok bool
		fyne.DoAndWait(func() { _, ok = l.tab().fs.(*vfs.Archive); ok = ok && !l.tab().loading })
		return ok
	})
	if !l.free.Visible() || l.free.Text != "ZIP archive, editable" {
		t.Fatalf("status %q", l.free.Text)
	}
	// F5 from the right panel copies into the archive
	fyne.DoAndWait(func() { r.focus() })
	cursor(r, "new.txt")
	key(a, fyne.KeyF5)
	key(a, fyne.KeyReturn) // confirm the target
	waitFor(t, func() bool { return zipNames(t, arch)["new.txt"] == "new" })
	// F7 inside the archive
	fyne.DoAndWait(func() { l.focus() })
	key(a, fyne.KeyF7)
	fyne.DoAndWait(func() {
		e := a.win.Canvas().Focused().(*dlgEntry)
		e.SetText("folder")
	})
	key(a, fyne.KeyReturn)
	waitFor(t, func() bool { _, ok := zipNames(t, arch)["folder/"]; return ok })
	// F8 deletes inside the archive
	waitLoaded(t, l)
	cursor(l, "old.txt")
	key(a, fyne.KeyF8)
	waitFor(t, func() bool { _, ok := zipNames(t, arch)["old.txt"]; return !ok })
	if got := zipNames(t, arch); len(got) != 2 {
		t.Fatalf("archive now: %v", got)
	}
}

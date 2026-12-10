package ui

import (
	"os"
	"path/filepath"
	"testing"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/storage"
	"fyne.io/fyne/v2/test"

	"twinfm/internal/config"
	"twinfm/internal/vfs"
)

func TestAboutAndOpenArg(t *testing.T) {
	fa := test.NewTempApp(t)
	dir := t.TempDir()
	sub := filepath.Join(dir, "sub")
	os.MkdirAll(sub, 0o755)
	os.WriteFile(filepath.Join(sub, "x.txt"), []byte("x"), 0o644)
	cfg := config.LoadFrom(filepath.Join(t.TempDir(), "c.json"))
	cfg.Left = config.PanelState{Tabs: []config.TabState{{Path: vfs.FromOS(dir)}}}
	cfg.Right = config.PanelState{Tabs: []config.TabState{{Path: vfs.FromOS(dir)}}}
	var a *App
	uiDoWait(func() { a = newApp(fa, cfg); a.win.Resize(fyne.NewSize(1000, 600)); a.win.Show() })
	l := a.panels[0]
	waitLoaded(t, l)

	uiDoWait(func() { a.showAbout() })
	uiDoWait(func() {
		if len(a.win.Canvas().Overlays().List()) == 0 {
			t.Error("no About dialog")
		}
	})

	// a file on the command line opens its folder with the cursor on it
	uiDoWait(func() { a.openArg(filepath.Join(sub, "x.txt")) })
	waitLoaded(t, l)
	waitFor(t, func() bool {
		ok := false
		uiDoWait(func() {
			tb := l.tab()
			ok = tb.path == vfs.FromOS(sub) && tb.cursor >= 0 && tb.cursor < len(tb.items) && tb.items[tb.cursor].Name == "x.txt"
		})
		return ok
	})
	// and file:// URIs work too
	uiDoWait(func() { a.openArg(storage.NewFileURI(dir).String()) })
	waitFor(t, func() bool {
		ok := false
		uiDoWait(func() { ok = l.tab().path == vfs.FromOS(dir) })
		return ok
	})
}

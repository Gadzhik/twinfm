package ui

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/test"

	"twinfm/internal/config"
	"twinfm/internal/vfs"
)

func TestPalette(t *testing.T) {
	fa := test.NewTempApp(t)
	root := t.TempDir()
	aur := filepath.Join(root, "Projects", "aurora")
	other := filepath.Join(root, "Work", "aurora-old")
	for _, d := range []string{aur, other, filepath.Join(root, "Music")} {
		os.MkdirAll(d, 0o755)
	}
	cfg := config.LoadFrom(filepath.Join(t.TempDir(), "c.json"))
	cfg.Left = config.PanelState{Tabs: []config.TabState{{Path: vfs.FromOS(root)}}}
	cfg.Right = config.PanelState{Tabs: []config.TabState{{Path: vfs.FromOS(root)}}}
	var a *App
	uiDoWait(func() { a = newApp(fa, cfg); a.win.Resize(fyne.NewSize(1200, 700)); a.win.Show(); a.panels[0].focus() })
	l, r := a.panels[0], a.panels[1]
	waitLoaded(t, l)

	// opening folders records them; reloading does not count again
	visit := func(d string) {
		uiDoWait(func() { l.navigate(a.local, vfs.FromOS(d), nil, "") })
		waitLoaded(t, l)
	}
	visit(aur)
	visit(other)
	visit(aur)
	uiDoWait(func() { l.reload() })
	waitLoaded(t, l)
	if n := a.dirs.Dirs[vfs.FromOS(aur)].Count; n != 2 {
		t.Fatalf("aurora visits: %v", n)
	}
	visit(root)

	typeIn := func(s string) {
		uiDoWait(func() { a.pal.entry.SetText(s) })
	}
	first := func() palItem {
		var it palItem
		uiDoWait(func() {
			if len(a.pal.items) == 0 {
				t.Fatalf("no items for %q", a.pal.entry.Text)
			}
			it = a.pal.items[a.pal.sel]
		})
		return it
	}

	// "proj aur" jumps to Projects/aurora, not Work/aurora-old
	uiDoWait(func() { a.showPalette() })
	typeIn("proj aur")
	if it := first(); !it.isFolder || it.title != "aurora" {
		t.Fatalf("first: %+v", it)
	}
	uiDoWait(func() { a.pal.entry.onEnter() })
	waitLoaded(t, l)
	uiDoWait(func() {
		if l.tab().path != vfs.FromOS(aur) || a.pal != nil {
			t.Errorf("not opened: %s", l.tab().path)
		}
	})

	// Ctrl+Enter is for the other panel: call run(true) like it does
	uiDoWait(func() { a.showPalette() })
	typeIn("aurora-old")
	it := first()
	uiDoWait(func() { a.pal.close(); it.run(true) })
	waitLoaded(t, r)
	uiDoWait(func() {
		if r.tab().path != vfs.FromOS(other) || l.tab().path != vfs.FromOS(aur) {
			t.Errorf("other panel: %s / %s", r.tab().path, l.tab().path)
		}
	})

	// a typed path is offered first
	uiDoWait(func() { a.showPalette() })
	typeIn(filepath.Join(root, "Music"))
	if it := first(); !strings.HasPrefix(it.title, "Go to ") {
		t.Fatalf("path item: %+v", it)
	}

	// > runs commands by name
	typeIn(">hidden")
	if it := first(); !strings.Contains(it.title, "hidden") {
		t.Fatalf("command: %+v", it)
	}
	before := a.cfg.ShowHidden
	uiDoWait(func() { a.pal.entry.onEnter() })
	uiDoWait(func() {
		if a.cfg.ShowHidden == before {
			t.Error("command did not run")
		}
	})

	// Esc closes and gives the keyboard back to the panel
	uiDoWait(func() { a.showCommands() })
	uiDoWait(func() {
		if a.pal.entry.Text != ">" {
			t.Errorf("commands palette text %q", a.pal.entry.Text)
		}
		a.pal.entry.onEsc()
	})
	uiDoWait(func() {
		if a.pal != nil || a.win.Canvas().Focused() != a.activePanel().list {
			t.Error("palette not closed / focus not back")
		}
	})

	// the history is saved with the state
	uiDoWait(func() { a.saveState() })
	if h := config.LoadDirHistory(cfg.DirHistoryPath()); h.Dirs[vfs.FromOS(aur)] == nil {
		t.Error("history not saved")
	}
}

package ui

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/test"

	"twinfm/internal/config"
	"twinfm/internal/vfs"
)

func waitLoaded(t *testing.T, p *Panel) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		done := false
		fyne.DoAndWait(func() { done = !p.tab().loading && p.tab().all != nil })
		if done {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("panel did not load")
}

func key(a *App, k fyne.KeyName) {
	fyne.DoAndWait(func() {
		f := a.win.Canvas().Focused()
		if f == nil {
			panic("nothing focused")
		}
		f.TypedKey(&fyne.KeyEvent{Name: k})
	})
}

func TestKeyboardNavigation(t *testing.T) {
	fa := test.NewTempApp(t)
	dir := t.TempDir()
	for _, d := range []string{"alpha", "beta"} {
		os.MkdirAll(filepath.Join(dir, d), 0o755)
	}
	os.WriteFile(filepath.Join(dir, "alpha", "inner.txt"), []byte("x"), 0o644)
	os.WriteFile(filepath.Join(dir, "file.txt"), []byte("hello"), 0o644)
	cfg := config.LoadFrom(filepath.Join(t.TempDir(), "c.json"))
	root := vfs.FromOS(dir)
	cfg.Left = config.PanelState{Tabs: []config.TabState{{Path: root}}}
	cfg.Right = config.PanelState{Tabs: []config.TabState{{Path: root}}}

	var a *App
	fyne.DoAndWait(func() {
		a = newApp(fa, cfg)
		a.win.Show()
		a.panels[0].focus()
	})
	l, r := a.panels[0], a.panels[1]
	waitLoaded(t, l)
	waitLoaded(t, r)

	if a.win.Canvas().Focused() != l.list {
		t.Fatalf("left list is not focused: %T", a.win.Canvas().Focused())
	}
	// items: .., alpha, beta, file.txt
	if n := len(l.tab().items); n != 4 {
		t.Fatalf("items = %d", n)
	}
	key(a, fyne.KeyDown) // -> alpha
	key(a, fyne.KeyReturn)
	waitLoaded(t, l)
	if l.tab().path != root+"/alpha" {
		t.Fatalf("enter dir: path=%s", l.tab().path)
	}
	key(a, fyne.KeyBackspace)
	waitLoaded(t, l)
	if l.tab().path != root {
		t.Fatalf("backspace: path=%s", l.tab().path)
	}
	if e, _ := l.tab().current(); e.Name != "alpha" {
		t.Fatalf("cursor should return to alpha, got %s", e.Name)
	}
	// Insert selects and moves down
	key(a, fyne.KeyInsert)
	if !l.tab().sel["alpha"] {
		t.Fatal("insert did not select")
	}
	if e, _ := l.tab().current(); e.Name != "beta" {
		t.Fatalf("insert did not move: %s", e.Name)
	}
	// Tab switches panel
	key(a, fyne.KeyTab)
	if a.activePanel() != r || a.win.Canvas().Focused() != r.list {
		t.Fatal("tab did not switch to right panel")
	}
	key(a, fyne.KeyTab)
	if a.activePanel() != l {
		t.Fatal("tab did not switch back")
	}
	// quick filter
	fyne.DoAndWait(func() { l.list.TypedRune('f'); l.list.TypedRune('i') })
	if n := len(l.tab().items); n != 2 { // .. + file.txt
		t.Fatalf("filter items = %d", n)
	}
	key(a, fyne.KeyEscape)
	if n := len(l.tab().items); n != 4 {
		t.Fatalf("filter not cleared: %d", n)
	}
	// history back/forward
	fyne.DoAndWait(func() { l.navigate(a.local, root+"/beta", nil, "") })
	waitLoaded(t, l)
	fyne.DoAndWait(func() { l.back() })
	waitLoaded(t, l)
	if l.tab().path != root {
		t.Fatalf("back: %s", l.tab().path)
	}
	// tabs
	fyne.DoAndWait(func() { a.newTab() })
	waitLoaded(t, l)
	if len(l.tabs) != 2 || l.active != 1 {
		t.Fatalf("new tab: %d active %d", len(l.tabs), l.active)
	}
	fyne.DoAndWait(func() { l.closeTab(1) })
	if len(l.tabs) != 1 {
		t.Fatal("close tab")
	}

	// F9 toggles the embedded terminal under the panels
	key(a, fyne.KeyF9)
	if !a.term.shown || a.center.Objects[0] != a.vsplit || a.win.Canvas().Focused() != a.term.term {
		t.Fatal("F9 did not show and focus the terminal")
	}
	fyne.DoAndWait(func() { a.term.toggle() }) // F9 pressed inside the terminal
	if a.term.shown || a.center.Objects[0] != a.split || a.win.Canvas().Focused() != l.list {
		t.Fatal("second F9 did not hide the terminal")
	}
	// mouse: the F9 button toggles by visibility, even though clicking moved focus away
	fyne.DoAndWait(func() { a.term.toggleVisible() })
	if !a.term.shown {
		t.Fatal("F9 button did not show the terminal")
	}
	fyne.DoAndWait(func() { l.focus(); a.term.toggleVisible() })
	if a.term.shown {
		t.Fatal("second F9 button click did not hide the terminal")
	}
	fyne.DoAndWait(func() { a.term.close() })
}

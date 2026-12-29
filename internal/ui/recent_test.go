package ui

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"fyne.io/fyne/v2"
)

// F3 and F4 put a file at the top of Ctrl+Alt+R; Enter in the list goes
// to it in the panel; Del takes it off the list only; a list kept off
// records nothing.
func TestRecentFiles(t *testing.T) {
	dir := t.TempDir()
	os.MkdirAll(filepath.Join(dir, "docs"), 0o755)
	os.WriteFile(filepath.Join(dir, "docs", "a.txt"), []byte("a"), 0o644)
	os.WriteFile(filepath.Join(dir, "b.txt"), []byte("b"), 0o644)
	a := duApp(t, dir)
	a.cfg.Editor = ""
	p := a.panels[0]
	uiDoWait(func() { a.runAction("recent_files") })
	waitFor(t, func() bool { return strings.Contains(overlayText(a), "No files yet") })
	tapButton(t, a, "OK")

	uiDoWait(func() { p.navigate(a.local, p.tab().fs.Join(p.tab().path, "docs"), nil, "a.txt") })
	uiDoWait(func() { a.noteRecent(p.tab().fs, p.tab().fs.Join(p.tab().path, "a.txt"), "view") })
	uiDoWait(func() { a.noteRecent(p.tab().fs, p.tab().fs.Join(p.tab().path, "a.txt"), "edit") })
	uiDoWait(func() { p.navigate(a.local, a.local.Parent(p.tab().path), nil, "b.txt") })
	waitFor(t, func() bool {
		found := false
		uiDoWait(func() {
			for _, e := range p.tab().items {
				found = found || e.Name == "b.txt"
			}
		})
		return found
	})
	cursorOn(t, p, "b.txt")
	uiDoWait(func() { a.runAction("view") })
	waitFor(t, func() bool { return len(a.cfg.Recent) == 2 })
	if filepath.Base(a.cfg.Recent[0].Path) != "b.txt" || a.cfg.Recent[0].How != "view" || a.cfg.Recent[1].How != "edit" {
		t.Fatal(a.cfg.Recent)
	}

	uiDoWait(func() { a.runAction("recent_files") })
	waitFor(t, func() bool {
		return strings.Contains(overlayText(a), "a.txt") && strings.Contains(overlayText(a), "edited")
	})
	var k *keyCatcher
	uiDoWait(func() { k, _ = a.win.Canvas().Focused().(*keyCatcher) })
	if k == nil {
		t.Fatal("the list has not the keys")
	}
	uiDoWait(func() { k.keys[fyne.KeyDown](); k.keys[fyne.KeyDelete]() })
	if len(a.cfg.Recent) != 1 {
		t.Fatal(a.cfg.Recent)
	}
	if _, err := os.Stat(filepath.Join(dir, "docs", "a.txt")); err != nil {
		t.Fatal("the file went with the list entry")
	}
	uiDoWait(func() { k.onEnter() })
	waitFor(t, func() bool {
		var name string
		uiDoWait(func() {
			if e, ok := p.tab().current(); ok {
				name = e.Name
			}
		})
		return name == "b.txt"
	})

	a.cfg.Recent, a.cfg.RecentOff = nil, true
	uiDoWait(func() { a.noteRecent(p.tab().fs, p.tab().fs.Join(p.tab().path, "b.txt"), "open") })
	if len(a.cfg.Recent) != 0 {
		t.Fatal("recorded while off")
	}
}

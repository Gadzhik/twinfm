package ui

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"fyne.io/fyne/v2"
)

func TestVersions(t *testing.T) {
	dir := t.TempDir()
	doc := filepath.Join(dir, "notes.txt")
	put(t, doc, []byte("one\ntwo\n"))
	old := time.Now().Add(-time.Hour)
	os.Chtimes(doc, old, old)
	put(t, filepath.Join(dir, "gone.txt"), []byte("bye"))
	store := filepath.Join(t.TempDir(), "store")
	oldDir := versionsDir
	versionsDir = func(*App) string { return store }
	defer func() { versionsDir = oldDir }()

	a := duApp(t, dir)
	defer uiDoWait(a.verStop)
	p := a.panels[0]
	uiDoWait(func() { a.setActive(p) })
	cursorOn(t, p, "notes.txt")
	uiDoWait(func() { a.runAction("versions") })
	waitFor(t, func() bool { return strings.Contains(overlayText(a), "Keep earlier versions") })
	tapButton(t, a, "Keep versions")
	waitFor(t, func() bool { return a.verView != nil && a.vers != nil })
	v := a.verView
	waitFor(t, func() bool { uiDoWait(v.reload); return len(v.vs) == 1 })
	// nothing deleted yet: the list says when a deletion is noticed
	was := v.file
	uiDoWait(func() { v.file = ""; v.reload() })
	if len(v.vs) != 0 || !strings.Contains(v.status.Text, "noticed at the next look") {
		t.Fatal(len(v.vs), v.status.Text)
	}
	uiDoWait(func() { v.file = was; v.reload() })
	if a.cfg.Versions.Roots[0] != dir || !a.cfg.Versions.On {
		t.Fatal(a.cfg.Versions)
	}
	// a change and a deletion, kept at the next look
	put(t, doc, []byte("one\nTWO\nthree\n"))
	// the same size: its time tells the change (Windows' clock may give
	// the same time to two writes close together)
	later := time.Now().Add(2 * time.Second)
	os.Chtimes(doc, later, later)
	os.Remove(filepath.Join(dir, "gone.txt"))
	uiDoWait(v.keepNow)
	waitFor(t, func() bool { uiDoWait(v.reload); return len(v.vs) == 2 })
	// the older version, compared with now (in the panel beside)
	uiDoWait(func() { v.sel = 1; v.compare() })
	var dv *diffView
	waitFor(t, func() bool {
		uiDoWait(func() {
			for _, pp := range a.panels { // over the panel the view was not in
				if d := pp.doc; d != nil && dv == nil {
					dv, _ = d.owner.(*diffView)
				}
			}
		})
		return dv != nil
	})
	if !strings.Contains(dv.l.title, "as of") || dv.r.title != doc {
		t.Fatal(dv.l.title, dv.r.title)
	}
	uiDoWait(func() { dv.frame.Close(); a.setActive(p) })
	cursorOn(t, p, "notes.txt")
	uiDoWait(func() { a.runAction("versions") })
	waitFor(t, func() bool { return a.verView != nil })
	v = a.verView
	waitFor(t, func() bool { uiDoWait(v.reload); return len(v.vs) == 2 })
	// bring it back: the present state is kept first
	uiDoWait(func() { v.sel = 1; v.restore() })
	waitFor(t, func() bool { return strings.Contains(overlayText(a), "kept as a version first") })
	tapButton(t, a, "Bring back")
	waitFor(t, func() bool { b, _ := os.ReadFile(doc); return string(b) == "one\ntwo\n" })
	waitFor(t, func() bool { uiDoWait(v.reload); return len(v.vs) == 2 }) // the present content was kept already
	// the deleted file
	uiDoWait(func() { v.file = ""; v.reload() })
	if len(v.vs) != 1 || filepath.Base(v.vs[0].Path) != "gone.txt" {
		t.Fatal(v.vs)
	}
	uiDoWait(func() { v.sel = 0; v.frame.onRune('s') })
	waitFor(t, func() bool {
		m, _ := filepath.Glob(filepath.Join(dir, "gone (*).txt"))
		return len(m) == 1
	})
	// Escape closes; off
	uiDoWait(func() { v.frame.onKey(&fyne.KeyEvent{Name: fyne.KeyEscape}) })
	if a.verView != nil {
		t.Fatal("not closed")
	}
}

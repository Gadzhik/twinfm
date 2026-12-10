package ui

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"
	"time"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/test"

	"twinfm/internal/config"
	"twinfm/internal/vfs"
)

func duApp(t *testing.T, dir string) *App {
	fa := test.NewTempApp(t)
	cfg := config.LoadFrom(filepath.Join(t.TempDir(), "c.json"))
	cfg.UseTrash = false // tests never touch the real trash
	cfg.Left = config.PanelState{Tabs: []config.TabState{{Path: vfs.FromOS(dir)}}}
	cfg.Right = config.PanelState{Tabs: []config.TabState{{Path: vfs.FromOS(t.TempDir())}}}
	var a *App
	uiDoWait(func() { a = newApp(fa, cfg); a.win.Resize(fyne.NewSize(1200, 700)); a.win.Show(); a.panels[0].focus() })
	waitLoaded(t, a.panels[0])
	waitLoaded(t, a.panels[1])
	return a
}

func put(t *testing.T, p string, b []byte) {
	os.MkdirAll(filepath.Dir(p), 0o755)
	if err := os.WriteFile(p, b, 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestDiskUsage(t *testing.T) {
	dir := t.TempDir()
	put(t, filepath.Join(dir, "videos", "a.mkv"), make([]byte, 90000))
	put(t, filepath.Join(dir, "videos", "old", "b.mkv"), make([]byte, 30000))
	put(t, filepath.Join(dir, "docs", "c.txt"), make([]byte, 5000))
	put(t, filepath.Join(dir, "notes.md"), make([]byte, 100))
	a := duApp(t, dir)
	l, r := a.panels[0], a.panels[1]

	uiDoWait(func() { a.runAction("disk_usage") })
	var v *duView
	waitFor(t, func() bool {
		ok := false
		uiDoWait(func() {
			if r.doc != nil {
				v, _ = r.doc.owner.(*duView)
				ok = v != nil && v.cur != nil
			}
		})
		return ok
	})
	uiDoWait(func() {
		if v.tree.Size != 125100 || v.cur.Children[0].Name != "videos" || v.selected().Name != "videos" {
			t.Fatalf("tree %d, first %s", v.tree.Size, v.cur.Children[0].Name)
		}
		if len(v.tm.hits) < 4 {
			t.Errorf("treemap tiles: %d", len(v.tm.hits))
		}
	})
	// Enter opens the folder, Backspace goes back with it selected
	key(a, fyne.KeyReturn)
	uiDoWait(func() {
		if v.cur.Name != "videos" || v.selected().Name != "a.mkv" {
			t.Errorf("in videos: %s / %s", v.cur.Name, v.selected().Name)
		}
	})
	key(a, fyne.KeyDown)
	key(a, fyne.KeyBackspace)
	uiDoWait(func() {
		if v.cur != v.tree || v.selected().Name != "videos" {
			t.Errorf("back: %s", v.selected().Name)
		}
	})
	// a tap on a tile (or a tile inside it) selects the top-level item
	uiDoWait(func() {
		var tile *tileHit
		for i, h := range v.tm.hits { // the deepest tile drawn for docs
			if h.top.Name == "docs" {
				tile = &v.tm.hits[i]
			}
		}
		if tile == nil {
			t.Fatal("no tile for docs")
		}
		v.tm.Tapped(&fyne.PointEvent{Position: fyne.NewPos(tile.x+tile.w/2, tile.y+tile.h/2)})
		if v.selected().Name != "docs" {
			t.Errorf("tap selected %s", v.selected().Name)
		}
	})
	// G shows the item in the file panel
	uiDoWait(func() { v.frame.TypedRune('g') })
	waitLoaded(t, l)
	uiDoWait(func() {
		tb := l.tab()
		if tb.path != vfs.FromOS(dir) || tb.items[tb.cursor].Name != "docs" {
			t.Errorf("reveal: %s %d", tb.path, tb.cursor)
		}
	})
}

func TestDuplicatesView(t *testing.T) {
	dir := t.TempDir()
	same := bytes.Repeat([]byte("photo"), 1000)
	put(t, filepath.Join(dir, "2024", "img.jpg"), same)
	put(t, filepath.Join(dir, "backup", "img.jpg"), same)
	put(t, filepath.Join(dir, "backup", "copy of img.jpg"), same)
	put(t, filepath.Join(dir, "unique.jpg"), bytes.Repeat([]byte("other"), 1000))
	old := filepath.Join(dir, "2024", "img.jpg")
	os.Chtimes(old, mustTime(t, "2024-01-01"), mustTime(t, "2024-01-01"))
	a := duApp(t, dir)

	uiDoWait(func() { a.runAction("duplicates") })
	var v *dupView
	waitFor(t, func() bool {
		ok := false
		uiDoWait(func() {
			if d := a.panels[1].doc; d != nil {
				v, _ = d.owner.(*dupView)
				ok = v != nil && len(v.groups) > 0
			}
		})
		return ok
	})
	uiDoWait(func() {
		if len(v.groups) != 1 || len(v.groups[0].Files) != 3 || len(v.rows) != 4 {
			t.Fatalf("groups %+v", v.groups)
		}
		v.markExtra() // keeps the oldest copy
		if len(v.marked) != 2 || v.marked[vfs.FromOS(old)] {
			t.Fatalf("marked %v", v.marked)
		}
		// unmarking all but one is refused
		v.toggle(1)
		v.toggle(2)
		v.toggle(3)
		n := 0
		for _, f := range v.groups[0].Files {
			if v.marked[f.Path] {
				n++
			}
		}
		if n == 3 {
			t.Fatal("every copy marked")
		}
		v.markExtra()
		v.deleteMarked()
	})
	key(a, fyne.KeyReturn) // confirm the delete
	waitFor(t, func() bool {
		_, e1 := os.Stat(filepath.Join(dir, "backup", "img.jpg"))
		_, e2 := os.Stat(filepath.Join(dir, "backup", "copy of img.jpg"))
		return os.IsNotExist(e1) && os.IsNotExist(e2)
	})
	if _, err := os.Stat(old); err != nil {
		t.Fatal("the kept copy was deleted")
	}
	waitFor(t, func() bool {
		n := -1
		uiDoWait(func() { n = len(v.groups) })
		return n == 0
	})
}

func mustTime(t *testing.T, s string) (tm time.Time) {
	tm, err := time.Parse("2006-01-02", s)
	if err != nil {
		t.Fatal(err)
	}
	return tm
}

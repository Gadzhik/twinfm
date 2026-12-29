package ui

import (
	"os"
	"path/filepath"
	"testing"

	"fyne.io/fyne/v2"

	"twinfm/internal/cleanup"
)

// Empty folders and junk are marked at once, a cache is not; Del (after
// the question) removes only what is marked.
func TestCleanupView(t *testing.T) {
	dir := t.TempDir()
	os.MkdirAll(filepath.Join(dir, "empty", "inner"), 0o755)
	put(t, filepath.Join(dir, "pics", ".DS_Store"), []byte("x"))
	put(t, filepath.Join(dir, "pics", "a.jpg"), []byte("x"))
	put(t, filepath.Join(dir, "app", "__pycache__", "m.pyc"), []byte("cache"))
	a := duApp(t, dir)
	uiDoWait(func() { a.runAction("cleanup") })
	var v *cleanView
	waitFor(t, func() bool {
		ok := false
		uiDoWait(func() {
			if d := a.panels[1].doc; d != nil {
				v, _ = d.owner.(*cleanView)
				ok = v != nil && len(v.items) > 0
			}
		})
		return ok
	})
	uiDoWait(func() {
		if len(v.items) != 3 || len(v.marked) != 2 {
			t.Fatalf("items %+v marked %v", v.items, v.marked)
		}
		for _, it := range v.items {
			if it.Kind == cleanup.Cache && v.marked[it.Path] {
				t.Fatal("a cache marked by itself")
			}
		}
		v.deleteMarked()
	})
	key(a, fyne.KeyReturn) // confirm
	waitFor(t, func() bool {
		_, e1 := os.Stat(filepath.Join(dir, "empty"))
		_, e2 := os.Stat(filepath.Join(dir, "pics", ".DS_Store"))
		return os.IsNotExist(e1) && os.IsNotExist(e2)
	})
	if _, err := os.Stat(filepath.Join(dir, "app", "__pycache__")); err != nil {
		t.Fatal("the unmarked cache was deleted")
	}
	if _, err := os.Stat(filepath.Join(dir, "pics", "a.jpg")); err != nil {
		t.Fatal("a photo was deleted")
	}
}

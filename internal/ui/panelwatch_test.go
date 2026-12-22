package ui

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"twinfm/internal/vfs"
)

// Files made or removed by other programs show up in the panel, with the
// cursor and the selection kept; a folder removed sends it up.
func TestPanelFollowsChanges(t *testing.T) {
	old := watchPause
	watchPause = 100 * time.Millisecond
	defer func() { watchPause = old }()
	root := t.TempDir()
	dir := filepath.Join(root, "inbox")
	put(t, filepath.Join(dir, "a.txt"), []byte("a"))
	put(t, filepath.Join(dir, "b.txt"), []byte("b"))
	a := duApp(t, dir)
	p := a.panels[0]
	uiDoWait(func() { a.setActive(p) })
	waitLoaded(t, p)
	cursorOn(t, p, "b.txt")
	uiDoWait(func() { p.tab().sel["a.txt"] = true })
	has := func(name string) bool {
		ok := false
		uiDoWait(func() {
			for _, e := range p.tab().items {
				if e.Name == name {
					ok = true
				}
			}
		})
		return ok
	}
	put(t, filepath.Join(dir, "download.pdf"), []byte("%PDF"))
	waitFor(t, func() bool { return has("download.pdf") })
	uiDoWait(func() {
		if e, _ := p.tab().current(); e.Name != "b.txt" || !p.tab().sel["a.txt"] {
			t.Error("cursor or selection lost:", e.Name, p.tab().sel)
		}
	})
	os.Remove(filepath.Join(dir, "download.pdf"))
	waitFor(t, func() bool { return !has("download.pdf") })
	os.RemoveAll(dir)
	waitFor(t, func() bool { var at string; uiDoWait(func() { at = p.tab().path }); return at == vfs.FromOS(root) })
}

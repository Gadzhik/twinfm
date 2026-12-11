package ui

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"fyne.io/fyne/v2/test"
	"fyne.io/fyne/v2/widget"

	"twinfm/internal/vfs"
)

// overlayEntries are the text fields of the dialogs on top.
func overlayEntries(a *App) []*dlgEntry {
	var out []*dlgEntry
	uiDoWait(func() {
		for _, o := range a.win.Canvas().Overlays().List() {
			for _, c := range test.LaidOutObjects(o) {
				if e, ok := c.(*dlgEntry); ok {
					out = append(out, e)
				}
			}
		}
	})
	return out
}

func TestPackWithPasswordAndOpen(t *testing.T) {
	root := t.TempDir()
	src, dst := filepath.Join(root, "src"), filepath.Join(root, "dst")
	os.Mkdir(src, 0o755)
	os.Mkdir(dst, 0o755)
	put(t, filepath.Join(src, "secret.txt"), []byte("top secret text"))
	a := duApp(t, src)
	a.cfg.UseTrash = false
	// the panels keep the archives open; Windows cannot delete open files
	t.Cleanup(func() {
		uiDoWait(func() {
			for _, ar := range a.archs.m {
				a.closeArchive(ar)
			}
		})
	})
	uiDoWait(func() { a.panels[1].navigate(a.panels[1].tab().fs, vfs.FromOS(dst), nil, "") })
	waitFor(t, func() bool {
		ok := false
		uiDoWait(func() { ok = a.panels[1].tab().path == vfs.FromOS(dst) })
		return ok
	})
	cursorOn(t, a.panels[0], "secret.txt")

	for _, ext := range []string{".7z", ".zip"} {
		uiDoWait(func() { a.setActive(a.panels[0]); a.pack() })
		var sel *widget.Select
		uiDoWait(func() {
			for _, o := range a.win.Canvas().Overlays().List() {
				for _, c := range test.LaidOutObjects(o) {
					if s, ok := c.(*widget.Select); ok {
						sel = s
					}
				}
			}
		})
		es := overlayEntries(a) // name, password, repeat
		if len(es) != 3 || sel == nil {
			t.Fatalf("pack dialog: %d entries", len(es))
		}
		uiDoWait(func() {
			sel.SetSelected(ext)
			es[0].SetText("box")
			es[1].SetText("pw")
			es[2].SetText("pw")
		})
		tapButton(t, a, "Pack")
		arch := filepath.Join(dst, "box"+ext)
		waitFor(t, func() bool { st, err := os.Stat(arch); return err == nil && st.Size() > 0 })
		waitFor(t, func() bool { return len(overlayEntries(a)) == 0 })
		raw, _ := os.ReadFile(arch)
		if strings.Contains(string(raw), "top secret") {
			t.Fatalf("%s: plain text inside", ext)
		}

		// entering it asks for the password: a wrong one, then the right one
		waitFor(t, func() bool { // the panel reloads after the job
			ok := false
			uiDoWait(func() {
				for _, e := range a.panels[1].tab().items {
					ok = ok || e.Name == "box"+ext
				}
			})
			if !ok {
				uiDoWait(a.panels[1].reload)
			}
			return ok
		})
		cursorOn(t, a.panels[1], "box"+ext)
		uiDoWait(func() { a.setActive(a.panels[1]); a.panels[1].rowActivated(a.panels[1].tab().cursor) })
		answer := func(pw string) {
			t.Helper()
			var e *dlgEntry
			waitFor(t, func() bool {
				for _, x := range overlayEntries(a) {
					if x.Password {
						e = x
					}
				}
				return e != nil
			})
			uiDoWait(func() { e.SetText(pw) })
			tapButton(t, a, "Open")
		}
		answer("wrong")
		waitFor(t, func() bool {
			found := false
			uiDoWait(func() {
				for _, o := range a.win.Canvas().Overlays().List() {
					for _, c := range test.LaidOutObjects(o) {
						if l, ok := c.(*widget.Label); ok && strings.Contains(l.Text, "The password is wrong") {
							found = true
						}
					}
				}
			})
			return found
		})
		answer("pw")
		p := a.panels[1]
		waitFor(t, func() bool { ok := false; uiDoWait(func() { ok = p.tab().path == "/" }); return ok })
		waitLoaded(t, p) // the path is set before the list is read
		cursorOn(t, p, "secret.txt")
		var got string
		uiDoWait(func() {
			r, err := p.tab().fs.Open("/secret.txt")
			if err == nil {
				b := make([]byte, 100)
				n, _ := r.Read(b)
				got = string(b[:n])
				r.Close()
			}
		})
		if got != "top secret text" {
			t.Fatalf("%s: read %q", ext, got)
		}
		uiDoWait(func() { p.goUp() })
		waitFor(t, func() bool { ok := false; uiDoWait(func() { ok = p.tab().path == vfs.FromOS(dst) }); return ok })
	}
}

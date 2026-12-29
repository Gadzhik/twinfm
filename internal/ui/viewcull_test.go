package ui

import (
	"errors"
	"image"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/driver/desktop"

	"twinfm/internal/tags"
	"twinfm/internal/vfs"
)

// In the viewer P and X tag the picture shown (also after moving on to
// the next), S steps by itself, Del deletes the shown one and goes on.
func TestViewerCull(t *testing.T) {
	dir := t.TempDir()
	for _, n := range []string{"a.png", "b.png", "c.png"} {
		f, _ := os.Create(filepath.Join(dir, n))
		png.Encode(f, image.NewRGBA(image.Rect(0, 0, 4, 3)))
		f.Close()
	}
	if err := tags.Set(filepath.Join(dir, "c.png"), []string{"blue"}); errors.Is(err, tags.ErrUnsupported) {
		t.Skip("no tags on this drive")
	}
	tags.Set(filepath.Join(dir, "c.png"), nil)
	a := duApp(t, dir)
	local := vfs.NewLocal()
	p := local.Join(vfs.FromOS(dir), "a.png")
	e, _ := local.Stat(p)
	data, trunc, _ := readHead(local, p, e)
	var v *viewer
	uiDoWait(func() { v = a.showViewer(local, p, e, data, trunc) })
	waitFor(t, func() bool {
		n := 0
		uiDoWait(func() { n = len(v.images) })
		return n == 3
	})
	uiDoWait(func() { v.typedRune('x') })
	uiDoWait(func() { v.typedKey(&fyne.KeyEvent{Name: fyne.KeyRight}) })
	waitFor(t, func() bool {
		name := ""
		uiDoWait(func() { name = v.entry.Name })
		return name == "b.png"
	})
	uiDoWait(func() { v.typedRune('p'); v.typedRune('з') }) // on and off again (Russian layout)
	uiDoWait(func() { v.typedRune('P') })
	uiDoWait(func() {
		v.w.TypedShortcut(&desktop.CustomShortcut{KeyName: fyne.Key4, Modifier: fyne.KeyModifierControl | fyne.KeyModifierAlt})
	}) // green off
	uiDoWait(func() {
		v.w.TypedShortcut(&desktop.CustomShortcut{KeyName: fyne.Key5, Modifier: fyne.KeyModifierControl | fyne.KeyModifierAlt})
	}) // blue on
	if l, _ := tags.Get(filepath.Join(dir, "a.png")); len(l) != 1 || l[0] != "red" {
		t.Errorf("a.png: %v", l)
	}
	if l, _ := tags.Get(filepath.Join(dir, "b.png")); len(l) != 1 || l[0] != "blue" {
		t.Errorf("b.png: %v", l)
	}
	var title string
	uiDoWait(func() { title = v.title.Text })
	if !strings.Contains(title, "● blue") {
		t.Errorf("title: %q", title)
	}
	// the panel shows the folder: its rows know the tags at once
	uiDoWait(func() {
		if got := a.panels[0].tab().tags["a.png"]; len(got) != 1 || got[0] != "red" {
			t.Errorf("panel tags %v", got)
		}
	})
	// slideshow at the fastest pace
	uiDoWait(func() { v.pace = 0; v.typedRune('s') })
	waitFor(t, func() bool {
		name := ""
		uiDoWait(func() { name = v.entry.Name })
		return name == "c.png"
	})
	uiDoWait(func() { v.typedRune('s') })
	time.Sleep(1200 * time.Millisecond)
	uiDoWait(func() {
		if v.entry.Name != "c.png" || v.showStop != nil {
			t.Errorf("stopped slideshow moved on: %s", v.entry.Name)
		}
	})
	// Del: c.png goes, the viewer shows another
	uiDoWait(func() { v.typedKey(&fyne.KeyEvent{Name: fyne.KeyDelete}) })
	key(a, fyne.KeyReturn)
	waitFor(t, func() bool {
		_, err := os.Stat(filepath.Join(dir, "c.png"))
		return os.IsNotExist(err)
	})
	waitFor(t, func() bool {
		ok := false
		uiDoWait(func() { ok = len(v.images) == 2 && v.entry.Name != "c.png" })
		return ok
	})
}

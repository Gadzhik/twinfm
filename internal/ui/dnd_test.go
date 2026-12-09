package ui

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/storage"
	"fyne.io/fyne/v2/test"

	"twinfm/internal/config"
	"twinfm/internal/vfs"
)

// center returns the absolute middle of an object.
func center(o fyne.CanvasObject) fyne.Position {
	p := fyne.CurrentApp().Driver().AbsolutePositionForObject(o)
	return p.Add(fyne.NewPos(o.Size().Width/2, o.Size().Height/2))
}

func TestDragBetweenPanels(t *testing.T) {
	fa := test.NewTempApp(t)
	left, right := t.TempDir(), t.TempDir()
	os.WriteFile(filepath.Join(left, "a.txt"), []byte("A"), 0o644)
	os.WriteFile(filepath.Join(left, "b.txt"), []byte("B"), 0o644)
	os.MkdirAll(filepath.Join(right, "sub"), 0o755)
	cfg := config.LoadFrom(filepath.Join(t.TempDir(), "c.json"))
	cfg.Left = config.PanelState{Tabs: []config.TabState{{Path: vfs.FromOS(left)}}}
	cfg.Right = config.PanelState{Tabs: []config.TabState{{Path: vfs.FromOS(right)}}}
	var a *App
	uiDoWait(func() { a = newApp(fa, cfg); a.win.Resize(fyne.NewSize(1200, 700)); a.win.Show(); a.panels[0].focus() })
	l, r := a.panels[0], a.panels[1]
	waitLoaded(t, l)
	waitLoaded(t, r)
	time.Sleep(100 * time.Millisecond)

	rowOf := func(p *Panel, name string) *fileRow {
		var row *fileRow
		uiDoWait(func() {
			for _, rr := range p.list.rows {
				if rr.index >= 0 && rr.index < len(p.tab().items) && p.tab().items[rr.index].Name == name {
					row = rr
				}
			}
		})
		if row == nil {
			t.Fatalf("no row for %s", name)
		}
		return row
	}
	drag := func(from *fileRow, to fyne.Position) {
		uiDoWait(func() {
			from.Dragged(&fyne.DragEvent{PointEvent: fyne.PointEvent{AbsolutePosition: center(from)}, Dragged: fyne.NewDelta(5, 0)})
			from.Dragged(&fyne.DragEvent{PointEvent: fyne.PointEvent{AbsolutePosition: to}, Dragged: fyne.NewDelta(5, 0)})
		})
	}

	// a.txt onto the "sub" folder row of the right panel: the row lights up
	sub := rowOf(r, "sub")
	drag(rowOf(l, "a.txt"), center(sub))
	var tg *dropTarget
	uiDoWait(func() { tg = a.drag.target })
	if tg == nil || tg.panel != r || tg.dir != vfs.FromOS(filepath.Join(right, "sub")) || r.list.dropIndex != sub.index {
		t.Fatalf("target %+v", tg)
	}
	// dropping on its own panel's empty area is not a target
	ra := rowOf(l, "a.txt")
	uiDoWait(func() {
		ra.Dragged(&fyne.DragEvent{PointEvent: fyne.PointEvent{AbsolutePosition: center(l.list).Add(fyne.NewPos(0, 200))}})
	})
	uiDoWait(func() { tg = a.drag.target })
	if tg != nil || r.list.dropIndex != -1 {
		t.Fatal("same folder accepted / highlight left behind")
	}
	// back over the sub folder and release: the menu asks; "Copy here"
	drag(rowOf(l, "a.txt"), center(sub))
	uiDoWait(func() { ra.DragEnd() })
	pick(t, a, "Copy here")
	waitFor(t, func() bool {
		b, err := os.ReadFile(filepath.Join(right, "sub", "a.txt"))
		return err == nil && string(b) == "A"
	})

	// files dropped from another program land in the panel under the mouse
	ext := filepath.Join(t.TempDir(), "from-outside.txt")
	os.WriteFile(ext, []byte("X"), 0o644)
	uiDoWait(func() {
		a.drag = nil
		a.dropFromOutside(center(r.list).Add(fyne.NewPos(0, 150)), []fyne.URI{storage.NewFileURI(ext)})
	})
	pick(t, a, "Copy here")
	waitFor(t, func() bool {
		_, err := os.Stat(filepath.Join(right, "from-outside.txt"))
		return err == nil
	})
}

// pick runs an item of the menu shown after a drop.
func pick(t *testing.T, a *App, label string) {
	t.Helper()
	var m *fyne.Menu
	uiDoWait(func() { m, a.dropMenu = a.dropMenu, nil })
	if m == nil {
		t.Fatal("no drop menu")
	}
	for _, it := range m.Items {
		if it.Label == label {
			uiDoWait(func() {
				it.Action()
				if o := a.win.Canvas().Overlays().Top(); o != nil {
					a.win.Canvas().Overlays().Remove(o)
				}
			})
			return
		}
	}
	t.Fatalf("no %q in the menu", label)
}

func TestShortenLeft(t *testing.T) {
	for _, c := range []struct {
		in   string
		max  int
		want string
	}{
		{"short", 10, "short"},
		{"C:/Users/x/папка/right", 10, "…пка/right"},
		{"abcdef", 6, "abcdef"},
	} {
		if got := shortenLeft(c.in, c.max); got != c.want {
			t.Errorf("shortenLeft(%q, %d) = %q, want %q", c.in, c.max, got, c.want)
		}
	}
}

func TestAttrNames(t *testing.T) {
	if got := attrNames("RH-A"); got != "Read-only, Hidden, Archive" {
		t.Error(got)
	}
	if got := attrNames("----"); got != "none" {
		t.Error(got)
	}
}

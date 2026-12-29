package ui

import (
	"testing"

	"fyne.io/fyne/v2"
)

// A click below the last row lands on the list (or the thumbnails), the
// deepest widget there that takes focus: it must make that panel active and
// give it the keys, as a click on a row does.
func TestTapBelowRows(t *testing.T) {
	a := duApp(t, t.TempDir())
	right := a.panels[1]
	for _, o := range []fyne.CanvasObject{right.list.listObj, right.list.gridObj} {
		tp, ok := o.(fyne.Tappable)
		if !ok {
			t.Fatalf("%T takes no tap", o)
		}
		if _, ok := o.(fyne.Focusable); !ok {
			t.Fatalf("%T is not the focusable widget Fyne gives the click to", o)
		}
		uiDoWait(func() { a.panels[0].focus() })
		uiDoWait(func() { tp.Tapped(&fyne.PointEvent{}) })
		uiDoWait(func() {
			if a.activePanel() != right || a.win.Canvas().Focused() != right.list {
				t.Errorf("%T: a tap below the rows left the other panel active", o)
			}
		})
	}
}

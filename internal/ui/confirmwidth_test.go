package ui

import (
	"strings"
	"testing"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/test"
	"fyne.io/fyne/v2/widget"
	"github.com/zalando/go-keyring"
)

// A confirm with one long paragraph is not squeezed to a narrow column.
func TestConfirmWidth(t *testing.T) {
	app := duApp(t, t.TempDir())
	msg := "Read the firewall rules of this computer? Only root may read them, so the system asks for your password. They are only read: nothing is changed."
	uiDoWait(func() { confirm(app.win, "Firewall rules", msg, "Read", func(bool) {}) })
	var w float32
	uiDoWait(func() {
		for _, o := range test.LaidOutObjects(app.win.Canvas().Overlays().Top()) {
			if l, ok := o.(*widget.Label); ok && strings.HasPrefix(l.Text, "Read the firewall") {
				w = l.Size().Width
			}
		}
	})
	if w < 380 {
		t.Errorf("the text is %v wide", w)
	}
}

// The font and the language dialogs close on Escape, as the others do.
func TestLookLanguageEscape(t *testing.T) {
	app := duApp(t, t.TempDir())
	for _, id := range []string{"look", "language"} {
		uiDoWait(func() { app.runAction(id) })
		var open bool
		uiDoWait(func() { open = app.win.Canvas().Overlays().Top() != nil })
		if !open {
			t.Fatal(id, "did not open")
		}
		uiDoWait(func() { app.typedKey(&fyne.KeyEvent{Name: fyne.KeyEscape}) })
		waitFor(t, func() bool {
			var top fyne.CanvasObject
			uiDoWait(func() { top = app.win.Canvas().Overlays().Top() })
			return top == nil
		})
	}
}

// Escape in the AI settings' model field closes the dialog: a plain
// SelectEntry kept it, and the dialog stayed open.
func TestSelectEntryEscape(t *testing.T) {
	keyring.MockInit()
	app := duApp(t, t.TempDir())
	var e *dlgSelectEntry
	uiDoWait(func() {
		app.showAISettings(nil, nil)
		var walk func(o fyne.CanvasObject)
		walk = func(o fyne.CanvasObject) {
			if s, ok := o.(*dlgSelectEntry); ok && e == nil {
				e = s
			}
			if c, ok := o.(*fyne.Container); ok {
				for _, x := range c.Objects {
					walk(x)
				}
			} else if w, ok := o.(fyne.Widget); ok {
				for _, x := range test.WidgetRenderer(w).Objects() {
					walk(x)
				}
			}
		}
		walk(app.win.Canvas().Overlays().Top())
	})
	if e == nil {
		t.Fatal("no model field in the AI settings")
	}
	uiDoWait(func() {
		app.win.Canvas().Focus(e)
		e.TypedKey(&fyne.KeyEvent{Name: fyne.KeyEscape})
	})
	waitFor(t, func() bool {
		var top fyne.CanvasObject
		uiDoWait(func() { top = app.win.Canvas().Overlays().Top() })
		return top == nil
	})
}

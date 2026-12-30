package ui

import (
	"reflect"
	"testing"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/test"
	"fyne.io/fyne/v2/widget"
)

// windowKey sends a key as the window does: to the focused widget, else
// to the window's own handler.
func windowKey(a *App, k fyne.KeyName) {
	uiDoWait(func() {
		ev := &fyne.KeyEvent{Name: k}
		if f := a.win.Canvas().Focused(); f != nil {
			f.TypedKey(ev)
		} else {
			a.typedKey(ev)
		}
	})
}

// findCheck is the first check box below o with the text.
func findCheck(o fyne.CanvasObject, text string) *widget.Check {
	switch w := o.(type) {
	case *widget.Check:
		if w.Text == text {
			return w
		}
	case *widget.PopUp:
		return findCheck(w.Content, text)
	case *fyne.Container:
		for _, x := range w.Objects {
			if c := findCheck(x, text); c != nil {
				return c
			}
		}
	default:
		if v := reflect.ValueOf(o); v.Kind() == reflect.Pointer && v.Elem().Kind() == reflect.Struct {
			if f := v.Elem().FieldByName("Content"); f.IsValid() && f.CanInterface() {
				if x, ok := f.Interface().(fyne.CanvasObject); ok && x != nil {
					return findCheck(x, text)
				}
			}
		}
	}
	return nil
}

// A check box clicked in a dialog kept the keys and the dialog no longer
// closed on Escape (sorting photos by date).
func TestEscapeAfterCheckBox(t *testing.T) {
	a := duApp(t, t.TempDir())
	uiDoWait(func() { a.photoSortDialog(a.panels[0], t.TempDir(), nil) })
	var c *widget.Check
	uiDoWait(func() { c = findCheck(a.win.Canvas().Overlays().Top(), tr("Copy, keep the files where they are")) })
	if c == nil {
		t.Fatal("no check box")
	}
	uiDoWait(func() { test.Tap(c) })
	if !c.Checked {
		t.Fatal("the tap did not tick it")
	}
	windowKey(a, fyne.KeyEscape)
	var open bool
	uiDoWait(func() { open = a.win.Canvas().Overlays().Top() != nil })
	if open {
		t.Fatal("Escape did not close the dialog after a check box was clicked")
	}
}

// The same in a view shown in a panel (Synchronize directories): after a
// click on "Show equal" Escape did nothing.
func TestEscapeAfterCheckBoxInPanel(t *testing.T) {
	a := duApp(t, t.TempDir())
	uiDoWait(func() { a.showSync() })
	var f *docFrame
	var c *widget.Check
	uiDoWait(func() {
		for _, p := range a.panels {
			if p.doc != nil {
				f = p.doc
			}
		}
		if f != nil {
			c = findCheck(f.body, tr("Show equal"))
		}
	})
	if c == nil {
		t.Fatal("no sync view or no check box")
	}
	uiDoWait(func() { test.Tap(c) })
	if !c.Checked {
		t.Fatal("the tap did not tick it")
	}
	windowKey(a, fyne.KeyEscape)
	var closed bool
	uiDoWait(func() { closed = f.closed })
	if !closed {
		t.Fatal("Escape did not close the view after a check box was clicked")
	}
}

// findButton is the first button below o with the text.
func findButton(o fyne.CanvasObject, text string) *widget.Button {
	switch w := o.(type) {
	case *widget.Button:
		if w.Text == text {
			return w
		}
	case *fyne.Container:
		for _, x := range w.Objects {
			if b := findButton(x, text); b != nil {
				return b
			}
		}
	}
	return nil
}

// A button clicked in a view shown in a panel (Compare, Run) kept the
// keys: Escape and F10 did nothing.
func TestEscapeAfterButtonInPanel(t *testing.T) {
	a := duApp(t, t.TempDir())
	uiDoWait(func() { a.showSync() })
	var f *docFrame
	var b *widget.Button
	uiDoWait(func() {
		for _, p := range a.panels {
			if p.doc != nil {
				f = p.doc
			}
		}
		if f != nil {
			b = findButton(f.body, tr("Skip all"))
		}
	})
	if b == nil {
		t.Fatal("no sync view or no Skip all button")
	}
	// a click as the window makes it: the button takes the focus, then
	// its action runs
	uiDoWait(func() { a.win.Canvas().Focus(b); b.OnTapped() })
	windowKey(a, fyne.KeyEscape)
	var closed bool
	uiDoWait(func() { closed = f.closed })
	if !closed {
		t.Fatal("Escape did not close the view after a button was clicked")
	}
}

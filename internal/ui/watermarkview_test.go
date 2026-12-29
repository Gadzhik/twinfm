package ui

import (
	"image"
	"image/png"
	"os"
	"path/filepath"
	"testing"

	"fyne.io/fyne/v2"
)

// The dialog puts the text on a PNG: a copy next to it, the cursor on it,
// the text remembered.
func TestWatermarkDialog(t *testing.T) {
	dir := t.TempDir()
	f, _ := os.Create(filepath.Join(dir, "pic.png"))
	png.Encode(f, image.NewGray(image.Rect(0, 0, 300, 200)))
	f.Close()
	a := duApp(t, dir)
	p := a.panels[0]
	waitFor(t, func() bool {
		ok := false
		uiDoWait(func() { ok = len(p.tab().items) > 1 })
		return ok
	})
	cursorOn(t, p, "pic.png")
	uiDoWait(func() { a.runAction("watermark") })
	var e *dlgEntry
	waitFor(t, func() bool {
		uiDoWait(func() { e, _ = a.win.Canvas().Focused().(*dlgEntry) })
		return e != nil
	})
	uiDoWait(func() { e.SetText("Draft"); e.onEnter() })
	waitFor(t, func() bool {
		var name string
		uiDoWait(func() {
			if c, ok := p.tab().current(); ok {
				name = c.Name
			}
		})
		return name == "pic (watermark).png"
	})
	if a.cfg.WatermarkText != "Draft" {
		t.Error("not remembered")
	}
}

// A click on "Small, bottom right corner" takes the keys to the radio
// button, which ignores Enter: after the choice they are back in the text,
// and Enter puts the watermark on.
func TestWatermarkEnterAfterRadio(t *testing.T) {
	dir := t.TempDir()
	f, _ := os.Create(filepath.Join(dir, "pic.png"))
	png.Encode(f, image.NewGray(image.Rect(0, 0, 300, 200)))
	f.Close()
	a := duApp(t, dir)
	p := a.panels[0]
	waitFor(t, func() bool {
		ok := false
		uiDoWait(func() { ok = len(p.tab().items) > 1 })
		return ok
	})
	cursorOn(t, p, "pic.png")
	uiDoWait(func() { a.runAction("watermark") })
	r := overlayRadio(a)
	if r == nil {
		t.Fatal("no radio")
	}
	uiDoWait(func() {
		a.win.Canvas().Unfocus() // as the click on the radio button leaves it
		r.SetSelected(r.Options[1])
	})
	var e *dlgEntry
	uiDoWait(func() { e, _ = a.win.Canvas().Focused().(*dlgEntry) })
	if e == nil {
		t.Fatal("after the choice the keys are not in the text")
	}
	uiDoWait(func() { e.SetText("Draft") })
	key(a, fyne.KeyReturn)
	waitFor(t, func() bool { _, err := os.Stat(filepath.Join(dir, "pic (watermark).png")); return err == nil })
}

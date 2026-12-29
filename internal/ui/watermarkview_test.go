package ui

import (
	"image"
	"image/png"
	"os"
	"path/filepath"
	"testing"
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

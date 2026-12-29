package ui

import (
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func writePNG(t *testing.T, p string, img image.Image) {
	t.Helper()
	f, err := os.Create(p)
	if err != nil {
		t.Fatal(err)
	}
	png.Encode(f, img)
	f.Close()
}

// Ctrl+Shift+F3 on two selected pictures: the picture comparison, not the
// text one, says how many pixels changed and where; 1 2 3 switch the view.
func TestComparePictures(t *testing.T) {
	dir := t.TempDir()
	a := image.NewNRGBA(image.Rect(0, 0, 200, 100))
	for i := range a.Pix {
		a.Pix[i] = 200
	}
	b := image.NewNRGBA(a.Rect)
	copy(b.Pix, a.Pix)
	for y := 20; y < 30; y++ {
		for x := 50; x < 70; x++ {
			b.SetNRGBA(x, y, color.NRGBA{255, 0, 0, 255})
		}
	}
	writePNG(t, filepath.Join(dir, "a.png"), a)
	writePNG(t, filepath.Join(dir, "b.png"), b)
	app := duApp(t, dir)
	p := app.activePanel()
	waitFor(t, func() bool { var n int; uiDoWait(func() { n = len(p.tab().items) }); return n > 2 })
	uiDoWait(func() {
		for _, name := range []string{"a.png", "b.png"} {
			p.tab().sel[name] = true
		}
		app.runAction("compare_files")
	})
	var v *picDiffView
	waitFor(t, func() bool {
		uiDoWait(func() {
			for _, pn := range app.panels {
				if pn.doc != nil {
					v, _ = pn.doc.owner.(*picDiffView)
				}
			}
			if v == nil && app.maxSaved != nil { // maximized: the frame is in the centre
				if f, ok := app.center.Objects[0].(*docFrame); ok {
					v, _ = f.owner.(*picDiffView)
				}
			}
		})
		return v != nil
	})
	var info string
	uiDoWait(func() { info = v.info.Text })
	if !strings.Contains(info, "200 pixels (1.00%) changed visibly, in 1 area; the largest at x 50–69, y 20–29") {
		t.Fatal(info)
	}
	uiDoWait(func() { v.frame.TypedRune('3') })
	if v.mode != "diff" {
		t.Fatal("3:", v.mode)
	}
	uiDoWait(func() { v.frame.TypedRune('2'); v.slider.SetValue(25) })
	if v.mode != "split" || v.split.Image.(*image.NRGBA).NRGBAAt(60, 25) != b.NRGBAAt(60, 25) {
		t.Fatal("slider: the right part is b")
	}
	uiDoWait(func() { v.frame.Close() })
}

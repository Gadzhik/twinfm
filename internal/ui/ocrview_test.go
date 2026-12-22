package ui

import (
	"bytes"
	"image"
	"image/color"
	"image/draw"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/test"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"
	"golang.org/x/image/font"
	"golang.org/x/image/font/opentype"
	"golang.org/x/image/math/fixed"

	"twinfm/internal/ocr"
)

func TestOCRView(t *testing.T) {
	if ocr.Find() == "" {
		t.Skip("no tesseract")
	}
	dir := t.TempDir()
	f, _ := opentype.Parse(theme.DefaultTextFont().Content())
	face, _ := opentype.NewFace(f, &opentype.FaceOptions{Size: 40, DPI: 72})
	img := image.NewRGBA(image.Rect(0, 0, 1100, 200))
	draw.Draw(img, img.Bounds(), image.White, image.Point{}, draw.Src)
	(&font.Drawer{Dst: img, Src: image.NewUniform(color.Black), Face: face, Dot: fixed.P(50, 110)}).DrawString("Parcel 8812 leaves on Monday")
	var b bytes.Buffer
	png.Encode(&b, img)
	os.WriteFile(filepath.Join(dir, "scan.png"), b.Bytes(), 0o644)
	os.WriteFile(filepath.Join(dir, "notes.txt"), []byte("x"), 0o644)

	app := duApp(t, dir)
	app.cfg.OCRLangs = "eng"
	other := app.local.LocalPath(app.panels[1].tab().path)

	// not a picture: said so
	cursorOn(t, app.panels[0], "notes.txt")
	uiDoWait(func() { app.runAction("ocr") })
	waitFor(t, func() bool { return strings.Contains(overlayText(app), "Put the cursor on a picture") })
	tapButton(t, app, "OK")

	cursorOn(t, app.panels[0], "scan.png")
	uiDoWait(func() { app.runAction("ocr") })
	waitFor(t, func() bool { return strings.Contains(overlayText(app), "Read the text in scan.png") })
	uiDoWait(func() {
		for _, o := range app.win.Canvas().Overlays().List() {
			for _, c := range test.LaidOutObjects(o) {
				if ch, ok := c.(*widget.Check); ok && strings.HasPrefix(ch.Text, "Also write") {
					ch.SetChecked(true)
				}
			}
		}
	})
	tapButton(t, app, "Read")
	waitFor(t, func() bool {
		return app.panels[1].doc != nil && strings.Contains(codeDocText(app), "Parcel 8812 leaves on Monday")
	})
	if got, _ := os.ReadFile(filepath.Join(other, "scan.png.txt")); !strings.Contains(string(got), "Parcel 8812") {
		t.Errorf("the .txt: %q", got)
	}
	if !strings.Contains(codeDocText(app), "Read by tesseract (eng)") {
		t.Error(codeDocText(app))
	}
}

// codeDocText is the text of a text document shown in the other panel
func codeDocText(app *App) string {
	var b strings.Builder
	uiDoWait(func() {
		if d := app.panels[1].doc; d != nil {
			var walk func(o fyne.CanvasObject)
			walk = func(o fyne.CanvasObject) {
				switch x := o.(type) {
				case *codeView:
					for _, l := range x.lines {
						b.WriteString(string(l.text) + "\n")
					}
				case *fyne.Container:
					for _, c := range x.Objects {
						walk(c)
					}
				}
			}
			walk(d.body)
		}
	})
	return b.String()
}

package ui

import (
	"image"
	"image/color"
	"image/png"
	"os"
	"testing"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/canvas"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/test"

	"twinfm/internal/vfs"
)

// Every style marks only the active panel, in its colour or the one
// chosen; the other panel gets only a veil.
func TestHighlightStyles(t *testing.T) {
	a := duApp(t, t.TempDir())
	for _, s := range hlStyles {
		uiDoWait(func() {
			a.cfg.Highlight, a.cfg.HighlightColor = s.id, ""
			a.setActive(a.panels[0])
			a.applyHighlight()
			on, off := a.panels[0], a.panels[1]
			lit := func(p *Panel) bool {
				m := p.marks
				for _, c := range []color.Color{p.activeBar.FillColor, m.headerTint.FillColor, m.statusTint.FillColor, m.tint.FillColor, m.stripe.FillColor, m.gradSide[0].FillColor} {
					if _, _, _, al := c.RGBA(); al > 0 {
						return true
					}
				}
				for _, g := range m.glow {
					if _, _, _, al := g.StrokeColor.RGBA(); al > 0 && g.StrokeWidth > 0 {
						return true
					}
				}
				return false
			}
			if s.id != "none" && !lit(on) {
				t.Errorf("%s: the active panel is not marked", s.id)
			}
			if lit(off) {
				t.Errorf("%s: the other panel is marked", s.id)
			}
			_, _, _, veil := off.marks.dim.FillColor.RGBA()
			if (veil > 0) != (s.dimOther > 0) {
				t.Errorf("%s: veil %d", s.id, veil)
			}
		})
	}
	// a colour of one's own; the cursor moves the marks
	uiDoWait(func() {
		a.cfg.Highlight, a.cfg.HighlightColor = "", "#2ecc71"
		a.setActive(a.panels[1])
		if a.panels[1].activeBar.FillColor != color.Color(hl(0x2e, 0xcc, 0x71)) {
			t.Error("chosen colour not used:", a.panels[1].activeBar.FillColor)
		}
		if _, _, _, al := a.panels[0].activeBar.FillColor.RGBA(); al != 0 {
			t.Error("the bar stayed on the panel left")
		}
	})
}

// The coloured icons draw (a broken SVG draws nothing) in their colour;
// TWINFM_ICON_PREVIEW=file.png writes them side by side to look at.
func TestColourIcons(t *testing.T) {
	test.NewTempApp(t)
	kinds := []string{"folder", "file", "text", "code", "image", "video", "audio", "archive", "app", "doc", "sheet", "slides", "pdf", "disk", "secret"}
	var objs []fyne.CanvasObject
	for _, k := range kinds {
		img := canvas.NewImageFromResource(colourIcons[k])
		img.SetMinSize(fyne.NewSize(48, 48))
		objs = append(objs, img)
	}
	w := test.NewTempWindow(t, container.NewGridWithColumns(len(kinds), objs...))
	w.Resize(fyne.NewSize(float32(52*len(kinds)), 56))
	shot := w.Canvas().Capture()
	b := shot.Bounds()
	bg := shot.At(b.Min.X, b.Min.Y)
	cell := b.Dx() / len(kinds)
	for i, k := range kinds {
		// the left edge of the body: the icon's own colour, never a mark
		if shot.At(b.Min.X+i*cell+cell/2-cell/4, b.Min.Y+b.Dy()*3/4) == bg {
			t.Errorf("%s: not drawn", k)
		}
	}
	if p := os.Getenv("TWINFM_ICON_PREVIEW"); p != "" {
		f, _ := os.Create(p)
		png.Encode(f, shot.(image.Image))
		f.Close()
	}
	if kindOf(vfs.Entry{Name: "Report.DOCX"}) != "doc" || kindOf(vfs.Entry{Name: "x", IsDir: true}) != "folder" {
		t.Error("kinds")
	}
}

package ui

import (
	"math"
	"testing"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/test"
	"fyne.io/fyne/v2/theme"

	"twinfm/internal/assets"
)

// A larger line gap makes every line taller, wrapped ones included, by
// what was asked for; the glyphs keep their width.
func TestLineGap(t *testing.T) {
	a := test.NewTempApp(t)
	base := appTheme{base: theme.DefaultTheme(), font: assets.NotoSansMedium}
	for _, st := range []fyne.TextStyle{{}, {Bold: true}, {Monospace: true}} {
		measure := func(spacing float32) fyne.Size {
			a.Settings().SetTheme(textSizeTheme{base, 14, spacing})
			return fyne.MeasureText("Строка Line", 14, st)
		}
		h0, h1 := measure(fyneLineSpacing), measure(fyneLineSpacing+7)
		if d := h1.Height - h0.Height; math.Abs(float64(d-7)) > 0.6 || h1.Width != h0.Width {
			t.Errorf("%+v: %v -> %v, want 7 more in height, the same width", st, h0, h1)
		}
	}
	r1 := withLineGap(assets.NotoSansMedium, 0.5)
	if withLineGap(assets.NotoSansMedium, 0) != assets.NotoSansMedium || r1 == assets.NotoSansMedium || withLineGap(assets.NotoSansMedium, 0.5) != r1 {
		t.Fatal("copies not made once and kept")
	}
	if _, ok := patchLineGap([]byte("not a font at all"), 0.5); ok {
		t.Fatal("a non-font patched")
	}
}

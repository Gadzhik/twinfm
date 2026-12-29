package picdiff

import (
	"image"
	"image/color"
	"testing"
)

func flat(w, h int, c color.NRGBA) *image.NRGBA {
	m := image.NewNRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			m.SetNRGBA(x, y, c)
		}
	}
	return m
}

func TestCompare(t *testing.T) {
	a := flat(100, 50, color.NRGBA{10, 20, 30, 255})
	b := flat(100, 50, color.NRGBA{10, 20, 30, 255})
	if r := Compare(a, b); r.Differ != 0 || r.Visibly != 0 || !r.Box.Empty() || r.Scaled {
		t.Fatalf("same: %+v", r)
	}
	b.SetNRGBA(3, 4, color.NRGBA{12, 20, 30, 255}) // a little
	for y := 10; y < 20; y++ {
		for x := 40; x < 60; x++ {
			b.SetNRGBA(x, y, color.NRGBA{200, 20, 30, 255})
		}
	}
	b.SetNRGBA(90, 40, color.NRGBA{200, 20, 30, 255}) // a speck
	r := Compare(a, b)
	if r.Differ != 202 || r.Visibly != 200 || r.Specks != 1 || r.Box != image.Rect(40, 10, 60, 20) || r.Areas != 1 || r.Biggest != r.Box || r.MaxDelta != 190 {
		t.Fatalf("%+v", r)
	}
	if c := r.Picture.NRGBAAt(45, 15); c.R != 230 {
		t.Fatal("red:", c)
	}
	if c := r.Picture.NRGBAAt(3, 4); c.R <= c.B || c.R == 230 {
		t.Fatal("yellow:", c)
	}
	if r := Compare(a, flat(50, 25, color.NRGBA{10, 20, 30, 255})); !r.Scaled || r.Visibly != 0 {
		t.Fatalf("scaled: %+v", r)
	}
	s := Split(a, b, 0.5)
	if s.NRGBAAt(45, 15) != a.NRGBAAt(45, 15) || s.NRGBAAt(55, 15) != b.NRGBAAt(55, 15) || s.NRGBAAt(50, 0).R != 255 {
		t.Fatal("split")
	}
	if w, h := Fit(4000, 3000, 1000); w != 1000 || h != 750 {
		t.Fatal(w, h)
	}
}

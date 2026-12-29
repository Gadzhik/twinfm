package fontview

import (
	"testing"

	"golang.org/x/image/font/gofont/gomono"
)

func TestRender(t *testing.T) {
	img, in, err := Render(gomono.TTF, 1000)
	if err != nil {
		t.Fatal(err)
	}
	if in.Family != "Go Mono" || in.Style != "Regular" || !in.Cyrillic || !in.Greek || in.Glyphs < 500 {
		t.Fatalf("%+v", in)
	}
	if img.Bounds().Dx() != 1000 || img.Bounds().Dy() < 600 {
		t.Fatal(img.Bounds())
	}
	if _, _, err := Render([]byte("not a font"), 800); err == nil {
		t.Fatal("not a font")
	}
	if !Is("a.TTF") || !Is("b.otf") || Is("c.woff2") {
		t.Error("Is")
	}
}

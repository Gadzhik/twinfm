package pics

import (
	"bytes"
	"image"
	"image/color"
	"image/jpeg"
	"math/rand"
	"testing"

	"golang.org/x/image/draw"
)

// shapes draws a made-up picture of overlapping boxes, seeded: two seeds
// are two different pictures. (A very smooth picture, all gradients, is
// a bad test: most of its frequencies are near nothing and their signs
// change with any noise, so its copies are found less well.)
func shapes(w, h int, seed int64) *image.RGBA {
	r := rand.New(rand.NewSource(seed))
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for i := 0; i < 60; i++ {
		x, y, bw, bh := r.Intn(w), r.Intn(h), 20+r.Intn(w/2), 20+r.Intn(h/2)
		c := color.RGBA{uint8(r.Intn(256)), uint8(r.Intn(256)), uint8(r.Intn(256)), 255}
		for yy := y; yy < min(h, y+bh); yy++ {
			for xx := x; xx < min(w, x+bw); xx++ {
				img.Set(xx, yy, c)
			}
		}
	}
	return img
}

func resized(img image.Image, w, h int) image.Image {
	out := image.NewRGBA(image.Rect(0, 0, w, h))
	draw.CatmullRom.Scale(out, out.Bounds(), img, img.Bounds(), draw.Src, nil)
	return out
}

func recompressed(img image.Image, q int) image.Image {
	var b bytes.Buffer
	jpeg.Encode(&b, img, &jpeg.Options{Quality: q})
	out, _ := jpeg.Decode(&b)
	return out
}

func TestPHash(t *testing.T) {
	a := shapes(800, 600, 1)
	h := PHash(a)
	for name, v := range map[string]image.Image{"quarter": resized(a, 200, 150), "jpeg q30": recompressed(a, 30)} {
		if d := Distance(h, PHash(v)); d > 4 {
			t.Errorf("%s: %d apart", name, d)
		}
	}
	for seed := int64(2); seed < 40; seed++ {
		if d := Distance(h, PHash(shapes(800, 600, seed))); d < 14 {
			t.Errorf("another picture (seed %v) only %d apart", seed, d)
		}
	}
}

func TestSimilarGroups(t *testing.T) {
	// 0 ~ 1 ~ 2 in a chain (a series), 3 alone, 4 ~ 5
	hs := []uint64{0, 0b111, 0b111111, ^uint64(0), 0xF0F0, 0xF0F1}
	g := SimilarGroups(hs, 3)
	if len(g) != 2 || len(g[0]) != 3 || g[0][2] != 2 || len(g[1]) != 2 || g[1][0] != 4 {
		t.Errorf("%v", g)
	}
	if g := SimilarGroups(hs, 0); len(g) != 0 {
		t.Errorf("exact: %v", g)
	}
}

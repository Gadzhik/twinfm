package watermark

import (
	"context"
	"image"
	"image/color"
	"image/jpeg"
	"os"
	"path/filepath"
	"testing"

	"github.com/pdfcpu/pdfcpu/pkg/api"

	"twinfm/internal/pdftools"
)

func gray(w, h int) *image.NRGBA {
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	for i := range img.Pix {
		img.Pix[i] = 128
		if i%4 == 3 {
			img.Pix[i] = 255
		}
	}
	return img
}

func changed(img image.Image, x, y int) bool {
	r, g, b, _ := img.At(x, y).RGBA()
	c := color.NRGBA64{uint16(r), uint16(g), uint16(b), 0xffff}
	d := func(v uint16) bool { return v>>8 < 120 || v>>8 > 136 }
	return d(c.R) || d(c.G) || d(c.B)
}

func count(img image.Image, r image.Rectangle) int {
	n := 0
	for y := r.Min.Y; y < r.Max.Y; y += 2 {
		for x := r.Min.X; x < r.Max.X; x += 2 {
			if changed(img, x, y) {
				n++
			}
		}
	}
	return n
}

func TestPicture(t *testing.T) {
	src := gray(1200, 800)
	a, err := Picture(src, "Черновик © 2026", Across, 0.5)
	if err != nil {
		t.Fatal(err)
	}
	if count(a, image.Rect(450, 300, 750, 500)) == 0 {
		t.Error("nothing in the middle")
	}
	if count(a, image.Rect(0, 0, 120, 80)) != 0 || count(a, image.Rect(1080, 720, 1200, 800)) != 0 {
		t.Error("text in the far corners off the diagonal")
	}
	c, _ := Picture(src, "© Anna", Corner, 0.6)
	if count(c, image.Rect(900, 700, 1200, 800)) == 0 || count(c, image.Rect(0, 0, 600, 400)) != 0 {
		t.Error("corner")
	}
	if _, err := Picture(src, "  ", Across, 0.5); err == nil {
		t.Error("empty text")
	}
	if src.Pix[0] != 128 {
		t.Error("the source changed")
	}
}

func TestFiles(t *testing.T) {
	dir := t.TempDir()
	in := filepath.Join(dir, "photo.jpg")
	f, _ := os.Create(in)
	jpeg.Encode(f, gray(600, 400), nil)
	f.Close()
	before, _ := os.ReadFile(in)
	out, err := PictureFile(context.Background(), in, "TwinFM", Across, 0.4)
	if err != nil || filepath.Base(out) != "photo (watermark).jpg" {
		t.Fatal(out, err)
	}
	if after, _ := os.ReadFile(in); string(after) != string(before) {
		t.Fatal("the original changed")
	}
	g, _ := os.Open(out)
	img, err := jpeg.Decode(g)
	g.Close()
	if err != nil || img.Bounds().Dx() != 600 || count(img, image.Rect(200, 150, 400, 250)) == 0 {
		t.Fatal("no text on the result", err)
	}
	if again, _ := PictureFile(context.Background(), in, "TwinFM", Corner, 0.4); filepath.Base(again) != "photo (watermark) (2).jpg" {
		t.Error("not a free name:", again)
	}

	pdf, err := pdftools.FromPictures(context.Background(), []string{in}, filepath.Join(dir, "doc.pdf"))
	if err != nil {
		t.Fatal(err)
	}
	wpdf, err := PDFFile(context.Background(), pdf, "Конфиденциально", Across, 0.3)
	if err != nil || filepath.Base(wpdf) != "doc (watermark).pdf" {
		t.Fatal(wpdf, err)
	}
	if ok, err := api.HasWatermarksFile(context.Background(), wpdf, nil); err != nil || !ok {
		t.Fatal("no watermark in the PDF", ok, err)
	}
	if _, err := PDFFile(context.Background(), pdf, "x", Corner, 0.5); err != nil {
		t.Fatal("corner:", err)
	}
}

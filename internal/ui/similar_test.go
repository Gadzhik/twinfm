package ui

import (
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"math/rand"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"fyne.io/fyne/v2"
	"golang.org/x/image/draw"
)

func boxes(w, h int, seed int64) *image.RGBA {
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

// A picture, its smaller copy and a recompressed one make a group, the
// biggest first; another picture stays out. M marks the two copies,
// Del deletes them.
func TestSimilarPictures(t *testing.T) {
	dir := t.TempDir()
	a := boxes(800, 600, 1)
	save := func(name string, img image.Image) {
		os.MkdirAll(filepath.Dir(filepath.Join(dir, name)), 0o755)
		f, _ := os.Create(filepath.Join(dir, name))
		defer f.Close()
		if strings.HasSuffix(name, ".png") {
			png.Encode(f, img)
		} else {
			jpeg.Encode(f, img, &jpeg.Options{Quality: 50})
		}
	}
	save("big.png", a)
	small := image.NewRGBA(image.Rect(0, 0, 200, 150))
	draw.CatmullRom.Scale(small, small.Bounds(), a, a.Bounds(), draw.Src, nil)
	save("sub/small.png", small)
	save("copy.jpg", a)
	save("other.png", boxes(800, 600, 7))
	os.WriteFile(filepath.Join(dir, "broken.jpg"), []byte("not a picture"), 0o644)
	app := duApp(t, dir)
	app.cfg.UseTrash = false
	uiDoWait(func() { app.runAction("similar") })
	var v *simView
	waitFor(t, func() bool {
		ok := false
		uiDoWait(func() {
			if d := app.panels[1].doc; d != nil {
				v, _ = d.owner.(*simView)
				ok = v != nil && v.read > 0
			}
		})
		return ok
	})
	uiDoWait(func() {
		if len(v.groups) != 1 || len(v.groups[0]) != 3 {
			t.Fatalf("groups %v", v.groups)
		}
		if best := v.pics[v.groups[0][0]]; best.entry.Name != "big.png" || best.w != 800 {
			t.Errorf("best %s %d", best.entry.Name, best.w)
		}
		if v.read != 4 || v.failed != 1 {
			t.Errorf("read %d failed %d", v.read, v.failed)
		}
		if !strings.Contains(v.summary.Text, "1 groups, 3 pictures, of 4 read (1 could not be read)") {
			t.Errorf("summary %q", v.summary.Text)
		}
		// "the same picture" (≤4) still takes these copies
		v.level.SetSelected("The same picture (resized, recompressed)")
		if len(v.groups) != 1 || len(v.groups[0]) != 3 {
			t.Errorf("at 4: %v", v.groups)
		}
		v.markExtra()
		if len(v.marked) != 2 || v.marked[v.pics[v.groups[0][0]].path] {
			t.Errorf("marked %v", v.marked)
		}
		v.deleteMarked()
	})
	key(app, fyne.KeyReturn) // confirm the delete
	waitFor(t, func() bool {
		_, e1 := os.Stat(filepath.Join(dir, "copy.jpg"))
		_, e2 := os.Stat(filepath.Join(dir, "sub", "small.png"))
		return e1 != nil && e2 != nil
	})
	if _, err := os.Stat(filepath.Join(dir, "big.png")); err != nil {
		t.Error("the best was deleted")
	}
}

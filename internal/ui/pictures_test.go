package ui

import (
	"bytes"
	"image"
	"image/jpeg"
	"image/png"
	"os"
	"path/filepath"
	"testing"

	"fyne.io/fyne/v2/test"
	"fyne.io/fyne/v2/widget"
)

func TestConvertPictures(t *testing.T) {
	root := t.TempDir()
	src, dst := filepath.Join(root, "src"), filepath.Join(root, "dst")
	os.Mkdir(src, 0o755)
	os.Mkdir(dst, 0o755)
	var jb, pb bytes.Buffer
	jpeg.Encode(&jb, image.NewRGBA(image.Rect(0, 0, 400, 200)), nil)
	png.Encode(&pb, image.NewRGBA(image.Rect(0, 0, 50, 100)))
	put(t, filepath.Join(src, "a.jpg"), jb.Bytes())
	put(t, filepath.Join(src, "b.png"), pb.Bytes())
	put(t, filepath.Join(src, "notes.txt"), []byte("x"))
	put(t, filepath.Join(dst, "b.jpg"), []byte("already here"))
	a := duApp(t, src)
	uiDoWait(func() { a.panels[1].navigate(a.panels[1].tab().fs, dst, nil, "") })
	waitFor(t, func() bool { ok := false; uiDoWait(func() { ok = a.panels[1].tab().path == dst }); return ok })
	p := a.panels[0]
	uiDoWait(func() {
		for _, n := range []string{"a.jpg", "b.png", "notes.txt"} {
			p.tab().sel[n] = true
		}
		a.convertPictures()
	})
	var maxW *dlgEntry
	var format *widget.Select
	uiDoWait(func() {
		for _, o := range a.win.Canvas().Overlays().List() {
			for _, c := range test.LaidOutObjects(o) {
				switch x := c.(type) {
				case *dlgEntry:
					if maxW == nil && x.Text == "" {
						maxW = x
					}
				case *widget.Select:
					if format == nil {
						format = x
					}
				}
			}
		}
	})
	if maxW == nil || format == nil {
		t.Fatal("dialog parts not found")
	}
	uiDoWait(func() { maxW.SetText("100"); format.SetSelectedIndex(1) })
	tapButton(t, a, "Convert")
	waitFor(t, func() bool { _, err := os.Stat(filepath.Join(dst, "a.jpg")); return err == nil })
	f, _ := os.Open(filepath.Join(dst, "a.jpg"))
	cfg, err := jpeg.DecodeConfig(f)
	f.Close()
	if err != nil || cfg.Width != 100 || cfg.Height != 50 {
		t.Fatalf("a.jpg %v %v", cfg, err)
	}
	if b, _ := os.ReadFile(filepath.Join(dst, "b.jpg")); string(b) != "already here" {
		t.Error("an existing file was overwritten")
	}
	if _, err := os.Stat(filepath.Join(dst, "notes.jpg")); err == nil {
		t.Error("a text file was converted")
	}
}

func TestConvertTarget(t *testing.T) {
	if g := convertTarget("a.b.JPG", "png", true); g != "a.b_converted.png" {
		t.Error(g)
	}
	if g := convertTarget("x", "jpg", false); g != "x.jpg" {
		t.Error(g)
	}
}

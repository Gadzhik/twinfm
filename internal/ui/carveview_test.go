package ui

import (
	"archive/zip"
	"bytes"
	"image"
	"image/png"
	"os"
	"path/filepath"
	"strconv"
	"testing"
)

// A zip after a PNG is listed and copied out into the other panel.
func TestCarveView(t *testing.T) {
	var p bytes.Buffer
	png.Encode(&p, image.NewGray(image.Rect(0, 0, 8, 8)))
	var z bytes.Buffer
	zw := zip.NewWriter(&z)
	w, _ := zw.Create("s.txt")
	w.Write([]byte("hidden"))
	zw.Close()
	dir := t.TempDir()
	put(t, filepath.Join(dir, "cat.png"), append(p.Bytes(), z.Bytes()...))
	app := duApp(t, dir)
	cursorOn(t, app.panels[0], "cat.png")
	uiDoWait(func() { app.runAction("carve") })
	var v *carveView
	uiDoWait(func() { v, _ = app.panels[1].doc.owner.(*carveView) })
	if v == nil || len(v.items) != 3 || v.items[1].Kind != "data after the end" {
		t.Fatalf("%+v", v)
	}
	uiDoWait(func() { v.sel = 2; v.extract() })
	right, _ := app.panels[1].currentDirLocal()
	got, err := os.ReadFile(filepath.Join(right, "cat."+hexOff(int64(p.Len()))+".zip"))
	if err != nil || !bytes.Equal(got, z.Bytes()) {
		t.Errorf("%v %d", err, len(got))
	}
}

func hexOff(n int64) string { return strconv.FormatInt(n, 16) }

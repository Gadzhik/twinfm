package ui

import (
	"image"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"fyne.io/fyne/v2"
	"golang.org/x/image/font/gofont/gomono"

	"twinfm/internal/tags"
)

// F3 on a font shows its sample; the picture keys do nothing to it: no
// stepping to the pictures next to it, no tag.
func TestFontPreview(t *testing.T) {
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, "mono.ttf"), gomono.TTF, 0o644)
	f, _ := os.Create(filepath.Join(dir, "pic.png"))
	png.Encode(f, image.NewGray(image.Rect(0, 0, 10, 10)))
	f.Close()
	a := duApp(t, dir)
	local := a.local
	p := local.Join(a.panels[0].tab().path, "mono.ttf")
	e, _ := local.Stat(p)
	data, trunc, _ := readHead(local, p, e)
	var v *viewer
	uiDoWait(func() { v = a.showViewer(local, p, e, data, trunc) })
	var mode, status string
	uiDoWait(func() { mode, status = v.mode, v.status.Text })
	if mode != "image" || !strings.Contains(status, "Go Mono Regular") || !strings.Contains(status, "Cyrillic") {
		t.Fatal(mode, status)
	}
	uiDoWait(func() {
		v.typedKey(&fyne.KeyEvent{Name: fyne.KeyRight})
		v.typedRune('x')
	})
	var name string
	uiDoWait(func() { name = v.entry.Name })
	if name != "mono.ttf" {
		t.Fatal("stepped to", name)
	}
	if l, _ := tags.Get(filepath.Join(dir, "mono.ttf")); len(l) != 0 {
		t.Fatal("tagged:", l)
	}
	uiDoWait(func() { v.typedKey(&fyne.KeyEvent{Name: fyne.KeyEscape}) })
}

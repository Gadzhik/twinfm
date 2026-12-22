package ui

import (
	"testing"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/theme"
)

// The theme list shows a theme at once; Escape brings back the one there
// was, Enter keeps the one chosen.
func TestThemes(t *testing.T) {
	app := duApp(t, t.TempDir())
	bg := func() (c [4]uint32) {
		uiDoWait(func() {
			r, g, b, a := app.fa.Settings().Theme().Color(theme.ColorNameBackground, theme.VariantDark).RGBA()
			c = [4]uint32{r, g, b, a}
		})
		return
	}
	before := bg()
	key := func(k fyne.KeyName) {
		uiDoWait(func() { app.win.Canvas().Focused().TypedKey(&fyne.KeyEvent{Name: k}) })
	}
	open := func() {
		uiDoWait(func() { app.runAction("themes") })
	}
	open()
	for range 3 { // system, dark, light, then neon
		key(fyne.KeyDown)
	}
	if app.cfg.Theme != "neon" || bg() == before {
		t.Fatalf("neon not shown: %q", app.cfg.Theme)
	}
	key(fyne.KeyEscape)
	if app.cfg.Theme != "" || bg() != before {
		t.Fatalf("Escape kept %q", app.cfg.Theme)
	}
	var top fyne.CanvasObject
	uiDoWait(func() { top = app.win.Canvas().Overlays().Top() })
	if top != nil {
		t.Fatal("the list is still open")
	}
	open()
	for range 3 {
		key(fyne.KeyDown)
	}
	key(fyne.KeyReturn)
	if app.cfg.Theme != "neon" {
		t.Fatalf("Enter did not keep neon: %q", app.cfg.Theme)
	}
	if c, _ := findPalette("neon").colors[theme.ColorNamePrimary]; c == nil {
		t.Fatal("neon has no primary color")
	}
}

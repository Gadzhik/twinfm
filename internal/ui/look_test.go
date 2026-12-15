package ui

import (
	"path/filepath"
	"runtime"
	"testing"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/driver/desktop"
	"fyne.io/fyne/v2/theme"

	"twinfm/internal/assets"
	"twinfm/internal/vfs"
)

// The interface's font and text size, the menu's key column, and the
// editor's own text size.
func TestLook(t *testing.T) {
	dir := t.TempDir()
	put(t, filepath.Join(dir, "a.txt"), []byte("hello\n"))
	a := duApp(t, dir)
	th := func() fyne.Theme { return fyne.CurrentApp().Settings().Theme() }

	// by default: Noto Sans Medium, Fyne's size; bold and code keep theirs
	if th().Font(fyne.TextStyle{}) != assets.NotoSansMedium || th().Size(theme.SizeNameText) != defaultTextSize {
		t.Fatal("the default look is not Noto Sans Medium at 14")
	}
	if th().Font(fyne.TextStyle{Bold: true}) == assets.NotoSansMedium || th().Font(fyne.TextStyle{Monospace: true}) == assets.NotoSansMedium {
		t.Fatal("bold or monospace text took the regular font")
	}
	uiDoWait(func() { a.cfg.UIFont, a.cfg.TextSize = "thin", 16; a.applyTheme() })
	if th().Font(fyne.TextStyle{}) != theme.DefaultTheme().Font(fyne.TextStyle{}) || th().Size(theme.SizeNameText) != 16 {
		t.Fatal("Fyne's font at 16 not applied")
	}
	uiDoWait(func() { a.cfg.UIFont = filepath.Join(dir, "missing.ttf"); a.applyTheme() })
	if th().Font(fyne.TextStyle{}) != assets.NotoSansMedium {
		t.Fatal("a missing font file did not fall back to the built-in font")
	}
	uiDoWait(func() { a.cfg.UIFont, a.cfg.TextSize = "", 0; a.applyTheme() })

	// the menu: keys at the right, not in the label; one Quit, the last
	m := a.buildMenu()
	files := m.Items[0].Items
	if last := files[len(files)-1]; !last.IsQuit || last.Action == nil {
		t.Fatal("Quit is not the Files menu's last item")
	}
	quits := 0
	for _, it := range files {
		if it.IsQuit {
			quits++
		}
		if it.Label == "View" {
			if runtime.GOOS != "darwin" && (it.Shortcut == nil || it.Shortcut.ShortcutName() != "F3") {
				t.Fatalf("View's keys: %v", it.Shortcut)
			}
		}
	}
	if quits != 1 {
		t.Fatalf("%d Quit items", quits)
	}

	// the editor: Ctrl+= / Ctrl+- / Ctrl+0
	uiDoWait(func() { a.showEditor(a.local, vfs.FromOS(filepath.Join(dir, "a.txt")), "hello\n") })
	ed, ok := a.win.Canvas().Focused().(*editEntry)
	if !ok {
		t.Fatal("editor not focused")
	}
	press := func(k fyne.KeyName) {
		uiDoWait(func() { ed.TypedShortcut(&desktop.CustomShortcut{KeyName: k, Modifier: fyne.KeyModifierControl}) })
	}
	press(fyne.KeyEqual)
	press(fyne.KeyEqual)
	if a.cfg.EditorTextSize != defaultTextSize+2 || ed.Text != "hello\n" {
		t.Fatalf("Ctrl+= twice: %v, text %q", a.cfg.EditorTextSize, ed.Text)
	}
	if ed.Theme().Size(theme.SizeNameText) != defaultTextSize+2 {
		t.Fatalf("the editor's text is %v", ed.Theme().Size(theme.SizeNameText))
	}
	press(fyne.KeyMinus)
	press(fyne.Key0)
	if a.cfg.EditorTextSize != defaultTextSize {
		t.Fatalf("Ctrl+- and Ctrl+0: %v", a.cfg.EditorTextSize)
	}
	for range 40 {
		press(fyne.KeyMinus)
	}
	if a.cfg.EditorTextSize != minTextSize {
		t.Fatalf("the size went under the least: %v", a.cfg.EditorTextSize)
	}
}

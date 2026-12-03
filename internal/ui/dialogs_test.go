package ui

import (
	"os"
	"path/filepath"
	"testing"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/test"

	"twinfm/internal/config"
	"twinfm/internal/vfs"
)

func TestDialogKeyboard(t *testing.T) {
	fa := test.NewTempApp(t)
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, "photo.jpeg"), []byte("x"), 0o644)
	cfg := config.LoadFrom(filepath.Join(t.TempDir(), "c.json"))
	cfg.ConfirmDelete = true
	cfg.UseTrash = false
	root := vfs.FromOS(dir)
	cfg.Left = config.PanelState{Tabs: []config.TabState{{Path: root}}}
	cfg.Right = config.PanelState{Tabs: []config.TabState{{Path: root}}}
	var a *App
	fyne.DoAndWait(func() { a = newApp(fa, cfg); a.win.Show(); a.panels[0].focus() })
	p := a.panels[0]
	waitLoaded(t, p)
	fyne.DoAndWait(func() {
		for i, it := range p.tab().items {
			if it.Name == "photo.jpeg" {
				p.setCursor(i)
			}
		}
	})

	// F2: the name field is focused with the base name selected
	key(a, fyne.KeyF2)
	var ent *dlgEntry
	fyne.DoAndWait(func() { ent, _ = a.win.Canvas().Focused().(*dlgEntry) })
	if ent == nil {
		t.Fatal("rename field is not focused")
	}
	if got := ent.SelectedText(); got != "photo" {
		t.Fatalf("selected %q, want the name without extension", got)
	}
	// typing replaces the selection, Enter renames
	fyne.DoAndWait(func() {
		for _, r := range "pic" {
			ent.TypedRune(r)
		}
	})
	key(a, fyne.KeyReturn)
	waitLoaded(t, p)
	if _, err := os.Stat(filepath.Join(dir, "pic.jpeg")); err != nil {
		t.Fatalf("Enter did not rename: %v", err)
	}
	fyne.DoAndWait(func() {})
	if a.win.Canvas().Focused() != p.list {
		t.Fatal("focus did not return to the panel")
	}

	// F7 + Escape cancels without creating anything
	key(a, fyne.KeyF7)
	fyne.DoAndWait(func() { a.win.Canvas().Focused().(*dlgEntry).SetText("newdir") })
	key(a, fyne.KeyEscape)
	if _, err := os.Stat(filepath.Join(dir, "newdir")); err == nil {
		t.Fatal("Escape created the folder")
	}
	if a.win.Canvas().Focused() != p.list {
		t.Fatal("focus did not return after Escape")
	}

	// F8: confirmation answers to the keyboard; Escape keeps the file, Enter deletes
	fyne.DoAndWait(func() {
		for i, it := range p.tab().items {
			if it.Name == "pic.jpeg" {
				p.setCursor(i)
			}
		}
	})
	key(a, fyne.KeyF8)
	if _, ok := a.win.Canvas().Focused().(*keyCatcher); !ok {
		t.Fatal("delete confirmation has no keyboard focus")
	}
	key(a, fyne.KeyEscape)
	if _, err := os.Stat(filepath.Join(dir, "pic.jpeg")); err != nil {
		t.Fatal("Escape deleted the file")
	}
	key(a, fyne.KeyF8)
	key(a, fyne.KeyReturn)
	for i := 0; i < 100; i++ {
		if _, err := os.Stat(filepath.Join(dir, "pic.jpeg")); err != nil {
			break
		}
		timeSleep(20)
	}
	if _, err := os.Stat(filepath.Join(dir, "pic.jpeg")); err == nil {
		t.Fatal("Enter did not delete")
	}
}

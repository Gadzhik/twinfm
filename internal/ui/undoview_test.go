package ui

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// F6 then Ctrl+Z: the file is back; the trash then Ctrl+Z: back again.
func TestUndoMoveAndTrash(t *testing.T) {
	t.Setenv("XDG_DATA_HOME", t.TempDir()) // a trash of the test's own
	dir := t.TempDir()
	p := filepath.Join(dir, "report.txt")
	os.WriteFile(p, []byte("the report"), 0o644)
	app := duApp(t, dir)
	other := app.panels[1].tab().path

	uiDoWait(func() { app.runAction("undo") })
	waitFor(t, func() bool { return strings.Contains(overlayText(app), "Nothing to undo") })
	tapButton(t, app, "OK")

	cursorOn(t, app.panels[0], "report.txt")
	uiDoWait(func() { app.runAction("move") })
	tapButton(t, app, "Move")
	moved := filepath.Join(app.local.LocalPath(other), "report.txt")
	waitFor(t, func() bool { _, err := os.Stat(moved); return err == nil && app.undo.Len() == 1 })

	uiDoWait(func() { app.runAction("undo") })
	waitFor(t, func() bool { return strings.Contains(overlayText(app), "Undo the move of \"report.txt\"") })
	tapButton(t, app, "Undo")
	waitFor(t, func() bool { b, _ := os.ReadFile(p); return string(b) == "the report" })
	if _, err := os.Stat(moved); !os.IsNotExist(err) {
		t.Error("the moved file is still in the other panel")
	}
	if app.undo.Len() != 0 {
		t.Error("undone, still in the list")
	}

	if runtime.GOOS == "windows" {
		return // the Recycle Bin there is the user's own
	}
	app.cfg.UseTrash = true
	waitFor(t, func() bool {
		for _, e := range app.panels[0].tab().items {
			if e.Name == "report.txt" {
				return true
			}
		}
		return false
	})
	cursorOn(t, app.panels[0], "report.txt")
	uiDoWait(func() { app.deleteSel(false) })
	if app.cfg.ConfirmDelete {
		tapButton(t, app, "Delete")
	}
	waitFor(t, func() bool { _, err := os.Stat(p); return os.IsNotExist(err) && app.undo.Len() == 1 })
	uiDoWait(func() { app.runAction("undo") })
	tapButton(t, app, "Undo")
	waitFor(t, func() bool { b, _ := os.ReadFile(p); return string(b) == "the report" })
}

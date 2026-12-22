package ui

import (
	"image/color"
	"testing"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/driver/desktop"

	"twinfm/internal/gitstat"
)

// From the command line Escape goes back to the panel, keeping the text,
// and the window's shortcuts work; Ctrl with the editing keys stays the
// entry's own.
func TestCmdLineKeys(t *testing.T) {
	a := duApp(t, t.TempDir())
	uiDoWait(func() {
		a.runAction("focus_cmd")
		a.cmdLine.SetText("ls -l")
		a.cmdLine.TypedKey(&fyne.KeyEvent{Name: fyne.KeyEscape})
	})
	uiDoWait(func() {
		if a.win.Canvas().Focused() != a.activePanel().list || a.cmdLine.Text != "ls -l" {
			t.Error("Escape: focus still on the command line, or the text lost:", a.cmdLine.Text)
		}
		a.win.Canvas().Focus(a.cmdLine)
		a.cmdLine.TypedShortcut(&desktop.CustomShortcut{KeyName: fyne.KeyP, Modifier: fyne.KeyModifierControl | fyne.KeyModifierShift})
	})
	uiDoWait(func() {
		if a.pal == nil {
			t.Error("Ctrl+Shift+P did not open the command palette from the command line")
		} else {
			a.pal.close()
		}
		a.win.Canvas().Focus(a.cmdLine)
		a.cmdLine.CursorColumn = 5
		a.cmdLine.TypedShortcut(&desktop.CustomShortcut{KeyName: fyne.KeyLeft, Modifier: fyne.KeyModifierControl})
	})
	uiDoWait(func() {
		if a.cmdLine.CursorColumn == 5 {
			t.Error("Ctrl+Left no longer moves by words")
		}
	})
}

// Git colours stay readable on light themes.
func TestGitColorsLight(t *testing.T) {
	a := duApp(t, t.TempDir())
	for _, th := range []string{"dark", "light"} {
		var got color.Color
		uiDoWait(func() {
			a.cfg.Theme = th
			a.applyTheme()
			got, _ = gitColor(gitstat.Modified)
		})
		want := colGitModified
		if th == "light" {
			want = colGitModifiedLight
		}
		if got != color.Color(want) {
			t.Errorf("%s: %v", th, got)
		}
	}
}

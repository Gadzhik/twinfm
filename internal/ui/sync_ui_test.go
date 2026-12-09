package ui

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/driver/desktop"
	"fyne.io/fyne/v2/test"

	"twinfm/internal/config"
	"twinfm/internal/vfs"
)

// Long folder paths must not make the sync window wider than the screen.
func TestSyncWindowWidthWithLongPaths(t *testing.T) {
	fa := test.NewTempApp(t)
	long := strings.Repeat("a-rather-long-folder-name-", 4)
	l := filepath.Join(t.TempDir(), long, long, "left")
	r := filepath.Join(t.TempDir(), long, long, "right")
	os.MkdirAll(l, 0o755)
	os.MkdirAll(r, 0o755)
	cfg := config.LoadFrom(filepath.Join(t.TempDir(), "c.json"))
	cfg.Left = config.PanelState{Tabs: []config.TabState{{Path: vfs.FromOS(l)}}}
	cfg.Right = config.PanelState{Tabs: []config.TabState{{Path: vfs.FromOS(r)}}}
	var a *App
	uiDoWait(func() { a = newApp(fa, cfg); a.win.Show() })
	waitLoaded(t, a.panels[0])
	waitLoaded(t, a.panels[1])
	uiDoWait(func() { a.showSync() })
	var min fyne.Size
	uiDoWait(func() {
		for _, w := range fa.Driver().AllWindows() {
			if w.Title() == "Synchronize directories" {
				min = w.Content().MinSize()
				w.Close()
			}
		}
	})
	if min.Width == 0 || min.Width > 1000 {
		t.Fatalf("sync window needs %v wide", min.Width)
	}
}

// Shortcuts that no widget took must not act on the panels behind a dialog,
// except Ctrl+J, which the progress dialog offers.
func TestShortcutsBlockedUnderDialog(t *testing.T) {
	fa := test.NewTempApp(t)
	cfg := config.LoadFrom(filepath.Join(t.TempDir(), "c.json"))
	cfg.Left = config.PanelState{Tabs: []config.TabState{{Path: vfs.FromOS(t.TempDir())}}}
	cfg.Right = cfg.Left
	var a *App
	uiDoWait(func() { a = newApp(fa, cfg); a.win.Show(); a.panels[0].focus() })
	waitLoaded(t, a.panels[0])
	ctrl := func(k fyne.KeyName) {
		uiDoWait(func() { a.canvasShortcut(&desktop.CustomShortcut{KeyName: k, Modifier: fyne.KeyModifierControl}) })
	}
	tabs := func() (n int) { uiDoWait(func() { n = len(a.panels[0].tabs) }); return }
	n := tabs()
	var d interface{ Hide() }
	uiDoWait(func() { d = confirm(a.win, "Q", "question", "OK", func(bool) {}) })
	ctrl(fyne.KeyT)
	if tabs() != n {
		t.Fatal("Ctrl+T opened a tab behind a dialog")
	}
	ctrl(fyne.KeyJ)
	var jobs bool
	uiDoWait(func() { jobs = a.jobs.view != nil })
	if !jobs {
		t.Fatal("Ctrl+J did not open the operations list over a dialog")
	}
	uiDoWait(func() { d.Hide(); a.jobs.view.frame.Close() })
	ctrl(fyne.KeyT)
	if tabs() != n+1 {
		t.Fatal("Ctrl+T did nothing without a dialog")
	}
}

// The hotkeys window opens with the filter focused; Esc closes tool windows.
func TestToolWindowsKeyboard(t *testing.T) {
	fa := test.NewTempApp(t)
	cfg := config.LoadFrom(filepath.Join(t.TempDir(), "c.json"))
	cfg.Left = config.PanelState{Tabs: []config.TabState{{Path: vfs.FromOS(t.TempDir())}}}
	cfg.Right = cfg.Left
	var a *App
	uiDoWait(func() { a = newApp(fa, cfg); a.win.Show() })
	waitLoaded(t, a.panels[0])
	find := func(title string) (w fyne.Window) {
		uiDoWait(func() {
			for _, x := range fa.Driver().AllWindows() {
				if x.Title() == title {
					w = x
				}
			}
		})
		return
	}
	for _, c := range []struct {
		title string
		open  func()
	}{{"Hotkeys", a.showHotkeys}, {"User commands", a.showUserCommands}} {
		uiDoWait(c.open)
		w := find(c.title)
		if w == nil {
			t.Fatalf("%s window not shown", c.title)
		}
		if c.title == "Hotkeys" {
			var ok bool
			uiDoWait(func() { _, ok = w.Canvas().Focused().(*dlgEntry) })
			if !ok {
				t.Fatal("hotkeys filter not focused")
			}
		}
		uiDoWait(func() {
			w.Canvas().Focus(nil)
			w.Canvas().OnTypedKey()(&fyne.KeyEvent{Name: fyne.KeyEscape})
		})
		if find(c.title) != nil {
			t.Fatalf("Esc did not close %s", c.title)
		}
	}
}

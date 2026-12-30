package ui

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/driver/desktop"
	"fyne.io/fyne/v2/test"
	"fyne.io/fyne/v2/widget"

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
	f := docTitled(a, "Synchronize directories")
	if f == nil {
		t.Fatal("no sync view")
	}
	uiDoWait(func() { min = f.body.MinSize(); f.Close() })
	if min.Width == 0 || min.Width > 1000 {
		t.Fatalf("sync view needs %v wide", min.Width)
	}
	if docTitled(a, "Synchronize directories") != nil || len(a.center.Objects) != 1 || a.center.Objects[0] != a.split {
		t.Fatal("closing the sync view did not bring the panels back")
	}
}

// docTitled is the tool shown in a panel under this title, or nil.
func docTitled(a *App, title string) (f *docFrame) {
	uiDoWait(func() {
		for _, p := range a.panels {
			if p.doc != nil && p.doc.title == title {
				f = p.doc
			}
		}
		if f == nil && len(a.center.Objects) == 1 { // maximized
			if d, ok := a.center.Objects[0].(*docFrame); ok && d.title == title {
				f = d
			}
		}
	})
	return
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
	for _, c := range []struct {
		title string
		open  func()
	}{{"Hotkeys", a.showHotkeys}, {"User commands", a.showUserCommands}} {
		uiDoWait(c.open)
		f := docTitled(a, c.title)
		if f == nil {
			t.Fatalf("%s not shown", c.title)
		}
		if c.title == "Hotkeys" {
			var ok bool
			uiDoWait(func() { _, ok = a.win.Canvas().Focused().(*dlgEntry) })
			if !ok {
				t.Fatal("hotkeys filter not focused")
			}
		}
		uiDoWait(func() { f.onKey(&fyne.KeyEvent{Name: fyne.KeyEscape}) })
		if docTitled(a, c.title) != nil {
			t.Fatalf("Esc did not close %s", c.title)
		}
	}
}

// The output of a user command run from the User commands view (which
// takes both panels) opened in the panel hidden behind it.
func TestOutputNotBehindWideView(t *testing.T) {
	fa := test.NewTempApp(t)
	cfg := config.LoadFrom(filepath.Join(t.TempDir(), "c.json"))
	cfg.Left = config.PanelState{Tabs: []config.TabState{{Path: vfs.FromOS(t.TempDir())}}}
	cfg.Right = cfg.Left
	var a *App
	uiDoWait(func() { a = newApp(fa, cfg); a.win.Show() })
	waitLoaded(t, a.panels[0])
	uiDoWait(a.showUserCommands)
	uc := docTitled(a, "User commands")
	if uc == nil || !uc.maximized {
		t.Fatal("User commands not shown over both panels")
	}
	var out *docFrame
	uiDoWait(func() { out = a.showTextDoc("Echo — echo hi", "hi", false) })
	var wide bool
	var shown bool
	uiDoWait(func() {
		wide = uc.maximized || a.maxSaved != nil
		shown = out.panel != nil && out.panel.docBox.Visible() && len(out.panel.docBox.Objects) == 1 && out.panel.docBox.Objects[0] == out
	})
	if wide {
		t.Fatal("User commands still cover both panels")
	}
	if !shown {
		t.Fatal("the output is not shown in a panel")
	}
	if docTitled(a, "User commands") == nil {
		t.Fatal("User commands closed")
	}
}

// walkObjects calls fn for o and everything below it.
func walkObjects(o fyne.CanvasObject, fn func(fyne.CanvasObject)) {
	if o == nil {
		return
	}
	fn(o)
	switch w := o.(type) {
	case *fyne.Container:
		for _, x := range w.Objects {
			walkObjects(x, fn)
		}
	case *container.Split:
		walkObjects(w.Leading, fn)
		walkObjects(w.Trailing, fn)
	case *container.Scroll:
		walkObjects(w.Content, fn)
	case *widget.Form:
		for _, it := range w.Items {
			walkObjects(it.Widget, fn)
		}
	}
}

// Run in User commands took the file under the cursor from the panel the
// view is shown in (its own, "..") instead of the one it was opened from.
func TestUserCommandRunUsesPanelOpenedFrom(t *testing.T) {
	fa := test.NewTempApp(t)
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "pick-me.txt"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	cfg := config.LoadFrom(filepath.Join(t.TempDir(), "c.json"))
	cfg.Left = config.PanelState{Tabs: []config.TabState{{Path: vfs.FromOS(dir)}}}
	cfg.Right = config.PanelState{Tabs: []config.TabState{{Path: vfs.FromOS(t.TempDir())}}}
	var a *App
	uiDoWait(func() { a = newApp(fa, cfg); a.win.Show() })
	waitLoaded(t, a.panels[0])
	uiDoWait(func() {
		p := a.panels[0]
		for i, it := range p.tab().items {
			if it.Name == "pick-me.txt" {
				p.setCursor(i)
			}
		}
		a.setActive(p)
		a.showUserCommands()
	})
	uc := docTitled(a, "User commands")
	if uc == nil {
		t.Fatal("User commands not shown")
	}
	var form *widget.Form
	var run *widget.Button
	uiDoWait(func() {
		walkObjects(uc.body, func(o fyne.CanvasObject) {
			switch w := o.(type) {
			case *widget.Form:
				form = w
			case *widget.Button:
				if w.Text == tr("Run") {
					run = w
				}
			}
		})
	})
	if form == nil || run == nil {
		t.Fatal("no form or no Run button")
	}
	uiDoWait(func() {
		form.Items[0].Widget.(*widget.Entry).SetText("Echo")
		form.Items[1].Widget.(*widget.Entry).SetText("echo %n")
		run.OnTapped()
	})
	deadline := time.Now().Add(10 * time.Second)
	for {
		var title string
		uiDoWait(func() {
			for _, p := range a.panels {
				if p.doc != nil && strings.HasPrefix(p.doc.title, "Echo — ") {
					title = p.doc.title
				}
			}
		})
		if strings.Contains(title, "pick-me.txt") {
			return
		}
		if title != "" || time.Now().After(deadline) {
			t.Fatalf("output title %q, want the file of the left panel", title)
		}
		time.Sleep(50 * time.Millisecond)
	}
}

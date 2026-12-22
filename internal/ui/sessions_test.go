package ui

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"fyne.io/fyne/v2"

	"twinfm/internal/config"
	"twinfm/internal/vfs"
)

func tabPaths(p *Panel) string {
	var s []string
	for i, t := range p.tabs {
		mark := ""
		if i == p.active {
			mark = "*"
		}
		s = append(s, mark+filepath.Base(t.path))
	}
	return strings.Join(s, " ")
}

func TestSessions(t *testing.T) {
	root := t.TempDir()
	for _, n := range []string{"alpha", "beta", "gamma", "delta"} {
		os.MkdirAll(filepath.Join(root, n), 0o755)
	}
	app := duApp(t, filepath.Join(root, "alpha"))
	l, r := app.panels[0], app.panels[1]
	uiDoWait(func() {
		l.addTab(app.local, vfs.FromOS(filepath.Join(root, "beta")), nil)
		r.navigate(app.local, vfs.FromOS(filepath.Join(root, "gamma")), nil, "")
		r.focus()
	})
	want := [2]string{tabPaths(l), tabPaths(r)}
	if want[0] != "alpha *beta" || want[1] != "*gamma" {
		t.Fatal(want)
	}

	// Alt+S, S, a name, Save
	uiDoWait(func() { app.runAction("sessions") })
	waitFor(t, func() bool { return strings.Contains(overlayText(app), "No sessions yet") })
	uiDoWait(func() {
		k, _ := app.win.Canvas().Focused().(*keyCatcher)
		if k == nil {
			t.Fatal("the list has no keys")
		}
		k.TypedKey(&fyne.KeyEvent{Name: fyne.KeyS}) // nothing yet: the letter follows
		if _, still := app.win.Canvas().Focused().(*keyCatcher); !still {
			t.Error("the key S alone opened the name field")
		}
		k.TypedRune('s')
	})
	var e *dlgEntry
	waitFor(t, func() bool { e, _ = app.win.Canvas().Focused().(*dlgEntry); return e != nil })
	uiDoWait(func() { e.SetText("project X"); e.onEnter() })
	waitFor(t, func() bool { return len(app.cfg.Sessions) == 1 })
	uiDoWait(func() {
		k, _ := app.win.Canvas().Focused().(*keyCatcher)
		k.TypedKey(&fyne.KeyEvent{Name: fyne.KeyEscape})
	})
	s := app.cfg.Sessions[0]
	if s.Name != "project X" || s.Focus != 1 || sessionLine(s) != "beta (+1 tabs)  |  gamma" {
		t.Errorf("%+v %q", s, sessionLine(s))
	}
	// kept in the settings file
	if c := config.LoadFrom(app.cfg.Path()); len(c.Sessions) != 1 {
		t.Error("not saved")
	}

	// elsewhere now; one of its folders goes away
	uiDoWait(func() {
		l.closeTab(0)
		l.navigate(app.local, vfs.FromOS(filepath.Join(root, "delta")), nil, "")
		l.focus()
	})
	// Windows (its virus scanner, the indexer) may hold a new folder for a moment
	waitFor(t, func() bool {
		err := os.Remove(filepath.Join(root, "alpha"))
		return err == nil || os.IsNotExist(err)
	})
	uiDoWait(func() { app.runAction("sessions") })
	waitFor(t, func() bool { return strings.Contains(overlayText(app), "project X") })
	uiDoWait(func() {
		k, _ := app.win.Canvas().Focused().(*keyCatcher)
		k.TypedKey(&fyne.KeyEvent{Name: fyne.KeyReturn})
	})
	waitFor(t, func() bool { return tabPaths(l) == "*beta" && tabPaths(r) == "*gamma" && app.activePanel() == r })
	waitFor(t, func() bool { return strings.Contains(overlayText(app), "1 of its folder(s) are no longer there") })
	tapButton(t, app, "OK")

	// the same name replaces it, after asking
	uiDoWait(func() { app.saveSession("PROJECT x", func() {}) })
	tapButton(t, app, "Replace")
	waitFor(t, func() bool { return len(app.cfg.Sessions) == 1 && app.cfg.Sessions[0].Name == "PROJECT x" })
}

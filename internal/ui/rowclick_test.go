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

// A click on a row, F3 at once: the clicked file opens and keeps the keys.
// Fyne gives the tap only after the double-click time, so the cursor must
// move as the button goes down, and the late tap must not take the keys back.
func TestRowClickThenKey(t *testing.T) {
	fa := test.NewTempApp(t)
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, "a.txt"), []byte("first"), 0o644)
	os.WriteFile(filepath.Join(dir, "b.txt"), []byte("second"), 0o644)
	cfg := config.LoadFrom(filepath.Join(t.TempDir(), "c.json"))
	cfg.Left = config.PanelState{Tabs: []config.TabState{{Path: vfs.FromOS(dir)}}}
	cfg.Right = cfg.Left
	var a *App
	uiDoWait(func() { a = newApp(fa, cfg); a.win.Show(); a.panels[0].focus() })
	l, r := a.panels[0], a.panels[1]
	waitLoaded(t, l)
	var row *fileRow
	uiDoWait(func() {
		for i, it := range l.tab().items {
			if it.Name == "a.txt" {
				l.setCursor(i)
			}
		}
		row = newFileRow(l.list)
		for i, it := range l.tab().items {
			if it.Name == "b.txt" {
				row.index = i
			}
		}
		a.win.Canvas().Unfocus() // the press of a click on a row does this
		row.MouseDown(&desktop.MouseEvent{Button: desktop.MouseButtonPrimary})
	})
	key(a, fyne.KeyF3)
	var v *viewer
	waitFor(t, func() bool {
		if r.doc != nil {
			v, _ = r.doc.owner.(*viewer)
		}
		return v != nil
	})
	if filepath.Base(v.path) != "b.txt" {
		t.Fatal("F3 right after the click opened", v.path)
	}
	uiDoWait(func() { row.Tapped(&fyne.PointEvent{}) }) // the late tap
	var foc fyne.Focusable
	uiDoWait(func() { foc = a.win.Canvas().Focused() })
	if foc != r.doc {
		t.Fatalf("the late tap took the keys from the viewer: %T", foc)
	}
	// a tap without a press before it (tests, touch) still moves the cursor
	uiDoWait(func() {
		row.index = 0
		row.Tapped(&fyne.PointEvent{})
	})
	if c := l.tab().cursor; c != 0 {
		t.Fatal("cursor", c)
	}
}

// Letters typed with the cursor on "..": it goes to the first file they match.
func TestQuickFilterLeavesParent(t *testing.T) {
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, "alpha.txt"), nil, 0o644)
	os.WriteFile(filepath.Join(dir, "ruleset.json"), nil, 0o644)
	a := duApp(t, dir)
	l := a.panels[0]
	var name string
	uiDoWait(func() {
		l.setCursor(0)
		for _, r := range "rule" {
			l.typedRune(r)
		}
		e, _ := l.tab().current()
		name = e.Name
	})
	if name != "ruleset.json" {
		t.Errorf("cursor on %q", name)
	}
}

// a folder that cannot be opened does not show the last folder's files
// under its own name
func TestFailedFolderShowsNothing(t *testing.T) {
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, "alpha.txt"), nil, 0o644)
	a := duApp(t, dir)
	l := a.panels[0]
	uiDoWait(func() { l.navigate(l.tab().fs, filepath.Join(dir, "missing"), nil, "") })
	waitFor(t, func() bool {
		var done bool
		uiDoWait(func() { done = !l.tab().loading })
		return done
	})
	var names []string
	uiDoWait(func() {
		for _, e := range l.tab().items {
			names = append(names, e.Name)
		}
	})
	if strings.Join(names, ",") != ".." {
		t.Errorf("%q", names)
	}
}

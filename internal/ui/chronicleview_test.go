package ui

import (
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"fyne.io/fyne/v2"

	"twinfm/internal/chronicle"
)

func TestChronicle(t *testing.T) {
	watched := t.TempDir()
	put(t, filepath.Join(watched, "old.txt"), []byte("x"))
	db := filepath.Join(t.TempDir(), "c.db")
	oldDB := chronDB
	chronDB = func(*App) string { return db }
	defer func() { chronDB = oldDB }()

	a := duApp(t, t.TempDir())
	defer uiDoWait(a.chronStop)
	a.cfg.Chronicle.Roots = []string{watched} // never the real home in a test
	uiDoWait(func() { a.setActive(a.panels[0]); a.runAction("chronicle") })
	waitFor(t, func() bool { return strings.Contains(overlayText(a), "Start recording") })
	if !strings.Contains(overlayText(a), watched) {
		t.Fatal(overlayText(a))
	}
	tapButton(t, a, "Start")
	waitFor(t, func() bool { return a.chron != nil && a.cfg.Chronicle.On })
	// the first look keeps the state; then changes are recorded
	waitFor(t, func() bool { return a.chron.r.Status().Files == 1 })
	live := runtime.GOOS == "linux" || runtime.GOOS == "windows"
	if live {
		waitFor(t, func() bool { return a.chron.r.Status().Live })
	}
	put(t, filepath.Join(watched, "report.pdf"), []byte("new"))
	if !live {
		uiDoWait(func() { a.chronView.lookNow() })
	}
	v := a.chronView
	// live: the open window shows it by itself, nothing pressed
	waitFor(t, func() bool {
		ok := false
		uiDoWait(func() {
			if !live {
				v.apply()
			}
			ok = len(v.evs) == 1 && strings.HasSuffix(v.evs[0].Path, "report.pdf") && v.evs[0].Kind == chronicle.Created
		})
		return ok
	})
	if !strings.Contains(v.status.Text, "1 changes shown") {
		t.Error(v.status.Text)
	}
	// filters
	uiDoWait(func() { v.kind.SetSelected("Deleted") })
	if len(v.evs) != 0 {
		t.Fatal("kind filter")
	}
	uiDoWait(func() { v.kind.SetSelected("All changes"); v.text.SetText("*.txt") })
	if len(v.evs) != 0 {
		t.Fatal("text filter")
	}
	uiDoWait(func() { v.text.SetText("") })
	// Enter shows the file in the panel beside the window
	uiDoWait(func() { v.sel = 0; v.frame.onKey(&fyne.KeyEvent{Name: fyne.KeyReturn}) })
	p := a.panels[0]
	waitFor(t, func() bool { return p.tab().path == filepath.ToSlash(watched) })
	waitLoaded(t, p)
	cursorOn(t, p, "report.pdf")

	// off, and on again at the next start
	uiDoWait(func() { v.onOff() })
	if a.chron != nil || a.cfg.Chronicle.On {
		t.Fatal("still recording")
	}
	a.cfg.Chronicle.On = true
	uiDoWait(a.startChronicleAtLaunch)
	if a.chron == nil {
		t.Fatal("not started at launch")
	}
}

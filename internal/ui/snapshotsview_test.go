package ui

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"twinfm/internal/platform"
	"twinfm/internal/snapshots"
)

func TestSystemSnapshots(t *testing.T) {
	t.Setenv("XDG_DATA_HOME", t.TempDir()) // a trash of the test's own
	vol := t.TempDir()
	snapDir := t.TempDir()
	doc := filepath.Join(vol, "plan.txt")
	put(t, doc, []byte("now\n"))
	t1 := time.Now().Add(-48 * time.Hour)
	var snaps []snapshots.Snap
	for i, text := range []string{"old\n", "old\n", "newer\n"} {
		base := filepath.Join(snapDir, string(rune('1'+i)))
		put(t, filepath.Join(base, "plan.txt"), []byte(text))
		mt := t1
		if i == 2 {
			mt = t1.Add(time.Hour)
		}
		os.Chtimes(filepath.Join(base, "plan.txt"), mt, mt)
		snaps = append([]snapshots.Snap{snapshots.Make("snapper", string(rune('1'+i)), t1.Add(time.Duration(i)*time.Hour), "timeline", vol, base)}, snaps...)
	}
	old := snapsFor
	snapsFor = func(string) ([]snapshots.Snap, error) { return snaps, nil }
	defer func() { snapsFor = old }()

	a := duApp(t, vol)
	p := a.panels[0]
	uiDoWait(func() { a.setActive(p) })
	waitLoaded(t, p)
	cursorOn(t, p, "plan.txt")
	uiDoWait(func() { a.runAction("snapshots") })
	var v *snapView
	waitFor(t, func() bool {
		uiDoWait(func() {
			if d := a.panels[1].doc; d != nil {
				v, _ = d.owner.(*snapView)
			}
		})
		return v != nil
	})
	if len(v.rows) != 2 || v.rows[1].count != 2 || !strings.Contains(v.status.Text, "3 snapshots") {
		t.Fatal(len(v.rows), v.status.Text)
	}
	// bring back the oldest state: what is there now goes to the trash first
	uiDoWait(func() { v.sel = 1; v.restore() })
	waitFor(t, func() bool { return strings.Contains(overlayText(a), "goes to the trash first") })
	tapButton(t, a, "Bring back")
	if _, no := platform.NoTrash(doc); no {
		// a Windows drive with its Recycle Bin turned off: nothing is
		// replaced, a copy is offered instead
		waitFor(t, func() bool { return strings.Contains(overlayText(a), "bring it back as a copy instead") })
		tapButton(t, a, "OK")
		if b, _ := os.ReadFile(doc); string(b) != "now\n" {
			t.Fatal("replaced with no trash to keep it:", string(b))
		}
	} else {
		waitFor(t, func() bool { b, _ := os.ReadFile(doc); return string(b) == "old\n" })
		if fi, _ := os.Stat(doc); fi.ModTime().Unix() != t1.Unix() {
			t.Fatal("time not kept")
		}
		// (on Windows it went to the Recycle Bin, which has no folder to look in)
		trashed, _ := filepath.Glob(filepath.Join(os.Getenv("XDG_DATA_HOME"), "Trash", "files", "plan*"))
		if runtime.GOOS != "windows" && len(trashed) != 1 {
			t.Fatal("the present file is not in the trash", trashed)
		}
	}
	// as a copy
	uiDoWait(func() { v.sel = 0; v.restoreCopy() })
	waitFor(t, func() bool { m, _ := filepath.Glob(filepath.Join(vol, "plan (*).txt")); return len(m) == 1 })
	// the copy is shown in the panel after it is written: wait for the cursor
	// on it, or it may come after the snapshot's folder opened below (the
	// panel is in vol already, so its path alone says nothing)
	waitFor(t, func() bool {
		var name string
		uiDoWait(func() {
			if e, ok := p.tab().current(); ok {
				name = e.Name
			}
		})
		return strings.HasPrefix(name, "plan (")
	})
	// the snapshot's folder in the panel
	uiDoWait(func() { v.sel = 0; v.open() })
	waitFor(t, func() bool { return p.tab().path == filepath.ToSlash(filepath.Join(snapDir, "3")) })

	// no snapshots: why, and what to do
	snapsFor = func(string) ([]snapshots.Snap, error) {
		return nil, &snapshots.Problem{Err: snapshots.ErrNone, Where: "/home", Hint: snapshots.Hints[0]}
	}
	uiDoWait(func() { v.frame.Close(); a.setActive(p); a.runAction("snapshots") })
	waitFor(t, func() bool {
		return strings.Contains(overlayText(a), "There are no snapshots of /home") && strings.Contains(overlayText(a), "ALLOW_USERS")
	})
}

// the hints come from the snapshots package: each has its Russian
func TestSnapshotHints(t *testing.T) {
	t.Setenv("TWINFM_LANG", "ru")
	setLanguage("ru")
	defer func() { os.Setenv("TWINFM_LANG", "en"); setLanguage("") }()
	for _, h := range snapshots.Hints {
		if tr(h) == h {
			t.Error("no Russian for", h)
		}
	}
}

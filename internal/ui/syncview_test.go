package ui

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"twinfm/internal/syncthing"
)

func TestSyncthingView(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the trash of the test would be the real Recycle Bin")
	}
	t.Setenv("XDG_DATA_HOME", t.TempDir()) // a trash of the test's own
	stFinder = func() (*syncthing.Client, error) { return nil, syncthing.ErrNotRunning }
	defer func() { stFinder = syncthing.Find }()
	dir := t.TempDir()
	os.MkdirAll(filepath.Join(dir, ".stfolder"), 0o755)
	plan := filepath.Join(dir, "plan.txt")
	os.WriteFile(plan, []byte("mine\n"), 0o644)
	conflict := filepath.Join(dir, "plan.sync-conflict-20261220-101500-ABCDEFG.txt")
	os.WriteFile(conflict, []byte("theirs\n"), 0o644)
	os.MkdirAll(filepath.Join(dir, ".stversions"), 0o755)
	os.WriteFile(filepath.Join(dir, ".stversions", "plan~20261219-080000.txt"), []byte("old\n"), 0o644)

	app := duApp(t, dir)
	cursorOn(t, app.panels[0], "plan.txt")
	uiDoWait(func() { app.runAction("syncthing") })
	waitFor(t, func() bool { return strings.Contains(overlayText(app), "Conflict copies: 1") })
	txt := overlayText(app)
	for _, s := range []string{"Syncthing is not running", "from device ABCDEFG", "Old versions of plan.txt: 1", "replaced on 2026-12-19 08:00:00"} {
		if !strings.Contains(txt, s) {
			t.Error(s, "\n", txt)
		}
	}
	// keep the copy: the file goes to the trash, the copy takes its name
	tapButton(t, app, "Keep the copy")
	waitFor(t, func() bool {
		b, _ := os.ReadFile(plan)
		return string(b) == "theirs\n"
	})
	if _, err := os.Stat(conflict); !os.IsNotExist(err) {
		t.Error("the copy is still there")
	}
	// Ctrl+Z brings both back
	waitFor(t, func() bool { return strings.Contains(overlayText(app), "Conflict copies: 0") })
	tapButton(t, app, "Close")
	uiDoWait(func() { app.runAction("undo") })
	tapButton(t, app, "Undo")
	waitFor(t, func() bool {
		b, _ := os.ReadFile(plan)
		c, _ := os.ReadFile(conflict)
		return string(b) == "mine\n" && string(c) == "theirs\n"
	})

	// restore the old version: a copy in the file's place, the version stays
	cursorOn(t, app.panels[0], "plan.txt")
	uiDoWait(func() { app.runAction("syncthing") })
	tapButton(t, app, "Restore")
	waitFor(t, func() bool {
		b, _ := os.ReadFile(plan)
		return string(b) == "old\n"
	})
	if _, err := os.Stat(filepath.Join(dir, ".stversions", "plan~20261219-080000.txt")); err != nil {
		t.Error("the version went")
	}
}

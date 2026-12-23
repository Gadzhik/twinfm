package ui

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"twinfm/internal/vault"
	"twinfm/internal/vfs"
)

// Make a vault, unlock it (the panel goes to the working folder), put a
// file there, lock it (the panel comes back; the file is encrypted in).
func TestVaultCommand(t *testing.T) {
	t.Setenv("XDG_RUNTIME_DIR", t.TempDir())
	t.Setenv("TMPDIR", t.TempDir())
	dir := t.TempDir()
	app := duApp(t, dir)
	const pw = "a long password"
	uiDoWait(func() { app.runAction("vault") })
	var es []*dlgEntry
	waitFor(t, func() bool { es = overlayEntries(app); return len(es) == 3 })
	uiDoWait(func() { es[0].SetText("Safe"); es[1].SetText(pw); es[2].SetText(pw) })
	tapButton(t, app, "Make")
	safe := filepath.Join(dir, "Safe")
	// made, and Make over: the marker file comes a moment before its last
	// step, which moves the panel
	waitFor(t, func() bool { return vault.IsVault(safe) && app.quickDlg == nil })
	cursorWhenListed(t, app.panels[0], "Safe")
	uiDoWait(func() { app.runAction("vault") })
	waitFor(t, func() bool { es = overlayEntries(app); return len(es) == 1 })
	uiDoWait(func() { es[0].SetText(pw) })
	tapButton(t, app, "Unlock")
	var work string
	waitFor(t, func() bool {
		uiDoWait(func() {
			for w := range app.vaults {
				if app.panels[0].tab().path == vfs.FromOS(w) {
					work = w
				}
			}
		})
		return work != ""
	})
	if !strings.HasPrefix(work, os.Getenv("XDG_RUNTIME_DIR")) && !strings.HasPrefix(work, os.TempDir()) {
		t.Errorf("working folder %s", work)
	}
	put(t, filepath.Join(work, "note.txt"), []byte("private"))
	uiDoWait(func() { app.runAction("vault") }) // in the working folder: locks
	waitFor(t, func() bool {
		ok := false
		uiDoWait(func() { ok = len(app.vaults) == 0 && app.panels[0].tab().path == vfs.FromOS(dir) })
		return ok
	})
	if _, err := os.Stat(work); err == nil {
		t.Error("the working folder is still there")
	}
	b, err := os.ReadFile(filepath.Join(safe, "note.txt.age"))
	if err != nil || strings.Contains(string(b), "private") {
		t.Errorf("%v", err)
	}
	// the wrong password is told
	cursorWhenListed(t, app.panels[0], "Safe")
	uiDoWait(func() { app.runAction("vault") })
	waitFor(t, func() bool { es = overlayEntries(app); return len(es) == 1 })
	uiDoWait(func() { es[0].SetText("not the password") })
	tapButton(t, app, "Unlock")
	waitFor(t, func() bool { return strings.Contains(overlayText(app), "Wrong password for this vault.") })
}

package ui

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// A file goes into quarantine after asking, is listed, and comes back.
func TestQuarantineView(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "sample.exe")
	put(t, p, []byte("MZ pretend sample"))
	app := duApp(t, dir)
	if !strings.HasPrefix(app.quarantineStore().Dir, os.TempDir()) {
		t.Fatal("quarantine outside the test's config folder")
	}
	cursorOn(t, app.panels[0], "sample.exe")
	uiDoWait(func() { app.runAction("quarantine_add") })
	tapButton(t, app, "Quarantine")
	waitFor(t, func() bool { _, err := os.Stat(p); return os.IsNotExist(err) })
	uiDoWait(func() { app.runAction("quarantine") })
	var v *quarantineView
	uiDoWait(func() { v, _ = app.panels[1].doc.owner.(*quarantineView) })
	if v == nil || len(v.items) != 1 || v.items[0].Original != p {
		t.Fatalf("%+v", v)
	}
	uiDoWait(func() { v.restore() })
	tapButton(t, app, "Restore")
	waitFor(t, func() bool { b, _ := os.ReadFile(p); return string(b) == "MZ pretend sample" })
	uiDoWait(func() {
		if len(v.items) != 0 {
			t.Errorf("%+v", v.items)
		}
	})
}

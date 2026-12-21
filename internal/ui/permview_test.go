//go:build !windows

package ui

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"twinfm/internal/permaudit"
)

// A readable credential file is found and fixed after asking.
func TestPermAuditView(t *testing.T) {
	if os.Getuid() == 0 {
		t.Skip("root")
	}
	home := t.TempDir()
	netrc := filepath.Join(home, ".netrc")
	os.WriteFile(netrc, []byte("machine example.invalid login a password b\n"), 0o644)
	os.Chmod(netrc, 0o644)
	old := permEnv
	defer func() { permEnv = old }()
	permEnv = func() permaudit.Env { return permaudit.Env{Home: home, Path: "/usr/bin"} }
	app := duApp(t, t.TempDir())
	uiDoWait(func() { app.runAction("permaudit") })
	var v *permView
	waitFor(t, func() bool {
		ok := false
		uiDoWait(func() {
			v = app.panels[1].doc.owner.(*permView)
			ok = len(v.finds) == 1
		})
		return ok
	})
	uiDoWait(func() {
		if v.finds[0].Path != netrc || !strings.Contains(v.summary.Text, "1 serious") {
			t.Errorf("%+v %q", v.finds, v.summary.Text)
		}
		v.fix()
	})
	tapButton(t, app, "Change")
	waitFor(t, func() bool {
		info, _ := os.Stat(netrc)
		return info.Mode().Perm() == 0o600
	})
	waitFor(t, func() bool {
		ok := false
		uiDoWait(func() { ok = len(v.finds) == 0 })
		return ok
	})
}

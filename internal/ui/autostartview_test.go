//go:build !windows

package ui

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"twinfm/internal/autostart"
)

// The entries with hints come first; the system's own are hidden until
// asked; Enter shows the file in the panel.
func TestAutostartView(t *testing.T) {
	root, home := t.TempDir(), t.TempDir()
	put(t, filepath.Join(root, "etc/xdg/autostart/keyring.desktop"), []byte("[Desktop Entry]\nName=Keyring\nExec=keyringd\n"))
	put(t, filepath.Join(home, ".config/autostart/a.desktop"), []byte("[Desktop Entry]\nName=Agent\nExec=agent\n"))
	put(t, filepath.Join(home, ".config/autostart/z.desktop"), []byte("[Desktop Entry]\nName=Zz\nExec=/tmp/zz\n"))
	long := time.Now().Add(-60 * 24 * time.Hour)
	for _, p := range []string{filepath.Join(root, "etc/xdg/autostart/keyring.desktop"), filepath.Join(home, ".config/autostart/a.desktop"), filepath.Join(home, ".config/autostart/z.desktop")} {
		os.Chtimes(p, long, long)
	}
	old := autostartEnv
	defer func() { autostartEnv = old }()
	autostartEnv = func() autostart.Env { return autostart.Env{Home: home, Root: root} }
	app := duApp(t, t.TempDir())
	uiDoWait(func() { app.runAction("autostart") })
	var v *autostartView
	uiDoWait(func() {
		v = app.panels[1].doc.owner.(*autostartView)
		if len(v.all) != 3 || len(v.shown) != 2 {
			t.Fatalf("all %d shown %d", len(v.all), len(v.shown))
		}
		if v.shown[0].Name != "Zz" {
			t.Errorf("first %q", v.shown[0].Name)
		}
		if !strings.Contains(v.summary.Text, "3 entries, 1 worth a look") || !strings.Contains(v.summary.Text, "1 that came with the system are hidden") {
			t.Errorf("summary %q", v.summary.Text)
		}
		v.onlyOwn.SetChecked(false)
		if len(v.shown) != 3 {
			t.Errorf("shown %d", len(v.shown))
		}
		v.sel = 0
		v.reveal()
	})
	waitFor(t, func() bool {
		ok := false
		uiDoWait(func() {
			tb := app.panels[0].tab()
			if e, has := tb.current(); has && !tb.loading {
				ok = e.Name == "z.desktop"
			}
		})
		return ok
	})
}

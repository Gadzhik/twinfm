package ui

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"twinfm/internal/backup"
)

// A restic repository opened from its folder: the password is asked, the
// snapshots listed, one opened read-only in the panel; a wrong password
// says so. Needs restic (TWINFM_RESTIC or PATH).
func TestBackupsWindow(t *testing.T) {
	bin := os.Getenv("TWINFM_RESTIC")
	if bin == "" {
		bin = backup.Find()
	}
	if bin == "" {
		t.Skip("restic is not installed")
	}
	src, repo := t.TempDir(), filepath.Join(t.TempDir(), "repo")
	put(t, filepath.Join(src, "notes.txt"), []byte("kept"))
	for _, args := range [][]string{{"init"}, {"backup", src}} {
		c := exec.Command(bin, append([]string{"-r", repo}, args...)...)
		c.Env = append(os.Environ(), "RESTIC_PASSWORD=secret pw 42")
		if out, err := c.CombinedOutput(); err != nil {
			t.Fatalf("%v %s", err, out)
		}
	}
	app := duApp(t, repo)
	app.cfg.ResticPath = bin
	open := func(pw string) {
		uiDoWait(func() { app.runAction("backups") })
		var es []*dlgEntry
		waitFor(t, func() bool { es = overlayEntries(app); return len(es) == 1 })
		uiDoWait(func() { es[0].SetText(pw) })
		tapButton(t, app, "Open")
	}
	open("wrong")
	waitFor(t, func() bool { return strings.Contains(overlayText(app), "Wrong password for this repository.") })
	tapButton(t, app, "OK")
	open("secret pw 42")
	var v *snapshotsView
	waitFor(t, func() bool {
		uiDoWait(func() {
			if d := app.panels[1].doc; d != nil {
				v, _ = d.owner.(*snapshotsView)
			}
		})
		return v != nil
	})
	uiDoWait(func() {
		if len(v.snaps) != 1 || v.r.Repo != repo {
			t.Fatalf("%+v %s", v.snaps, v.r.Repo)
		}
		if len(app.cfg.ResticRepos) != 1 || app.cfg.ResticRepos[0] != repo {
			t.Errorf("remembered %v", app.cfg.ResticRepos)
		}
		v.open()
	})
	waitFor(t, func() bool {
		ok := false
		uiDoWait(func() {
			tb := app.panels[0].tab()
			if _, is := tb.fs.(*backup.SnapshotFS); is && !tb.loading {
				for _, e := range tb.items {
					ok = ok || e.Name == "notes.txt"
				}
			}
		})
		return ok
	})
	var b []byte
	uiDoWait(func() { b, _ = json.Marshal(app.cfg) })
	if strings.Contains(string(b), "secret pw 42") {
		t.Error("the password was saved")
	}
}

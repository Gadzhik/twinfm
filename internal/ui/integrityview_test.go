package ui

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"fyne.io/fyne/v2"

	"twinfm/internal/integrity"
)

// A snapshot, then changes: the check lists them; accepting takes a new
// snapshot; the daily check tells of changes by itself.
func TestIntegrityView(t *testing.T) {
	dir := t.TempDir()
	put(t, filepath.Join(dir, "a.conf"), []byte("a=1"))
	put(t, filepath.Join(dir, "b.conf"), []byte("b=1"))
	app := duApp(t, dir)
	uiDoWait(func() { app.runAction("integrity") })
	var v *integrityView
	uiDoWait(func() {
		v = app.panels[1].doc.owner.(*integrityView)
		if v.base != nil {
			t.Fatal("a snapshot already")
		}
		v.frame.onRune('s') // S takes the snapshot
	})
	waitFor(t, func() bool {
		ok := false
		uiDoWait(func() { ok = v.base != nil && !v.busy })
		return ok
	})
	if b, err := app.integrityStore().Load(dir); err != nil || len(b.Items) != 2 || !b.Daily {
		t.Fatalf("%+v %v", b, err)
	}
	put(t, filepath.Join(dir, "a.conf"), []byte("a=2, longer"))
	os.Remove(filepath.Join(dir, "b.conf"))
	put(t, filepath.Join(dir, "c.sh"), []byte("#!/bin/sh"))
	uiDoWait(func() { v.key(&fyne.KeyEvent{Name: fyne.KeyF5}) }) // F5 checks
	waitFor(t, func() bool {
		ok := false
		uiDoWait(func() { ok = !v.busy && len(v.changes) == 3 })
		return ok
	})
	uiDoWait(func() {
		var lines []string
		for _, c := range v.changes {
			lines = append(lines, changeText(c))
		}
		got := strings.Join(lines, "\n")
		for _, want := range []string{"a.conf   —   contents changed (3 B → 11 B)", "b.conf   —   file removed", "c.sh   —   new file"} {
			if !strings.Contains(got, want) {
				t.Errorf("no %q in\n%s", want, got)
			}
		}
		if !strings.Contains(v.summary.Text, "1 added, 1 removed, 1 changed") {
			t.Errorf("summary %q", v.summary.Text)
		}
		v.frame.onRune('S') // accept
	})
	waitFor(t, func() bool {
		b, err := app.integrityStore().Load(dir)
		return err == nil && len(b.Items) == 2 && b.Items["c.sh"].Kind == "f"
	})
	// the daily check: the snapshot is old, the folder changed
	b, _ := app.integrityStore().Load(dir)
	b.Checked = time.Now().Add(-48 * time.Hour)
	app.integrityStore().Save(b)
	put(t, filepath.Join(dir, "d.txt"), []byte("d"))
	app.checkDailyIntegrity(time.Now())
	waitFor(t, func() bool {
		s := ""
		uiDoWait(func() { s = app.panels[0].status.Text + app.panels[1].status.Text })
		return strings.Contains(s, "1 change since the snapshot")
	})
	// not again within the day
	b, _ = app.integrityStore().Load(dir)
	if time.Since(b.Checked) > time.Minute {
		t.Error("checked time not saved")
	}
	if _, ok := b.Items["d.txt"]; ok {
		t.Error("the daily check accepted the change")
	}
	_ = integrity.Added
}

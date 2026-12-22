package ui

import (
	"crypto/rand"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/widget"

	"twinfm/internal/decoy"
	"twinfm/internal/vfs"
)

func listRows(app *App, p int) string {
	var s []string
	uiDoWait(func() {
		l := app.panels[p].doc.owner.(*docList)
		for i := 0; i < l.Length(); i++ {
			o := l.CreateItem()
			l.UpdateItem(i, o)
			s = append(s, o.(*widget.Label).Text)
		}
	})
	return strings.Join(s, "\n")
}

func TestDecoys(t *testing.T) {
	dir := t.TempDir()
	os.MkdirAll(filepath.Join(dir, "docs"), 0o755)
	app := duApp(t, dir)
	uiDoWait(func() { app.panels[0].navigate(app.local, vfs.FromOS(filepath.Join(dir, "docs")), nil, "") })
	waitFor(t, func() bool { d, ok := app.panels[0].currentDirLocal(); return ok && d == filepath.Join(dir, "docs") })
	uiDoWait(func() { app.runAction("decoys") })
	waitFor(t, func() bool { return strings.Contains(docText(app), "No decoy files yet") })
	uiDoWait(func() { app.panels[1].doc.onKey(&fyne.KeyEvent{Name: fyne.KeyInsert}) })
	waitFor(t, func() bool { return len(app.decoyStore().All()) == 4 })
	for _, k := range decoy.Kinds {
		if _, err := os.Stat(filepath.Join(dir, "docs", decoy.Names[k])); err != nil {
			t.Error(err)
		}
	}
	if rows := listRows(app, 1); strings.Count(rows, "is as it was made") != 4 {
		t.Error(rows)
	}
	// placing again makes none
	uiDoWait(func() { app.panels[1].doc.onKey(&fyne.KeyEvent{Name: fyne.KeyInsert}) })
	if n := len(app.decoyStore().All()); n != 4 {
		t.Error(n)
	}
}

func TestDecoyAlarm(t *testing.T) {
	dir := t.TempDir()
	app := duApp(t, dir)
	d, err := decoy.Make(dir, decoy.Names[".txt"])
	if err != nil {
		t.Fatal(err)
	}
	app.decoyStore().Add(d)
	rnd := make([]byte, 4096)
	rand.Read(rnd)
	os.WriteFile(d.Path, rnd, 0o644)
	r := decoy.Check(d)
	uiDoWait(func() {
		app.decoyAlarm([]decoy.Result{r}, nil, []decoy.Writer{{PID: 4242, Name: "encryptor", Bytes: 50 << 20}})
	})
	rows := listRows(app, 1)
	for _, w := range []string{"✗  " + d.Path + " was overwritten with data that looks encrypted", "Programs that wrote most in the last seconds", "4242  encryptor  · 50.0 MB"} {
		if !strings.Contains(rows, w) {
			t.Errorf("no %q in\n%s", w, rows)
		}
	}
	// R writes the decoy again and keeps the changed file aside: at once,
	// the touched decoy is selected when the alarm opens
	uiDoWait(func() { app.panels[1].doc.onRune('r') })
	if decoy.Check(app.decoyStore().All()[0]).State != decoy.OK {
		t.Error("not restored")
	}
	if b, _ := os.ReadFile(d.Path + ".changed"); len(b) != len(rnd) {
		t.Error("changed file not kept")
	}
	if !strings.Contains(listRows(app, 1), "is as it was made") {
		t.Error(listRows(app, 1))
	}
}

func TestDecoyWatchAlarms(t *testing.T) {
	old := decoyPoll
	decoyPoll = time.Hour
	t.Cleanup(func() { decoyPoll = old })
	dir := t.TempDir()
	app := duApp(t, dir)
	d, _ := decoy.Make(dir, decoy.Names[".txt"])
	app.decoyStore().Add(d)
	go app.watchDecoys()
	time.Sleep(300 * time.Millisecond)
	os.Remove(d.Path)
	waitFor(t, func() bool { return app.panels[1].doc != nil && strings.Contains(docText(app), "Decoy alarm") })
	if !strings.Contains(listRows(app, 1), d.Path+" was deleted") {
		t.Error(listRows(app, 1))
	}
}

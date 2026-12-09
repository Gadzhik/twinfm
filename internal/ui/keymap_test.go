package ui

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/test"

	"twinfm/internal/config"
	"twinfm/internal/vfs"
)

func TestNormalizeKey(t *testing.T) {
	cases := map[string]string{"shift+ctrl+t": "Ctrl+Shift+T", "F5": "F5", "alt+Return": "Alt+Return",
		"Ctrl+.": "Ctrl+.", "ctrl+alt+shift+x": "Ctrl+Alt+Shift+X", "": ""}
	for in, want := range cases {
		if got := normalizeKey(in); got != want {
			t.Errorf("normalizeKey(%q)=%q want %q", in, got, want)
		}
	}
}

func TestRebindAndUserCommand(t *testing.T) {
	fa := test.NewTempApp(t)
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, "it's.txt"), []byte("x"), 0o644)
	cfg := config.LoadFrom(filepath.Join(t.TempDir(), "c.json"))
	root := vfs.FromOS(dir)
	cfg.Left = config.PanelState{Tabs: []config.TabState{{Path: root}}}
	cfg.Right = config.PanelState{Tabs: []config.TabState{{Path: root}}}
	var a *App
	fyne.DoAndWait(func() { a = newApp(fa, cfg); a.win.Show(); a.panels[0].focus() })
	waitLoaded(t, a.panels[0])

	// default binding
	if a.bindings["Ctrl+G"] != "thumbs" || a.bindings["F5"] != "copy" {
		t.Fatalf("defaults missing: %v %v", a.bindings["Ctrl+G"], a.bindings["F5"])
	}
	// rebind thumbs to F5: F5 must leave "copy"
	fyne.DoAndWait(func() { a.setKeys("thumbs", []string{"F5"}) })
	if a.bindings["F5"] != "thumbs" || len(a.keysFor("copy")) != 0 {
		t.Fatalf("rebind failed: F5=%s copy=%v", a.bindings["F5"], a.keysFor("copy"))
	}
	if _, ok := a.bindings["Ctrl+G"]; ok {
		t.Fatal("old key still bound")
	}
	key(a, fyne.KeyF5) // plain F-key goes through dispatch
	if !a.panels[0].tab().thumbs {
		t.Fatal("F5 did not run the rebound action")
	}
	// back to default
	fyne.DoAndWait(func() {
		delete(a.cfg.Hotkeys, "thumbs")
		delete(a.cfg.Hotkeys, "copy")
		a.applyKeyChanges()
	})
	if a.bindings["F5"] != "copy" || a.bindings["Ctrl+G"] != "thumbs" {
		t.Fatal("defaults not restored")
	}

	// placeholders, with shell quoting of a quote in the name
	var cmd string
	fyne.DoAndWait(func() {
		p := a.panels[0]
		for i, it := range p.tab().items {
			if it.Name == "it's.txt" {
				p.setCursor(i)
			}
		}
		var err error
		cmd, _, err = a.expandCommand("ls %p && cat %f # %n 100%%")
		if err != nil {
			t.Fatal(err)
		}
	})
	wantName, wantDir := `'it'\''s.txt'`, "'"+dir+"'"
	if runtime.GOOS == "windows" { // cmd.exe: double quotes; ' needs no escaping
		wantName, wantDir = `"it's.txt"`, `"`+dir+`"`
	}
	if !strings.Contains(cmd, wantName) || !strings.HasSuffix(cmd, "100%") || !strings.HasPrefix(cmd, "ls "+wantDir) {
		t.Fatalf("expanded: %s", cmd)
	}
	// user command bound to a key appears in bindings and menu
	fyne.DoAndWait(func() {
		a.cfg.UserCommands = []config.UserCommand{{Name: "Hello", Keys: "ctrl+alt+h", Command: "echo hi", Mode: "background"}}
		a.applyKeyChanges()
	})
	if a.bindings["Ctrl+Alt+H"] != "user:Hello" {
		t.Fatalf("user command not bound: %v", a.bindings["Ctrl+Alt+H"])
	}
}

package ui

import (
	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/driver/desktop"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"twinfm/internal/tasks"
)

func TestTasksPalette(t *testing.T) {
	dir := t.TempDir()
	os.MkdirAll(filepath.Join(dir, ".git"), 0o755)
	os.WriteFile(filepath.Join(dir, "Makefile"), []byte("build: ## compile\n\tgo build\nclean:\n\trm -rf bin\n"), 0o644)
	a := duApp(t, dir)
	titles := func() (s []string) {
		uiDoWait(func() {
			for _, it := range a.pal.items {
				s = append(s, it.title)
			}
		})
		return
	}
	uiDoWait(func() { a.showTasks() })
	if got := strings.Join(titles(), ","); got != "make: build,make: clean" {
		t.Fatalf("tasks %s", got)
	}
	uiDoWait(func() { a.pal.entry.SetText("!cle") })
	if got := titles(); len(got) == 0 || got[0] != "make: clean" { // "compile" fits "cle" too, lower
		t.Fatalf("filtered %v", got)
	}
	uiDoWait(func() { a.pal.close() })

	// a task's output goes to the other panel; it becomes the first in the list
	var lv *logView
	uiDoWait(func() {
		lv = a.runTask(tasks.Task{Source: "make", Name: "clean", Command: "echo cleaning && echo error: nothing to clean", Dir: dir}, false)
	})
	waitFor(t, func() bool {
		var text string
		uiDoWait(func() {
			for _, l := range lv.lines {
				text += l.text + "\n"
			}
		})
		return strings.Contains(text, "cleaning") && strings.Contains(text, "done in")
	})
	uiDoWait(func() {
		if lv.errs != 1 {
			t.Errorf("errors %d", lv.errs)
		}
		lv.frame.Close()
		a.showTasks()
	})
	if got := titles(); len(got) != 2 || got[0] != "make: clean" {
		t.Errorf("last task not first: %v", got)
	}
	uiDoWait(func() { a.pal.close() })
}

func TestTaskFails(t *testing.T) {
	dir := t.TempDir()
	a := duApp(t, dir)
	var lv *logView
	uiDoWait(func() { lv = a.runTask(tasks.Task{Source: "make", Name: "x", Command: "exit 3", Dir: dir}, false) })
	waitFor(t, func() bool {
		var last logLine
		uiDoWait(func() {
			if n := len(lv.lines); n > 0 {
				last = lv.lines[n-1]
			}
		})
		return strings.Contains(last.text, "failed: exit status 3") && last.level == logError
	})
	uiDoWait(func() { lv.frame.Close() })
}

func TestPaletteCtrlEnter(t *testing.T) {
	dir := t.TempDir()
	a := duApp(t, dir)
	ran := false
	uiDoWait(func() {
		a.showPalette()
		a.pal.items = []palItem{{title: "x", run: func(other bool) { ran = other }}}
		a.pal.sel = 0
		a.pal.entry.TypedShortcut(&desktop.CustomShortcut{KeyName: fyne.KeyReturn, Modifier: fyne.KeyModifierControl})
	})
	if !ran {
		t.Fatal("Ctrl+Enter did not run the item in the other place")
	}
}

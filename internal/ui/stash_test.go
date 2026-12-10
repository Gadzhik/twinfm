package ui

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"fyne.io/fyne/v2"

	"twinfm/internal/gitstat"
)

func TestStashView(t *testing.T) {
	if !gitstat.Available() {
		t.Skip("no git")
	}
	for k, v := range map[string]string{"GIT_CONFIG_GLOBAL": os.DevNull, "GIT_CONFIG_NOSYSTEM": "1", "GIT_AUTHOR_NAME": "t", "GIT_AUTHOR_EMAIL": "t@example.com",
		"GIT_COMMITTER_NAME": "t", "GIT_COMMITTER_EMAIL": "t@example.com"} {
		t.Setenv(k, v)
	}
	dir := t.TempDir()
	git := func(args ...string) {
		cmd := exec.Command("git", args...)
		cmd.Dir = dir
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v %s", args, err, out)
		}
	}
	git("init", "-q", "-b", "main")
	put(t, filepath.Join(dir, "a.txt"), []byte("one\n"))
	git("add", ".")
	git("commit", "-q", "-m", "add a")
	put(t, filepath.Join(dir, "a.txt"), []byte("two\n"))

	a := duApp(t, dir)
	var v *stashView
	uiDoWait(func() { a.runAction("git_stash") })
	uiDoWait(func() { v, _ = a.panels[1].doc.owner.(*stashView) })
	if v == nil || len(v.list) != 0 {
		t.Fatal("stash view")
	}
	// N: the dialog; Enter in its field stashes
	uiDoWait(func() { v.frame.onRune('n') })
	uiDoWait(func() {
		e, ok := a.win.Canvas().Focused().(*dlgEntry)
		if !ok {
			t.Fatal("message field not focused")
		}
		e.SetText("try something")
		e.onEnter()
	})
	if len(v.list) != 1 || !strings.Contains(v.list[0].Subject, "try something") {
		t.Fatalf("after stash: %+v", v.list)
	}
	if b, _ := os.ReadFile(filepath.Join(dir, "a.txt")); string(b) != "one\n" {
		t.Fatalf("file %q", b)
	}
	// P: back and gone from the list
	uiDoWait(func() { v.frame.onRune('p') })
	if b, _ := os.ReadFile(filepath.Join(dir, "a.txt")); string(b) != "two\n" || len(v.list) != 0 {
		t.Fatalf("after pop: %q, %d stashes", b, len(v.list))
	}
	uiDoWait(func() { v.key(&fyne.KeyEvent{Name: fyne.KeyEscape}) })
}

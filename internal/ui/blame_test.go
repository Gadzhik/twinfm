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

func TestBlameView(t *testing.T) {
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
	put(t, filepath.Join(dir, "a.txt"), []byte("one\ntwo\n"))
	git("commit", "-qam", "more a")
	put(t, filepath.Join(dir, "a.txt"), []byte("one\ntwo\nthree\n"))

	a := duApp(t, dir)
	cursorOn(t, a.panels[0], "a.txt")
	uiDoWait(func() { a.runAction("git_blame") })
	var b *blameView
	waitFor(t, func() bool {
		uiDoWait(func() {
			if d := a.panels[1].doc; d != nil {
				b, _ = d.owner.(*blameView)
			}
		})
		return b != nil
	})
	if len(b.lines) != 3 || b.lines[1].Summary != "more a" || !b.lines[2].Uncommitted() {
		t.Fatalf("lines %+v", b.lines)
	}
	// line 2: Enter shows the commit's change
	uiDoWait(func() { b.key(&fyne.KeyEvent{Name: fyne.KeyDown}) })
	if !strings.Contains(b.status.Text, "more a") {
		t.Errorf("status %q", b.status.Text)
	}
	uiDoWait(func() { b.key(&fyne.KeyEvent{Name: fyne.KeyReturn}) })
	var d *diffView
	waitFor(t, func() bool {
		uiDoWait(func() {
			for _, p := range a.panels {
				if p.doc != nil {
					if x, ok := p.doc.owner.(*diffView); ok {
						d = x
					}
				}
			}
		})
		return d != nil
	})
	uiDoWait(func() { d.frame.Close() })
	// Ctrl+I: the commit's patch and the lines around go to Claude
	var ask *askView
	uiDoWait(func() { ask = b.askClaude() })
	if ask == nil || !strings.Contains(ask.context, "+two") || !strings.Contains(ask.context, "> 2: two") {
		t.Fatalf("material %+v", ask)
	}
	uiDoWait(func() { ask.frame.Close() })
}

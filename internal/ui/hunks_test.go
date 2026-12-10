package ui

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"twinfm/internal/gitstat"
)

func TestGitHunks(t *testing.T) {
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
	f := filepath.Join(dir, "a.txt")
	put(t, f, []byte("1\n2\n3\n4\n5\n6\n7\n8\n9\n"))
	git("add", ".")
	git("commit", "-q", "-m", "start")
	put(t, f, []byte("1 new\n2\n3\n4\n5\n6\n7\n8\n9 new\n"))
	index := func() string {
		b, _, _ := gitstat.Show(context.Background(), dir, ":", f)
		return string(b)
	}

	a := duApp(t, dir)
	cursorOn(t, a.panels[0], "a.txt")
	current := func() *diffView {
		var d *diffView
		uiDoWait(func() {
			for _, p := range a.panels {
				if p.doc != nil {
					if x, ok := p.doc.owner.(*diffView); ok {
						d = x
					}
				}
			}
		})
		return d
	}
	// waits for a diff view other than old
	diffNow := func(old *diffView) *diffView {
		var d *diffView
		waitFor(t, func() bool { d = current(); return d != nil && d != old })
		return d
	}
	uiDoWait(func() { a.runAction("git_hunks") })
	d := diffNow(nil)
	if len(d.hunks) != 2 || d.l.index == nil {
		t.Fatalf("hunks %d", len(d.hunks))
	}
	// S on the first change stages only it
	uiDoWait(func() { d.goRow(d.hunks[0].row0); d.rune('s') })
	if got := index(); got != "1 new\n2\n3\n4\n5\n6\n7\n8\n9\n" {
		t.Fatalf("index %q", got)
	}
	if b, _ := os.ReadFile(f); string(b) != "1 new\n2\n3\n4\n5\n6\n7\n8\n9 new\n" {
		t.Fatalf("file %q", b)
	}
	if len(d.hunks) != 1 {
		t.Fatalf("left %d", len(d.hunks))
	}
	// I: the staged view; U takes it back out
	uiDoWait(func() { d.rune('i') })
	s := diffNow(d)
	if s.r.index == nil || len(s.hunks) != 1 {
		t.Fatalf("staged view: %d hunks", len(s.hunks))
	}
	uiDoWait(func() { s.goRow(s.hunks[0].row0); s.rune('u') })
	if got := index(); got != "1\n2\n3\n4\n5\n6\n7\n8\n9\n" {
		t.Fatalf("after unstage %q", got)
	}
	uiDoWait(func() { s.frame.Close() })

	// a new file: staged in part, then all of it unstaged leaves it untracked
	n := filepath.Join(dir, "n.txt")
	put(t, n, []byte("x\n"))
	uiDoWait(func() { a.panels[0].reload() })
	waitFor(t, func() bool {
		found := false
		uiDoWait(func() {
			for _, e := range a.panels[0].tab().items {
				found = found || e.Name == "n.txt"
			}
		})
		return found
	})
	cursorOn(t, a.panels[0], "n.txt")
	uiDoWait(func() { a.runAction("git_hunks") })
	d = diffNow(s)
	uiDoWait(func() { d.goRow(d.hunks[0].row0); d.rune('s'); d.rune('i') })
	s = diffNow(d)
	uiDoWait(func() { s.goRow(s.hunks[0].row0); s.rune('u') })
	if _, ok, _ := gitstat.Show(context.Background(), dir, ":", n); ok {
		t.Fatal("new file still in the index")
	}
}

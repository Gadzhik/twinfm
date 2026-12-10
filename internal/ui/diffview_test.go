package ui

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/driver/desktop"

	"twinfm/internal/diff"
	"twinfm/internal/gitstat"
)

// cursorOn puts p's cursor on the entry called name.
func cursorOn(t *testing.T, p *Panel, name string) {
	t.Helper()
	uiDoWait(func() {
		for i, e := range p.tab().items {
			if e.Name == name {
				p.setCursor(i)
				return
			}
		}
		t.Fatalf("no %s in %s", name, p.tab().path)
	})
}

func openDiff(t *testing.T, a *App, action string) *diffView {
	t.Helper()
	uiDoWait(func() { a.runAction(action) })
	var v *diffView
	waitFor(t, func() bool {
		uiDoWait(func() {
			for _, p := range a.panels {
				if p.doc != nil {
					if x, ok := p.doc.owner.(*diffView); ok {
						v = x
					}
				}
			}
		})
		return v != nil
	})
	return v
}

func TestCompareFiles(t *testing.T) {
	dir := t.TempDir()
	other := t.TempDir()
	put(t, filepath.Join(dir, "a.txt"), []byte("one\ntwo\nthree\nfour\nfive\n"))
	put(t, filepath.Join(other, "a.txt"), []byte("one\nTWO\nthree\nfour\nfive\nsix\n"))
	a := duApp(t, dir)
	l, r := a.panels[0], a.panels[1]
	uiDoWait(func() { r.navigate(r.tab().fs, filepath.ToSlash(other), nil, "") })
	waitLoaded(t, r)
	cursorOn(t, l, "a.txt")

	v := openDiff(t, a, "compare_files")
	uiDoWait(func() {
		if len(v.hunks) != 2 || v.cur != 1 {
			t.Fatalf("hunks %+v cur %d", v.hunks, v.cur)
		}
		if r := v.rows[1]; !r.pair || v.l.lines[r.la] != "two" || v.r.lines[r.lb] != "TWO" {
			t.Fatalf("row 1: %+v", r)
		}
		if s := v.spans(1); len(s[0]) != 1 || s[0][0] != (diff.Span{From: 0, To: 3}) {
			t.Errorf("inline %v", s)
		}
		if !strings.Contains(v.status.Text, "change 1 of 2") {
			t.Errorf("status %q", v.status.Text)
		}
	})
	// N goes to the next change; Alt+← copies it to the left side
	uiDoWait(func() { a.win.Canvas().Focused().(fyne.Focusable).TypedRune('n') })
	uiDoWait(func() {
		if v.curHunk() != 1 {
			t.Fatalf("cur hunk %d", v.curHunk())
		}
		v.frame.TypedShortcut(&desktop.CustomShortcut{KeyName: fyne.KeyLeft, Modifier: fyne.KeyModifierAlt})
		if len(v.hunks) != 1 || !v.l.dirty || !strings.HasPrefix(v.title.Text, "●") {
			t.Fatalf("after copy: %d hunks dirty %v %q", len(v.hunks), v.l.dirty, v.title.Text)
		}
		v.frame.TypedShortcut(&desktop.CustomShortcut{KeyName: fyne.KeyS, Modifier: fyne.KeyModifierControl})
	})
	if b, _ := os.ReadFile(filepath.Join(dir, "a.txt")); string(b) != "one\ntwo\nthree\nfour\nfive\nsix\n" {
		t.Fatalf("saved %q", b)
	}
	// identical after copying the other change too
	uiDoWait(func() {
		v.goRow(1)
		v.copyHunk(false)
		if len(v.hunks) != 0 || v.empty.Text != "The files are identical" {
			t.Fatalf("hunks %d %q", len(v.hunks), v.empty.Text)
		}
		// closing with unsaved changes asks first
		v.frame.Close()
		if v.frame.closed {
			t.Fatal("closed without asking")
		}
		v.l.dirty = false
		v.frame.Close()
		if !v.frame.closed {
			t.Fatal("not closed")
		}
	})
}

func TestGitPanel(t *testing.T) {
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
	put(t, filepath.Join(dir, "main.go"), []byte("package main\n\nfunc main() {}\n"))
	put(t, filepath.Join(dir, ".gitignore"), []byte("bin/\n"))
	git("add", ".")
	git("commit", "-q", "-m", "init")
	put(t, filepath.Join(dir, "main.go"), []byte("package main\n\nfunc main() { println(1) }\n"))
	put(t, filepath.Join(dir, "new.txt"), []byte("x\n"))
	put(t, filepath.Join(dir, "bin", "app"), []byte("x"))

	a := duApp(t, dir)
	l := a.panels[0]
	waitFor(t, func() bool {
		ok := false
		uiDoWait(func() { ok = l.tab().gitSt != nil })
		return ok
	})
	uiDoWait(func() {
		g := l.tab().git
		if g["main.go"] != gitstat.Modified || g["new.txt"] != gitstat.Untracked || g["bin"] != gitstat.Ignored {
			t.Errorf("states %v", g)
		}
		if s := l.status.Text; !strings.HasPrefix(s, "⎇ main ●2") {
			t.Errorf("status %q", s)
		}
	})
	// diff with HEAD
	cursorOn(t, l, "main.go")
	v := openDiff(t, a, "git_diff")
	uiDoWait(func() {
		if len(v.hunks) != 1 || v.l.writable || !strings.Contains(v.l.title, "@") {
			t.Errorf("git diff: %+v %q", v.hunks, v.l.title)
		}
		v.frame.Close()
	})
	// stage, then commit everything staged
	cursorOn(t, l, "main.go")
	uiDoWait(func() { a.runAction("git_stage") })
	waitFor(t, func() bool {
		ok := false
		uiDoWait(func() { ok = l.tab().git["main.go"] == gitstat.Staged })
		return ok
	})
	staged, _ := gitstat.StagedFiles(t.Context(), dir)
	if len(staged) != 1 {
		t.Fatalf("staged %v", staged)
	}
	sum, err := gitstat.Commit(t.Context(), dir, "print")
	if err != nil || !strings.HasSuffix(sum, "print") {
		t.Fatal(sum, err)
	}
	uiDoWait(func() { a.refreshBoth() })
	waitFor(t, func() bool {
		ok := false
		uiDoWait(func() { ok = l.tab().gitSt != nil && l.tab().gitSt.Changed == 1 })
		return ok
	})
	// hiding git status clears the colours
	uiDoWait(func() { a.runAction("git_toggle") })
	uiDoWait(func() {
		if l.tab().git != nil || strings.HasPrefix(l.status.Text, "⎇") {
			t.Errorf("still shown: %v %q", l.tab().git, l.status.Text)
		}
	})
}

func TestGitHistory(t *testing.T) {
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

	a := duApp(t, dir)
	l := a.panels[0]
	cursorOn(t, l, "a.txt")
	uiDoWait(func() { a.runAction("git_log") })
	var h *historyView
	waitFor(t, func() bool {
		uiDoWait(func() {
			if r := a.panels[1]; r.doc != nil {
				h, _ = r.doc.owner.(*historyView)
			}
		})
		return h != nil
	})
	uiDoWait(func() {
		if len(h.log) != 2 || h.log[0].Subject != "more a" || !strings.Contains(h.status.Text, "1 of 2") {
			t.Fatalf("log %+v %q", h.log, h.status.Text)
		}
	})
	// Enter: the diff of the newest commit adds one line
	key(a, fyne.KeyReturn)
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
	uiDoWait(func() {
		if len(d.hunks) != 1 || d.hunks[0].b1-d.hunks[0].b0 != 1 || d.r.writable || d.l.writable {
			t.Fatalf("commit diff %+v", d.hunks)
		}
		d.frame.Close()
	})
	// branches: create and come back
	uiDoWait(func() {
		if err := gitstat.NewBranch(t.Context(), dir, "topic"); err != nil {
			t.Fatal(err)
		}
	})
	bs, cur, _ := gitstat.Branches(t.Context(), dir)
	if cur != "topic" || len(bs) != 2 {
		t.Fatalf("%v %q", bs, cur)
	}
}

// The diff of the commit that added a file later renamed is labelled with
// the name the file had then.
func TestGitHistoryRenamedTitle(t *testing.T) {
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
	put(t, filepath.Join(dir, "old.txt"), []byte("one\n"))
	git("add", ".")
	git("commit", "-q", "-m", "add old")
	git("mv", "old.txt", "new.txt")
	git("commit", "-q", "-m", "rename")

	a := duApp(t, dir)
	cursorOn(t, a.panels[0], "new.txt")
	uiDoWait(func() { a.runAction("git_log") })
	var h *historyView
	waitFor(t, func() bool {
		uiDoWait(func() {
			if r := a.panels[1]; r.doc != nil {
				h, _ = r.doc.owner.(*historyView)
			}
		})
		return h != nil
	})
	uiDoWait(func() {
		if len(h.log) != 2 {
			t.Fatalf("log %+v", h.log)
		}
		h.goRow(1) // "add old"
	})
	key(a, fyne.KeyReturn)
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
	uiDoWait(func() {
		if !strings.HasPrefix(d.l.title, "old.txt") || !strings.HasPrefix(d.r.title, "old.txt @ ") {
			t.Errorf("titles %q | %q", d.l.title, d.r.title)
		}
		d.frame.Close()
	})
}

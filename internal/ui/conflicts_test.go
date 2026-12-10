package ui

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"twinfm/internal/ai"
	"twinfm/internal/ai/aitest"
	"twinfm/internal/gitstat"
)

func TestConflictView(t *testing.T) {
	if !gitstat.Available() {
		t.Skip("no git")
	}
	for k, v := range map[string]string{"GIT_CONFIG_GLOBAL": os.DevNull, "GIT_CONFIG_NOSYSTEM": "1", "GIT_AUTHOR_NAME": "t", "GIT_AUTHOR_EMAIL": "t@example.com",
		"GIT_COMMITTER_NAME": "t", "GIT_COMMITTER_EMAIL": "t@example.com", "ANTHROPIC_API_KEY": "test"} {
		t.Setenv(k, v)
	}
	srv := aitest.New(`{"resolution":"limit := 20 // both","explanation":"Ours raised the limit, theirs added a comment."}`)
	defer srv.Close()
	ai.TestOptions = srv.Options()
	defer func() { ai.TestOptions = nil }()

	dir := t.TempDir()
	git := func(ok bool, args ...string) {
		cmd := exec.Command("git", args...)
		cmd.Dir = dir
		if out, err := cmd.CombinedOutput(); (err == nil) != ok {
			t.Fatalf("git %v: %v %s", args, err, out)
		}
	}
	f := filepath.Join(dir, "a.go")
	git(true, "init", "-q", "-b", "main")
	git(true, "config", "merge.conflictStyle", "diff3")
	put(t, f, []byte("name := \"a\"\nx\nx\nx\nlimit := 10\n"))
	git(true, "add", ".")
	git(true, "commit", "-qm", "base")
	git(true, "checkout", "-qb", "topic")
	put(t, f, []byte("name := \"topic\"\nx\nx\nx\nlimit := 10 // why\n"))
	git(true, "commit", "-qam", "topic")
	git(true, "checkout", "-q", "main")
	put(t, f, []byte("name := \"main\"\nx\nx\nx\nlimit := 20\n"))
	git(true, "commit", "-qam", "main")
	git(false, "merge", "-q", "topic") // conflicts

	a := duApp(t, dir)
	a.cfg.AISendOK = true
	cursorOn(t, a.panels[0], "a.go")
	uiDoWait(func() { a.runAction("git_conflicts") })
	var v *conflictView
	uiDoWait(func() { v, _ = a.panels[1].doc.owner.(*conflictView) })
	if v == nil || len(v.cs) != 2 || !v.cs[0].HasBase || v.cs[0].OursLabel != "HEAD" || v.cs[0].TheirsLabel != "topic" {
		t.Fatalf("view %+v", v)
	}
	// T: theirs for the first, the view moves to the second
	uiDoWait(func() { v.rune('t') })
	if !v.cs[0].Resolved || v.cur != 1 {
		t.Fatalf("after T: cur %d", v.cur)
	}
	// Ctrl+I: Claude's resolution goes into the result
	uiDoWait(func() { v.askClaude() })
	waitFor(t, func() bool {
		ok := false
		uiDoWait(func() { ok = v.cs[1].Resolved })
		return ok
	})
	uiDoWait(func() {
		if v.result.Text != "limit := 20 // both" || !strings.Contains(v.info.Text, "raised the limit") {
			t.Fatalf("result %q, info %q", v.result.Text, v.info.Text)
		}
	})
	if reqs := srv.Requests(); len(reqs) != 1 || !strings.Contains(reqs[0].Text(), "<base>") || !strings.Contains(reqs[0].Text(), "limit := 10 // why") {
		t.Fatalf("request %v", reqs)
	}
	// typing in the result changes it
	uiDoWait(func() { v.result.SetText("limit := 20 // why") })
	uiDoWait(func() { v.save() })
	if b, _ := os.ReadFile(f); string(b) != "name := \"topic\"\nx\nx\nx\nlimit := 20 // why\n" {
		t.Fatalf("file %q", b)
	}
	st, _ := gitstat.Read(t.Context(), dir)
	if s := gitstat.Lookup(st.For(dir), "a.go"); s == gitstat.Conflict {
		t.Fatal("still a conflict after saving")
	}
	uiDoWait(func() { v.frame.Close() })
}

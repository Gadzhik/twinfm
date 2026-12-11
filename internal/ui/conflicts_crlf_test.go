package ui

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"twinfm/internal/gitstat"
)

// Resolving the conflicts of a CRLF file writes it back with CRLF.
func TestConflictViewCRLF(t *testing.T) {
	if !gitstat.Available() {
		t.Skip("no git")
	}
	for k, v := range map[string]string{"GIT_CONFIG_GLOBAL": os.DevNull, "GIT_CONFIG_NOSYSTEM": "1", "GIT_AUTHOR_NAME": "t", "GIT_AUTHOR_EMAIL": "t@example.com",
		"GIT_COMMITTER_NAME": "t", "GIT_COMMITTER_EMAIL": "t@example.com"} {
		t.Setenv(k, v)
	}
	crlf := func(s string) []byte { return []byte(strings.ReplaceAll(s, "\n", "\r\n")) }
	dir := t.TempDir()
	git := func(ok bool, args ...string) {
		cmd := exec.Command("git", args...)
		cmd.Dir = dir
		if out, err := cmd.CombinedOutput(); (err == nil) != ok {
			t.Fatalf("git %v: %v %s", args, err, out)
		}
	}
	f := filepath.Join(dir, "a.txt")
	git(true, "init", "-q", "-b", "main")
	git(true, "config", "core.autocrlf", "false")
	git(true, "config", "merge.conflictStyle", "diff3")
	put(t, f, crlf("name a\nx\nx\nx\nlimit 10\n"))
	git(true, "add", ".")
	git(true, "commit", "-qm", "base")
	git(true, "checkout", "-qb", "topic")
	put(t, f, crlf("name topic\nx\nx\nx\nlimit 10 why\n"))
	git(true, "commit", "-qam", "topic")
	git(true, "checkout", "-q", "main")
	put(t, f, crlf("name main\nx\nx\nx\nlimit 20\n"))
	git(true, "commit", "-qam", "main")
	git(false, "merge", "-q", "topic")

	a := duApp(t, dir)
	cursorOn(t, a.panels[0], "a.txt")
	uiDoWait(func() { a.runAction("git_conflicts") })
	var v *conflictView
	uiDoWait(func() { v, _ = a.panels[1].doc.owner.(*conflictView) })
	if v == nil || len(v.cs) != 2 {
		t.Fatalf("view %+v", v)
	}
	uiDoWait(func() { v.rune('t') }) // theirs, then ours
	uiDoWait(func() { v.rune('o') })
	uiDoWait(func() { v.save() })
	if b, _ := os.ReadFile(f); string(b) != string(crlf("name topic\nx\nx\nx\nlimit 20\n")) {
		t.Fatalf("file %q", b)
	}
	uiDoWait(func() { v.frame.Close() })
}

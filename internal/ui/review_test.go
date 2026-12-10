package ui

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"twinfm/internal/gitstat"
)

func TestDiffUnified(t *testing.T) {
	a := duApp(t, t.TempDir())
	var lines []string
	for i := 1; i <= 20; i++ {
		lines = append(lines, "l"+string(rune('a'+i-1)))
	}
	left := strings.Join(lines, "\n") + "\n"
	lines[1] = "CHANGED" // near the start
	lines[3] = "ALSO"    // close: same block
	lines[17] = "LATE"   // far: a block of its own
	right := strings.Join(lines, "\n") + "\n"
	var v *diffView
	uiDoWait(func() {
		v = a.showDiff(diffSource{title: "old", data: []byte(left)}, diffSource{title: "new", data: []byte(right)})
	})
	got := v.unified()
	want := `--- old
+++ new
@@ -1,7 +1,7 @@
 la
-lb
+CHANGED
 lc
-ld
+ALSO
 le
 lf
 lg
@@ -15,6 +15,6 @@
 lo
 lp
 lq
-lr
+LATE
 ls
 lt
`
	if got != want {
		t.Fatalf("got\n%s", got)
	}
	var ask *askView
	uiDoWait(func() { ask = v.review() })
	if ask == nil || !strings.Contains(ask.context, "+LATE") || !strings.Contains(ask.input.Text, "Review this change") {
		t.Fatalf("review %+v", ask)
	}
	uiDoWait(func() { ask.frame.Close(); v.frame.forceClose() })
}

func TestGitReview(t *testing.T) {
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
	put(t, filepath.Join(dir, "a.go"), []byte("x := 1\n"))
	git("add", ".")
	git("commit", "-qm", "a")
	put(t, filepath.Join(dir, "a.go"), []byte("x := 2\n"))
	a := duApp(t, dir)
	askNow := func() *askView {
		var v *askView
		waitFor(t, func() bool {
			uiDoWait(func() {
				for _, p := range a.panels {
					if p.doc != nil {
						if x, ok := p.doc.owner.(*askView); ok {
							v = x
						}
					}
				}
			})
			return v != nil
		})
		return v
	}
	// nothing staged: every change
	uiDoWait(func() { a.runAction("git_review") })
	v := askNow()
	if !strings.Contains(v.context, "+x := 2") || v.what != "every change not committed yet" {
		t.Fatalf("%q %q", v.context, v.what)
	}
	uiDoWait(func() { v.frame.Close() })
	// staged: only those
	put(t, filepath.Join(dir, "b.go"), []byte("y\n"))
	git("add", "b.go")
	uiDoWait(func() { a.runAction("git_review") })
	v = askNow()
	if !strings.Contains(v.context, "+y") || strings.Contains(v.context, "x := 2") || v.what != "the staged changes" {
		t.Fatalf("staged: %q %q", v.context, v.what)
	}
}

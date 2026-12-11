package ui

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"twinfm/internal/gitstat"
)

// Staging one change of a CRLF file keeps its line ends: CRLF in the index
// when the file is stored with them, LF when core.autocrlf converts; the
// file itself is never touched.
func TestGitHunksCRLF(t *testing.T) {
	if !gitstat.Available() {
		t.Skip("no git")
	}
	for k, v := range map[string]string{"GIT_CONFIG_GLOBAL": os.DevNull, "GIT_CONFIG_NOSYSTEM": "1", "GIT_AUTHOR_NAME": "t", "GIT_AUTHOR_EMAIL": "t@example.com",
		"GIT_COMMITTER_NAME": "t", "GIT_COMMITTER_EMAIL": "t@example.com"} {
		t.Setenv(k, v)
	}
	crlf := func(s string) string { return strings.ReplaceAll(s, "\n", "\r\n") }
	for _, autocrlf := range []string{"false", "true"} {
		t.Run("autocrlf="+autocrlf, func(t *testing.T) {
			dir := t.TempDir()
			git := func(args ...string) {
				cmd := exec.Command("git", args...)
				cmd.Dir = dir
				if out, err := cmd.CombinedOutput(); err != nil {
					t.Fatalf("git %v: %v %s", args, err, out)
				}
			}
			git("init", "-q", "-b", "main")
			git("config", "core.autocrlf", autocrlf)
			f := filepath.Join(dir, "a.txt")
			put(t, f, []byte(crlf("1\n2\n3\n4\n5\n6\n7\n8\n9\n")))
			git("add", ".")
			git("commit", "-q", "-m", "start")
			edited := crlf("1 new\n2\n3\n4\n5\n6\n7\n8\n9 new\n")
			put(t, f, []byte(edited))

			a := duApp(t, dir)
			cursorOn(t, a.panels[0], "a.txt")
			uiDoWait(func() { a.runAction("git_hunks") })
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
			if len(d.hunks) != 2 {
				t.Fatalf("hunks %d", len(d.hunks))
			}
			uiDoWait(func() { d.goRow(d.hunks[0].row0); d.rune('s') })
			b, _, _ := gitstat.Show(context.Background(), dir, ":", f)
			want := "1 new\n2\n3\n4\n5\n6\n7\n8\n9\n"
			if autocrlf == "false" {
				want = crlf(want)
			}
			if string(b) != want {
				t.Errorf("index %q, want %q", b, want)
			}
			if got, _ := os.ReadFile(f); string(got) != edited {
				t.Errorf("file %q", got)
			}
		})
	}
}

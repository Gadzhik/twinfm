package ui

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"twinfm/internal/gitstat"
)

// Without a git identity the commit dialog asks for one; committing with
// it empty says so and brings the dialog back with the message kept.
func TestCommitAsksForAuthor(t *testing.T) {
	if !gitstat.Available() {
		t.Skip("no git")
	}
	home := t.TempDir()
	for k, v := range map[string]string{"GIT_CONFIG_GLOBAL": os.DevNull, "GIT_CONFIG_NOSYSTEM": "1", "HOME": home, "USERPROFILE": home,
		// no name made up from the login and the host name
		"GIT_CONFIG_COUNT": "1", "GIT_CONFIG_KEY_0": "user.useConfigOnly", "GIT_CONFIG_VALUE_0": "true"} {
		t.Setenv(k, v)
	}
	for _, k := range []string{"GIT_AUTHOR_NAME", "GIT_AUTHOR_EMAIL", "GIT_COMMITTER_NAME", "GIT_COMMITTER_EMAIL", "EMAIL"} {
		t.Setenv(k, "")
		os.Unsetenv(k)
	}
	dir := t.TempDir()
	git := func(args ...string) string {
		cmd := exec.Command("git", args...)
		cmd.Dir = dir
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %v %s", args, err, out)
		}
		return string(out)
	}
	git("init", "-q", "-b", "main")
	put(t, filepath.Join(dir, "a.txt"), []byte("a\n"))
	git("add", ".")
	if gitstat.HasIdentity(t.Context(), dir) {
		t.Skip("git finds an identity here")
	}

	a := duApp(t, dir)
	uiDoWait(func() { a.gitCommit() })
	var es []*dlgEntry
	waitFor(t, func() bool { es = overlayEntries(a); return len(es) == 3 }) // message, name, e-mail
	uiDoWait(func() { es[0].SetText("First commit"); es[0].ctrlEnter() })
	tapButton(t, a, "OK") // "Enter the author's name and e-mail first."
	waitFor(t, func() bool { es = overlayEntries(a); return len(es) == 3 })
	uiDoWait(func() {
		if es[0].Text != "First commit" {
			t.Errorf("message lost: %q", es[0].Text)
		}
		es[1].SetText("Test User")
		es[2].SetText("test@example.com")
		es[2].onEnter()
	})
	waitFor(t, func() bool {
		cmd := exec.Command("git", "log", "-1", "--format=%an <%ae> %s")
		cmd.Dir = dir
		out, _ := cmd.Output()
		return strings.TrimSpace(string(out)) == "Test User <test@example.com> First commit"
	})
	if got := strings.TrimSpace(git("config", "--local", "user.name")); got != "Test User" {
		t.Errorf("local user.name %q", got)
	}
}

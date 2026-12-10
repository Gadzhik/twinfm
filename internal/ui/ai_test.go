package ui

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"fyne.io/fyne/v2/widget"
	"github.com/zalando/go-keyring"

	"twinfm/internal/ai"
	"twinfm/internal/ai/aitest"
	"twinfm/internal/gitstat"
)

func TestAICommitMessage(t *testing.T) {
	if !gitstat.Available() {
		t.Skip("no git")
	}
	for k, v := range map[string]string{"GIT_CONFIG_GLOBAL": os.DevNull, "GIT_CONFIG_NOSYSTEM": "1", "GIT_AUTHOR_NAME": "t", "GIT_AUTHOR_EMAIL": "t@example.com",
		"GIT_COMMITTER_NAME": "t", "GIT_COMMITTER_EMAIL": "t@example.com", "ANTHROPIC_API_KEY": "test"} {
		t.Setenv(k, v)
	}
	srv := aitest.New("Print a greeting at start\n\nmain now says hello.")
	defer srv.Close()
	ai.TestOptions = srv.Options()
	defer func() { ai.TestOptions = nil }()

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
	git("add", ".")
	git("commit", "-q", "-m", "Start the aurora tool")
	put(t, filepath.Join(dir, "main.go"), []byte("package main\n\nfunc main() { println(\"hello\") }\n"))
	git("add", "main.go")

	a := duApp(t, dir)
	st, err := gitstat.Read(context.Background(), dir)
	if err != nil {
		t.Fatal(err)
	}
	var msg *dlgEntry
	var btn *widget.Button
	var note *widget.Label
	uiDoWait(func() {
		msg = newDlgEntry()
		msg.SetText("say hello")
		btn = widget.NewButton("", nil)
		note = widget.NewLabel("")
	})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	// first: the user is asked before anything is sent, and can say no
	uiDoWait(func() { a.aiCommitMessage(ctx, st, false, msg, btn, note) })
	waitFor(t, func() bool {
		var n int
		uiDoWait(func() { n = len(a.win.Canvas().Overlays().List()) })
		return n == 1
	})
	uiDoWait(func() { dismissTop(a.win) })
	waitFor(t, func() bool {
		var off bool
		uiDoWait(func() { off = btn.Disabled() })
		return !off
	})
	if n := len(srv.Requests()); n != 0 {
		t.Fatalf("%d requests sent without consent", n)
	}

	// with consent the message streams into the field
	a.cfg.AISendOK = true
	uiDoWait(func() { a.aiCommitMessage(ctx, st, false, msg, btn, note) })
	waitFor(t, func() bool {
		var txt string
		var off bool
		uiDoWait(func() { txt, off = msg.Text, btn.Disabled() })
		return txt == "Print a greeting at start\n\nmain now says hello." && !off
	})
	req := srv.Requests()[0].Text()
	for _, want := range []string{"println(\"hello\")", "Start the aurora tool", "say hello", "Branch: main"} {
		if !strings.Contains(req, want) {
			t.Errorf("request lacks %q:\n%s", want, req)
		}
	}
	if sys, _ := srv.Requests()[0].Body["system"].([]any); len(sys) != 1 {
		t.Errorf("system %v", srv.Requests()[0].Body["system"])
	}
}

func TestAICredentials(t *testing.T) {
	t.Setenv("ANTHROPIC_API_KEY", "")
	t.Setenv("ANTHROPIC_AUTH_TOKEN", "")
	t.Setenv("HOME", t.TempDir())
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	t.Setenv("APPDATA", t.TempDir())
	keyring.MockInit()
	if aiCredentials() {
		t.Fatal("credentials found in an empty home")
	}
	if err := keyring.Set(keyringService, keyringUser, "sk-ant-x"); err != nil {
		t.Fatal(err)
	}
	if !aiCredentials() || aiStoredKey() != "sk-ant-x" {
		t.Fatal("stored key not found")
	}
	keyring.Delete(keyringService, keyringUser)
	os.MkdirAll(filepath.Join(os.Getenv("HOME"), ".config", "anthropic"), 0o700)
	if !aiCredentials() {
		t.Fatal("ant profile not seen")
	}
}

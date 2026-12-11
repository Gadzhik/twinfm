package ui

import (
	"context"
	"fmt"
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
	"twinfm/internal/ops"
	"twinfm/internal/vfs"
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
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home) // the home on Windows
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
	os.MkdirAll(filepath.Join(home, ".config", "anthropic"), 0o700)
	if !aiCredentials() {
		t.Fatal("ant profile not seen")
	}
}

func TestAskMaterial(t *testing.T) {
	dir := t.TempDir()
	put(t, filepath.Join(dir, "app.conf"), []byte("port = 8080\n"))
	put(t, filepath.Join(dir, "blob.bin"), []byte{0, 1, 2, 0, 0, 3})
	put(t, filepath.Join(dir, "big.log"), []byte(strings.Repeat("x", askFileMax+10)))
	put(t, filepath.Join(dir, "src", "main.go"), []byte("package main\n"))
	f := vfs.NewLocal()
	item := func(name string) ops.Item {
		p := filepath.Join(dir, name)
		e, err := f.Stat(vfs.FromOS(p))
		if err != nil {
			t.Fatal(err)
		}
		return ops.Item{Path: vfs.FromOS(p), Entry: e}
	}
	text, what, _, err := askMaterial(context.Background(), f, []ops.Item{item("app.conf"), item("blob.bin"), item("big.log"), item("src")})
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"port = 8080", "binary file: contents left out", "only its first 262144 bytes", "<folder", "main.go"} {
		if !strings.Contains(text, want) {
			t.Errorf("material lacks %q", want)
		}
	}
	if what != "3 files, 1 folder" {
		t.Errorf("what %q", what)
	}
}

func TestAskClaude(t *testing.T) {
	t.Setenv("ANTHROPIC_API_KEY", "test")
	n := 0
	srv := aitest.New("")
	srv.Reply = func(aitest.Request) (string, string, int) {
		n++
		return fmt.Sprintf("Answer **%d**", n), "", 0
	}
	defer srv.Close()
	ai.TestOptions = srv.Options()
	defer func() { ai.TestOptions = nil }()

	dir := t.TempDir()
	put(t, filepath.Join(dir, "nginx.conf"), []byte("worker_processes 4;\n"))
	a := duApp(t, dir)
	a.cfg.AISendOK = true
	l := a.panels[0]
	cursorOn(t, l, "nginx.conf")
	uiDoWait(a.askClaude)
	var v *askView
	waitFor(t, func() bool {
		uiDoWait(func() {
			if f := a.panels[1].doc; f != nil {
				v, _ = f.owner.(*askView)
			}
		})
		return v != nil
	})
	say := func(q string) {
		uiDoWait(func() { v.input.SetText(q); v.ask() })
		waitFor(t, func() bool {
			var busy bool
			uiDoWait(func() { busy = v.busy })
			return !busy
		})
	}
	say("What does it set?")
	say("And in Russian?")
	reqs := srv.Requests()
	if len(reqs) != 2 {
		t.Fatalf("%d requests", len(reqs))
	}
	if !strings.Contains(reqs[0].Text(), "worker_processes 4;") || !strings.Contains(reqs[0].Text(), "What does it set?") {
		t.Errorf("first request: %s", reqs[0].Text())
	}
	// the follow-up carries the whole conversation, the file once
	second := reqs[1].Text()
	if strings.Count(second, "worker_processes") != 1 || !strings.Contains(second, "Answer **1**") || !strings.Contains(second, "And in Russian?") {
		t.Errorf("second request: %s", second)
	}
	if msgs, _ := reqs[1].Body["messages"].([]any); len(msgs) != 3 {
		t.Errorf("second request has %d messages", len(msgs))
	}
	var last string
	uiDoWait(func() { last = v.last })
	if last != "Answer **2**" {
		t.Errorf("last answer %q", last)
	}
	// a new conversation sends the file again
	uiDoWait(v.clear)
	say("Again?")
	if r := srv.Requests()[2]; !strings.Contains(r.Text(), "worker_processes") {
		t.Errorf("after clearing: %s", r.Text())
	}
}

func TestAICommandLine(t *testing.T) {
	t.Setenv("ANTHROPIC_API_KEY", "test")
	srv := aitest.New(`{"command":"find . -size +100M -mtime +365","explanation":"Lists files over 100 MB not changed for a year.","risk":"read_only","note":""}`)
	defer srv.Close()
	ai.TestOptions = srv.Options()
	defer func() { ai.TestOptions = nil }()
	dir := t.TempDir()
	put(t, filepath.Join(dir, "video.mkv"), []byte("x"))
	a := duApp(t, dir)
	a.cfg.AISendOK = true
	cursorOn(t, a.panels[0], "video.mkv")
	uiDoWait(func() { a.runCommandLine("? find big old files") })
	waitFor(t, func() bool { return len(srv.Requests()) == 1 })
	req := srv.Requests()[0]
	for _, want := range []string{"Task: find big old files", "Current folder: " + dir, "video.mkv", "Operating system: "} {
		if !strings.Contains(req.Text(), want) {
			t.Errorf("request lacks %q:\n%s", want, req.Text())
		}
	}
	if f, _ := req.Body["output_config"].(map[string]any)["format"].(map[string]any); f["type"] != "json_schema" {
		t.Errorf("no JSON schema: %v", req.Body["output_config"])
	}
	// the proposal is shown, nothing runs by itself
	waitFor(t, func() bool {
		var n int
		uiDoWait(func() { n = len(a.win.Canvas().Overlays().List()) })
		return n == 1
	})
	uiDoWait(func() { dismissTop(a.win) })

	// "To the command line" puts the edited command there
	var dl *aiCmdDialog
	uiDoWait(func() {
		dl = a.showAICommand("x", aiCommand{Command: "rm -rf build", Risk: "dangerous", Explanation: "Deletes build."}, nil)
		dl.cmd.SetText("rm -rf ./build")
	})
	if dl.cmd.ctrlEnter != nil {
		t.Error("Ctrl+Enter runs a dangerous command")
	}
	uiDoWait(func() { dl.put.OnTapped() })
	var line string
	uiDoWait(func() { line = a.cmdLine.Text })
	if line != "rm -rf ./build" {
		t.Errorf("command line %q", line)
	}
	// no command: nothing to run
	uiDoWait(func() { dl = a.showAICommand("x", aiCommand{Note: "unclear"}, nil) })
	if !dl.run.Disabled() || !dl.put.Disabled() {
		t.Error("buttons on for an empty command")
	}
	uiDoWait(func() { dl.d.Hide() })
}

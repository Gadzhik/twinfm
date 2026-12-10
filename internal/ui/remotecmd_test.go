package ui

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"fyne.io/fyne/v2/test"
	"fyne.io/fyne/v2/widget"

	"twinfm/internal/ai"
	"twinfm/internal/ai/aitest"
	"twinfm/internal/vfs"
	"twinfm/internal/vfs/sshtest"
)

func TestRemoteCommands(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the test server runs commands with sh")
	}
	home := t.TempDir() // the user's keys, agent and known_hosts stay out
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("SSH_AUTH_SOCK", "")
	t.Setenv("ANTHROPIC_API_KEY", "test")
	fake := aitest.New(`{"command":"echo from-claude > claude.txt","explanation":"Writes a file.","risk":"changes","note":""}`)
	defer fake.Close()
	ai.TestOptions = fake.Options()
	defer func() { ai.TestOptions = nil }()

	srv, err := sshtest.Start("u", "pw")
	if err != nil {
		t.Fatal(err)
	}
	defer srv.Close()
	s, err := vfs.DialSFTP(vfs.ConnParams{Proto: "sftp", Host: "127.0.0.1", Port: srv.Port(), User: "u", Password: "pw"},
		func(string, string, bool) bool { return true })
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	dir := t.TempDir()

	a := duApp(t, t.TempDir())
	a.cfg.AISendOK = true
	p := a.panels[0]
	uiDoWait(func() { p.navigate(s, filepath.ToSlash(dir), nil, "") })
	waitFor(t, func() bool {
		ok := false
		uiDoWait(func() { ok = p.tab().fs == vfs.FS(s) })
		return ok
	})
	logNow := func() *logView {
		var lv *logView
		waitFor(t, func() bool {
			uiDoWait(func() {
				if d := a.panels[1].doc; d != nil {
					lv, _ = d.owner.(*logView)
				}
			})
			return lv != nil
		})
		return lv
	}
	ended := func(lv *logView, want string) {
		t.Helper()
		waitFor(t, func() bool {
			var all []string
			uiDoWait(func() {
				for _, l := range lv.lines {
					all = append(all, l.text)
				}
			})
			j := strings.Join(all, "\n")
			return strings.Contains(j, want) && strings.Contains(j, "done in")
		})
	}
	// the command line runs on the server, in the panel's folder
	uiDoWait(func() { a.runCommandLine("echo hi > made.txt; echo out") })
	lv := logNow()
	ended(lv, "out")
	if b, _ := os.ReadFile(filepath.Join(dir, "made.txt")); string(b) != "hi\n" {
		t.Fatalf("made.txt %q", b)
	}
	if !strings.Contains(lv.title, "u@127.0.0.1") {
		t.Errorf("title %q", lv.title)
	}
	waitFor(t, func() bool { // the panel was reloaded
		found := false
		uiDoWait(func() {
			for _, e := range p.tab().items {
				found = found || e.Name == "made.txt"
			}
		})
		return found
	})
	uiDoWait(func() { lv.frame.Close() })

	// "?": Claude is told about the server, and Run runs it there
	uiDoWait(func() { a.setActive(p); a.runCommandLine("? make a file") })
	var run *widget.Button
	waitFor(t, func() bool {
		uiDoWait(func() {
			for _, o := range a.win.Canvas().Overlays().List() {
				for _, c := range test.LaidOutObjects(o) {
					if b, ok := c.(*widget.Button); ok && b.Text == "Run on the server" {
						run = b
					}
				}
			}
		})
		return run != nil
	})
	if reqs := fake.Requests(); len(reqs) != 1 || !strings.Contains(reqs[0].Text(), "server reached over SSH") || !strings.Contains(reqs[0].Text(), filepath.ToSlash(dir)) {
		t.Fatalf("request %v", fake.Requests())
	}
	uiDoWait(func() { run.OnTapped() })
	ended(logNow(), "")
	if b, _ := os.ReadFile(filepath.Join(dir, "claude.txt")); string(b) != "from-claude\n" {
		t.Fatalf("claude.txt %q", b)
	}
}

// The host key question is not covered by the "Connecting…" progress.
func TestHostKeyPromptOverProgress(t *testing.T) {
	a := duApp(t, t.TempDir())
	answer := make(chan bool, 1)
	uiDoWait(func() {
		a.runQuick("Connecting…", func() (func(), error) {
			answer <- a.hostKeyPrompt("example.com", "SHA256:x", false)
			return nil, nil
		})
	})
	time.Sleep(600 * time.Millisecond) // past the progress' delay
	var n int
	uiDoWait(func() { n = len(a.win.Canvas().Overlays().List()) })
	if n != 1 {
		t.Fatalf("%d overlays: the progress shows over the question", n)
	}
	uiDoWait(func() { dismissTop(a.win) })
	if <-answer {
		t.Fatal("dismissed, but trusted")
	}
}

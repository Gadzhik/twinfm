package ui

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"twinfm/internal/sandbox"
)

func TestSandboxCommand(t *testing.T) {
	for in, want := range map[string]string{"setup.sh": "sh setup.sh", "a b.py": "python3 'a b.py'", "tool": "./tool", "x.JAR": "java -jar x.JAR"} {
		if got := sandboxCommand(in); got != want {
			t.Errorf("%s: %s", in, got)
		}
	}
}

func TestSandboxView(t *testing.T) {
	if !sandbox.Available() || exec.Command("bwrap", "--ro-bind", "/", "/", "--unshare-all", "true").Run() != nil {
		t.Skip("no working bwrap")
	}
	t.Setenv("TMPDIR", t.TempDir()) // the work folder
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, "hello.sh"), []byte("echo sandboxed-hello; echo kept > left.txt; exit 3\n"), 0o644)
	app := duApp(t, dir)
	cursorOn(t, app.panels[0], "hello.sh")
	uiDoWait(func() { app.runAction("sandbox") })
	waitFor(t, func() bool { return strings.Contains(overlayText(app), "no home folder") })
	tapButton(t, app, "Run")
	var text string
	waitFor(t, func() bool { text = docText(app); return strings.Contains(text, "sandboxed-hello") })
	for _, w := range []string{"Command: sh hello.sh", "No network, no home folder, no other programs.", "Finished with code 3", "It left 1 files in", "left.txt"} {
		if !strings.Contains(text, w) {
			t.Errorf("no %q in\n%s", w, text)
		}
	}
	if sandbox.CanTrace() {
		for _, w := range []string{"What it did (strace)", "Programs it started", "Files it wrote (1):", "/sandbox/work/left.txt"} {
			if !strings.Contains(text, w) {
				t.Errorf("trace: no %q in\n%s", w, text)
			}
		}
	}
	if _, err := os.Stat(filepath.Join(dir, "left.txt")); err == nil {
		t.Error("wrote into the program's folder")
	}
}

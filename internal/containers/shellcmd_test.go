package containers

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"twinfm/internal/platform"
)

// dumpArgs, run as the fake engine, writes its arguments to $DUMP_ARGS.
func dumpArgs() bool {
	f := os.Getenv("DUMP_ARGS")
	if f == "" {
		return false
	}
	b, _ := json.Marshal(os.Args[1:])
	os.WriteFile(f, b, 0o644)
	return true
}

// The shell command reaches the engine with the script as one argument
// in every shell the terminal offers.
func TestShellCommandQuoting(t *testing.T) {
	dir := t.TempDir()
	exe, _ := os.Executable()
	name := "fakeengine"
	if runtime.GOOS == "windows" {
		b, err := os.ReadFile(exe)
		if err != nil {
			t.Fatal(err)
		}
		os.WriteFile(filepath.Join(dir, name+".exe"), b, 0o755)
	} else if err := os.Symlink(exe, filepath.Join(dir, name)); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	line := Engine{Name: name}.ShellCommand("abc123")
	want := []string{"exec", "-it", "abc123", "sh", "-c", "command -v bash >/dev/null && exec bash || exec sh"}

	shells := map[string]func() *exec.Cmd{
		"system shell": func() *exec.Cmd { return platform.ShellCommand(context.Background(), dir, line) },
	}
	for _, ps := range []string{"pwsh", "powershell"} {
		if p, err := exec.LookPath(ps); err == nil {
			shells[ps] = func() *exec.Cmd { return exec.Command(p, "-NoProfile", "-NonInteractive", "-Command", line) }
		}
	}
	if runtime.GOOS != "windows" {
		if p, err := exec.LookPath("bash"); err == nil {
			shells["bash"] = func() *exec.Cmd { return exec.Command(p, "-c", line) }
		}
	}
	for sh, mk := range shells {
		out := filepath.Join(dir, "args.json")
		os.Remove(out)
		cmd := mk()
		cmd.Env = append(os.Environ(), "DUMP_ARGS="+out)
		if b, err := cmd.CombinedOutput(); err != nil {
			t.Errorf("%s: %v %s", sh, err, b)
			continue
		}
		var got []string
		b, err := os.ReadFile(out)
		if err == nil {
			err = json.Unmarshal(b, &got)
		}
		if err != nil || strings.Join(got, "|") != strings.Join(want, "|") {
			t.Errorf("%s: args %q (%v), want %q", sh, got, err, want)
		}
	}
}

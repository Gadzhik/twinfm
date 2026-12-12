package procs

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"testing"
	"time"
)

func TestParseCgroup(t *testing.T) {
	for in, want := range map[string]struct {
		unit string
		user bool
	}{
		"0::/system.slice/sshd.service\n":                                                         {"sshd.service", false},
		"0::/user.slice/user-1000.slice/user@1000.service/app.slice/pipewire.service\n":           {"pipewire.service", true},
		"0::/user.slice/user-1000.slice/user@1000.service/app.slice/app-foot-123.scope\n":         {"", false},
		"0::/user.slice/user-1000.slice/session-2.scope\n":                                        {"", false},
		"12:pids:/\n1:name=systemd:/system.slice/docker.service\n0::/system.slice/docker.service": {"docker.service", false},
	} {
		u, user := parseCgroup(in)
		if u != want.unit || user != want.user {
			t.Errorf("%q: %q %v", in, u, user)
		}
	}
}

func TestOpenFiles(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("/proc is Linux's")
	}
	p := filepath.Join(t.TempDir(), "held.txt")
	os.WriteFile(p, nil, 0o644)
	f, _ := os.Open(p)
	defer f.Close()
	fs, err := OpenFiles(int32(os.Getpid()))
	if err != nil {
		t.Fatal(err)
	}
	for _, o := range fs {
		if o.Target == p && o.IsPath() {
			return
		}
	}
	t.Errorf("held.txt not in %v", fs)
}

// A child process working in a folder and one holding a file there are
// both found.
func TestHolding(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("/proc is Linux's")
	}
	dir := t.TempDir()
	f := filepath.Join(dir, "held.txt")
	os.WriteFile(f, nil, 0o644)
	cmd := exec.Command("sleep", "30")
	cmd.Dir = dir
	if err := cmd.Start(); err != nil {
		t.Skip(err)
	}
	defer func() { cmd.Process.Kill(); cmd.Wait() }()
	hold := exec.Command("sh", "-c", "exec 3<\"$1\"; exec sleep 30", "sh", f)
	if err := hold.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() { hold.Process.Kill(); hold.Wait() }()
	var hs []Holder
	for i := 0; i < 50; i++ { // the shell opens the file after it starts
		hs = Holding([]string{dir})
		if len(hs) >= 2 {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	got := map[int32]string{}
	for _, h := range hs {
		got[h.PID] = h.What
	}
	if got[int32(cmd.Process.Pid)] != "cwd: "+dir || got[int32(hold.Process.Pid)] != f {
		t.Errorf("holders %+v", hs)
	}
	if hs := Holding([]string{filepath.Join(dir, "nothing")}); len(hs) != 0 {
		t.Errorf("an unused folder held by %+v", hs)
	}
}

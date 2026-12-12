package procs

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"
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

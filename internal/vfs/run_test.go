package vfs

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"twinfm/internal/vfs/sshtest"
)

// safeBuf is a bytes.Buffer for two goroutines.
type safeBuf struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (s *safeBuf) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.Write(p)
}

func (s *safeBuf) String() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.String()
}

// isolateSSH keeps the test away from the user's keys, agent and known_hosts.
func isolateSSH(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("SSH_AUTH_SOCK", "")
}

func TestSFTPRun(t *testing.T) {
	if _, err := os.Stat("/bin/sh"); err != nil {
		t.Skip("no sh")
	}
	isolateSSH(t)
	srv, err := sshtest.Start("u", "pw")
	if err != nil {
		t.Fatal(err)
	}
	defer srv.Close()
	s, err := DialSFTP(ConnParams{Proto: "sftp", Host: "127.0.0.1", Port: srv.Port(), User: "u", Password: "pw"},
		func(string, string, bool) bool { return true })
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "it's.txt"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	var r Runner = s
	if r.Where() != "u@127.0.0.1" {
		t.Errorf("where %q", r.Where())
	}
	var out safeBuf
	wait, err := r.Run(context.Background(), filepath.ToSlash(dir), "ls; echo oops >&2; exit 3", &out)
	if err != nil {
		t.Fatal(err)
	}
	err = wait()
	if err == nil || !strings.Contains(err.Error(), "3") {
		t.Errorf("exit: %v", err)
	}
	if got := out.String(); !strings.Contains(got, "it's.txt") || !strings.Contains(got, "oops") {
		t.Errorf("output %q", got)
	}
	if cmds := srv.Commands(); len(cmds) != 1 || !strings.HasPrefix(cmds[0], "cd '") {
		t.Errorf("commands %q", cmds)
	}
	// cancelling stops a command that would run long
	ctx, cancel := context.WithCancel(context.Background())
	var out2 safeBuf
	wait, err = r.Run(ctx, "/", "echo started; sleep 30; echo never", &out2)
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 50 && !strings.Contains(out2.String(), "started"); i++ {
		time.Sleep(20 * time.Millisecond)
	}
	start := time.Now()
	cancel()
	done := make(chan error, 1)
	go func() { done <- wait() }()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("the command was not stopped")
	}
	if time.Since(start) > 3*time.Second || strings.Contains(out2.String(), "never") {
		t.Errorf("slow stop or output after it: %q", out2.String())
	}
}

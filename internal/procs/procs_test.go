package procs

import (
	"context"
	"net"
	"os"
	"os/exec"
	"runtime"
	"strconv"
	"testing"
	"time"
)

func TestSampleAndKill(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	port := strconv.Itoa(ln.Addr().(*net.TCPAddr).Port)

	// a child to end: the test binary waiting
	cmd := exec.Command(os.Args[0], "-test.run=TestHelperSleep")
	cmd.Env = append(os.Environ(), "PROCS_SLEEP=1")
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()

	ctx := context.Background()
	s := NewSampler()
	if _, err := s.Sample(ctx); err != nil {
		t.Fatal(err)
	}
	ps, err := s.Sample(ctx)
	if err != nil {
		t.Fatal(err)
	}
	var me, child *Proc
	for i := range ps {
		switch int(ps[i].PID) {
		case os.Getpid():
			me = &ps[i]
		case cmd.Process.Pid:
			child = &ps[i]
		}
	}
	if me == nil || child == nil {
		t.Fatalf("not listed: me %v child %v", me, child)
	}
	if me.RSS == 0 || me.Started.IsZero() || me.Exe == "" {
		t.Errorf("me %+v", me)
	}
	if int(child.PPID) != os.Getpid() {
		t.Errorf("child's parent %d", child.PPID)
	}
	if runtime.GOOS == "linux" {
		found := false
		for _, p := range me.Ports {
			found = found || p == "tcp "+port
		}
		if !found {
			t.Errorf("port %s not in %v", port, me.Ports)
		}
	}
	if err := Kill(ctx, int32(os.Getpid()), false); err == nil {
		t.Fatal("killed itself")
	}
	if err := Kill(ctx, int32(cmd.Process.Pid), false); err != nil {
		t.Fatal(err)
	}
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		cmd.Process.Kill()
		t.Fatal("child not ended")
	}
}

func TestHelperSleep(t *testing.T) {
	if os.Getenv("PROCS_SLEEP") == "" {
		t.Skip("helper")
	}
	time.Sleep(time.Minute)
}

func TestShort(t *testing.T) {
	p := Proc{Name: "x", Cmdline: "/usr/bin/python3   -m   http.server 8000"}
	if got := p.Short(20); got != "/usr/bin/python3 -m…" {
		t.Fatal(got)
	}
	if (Proc{Name: "kthreadd"}).Short(20) != "kthreadd" {
		t.Fatal("no cmdline")
	}
}

// Ending a program that has already ended says so in plain words.
func TestKillGone(t *testing.T) {
	exe, _ := os.Executable()
	cmd := exec.Command(exe, "-test.run=^$")
	if err := cmd.Run(); err != nil {
		t.Skip(err)
	}
	if err := Kill(context.Background(), int32(cmd.Process.Pid), true); err != ErrGone {
		t.Fatal(err)
	}
}

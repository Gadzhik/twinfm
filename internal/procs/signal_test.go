//go:build !windows

package procs

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"testing"
	"time"
)

func TestSignalAndNice(t *testing.T) {
	cmd := exec.Command("sleep", "30")
	if err := cmd.Start(); err != nil {
		t.Skip(err)
	}
	defer func() { cmd.Process.Kill(); cmd.Wait() }()
	pid := int32(cmd.Process.Pid)
	ctx := context.Background()
	if err := Signal(ctx, pid, "STOP", false); err != nil {
		t.Fatal(err)
	}
	if err := Signal(ctx, pid, "CONT", false); err != nil {
		t.Fatal(err)
	}
	n, err := Nice(pid)
	if err != nil {
		t.Fatal(err)
	}
	if err := Renice(ctx, pid, n+3, false); err != nil {
		t.Fatal(err)
	}
	if got, _ := Nice(pid); got != min(19, n+3) {
		t.Errorf("nice %d, want %d", got, n+3)
	}
	// raising it back needs root: through the admin path only when asked
	var asked []string
	old := AsAdmin
	defer func() { AsAdmin = old }()
	AsAdmin = func(_ context.Context, name string, args ...string) error {
		asked = append([]string{name}, args...)
		return nil
	}
	// below what RLIMIT_NICE allows this user (Linux: 20 − the limit)
	high := min(-5, niceFloor()-1)
	if high < -20 || os.Geteuid() == 0 {
		t.Logf("any priority may be set here (floor %d, euid %d): raising without root not tried", niceFloor(), os.Geteuid())
	} else {
		if err := Renice(ctx, pid, high, false); !errors.Is(err, ErrNotYours) {
			t.Errorf("raised to %d without root: %v", high, err)
		}
		if err := Renice(ctx, pid, high, true); err != nil || len(asked) == 0 || asked[0] != "renice" {
			t.Errorf("admin renice: %v %v", err, asked)
		}
	}
	// pid 1 is root's (as root it would really get the signal: not tried)
	if os.Geteuid() == 0 {
		return
	}
	asked = nil
	if err := Signal(ctx, 1, "HUP", false); !errors.Is(err, ErrNotYours) {
		t.Errorf("signalled init: %v", err)
	}
	if err := Signal(ctx, 1, "HUP", true); err != nil || len(asked) < 4 || asked[0] != "kill" || asked[2] != "HUP" {
		t.Errorf("admin signal: %v %v", err, asked)
	}
	if err := Signal(ctx, pid, "TERM", false); err != nil {
		t.Fatal(err)
	}
	done := make(chan struct{})
	go func() { cmd.Wait(); close(done) }()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Error("TERM did not end it")
	}
}

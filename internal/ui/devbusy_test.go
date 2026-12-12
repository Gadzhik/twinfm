package ui

import (
	"errors"
	"os/exec"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"time"
)

// "target is busy" names the processes that use the mount point.
func TestWhoHolds(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("/proc is Linux's")
	}
	dir := t.TempDir()
	cmd := exec.Command("sleep", "30")
	cmd.Dir = dir
	if err := cmd.Start(); err != nil {
		t.Skip(err)
	}
	defer func() { cmd.Process.Kill(); cmd.Wait() }()
	time.Sleep(50 * time.Millisecond)
	busy := errors.New("Error unmounting /dev/sdb1: target is busy")
	err := whoHolds(busy, []string{dir})
	if !errors.Is(err, busy) || !strings.Contains(err.Error(), "sleep (PID "+strconv.Itoa(cmd.Process.Pid)+"): cwd: "+dir) {
		t.Errorf("%v", err)
	}
	if err := whoHolds(errors.New("not authorized"), []string{dir}); strings.Contains(err.Error(), "sleep") {
		t.Errorf("named holders for another error: %v", err)
	}
}

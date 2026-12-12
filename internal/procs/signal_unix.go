//go:build !windows

package procs

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strconv"
	"strings"

	"golang.org/x/sys/unix"
)

// Signals that can be sent, by name.
var signals = map[string]unix.Signal{
	"HUP": unix.SIGHUP, "STOP": unix.SIGSTOP, "CONT": unix.SIGCONT,
	"TERM": unix.SIGTERM, "KILL": unix.SIGKILL, "INT": unix.SIGINT,
	"USR1": unix.SIGUSR1, "USR2": unix.SIGUSR2,
}

// AsAdmin runs a command as root through the desktop's password dialog
// (polkit); tests replace it. Without a polkit agent pkexec fails at once.
var AsAdmin = func(ctx context.Context, name string, args ...string) error {
	out, err := exec.CommandContext(ctx, "pkexec", append([]string{name}, args...)...).CombinedOutput()
	if err != nil {
		if msg := strings.TrimSpace(string(out)); msg != "" {
			return fmt.Errorf("%s: %s", name, msg)
		}
		return err
	}
	return nil
}

// Signal sends signal sig (HUP, STOP, CONT, TERM, KILL…) to pid. A process
// of another user is signalled as root when admin is set, after the
// administrator's password; else ErrNotYours.
func Signal(ctx context.Context, pid int32, sig string, admin bool) error {
	s, ok := signals[sig]
	if !ok {
		return fmt.Errorf("unknown signal %s", sig)
	}
	if int(pid) == os.Getpid() {
		return fmt.Errorf("process %d is TwinFM itself", pid)
	}
	err := unix.Kill(int(pid), s)
	if errors.Is(err, unix.EPERM) {
		if !admin {
			return ErrNotYours
		}
		return AsAdmin(ctx, "kill", "-s", sig, strconv.Itoa(int(pid)))
	}
	if err != nil {
		return fmt.Errorf("process %d: %w", pid, err)
	}
	return nil
}

// Nice is the process's niceness: -20 (first) to 19 (last).
func Nice(pid int32) (int, error) {
	// the raw system call gives 20 - nice, so that it is never negative
	p, err := unix.Getpriority(unix.PRIO_PROCESS, int(pid))
	if err != nil {
		return 0, err
	}
	return 20 - p, nil
}

// Renice sets the niceness. Raising the priority (a lower value) or
// changing another user's process needs root: with admin it goes through
// the password dialog, else ErrNotYours.
func Renice(ctx context.Context, pid int32, nice int, admin bool) error {
	nice = max(-20, min(19, nice))
	err := unix.Setpriority(unix.PRIO_PROCESS, int(pid), nice)
	if errors.Is(err, unix.EPERM) || errors.Is(err, unix.EACCES) {
		if !admin {
			return ErrNotYours
		}
		return AsAdmin(ctx, "renice", "-n", strconv.Itoa(nice), "-p", strconv.Itoa(int(pid)))
	}
	return err
}

package memdump

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
)

// ErrNoRight: the system does not let this user read that process.
type ErrNoRight struct {
	Scope int    // Linux kernel.yama.ptrace_scope, -1 if unknown
	Out   string // what the tool said
}

func (e *ErrNoRight) Error() string { return "not allowed to read the memory of this process" }

// PtraceScope reads kernel.yama.ptrace_scope (-1: not there).
func PtraceScope() int {
	b, err := os.ReadFile("/proc/sys/kernel/yama/ptrace_scope")
	if err != nil {
		return -1
	}
	n, err := strconv.Atoi(strings.TrimSpace(string(b)))
	if err != nil {
		return -1
	}
	return n
}

// Gcore is the gcore tool, "" if missing.
func Gcore() string {
	p, err := exec.LookPath("gcore")
	if err != nil {
		return ""
	}
	return p
}

// Dump writes the memory of pid into dir and gives the file. The process
// is stopped while it is read (gcore), and goes on afterwards.
func Dump(ctx context.Context, pid int, name, dir string) (string, error) {
	base := fmt.Sprintf("%s-%d-memory", safe(name), pid)
	switch runtime.GOOS {
	case "linux":
		g := Gcore()
		if g == "" {
			return "", errors.New("gcore is missing: install gdb")
		}
		prefix := filepath.Join(dir, base)
		for i := 1; fileExists(prefix + "." + strconv.Itoa(pid)); i++ {
			prefix = filepath.Join(dir, fmt.Sprintf("%s-%d", base, i))
		}
		// made first, for this user only: gcore writes into it and keeps
		// its rights, so the memory is never readable by others
		file := prefix + "." + strconv.Itoa(pid)
		if fh, err := os.OpenFile(file, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600); err == nil {
			fh.Close()
		} else {
			return "", err
		}
		cmd := exec.CommandContext(ctx, g, "-o", prefix, strconv.Itoa(pid))
		var out bytes.Buffer
		cmd.Stdout, cmd.Stderr = &out, &out
		err := cmd.Run()
		if fi, e := os.Stat(file); e == nil && fi.Size() > 0 && err == nil {
			// everything the process held, passwords too: for this user only
			os.Chmod(file, 0o600)
			return file, nil
		}
		os.Remove(file)
		s := out.String()
		if strings.Contains(s, "ptrace: Operation not permitted") || strings.Contains(s, "Could not attach") {
			return "", &ErrNoRight{Scope: PtraceScope(), Out: lastLines(s, 4)}
		}
		if err == nil {
			err = errors.New("gcore wrote nothing")
		}
		return "", fmt.Errorf("%v: %s", err, lastLines(s, 4))
	case "windows":
		return dumpWindows(pid, filepath.Join(dir, base+".dmp"))
	}
	return "", ErrUnsupported
}

func fileExists(p string) bool { _, err := os.Stat(p); return err == nil }

func lastLines(s string, n int) string {
	l := strings.Split(strings.TrimSpace(s), "\n")
	return strings.Join(l[max(0, len(l)-n):], "\n")
}

func safe(s string) string {
	s = strings.Map(func(c rune) rune {
		if c < 32 || strings.ContainsRune(`/\:*?"<>|`, c) {
			return '_'
		}
		return c
	}, s)
	if s == "" {
		return "process"
	}
	return s
}

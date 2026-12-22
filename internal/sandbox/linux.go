//go:build linux

package sandbox

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"
)

var lookPath = exec.LookPath

// Available says whether programs can be run in a sandbox here.
func Available() bool {
	_, err := lookPath("bwrap")
	return err == nil
}

// args builds the bwrap command line.
func args(o Options, work string) []string {
	a := []string{"--ro-bind", "/usr", "/usr"}
	for _, d := range []string{"/bin", "/sbin", "/lib", "/lib64", "/lib32"} {
		fi, err := os.Lstat(d)
		switch {
		case err != nil:
		case fi.Mode()&os.ModeSymlink != 0:
			if t, err := os.Readlink(d); err == nil {
				a = append(a, "--symlink", t, d)
			}
		case fi.IsDir():
			a = append(a, "--ro-bind", d, d)
		}
	}
	for _, d := range []string{"/etc", "/opt"} {
		if fi, err := os.Stat(d); err == nil && fi.IsDir() {
			a = append(a, "--ro-bind", d, d)
		}
	}
	a = append(a, "--proc", "/proc", "--dev", "/dev", "--tmpfs", "/tmp",
		"--ro-bind", o.Dir, "/sandbox/in", "--bind", work, "/sandbox/work", "--chdir", "/sandbox/work",
		"--unshare-all", "--die-with-parent", "--new-session", "--cap-drop", "ALL", "--hostname", "sandbox",
		"--clearenv", "--setenv", "HOME", "/sandbox/work", "--setenv", "PATH", "/usr/local/bin:/usr/bin:/bin",
		"--setenv", "TMPDIR", "/tmp", "--setenv", "LANG", "C.UTF-8", "--setenv", "TERM", "dumb")
	if o.Network {
		a = append(a, "--share-net")
	}
	// words naming a file of the program's folder (setup.sh, ./setup.sh,
	// data/x.txt) are given as its path in /sandbox/in, as the program
	// runs in /sandbox/work
	cmd := append([]string(nil), o.Command...)
	for i, w := range cmd {
		if w == "" || strings.HasPrefix(w, "-") || filepath.IsAbs(w) {
			continue
		}
		rel := filepath.Clean(w)
		if rel == "." || strings.HasPrefix(rel, "..") {
			continue
		}
		if _, err := os.Lstat(filepath.Join(o.Dir, rel)); err == nil {
			cmd[i] = "/sandbox/in/" + filepath.ToSlash(rel)
		}
	}
	return append(append(a, "--"), cmd...)
}

// Run runs o.Command in a sandbox.
func Run(ctx context.Context, o Options) (*Result, error) {
	bwrap, err := lookPath("bwrap")
	if err != nil {
		return nil, ErrNoSandbox
	}
	if len(o.Command) == 0 || o.Command[0] == "" {
		return nil, errors.New("no command")
	}
	if fi, err := os.Stat(o.Dir); err != nil || !fi.IsDir() {
		return nil, errors.New("no folder to run in")
	}
	work := o.Work
	if work == "" {
		if work, err = os.MkdirTemp("", "twinfm-sandbox-"); err != nil {
			return nil, err
		}
	}
	if o.Limit <= 0 {
		o.Limit = time.Minute
	}
	ctx, cancel := context.WithTimeout(ctx, o.Limit)
	defer cancel()
	r := &Result{Work: work, Args: append([]string{bwrap}, args(o, work)...)}
	c := exec.CommandContext(ctx, bwrap, r.Args[1:]...)
	var out capped
	c.Stdout, c.Stderr = &out, &out
	c.Stdin = nil
	c.SysProcAttr = &syscall.SysProcAttr{Setpgid: true, Pdeathsig: syscall.SIGKILL}
	c.Cancel = func() error { return syscall.Kill(-c.Process.Pid, syscall.SIGKILL) }
	c.WaitDelay = 2 * time.Second
	start := time.Now()
	err = c.Run()
	r.Took = time.Since(start)
	r.Output, r.Cut = out.b, out.cut
	r.TimedOut = ctx.Err() == context.DeadlineExceeded
	var ee *exec.ExitError
	switch {
	case err == nil:
	case errors.As(err, &ee):
		r.Exit = ee.ExitCode()
	case r.TimedOut:
		r.Exit = -1
	default:
		return nil, err
	}
	r.Files = listFiles(work)
	return r, nil
}

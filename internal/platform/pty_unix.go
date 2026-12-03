//go:build !windows

package platform

import (
	"bufio"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"

	"github.com/creack/pty"
)

// Shells lists installed shells; the first one is the user's login shell.
func Shells() []Shell {
	var out []Shell
	seen := map[string]bool{}
	add := func(p string) {
		if p == "" {
			return
		}
		if rp, err := filepath.EvalSymlinks(p); err == nil {
			if seen[rp] {
				return
			}
			seen[rp] = true
		}
		if fi, err := os.Stat(p); err != nil || fi.IsDir() || fi.Mode()&0o111 == 0 {
			return
		}
		name := filepath.Base(p)
		for _, s := range out {
			if s.Name == name {
				return // same shell in /bin and /usr/bin
			}
		}
		out = append(out, Shell{Name: name, Path: p})
	}
	add(os.Getenv("SHELL"))
	if f, err := os.Open("/etc/shells"); err == nil {
		sc := bufio.NewScanner(f)
		for sc.Scan() {
			l := strings.TrimSpace(sc.Text())
			if l == "" || strings.HasPrefix(l, "#") {
				continue
			}
			switch filepath.Base(l) {
			case "nologin", "false", "git-shell", "rbash", "systemd-home-fallback-shell":
				continue
			}
			add(l)
		}
		f.Close()
	}
	for _, n := range []string{"bash", "zsh", "fish", "nu", "pwsh", "sh"} {
		if p, err := exec.LookPath(n); err == nil {
			add(p)
		}
	}
	if len(out) == 0 {
		out = append(out, Shell{Name: "sh", Path: "/bin/sh"})
	}
	return out
}

// Pty is a running shell attached to a pseudo terminal.
type Pty struct {
	f    *os.File
	cmd  *exec.Cmd
	once sync.Once
	done chan struct{}
}

// StartShell runs a shell in dir on a new pseudo terminal.
func StartShell(s Shell, dir string, cols, rows int) (*Pty, error) {
	c := exec.Command(s.Path, s.Args...)
	c.Dir = dir
	c.Env = append(os.Environ(), "TERM=xterm-256color", "COLORTERM=truecolor", "TWINFM=1")
	f, err := pty.StartWithSize(c, &pty.Winsize{Cols: uint16(max(cols, 20)), Rows: uint16(max(rows, 5))})
	if err != nil {
		return nil, err
	}
	p := &Pty{f: f, cmd: c, done: make(chan struct{})}
	go func() { _ = c.Wait(); close(p.done) }()
	return p, nil
}

func (p *Pty) Read(b []byte) (int, error)  { return p.f.Read(b) }
func (p *Pty) Write(b []byte) (int, error) { return p.f.Write(b) }

// Close closes the terminal; the shell receives SIGHUP.
func (p *Pty) Close() error {
	var err error
	p.once.Do(func() { err = p.f.Close() })
	return err
}

// Resize changes the terminal size seen by the shell.
func (p *Pty) Resize(cols, rows int) {
	if cols > 0 && rows > 0 {
		_ = pty.Setsize(p.f, &pty.Winsize{Cols: uint16(cols), Rows: uint16(rows)})
	}
}

// Done is closed when the shell exits.
func (p *Pty) Done() <-chan struct{} { return p.done }

// Dir returns the shell's current working directory ("" if unknown).
func (p *Pty) Dir() string {
	if p.cmd.Process == nil {
		return ""
	}
	d, err := os.Readlink(fmt.Sprintf("/proc/%d/cwd", p.cmd.Process.Pid))
	if err != nil {
		return ""
	}
	return d
}

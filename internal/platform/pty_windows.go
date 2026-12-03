//go:build windows

package platform

import (
	"os"
	"os/exec"
	"path/filepath"
	"sync"
	"syscall"

	"github.com/ActiveState/termtest/conpty"
)

// Shells lists available shells: PowerShell 7, Windows PowerShell, cmd, Git Bash, WSL.
func Shells() []Shell {
	var out []Shell
	add := func(name, p string, args ...string) {
		if p == "" {
			return
		}
		if _, err := os.Stat(p); err == nil {
			out = append(out, Shell{Name: name, Path: p, Args: args})
		}
	}
	look := func(n string) string {
		p, _ := exec.LookPath(n)
		return p
	}
	add("pwsh", look("pwsh.exe"))
	sys := os.Getenv("SystemRoot")
	if sys == "" {
		sys = `C:\Windows`
	}
	add("powershell", filepath.Join(sys, `System32\WindowsPowerShell\v1.0\powershell.exe`), "-NoLogo")
	add("cmd", filepath.Join(sys, `System32\cmd.exe`))
	for _, pf := range []string{os.Getenv("ProgramFiles"), os.Getenv("ProgramW6432")} {
		if pf != "" {
			if p := filepath.Join(pf, `Git\bin\bash.exe`); len(out) > 0 && out[len(out)-1].Path != p {
				add("git bash", p, "--login", "-i")
			}
		}
	}
	add("wsl", filepath.Join(sys, `System32\wsl.exe`))
	if len(out) == 0 {
		out = append(out, Shell{Name: "cmd", Path: `C:\Windows\System32\cmd.exe`})
	}
	return out
}

// Pty is a running shell attached to a Windows pseudo console.
type Pty struct {
	c    *conpty.ConPty
	proc *os.Process
	once sync.Once
	done chan struct{}
}

// StartShell runs a shell in dir on a new pseudo console (ConPTY).
func StartShell(s Shell, dir string, cols, rows int) (*Pty, error) {
	c, err := conpty.New(int16(max(cols, 20)), int16(max(rows, 5)))
	if err != nil {
		return nil, err
	}
	env := append(os.Environ(), "TWINFM=1")
	pid, _, err := c.Spawn(s.Path, append([]string{s.Path}, s.Args...), &syscall.ProcAttr{Env: env, Dir: dir})
	if err != nil {
		c.Close()
		return nil, err
	}
	proc, err := os.FindProcess(pid)
	if err != nil {
		c.Close()
		return nil, err
	}
	p := &Pty{c: c, proc: proc, done: make(chan struct{})}
	go func() {
		_, _ = proc.Wait()
		p.Close() // ends reads from the console
		close(p.done)
	}()
	return p, nil
}

func (p *Pty) Read(b []byte) (int, error)  { return p.c.OutPipe().Read(b) }
func (p *Pty) Write(b []byte) (int, error) { return p.c.InPipe().Write(b) }

// Close closes the console and stops the shell.
func (p *Pty) Close() error {
	var err error
	p.once.Do(func() {
		_ = p.proc.Kill()
		err = p.c.Close()
	})
	return err
}

// Resize changes the console size.
func (p *Pty) Resize(cols, rows int) {
	if cols > 0 && rows > 0 {
		_ = p.c.Resize(uint16(cols), uint16(rows))
	}
}

// Done is closed when the shell exits.
func (p *Pty) Done() <-chan struct{} { return p.done }

// Dir is not available for Windows processes.
func (p *Pty) Dir() string { return "" }

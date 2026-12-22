// Package harden checks how well a computer is set up against attacks,
// as Lynis does, with what a user may read: the kernel's settings, the
// boot, disk encryption, the firewall, the SSH server, accounts and the
// last update. Nothing is changed; the fixes are given to run by hand.
package harden

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

// Status of a check.
type Status int

const (
	Good Status = iota
	Warn
	Bad
	Info
	Unknown
)

// Check is one finding. Title and Detail are English texts that the UI
// translates; Detail is a format for Args.
type Check struct {
	Area   string
	Title  string
	Status Status
	Detail string
	Args   []any
	Fix    string // a setting or command to run by hand, or ""
	Sysctl bool   // Fix is a line for /etc/sysctl.d
}

// Report is all checks.
type Report struct {
	Checks []Check
}

// Score is the good checks out of the rated ones (Info and Unknown are not rated).
func (r *Report) Score() (good, rated int) {
	for _, c := range r.Checks {
		switch c.Status {
		case Good:
			good++
			rated++
		case Warn, Bad:
			rated++
		}
	}
	return
}

// Fixes is a script of the fixes: the kernel settings as a sysctl.d file,
// then the commands.
func (r *Report) Fixes() string {
	var sys, cmds []string
	for _, c := range r.Checks {
		if c.Fix == "" || c.Status == Good || c.Status == Info {
			continue
		}
		if c.Sysctl {
			sys = append(sys, c.Fix)
		} else {
			cmds = append(cmds, c.Fix)
		}
	}
	var b strings.Builder
	if len(sys) > 0 {
		b.WriteString("# Kernel settings: save as /etc/sysctl.d/99-hardening.conf, then run: sudo sysctl --system\n")
		for _, s := range sys {
			b.WriteString(s + "\n")
		}
	}
	if len(cmds) > 0 {
		if b.Len() > 0 {
			b.WriteString("\n")
		}
		b.WriteString("# Then, one by one, after reading what each does:\n")
		for _, s := range cmds {
			b.WriteString(s + "\n")
		}
	}
	return b.String()
}

// Root is where the system's files are; tests point it at a made-up tree.
var Root = "/"

func path(p string) string { return filepath.Join(Root, filepath.FromSlash(p)) }

func readFile(p string) (string, error) {
	b, err := os.ReadFile(path(p))
	return strings.TrimSpace(string(b)), err
}

// run runs a program; tests replace it.
var run = func(ctx context.Context, name string, args ...string) (string, error) {
	cmd := exec.CommandContext(ctx, name, args...)
	hideWindow(cmd)
	out, err := cmd.Output()
	return strings.TrimSpace(string(out)), err
}

var now = time.Now

// Run makes the checks of this system.
func Run(ctx context.Context) *Report {
	return &Report{Checks: platformChecks(ctx)}
}

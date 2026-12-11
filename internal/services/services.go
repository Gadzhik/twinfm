// Package services drives systemd services through systemctl and
// journalctl, and on Windows the Service Control Manager's services, with
// the event log for their journal.
package services

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os/exec"
	"sort"
	"strings"
)

// Manager runs systemctl for the system's services or the user's.
type Manager struct {
	User      bool // the user's services (systemctl --user)
	systemctl string
	journal   string
	scm       bool // Windows: the Service Control Manager
}

// TestSystemctl and TestJournalctl, when set, replace the commands (tests).
var TestSystemctl, TestJournalctl string

// Find returns a manager when systemctl is there.
func Find(user bool) (Manager, bool) {
	if native && TestSystemctl == "" {
		return findNative(user)
	}
	m := Manager{User: user, systemctl: TestSystemctl, journal: TestJournalctl}
	if m.systemctl == "" {
		p, err := exec.LookPath("systemctl")
		if err != nil {
			return Manager{}, false
		}
		m.systemctl = p
		m.journal, _ = exec.LookPath("journalctl")
		if m.journal == "" {
			m.journal = "journalctl"
		}
	}
	return m, true
}

// Service is one service unit.
type Service struct {
	Unit        string // nginx.service
	Description string
	Load        string // loaded, not-found, masked…
	Active      string // active, inactive, failed, activating…
	Sub         string // running, exited, dead…
	Enabled     string // enabled, disabled, static, masked… ("" when not known)
}

// Name is the unit without ".service".
func (s Service) Name() string { return strings.TrimSuffix(s.Unit, ".service") }

// Running tells whether the service is up (or coming up).
func (s Service) Running() bool {
	return s.Active == "active" || s.Active == "activating" || s.Active == "reloading"
}

func (m Manager) args(a ...string) []string {
	if m.User {
		return append([]string{"--user"}, a...)
	}
	return a
}

func (m Manager) command(ctx context.Context, name string, args ...string) *exec.Cmd {
	cmd := exec.CommandContext(ctx, name, args...)
	hideWindow(cmd)
	return cmd
}

func (m Manager) run(ctx context.Context, args ...string) ([]byte, error) {
	cmd := m.command(ctx, m.systemctl, m.args(args...)...)
	var errb bytes.Buffer
	cmd.Stderr = &errb
	out, err := cmd.Output()
	if err != nil {
		msg := strings.TrimSpace(errb.String())
		if msg == "" {
			msg = err.Error()
		}
		return out, fmt.Errorf("systemctl %s: %s", args[0], msg)
	}
	return out, nil
}

// List returns the services systemd knows: failed first, then running
// ones, then the rest, each by name. Unit files never loaded (installed
// but disabled) are in the list too.
func (m Manager) List(ctx context.Context) ([]Service, error) {
	if m.scm {
		return listNative(ctx)
	}
	out, err := m.run(ctx, "list-units", "--type=service", "--all", "--output=json", "--no-pager")
	if err != nil {
		return nil, err
	}
	var units []struct{ Unit, Load, Active, Sub, Description string }
	if err := json.Unmarshal(out, &units); err != nil {
		return nil, fmt.Errorf("unexpected systemctl output: %w", err)
	}
	byName := map[string]*Service{}
	var list []Service
	for _, u := range units {
		list = append(list, Service{Unit: u.Unit, Description: u.Description, Load: u.Load, Active: u.Active, Sub: u.Sub})
	}
	if out, err := m.run(ctx, "list-unit-files", "--type=service", "--output=json", "--no-pager"); err == nil {
		var files []struct {
			UnitFile string `json:"unit_file"`
			State    string
		}
		if json.Unmarshal(out, &files) == nil {
			for i := range list {
				byName[list[i].Unit] = &list[i]
			}
			var more []Service // appended after: list must not move while byName points into it
			for _, f := range files {
				if strings.HasSuffix(f.UnitFile, "@.service") {
					continue // templates: their instances are listed
				}
				if s, ok := byName[f.UnitFile]; ok {
					s.Enabled = f.State
				} else {
					more = append(more, Service{Unit: f.UnitFile, Load: "not loaded", Active: "inactive", Sub: "dead", Enabled: f.State})
				}
			}
			list = append(list, more...)
		}
	}
	rank := func(s Service) int {
		switch {
		case s.Active == "failed":
			return 0
		case s.Running():
			return 1
		}
		return 2
	}
	sort.SliceStable(list, func(i, j int) bool {
		if ri, rj := rank(list[i]), rank(list[j]); ri != rj {
			return ri < rj
		}
		return list[i].Unit < list[j].Unit
	})
	return list, nil
}

// Do runs start, stop, restart, reload, enable or disable on a unit. For
// the system's services systemd asks for the password itself (polkit).
func (m Manager) Do(ctx context.Context, verb, unit string) error {
	switch verb {
	case "start", "stop", "restart", "reload", "enable", "disable", "reset-failed":
	default:
		return errors.New("unknown service action " + verb)
	}
	if m.scm {
		return doNative(ctx, verb, unit)
	}
	_, err := m.run(ctx, verb, unit)
	return err
}

// Status is `systemctl status` of the unit (its exit code is not an error:
// it is 3 for a stopped service).
func (m Manager) Status(ctx context.Context, unit string) string {
	if m.scm {
		return statusNative(ctx, unit)
	}
	out, _ := m.command(ctx, m.systemctl, m.args("status", "--no-pager", "--full", "--lines=0", unit)...).CombinedOutput()
	return string(out)
}

func (m Manager) journalArgs(unit string, lines int, follow bool) []string {
	a := []string{"--no-pager", "-o", "short-iso", "-n", fmt.Sprint(lines)}
	if m.User {
		a = append(a, "--user-unit", unit)
	} else {
		a = append(a, "-u", unit)
	}
	if follow {
		a = append(a, "-f")
	}
	return a
}

// Journal returns the last lines of the unit's journal.
func (m Manager) Journal(ctx context.Context, unit string, lines int) (string, error) {
	if m.scm {
		out, err := m.command(ctx, "powershell.exe", eventArgs(unit, lines, false)...).Output()
		return string(out), err
	}
	out, err := m.command(ctx, m.journal, m.journalArgs(unit, lines, false)...).CombinedOutput()
	if err != nil {
		return string(out), fmt.Errorf("journalctl: %v", err)
	}
	return string(out), nil
}

// FollowJournal is `journalctl -f` for the unit; the caller runs it.
func (m Manager) FollowJournal(ctx context.Context, unit string, lines int) *exec.Cmd {
	if m.scm {
		return m.command(ctx, "powershell.exe", eventArgs(unit, lines, true)...)
	}
	return m.command(ctx, m.journal, m.journalArgs(unit, lines, true)...)
}

// Windows tells whether these are Windows services (no systemd journal:
// the event log).
func (m Manager) Windows() bool { return m.scm }

// StatusTitle and JournalTitle name the status and the journal of unit.
func (m Manager) StatusTitle(unit string) string {
	if m.scm {
		return "Service " + unit
	}
	return "systemctl status " + unit
}

func (m Manager) JournalTitle(unit string) string {
	if m.scm {
		return "Event log: " + unit
	}
	return "journalctl -u " + unit
}

// JournalQuery picks lines of the whole journal.
type JournalQuery struct {
	Unit     string // "" for every unit
	Priority string // "" for all, "warning" or "err": that and worse
	Since    string // journalctl --since ("1 hour ago", "today"); "" for none
	Boot     bool   // this boot only
	Kernel   bool   // kernel messages only
	Lines    int    // the last lines to start with
}

// JournalArgs are journalctl's arguments for q, following when follow.
func (m Manager) JournalArgs(q JournalQuery, follow bool) []string {
	a := []string{"--no-pager", "-o", "short-iso", "-n", fmt.Sprint(max(1, q.Lines))}
	if m.User {
		a = append(a, "--user")
	}
	if q.Unit != "" {
		unit := q.Unit
		if !strings.Contains(unit, ".") {
			unit += ".service"
		}
		a = append(a, "-u", unit)
	}
	if q.Priority != "" {
		a = append(a, "-p", q.Priority)
	}
	if q.Since != "" {
		a = append(a, "--since", q.Since)
	}
	if q.Boot {
		a = append(a, "-b")
	}
	if q.Kernel {
		a = append(a, "-k")
	}
	if follow {
		a = append(a, "-f")
	}
	return a
}

// FollowSystemJournal is `journalctl -f` for q; the caller runs it.
func (m Manager) FollowSystemJournal(ctx context.Context, q JournalQuery) *exec.Cmd {
	return m.command(ctx, m.journal, m.JournalArgs(q, true)...)
}

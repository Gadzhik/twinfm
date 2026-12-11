// Package containers drives Docker or Podman through their command line.
package containers

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os/exec"
	"sort"
	"strings"
	"time"
)

// Engine is a container command: docker or podman.
type Engine struct {
	Name string // "docker" or "podman"
	Path string
}

// TestPath, when set, is used as the engine binary (tests).
var TestPath string

// Detect finds docker, else podman. ok is false when neither is there.
func Detect() (Engine, bool) {
	if TestPath != "" {
		return Engine{Name: "docker", Path: TestPath}, true
	}
	for _, n := range []string{"docker", "podman"} {
		if p, err := exec.LookPath(n); err == nil {
			return Engine{Name: n, Path: p}, true
		}
	}
	return Engine{}, false
}

// Container is one line of `ps -a`.
type Container struct {
	ID      string
	Name    string
	Image   string
	State   string // running, exited, paused, created, restarting…
	Status  string // "Up 2 hours", "Exited (0) 3 days ago"
	Ports   string
	Created time.Time
}

// Running tells whether the container runs (or is paused).
func (c Container) Running() bool {
	return c.State == "running" || c.State == "paused" || c.State == "restarting"
}

func (e Engine) command(ctx context.Context, args ...string) *exec.Cmd {
	cmd := exec.CommandContext(ctx, e.Path, args...)
	hideWindow(cmd)
	return cmd
}

// run runs a command and returns its output; stderr goes into the error.
func (e Engine) run(ctx context.Context, args ...string) ([]byte, error) {
	cmd := e.command(ctx, args...)
	var errb bytes.Buffer
	cmd.Stderr = &errb
	out, err := cmd.Output()
	if err != nil {
		msg := strings.TrimSpace(errb.String())
		if msg == "" {
			msg = err.Error()
		}
		return out, fmt.Errorf("%s %s: %s", e.Name, args[0], msg)
	}
	return out, nil
}

// List returns every container, running ones first, then by name.
func (e Engine) List(ctx context.Context) ([]Container, error) {
	out, err := e.run(ctx, "ps", "-a", "--no-trunc", "--format", "{{json .}}")
	if err != nil {
		return nil, err
	}
	cs, err := parsePS(out)
	if err != nil {
		return nil, err
	}
	sort.SliceStable(cs, func(i, j int) bool {
		if cs[i].Running() != cs[j].Running() {
			return cs[i].Running()
		}
		return cs[i].Name < cs[j].Name
	})
	return cs, nil
}

// parsePS reads both shapes: docker's JSON object per line, and podman's
// (an object per line with other field types, or one JSON array).
func parsePS(out []byte) ([]Container, error) {
	out = bytes.TrimSpace(out)
	var objs []map[string]any
	if len(out) > 0 && out[0] == '[' {
		if err := json.Unmarshal(out, &objs); err != nil {
			return nil, err
		}
	} else {
		for _, l := range bytes.Split(out, []byte("\n")) {
			if l = bytes.TrimSpace(l); len(l) == 0 {
				continue
			}
			var m map[string]any
			if err := json.Unmarshal(l, &m); err != nil {
				return nil, fmt.Errorf("unexpected ps output: %w", err)
			}
			objs = append(objs, m)
		}
	}
	cs := make([]Container, 0, len(objs))
	for _, m := range objs {
		c := Container{
			ID:     str(m, "ID", "Id"),
			Name:   strings.TrimPrefix(str(m, "Names", "Name"), "/"),
			Image:  str(m, "Image"),
			State:  strings.ToLower(str(m, "State")),
			Status: str(m, "Status"),
			Ports:  ports(m["Ports"]),
		}
		if len(c.ID) > 12 {
			c.ID = c.ID[:12]
		}
		switch v := m["Created"].(type) {
		case float64:
			c.Created = time.Unix(int64(v), 0)
		}
		if c.Created.IsZero() {
			c.Created, _ = time.Parse("2006-01-02 15:04:05 -0700 MST", str(m, "CreatedAt"))
		}
		if c.State == "" { // old docker: only the status text
			if strings.HasPrefix(c.Status, "Up") {
				c.State = "running"
			} else {
				c.State = "exited"
			}
		}
		cs = append(cs, c)
	}
	return cs, nil
}

// str returns the first of the keys present, joining lists with ", ".
func str(m map[string]any, keys ...string) string {
	for _, k := range keys {
		switch v := m[k].(type) {
		case string:
			return v
		case []any:
			var parts []string
			for _, x := range v {
				parts = append(parts, fmt.Sprint(x))
			}
			return strings.Join(parts, ", ")
		}
	}
	return ""
}

// ports renders docker's string or podman's list of mappings.
func ports(v any) string {
	switch p := v.(type) {
	case string:
		return p
	case []any:
		var parts []string
		for _, x := range p {
			m, ok := x.(map[string]any)
			if !ok {
				continue
			}
			host, _ := m["host_port"].(float64)
			ctr, _ := m["container_port"].(float64)
			proto, _ := m["protocol"].(string)
			ip, _ := m["host_ip"].(string)
			if ip == "" {
				ip = "0.0.0.0"
			}
			parts = append(parts, fmt.Sprintf("%s:%d->%d/%s", ip, int(host), int(ctr), proto))
		}
		return strings.Join(parts, ", ")
	}
	return ""
}

// Do runs an action on a container: start, stop, restart, pause, unpause, rm.
func (e Engine) Do(ctx context.Context, verb, id string) error {
	switch verb {
	case "start", "stop", "restart", "pause", "unpause", "rm":
	default:
		return errors.New("unknown container action " + verb)
	}
	_, err := e.run(ctx, verb, id)
	return err
}

// Inspect returns the container's JSON description.
func (e Engine) Inspect(ctx context.Context, id string) (string, error) {
	out, err := e.run(ctx, "inspect", id)
	return string(out), err
}

// Logs returns the last lines of the container's log (stdout and stderr).
func (e Engine) Logs(ctx context.Context, id string, tail int) (string, error) {
	cmd := e.command(ctx, "logs", "--tail", fmt.Sprint(tail), id)
	out, err := cmd.CombinedOutput()
	if err != nil {
		return string(out), fmt.Errorf("%s logs: %v", e.Name, err)
	}
	return string(out), nil
}

// FollowLogs starts `logs -f`: the returned command's output is the log
// as it grows (stdout and stderr together). The caller starts and stops it.
func (e Engine) FollowLogs(ctx context.Context, id string, tail int) *exec.Cmd {
	return e.command(ctx, "logs", "-f", "--tail", fmt.Sprint(tail), id)
}

// ShellCommand is the command line that opens a shell in the container,
// for a terminal (bash if the image has it, else sh). It names the engine
// by its name, found in PATH, so it reads the same in every shell. The
// script is in double quotes: cmd.exe does not take single quotes as
// quotes and would run >, && and || itself; bash, zsh, fish, nu and
// PowerShell read the double-quoted text unchanged (it has no $ or `).
func (e Engine) ShellCommand(id string) string {
	return fmt.Sprintf(`%s exec -it %s sh -c "command -v bash >/dev/null && exec bash || exec sh"`, e.Name, id)
}

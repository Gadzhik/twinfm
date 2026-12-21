package netcap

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

// Dumpcap is Wireshark's capture program, or "". On Linux it captures
// without an administrator when the user is in the wireshark group.
func Dumpcap() string {
	if p, err := exec.LookPath("dumpcap"); err == nil {
		return p
	}
	if runtime.GOOS == "windows" {
		for _, env := range []string{"ProgramFiles", "ProgramFiles(x86)"} {
			if d := os.Getenv(env); d != "" {
				p := filepath.Join(d, "Wireshark", "dumpcap.exe")
				if _, err := os.Stat(p); err == nil {
					return p
				}
			}
		}
	}
	return ""
}

// Interface is one a capture can listen on.
type Interface struct{ Name, Description string }

// Interfaces lists them as dumpcap -D does ("1. eth0", "2. \Device\NPF_{…} (Ethernet)").
func Interfaces(ctx context.Context, bin string) ([]Interface, error) {
	cmd := exec.CommandContext(ctx, bin, "-D")
	hideWindow(cmd)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		return nil, fmt.Errorf("dumpcap -D: %v %s", err, strings.TrimSpace(stderr.String()))
	}
	return parseInterfaces(string(out)), nil
}

func parseInterfaces(s string) []Interface {
	var out []Interface
	for _, l := range strings.Split(s, "\n") {
		l = strings.TrimSpace(l)
		n, rest, ok := strings.Cut(l, ". ")
		if !ok {
			continue
		}
		if _, err := strconv.Atoi(n); err != nil {
			continue
		}
		name, desc := rest, ""
		if i := strings.Index(rest, " ("); i > 0 && strings.HasSuffix(rest, ")") {
			name, desc = rest[:i], rest[i+2:len(rest)-1]
		}
		out = append(out, Interface{name, desc})
	}
	return out
}

// ErrNoRights is dumpcap refused the interface.
var ErrNoRights = errors.New("capturing needs the right to: on Linux, be in the wireshark group (then log in again); on Windows, Npcap installed")

// Record listens on iface for seconds (or until ctx ends) and writes
// a pcapng file. filter is a capture filter (tcpdump syntax), or "".
func Record(ctx context.Context, bin, iface, filter string, seconds int, out string) error {
	args := []string{"-i", iface, "-q", "-w", out, "-a", "duration:" + strconv.Itoa(seconds)}
	if filter != "" {
		args = append(args, "-f", filter)
	}
	cmd := exec.CommandContext(ctx, bin, args...)
	hideWindow(cmd)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	cmd.Cancel = func() error { return cmd.Process.Signal(os.Interrupt) }
	err := cmd.Run()
	msg := strings.TrimSpace(stderr.String())
	if err != nil && ctx.Err() == nil {
		if strings.Contains(msg, "ermission") || strings.Contains(msg, "privileges") {
			return ErrNoRights
		}
		return fmt.Errorf("dumpcap: %v %s", err, msg)
	}
	if fi, serr := os.Stat(out); serr != nil || fi.Size() == 0 {
		if msg == "" {
			msg = "no file was written"
		}
		return fmt.Errorf("dumpcap: %s", msg)
	}
	return nil
}

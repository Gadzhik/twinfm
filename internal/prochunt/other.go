//go:build !linux

package prochunt

import (
	"context"
	"os"
	"runtime"
	"strings"

	"github.com/shirou/gopsutil/v4/process"
)

// Scan looks at every process (Windows and macOS: what gopsutil gives).
func Scan(ctx context.Context) (*Result, error) {
	ps, err := process.ProcessesWithContext(ctx)
	if err != nil {
		return nil, err
	}
	r := &Result{}
	sysRoot := os.Getenv("SystemRoot")
	if sysRoot == "" {
		sysRoot = `C:\Windows`
	}
	for _, p := range ps {
		name, _ := p.NameWithContext(ctx)
		exe, err := p.ExeWithContext(ctx)
		if err != nil || exe == "" {
			r.Unreadable++
			continue
		}
		r.Scanned++
		u, _ := p.UsernameWithContext(ctx)
		add := func(fd Finding) {
			fd.PID, fd.Name, fd.Exe, fd.User = p.Pid, name, exe, u
			r.Findings = append(r.Findings, fd)
		}
		if _, err := os.Stat(exe); os.IsNotExist(err) {
			add(Finding{Status: Bad, Kind: "Program file deleted", Detail: "its file %s was deleted after it started: a usual way to hide", Args: []any{exe}})
		}
		if runtime.GOOS == "windows" {
			for _, fd := range winPlace(name, exe, sysRoot) {
				add(fd)
			}
		} else if strings.HasPrefix(exe, "/tmp/") || strings.HasPrefix(exe, "/private/tmp/") {
			add(Finding{Status: Warn, Kind: "Runs from a temporary folder", Detail: "%s: anyone may write there", Args: []any{exe}})
		}
	}
	return r, nil
}

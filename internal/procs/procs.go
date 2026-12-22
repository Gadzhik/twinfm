// Package procs lists running processes (through gopsutil, on Linux,
// Windows and macOS) and the ports they listen on.
package procs

import (
	"context"
	"errors"
	"fmt"
	"os"
	"sort"
	"strings"
	"time"

	"github.com/shirou/gopsutil/v4/net"
	"github.com/shirou/gopsutil/v4/process"
)

// Proc is one process at the moment of the last Sample.
type Proc struct {
	PID, PPID int32
	Name      string
	User      string
	CPU       float64 // percent of one core since the previous sample
	RSS       uint64  // resident memory, bytes
	Cmdline   string
	Exe       string
	Started   time.Time
	Ports     []string // listening, as "tcp 8080"
}

// Sampler lists processes; CPU use is measured between two samples, so it
// keeps the processes it saw.
type Sampler struct {
	seen map[int32]*process.Process
}

// NewSampler makes an empty sampler.
func NewSampler() *Sampler { return &Sampler{seen: map[int32]*process.Process{}} }

// Sample lists the processes now. Ones that cannot be read (other users'
// on some systems) still show their name and PID.
func (s *Sampler) Sample(ctx context.Context) ([]Proc, error) {
	ps, err := process.ProcessesWithContext(ctx)
	if err != nil {
		return nil, err
	}
	ports := listening(ctx)
	next := make(map[int32]*process.Process, len(ps))
	out := make([]Proc, 0, len(ps))
	for _, p := range ps {
		if old, ok := s.seen[p.Pid]; ok {
			p = old // keeps the previous CPU times
		}
		next[p.Pid] = p
		pr := Proc{PID: p.Pid, Ports: ports[p.Pid]}
		pr.Name, _ = p.NameWithContext(ctx)
		if pr.Name == "" {
			continue // gone meanwhile
		}
		pr.PPID, _ = p.PpidWithContext(ctx)
		pr.User, _ = p.UsernameWithContext(ctx)
		pr.CPU, _ = p.PercentWithContext(ctx, 0)
		if m, err := p.MemoryInfoWithContext(ctx); err == nil {
			pr.RSS = m.RSS
		}
		pr.Cmdline, _ = p.CmdlineWithContext(ctx)
		pr.Exe, _ = p.ExeWithContext(ctx)
		if ms, err := p.CreateTimeWithContext(ctx); err == nil {
			pr.Started = time.UnixMilli(ms)
		}
		out = append(out, pr)
	}
	s.seen = next
	return out, nil
}

// listening maps PIDs to the ports they listen on. What cannot be read
// (other users' sockets without root) is left out.
func listening(ctx context.Context) map[int32][]string {
	m := map[int32][]string{}
	cs, err := net.ConnectionsWithContext(ctx, "inet")
	if err != nil {
		return m
	}
	seen := map[string]bool{}
	for _, c := range cs {
		udp := c.Type == 2 // SOCK_DGRAM
		if c.Pid == 0 || (!udp && c.Status != "LISTEN") || (udp && c.Raddr.Port != 0) {
			continue
		}
		proto := "tcp"
		if udp {
			proto = "udp"
		}
		p := fmt.Sprintf("%s %d", proto, c.Laddr.Port)
		key := fmt.Sprint(c.Pid, p)
		if !seen[key] {
			seen[key] = true
			m[c.Pid] = append(m[c.Pid], p)
		}
	}
	for _, ps := range m {
		sort.Strings(ps)
	}
	return m
}

// ErrNotYours is a process of another user: only root may change it.
var ErrNotYours = errors.New("the process belongs to another user: only the administrator may do that")

// Kill ends a process: politely (SIGTERM; on Windows there is only the
// hard way) or at once (SIGKILL).
// ErrGone: the program ended before it was asked to.
var ErrGone = errors.New("the program has already ended")

func Kill(ctx context.Context, pid int32, force bool) error {
	if int(pid) == os.Getpid() {
		return fmt.Errorf("process %d is TwinFM itself", pid)
	}
	p, err := process.NewProcessWithContext(ctx, pid)
	if errors.Is(err, process.ErrorProcessNotRunning) {
		return ErrGone
	}
	if err != nil {
		return err
	}
	if force {
		err = p.KillWithContext(ctx)
	} else {
		err = p.TerminateWithContext(ctx)
	}
	if err != nil {
		return fmt.Errorf("process %d: %w", pid, err)
	}
	return nil
}

// Short is the command line cut to n characters.
func (p Proc) Short(n int) string {
	s := strings.Join(strings.Fields(p.Cmdline), " ")
	if s == "" {
		s = p.Name
	}
	if r := []rune(s); len(r) > n {
		s = string(r[:n-1]) + "…"
	}
	return s
}

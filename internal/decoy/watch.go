package decoy

import (
	"context"
	"path/filepath"
	"sort"
	"time"

	"github.com/fsnotify/fsnotify"
	"github.com/shirou/gopsutil/v4/process"
)

// Watch checks the decoys whenever their folders change, and every poll
// besides; alarm gets the decoys found not OK. A decoy is told once, until
// it is OK again (restored) or the list changes.
func Watch(ctx context.Context, s *Store, poll time.Duration, alarm func([]Result)) error {
	w, err := fsnotify.NewWatcher()
	if err != nil {
		return err
	}
	defer w.Close()
	told := map[string]State{}
	watched := map[string]bool{}
	sync := func() {
		dirs := map[string]bool{}
		for _, d := range s.All() {
			dirs[filepath.Dir(d.Path)] = true
		}
		for d := range dirs {
			if !watched[d] && w.Add(d) == nil {
				watched[d] = true
			}
		}
		for d := range watched {
			if !dirs[d] {
				w.Remove(d)
				delete(watched, d)
			}
		}
	}
	check := func() {
		sync()
		var bad []Result
		for _, d := range s.All() {
			r := Check(d)
			if r.State == OK {
				delete(told, d.Path)
				continue
			}
			if st, ok := told[d.Path]; ok && st == r.State {
				continue
			}
			told[d.Path] = r.State
			bad = append(bad, r)
		}
		if len(bad) > 0 {
			alarm(bad)
		}
	}
	check()
	tick := time.NewTicker(poll)
	defer tick.Stop()
	var soon <-chan time.Time
	for {
		select {
		case <-ctx.Done():
			return nil
		case <-tick.C:
			check()
		case _, ok := <-w.Events:
			if !ok {
				return nil
			}
			// a burst of changes: look once it settles a little
			if soon == nil {
				soon = time.After(300 * time.Millisecond)
			}
		case <-soon:
			soon = nil
			check()
		case <-s.Changed():
			check()
		case <-w.Errors:
		}
	}
}

// Writer is a process and how much it wrote since the last sample.
type Writer struct {
	PID   int32
	Name  string
	Bytes uint64
}

// IOSample is how much each process has written so far.
type IOSample map[int32]uint64

// SampleIO reads the written bytes of the processes this user may read.
func SampleIO(ctx context.Context) IOSample {
	out := IOSample{}
	ps, err := process.ProcessesWithContext(ctx)
	if err != nil {
		return out
	}
	for _, p := range ps {
		if io, err := p.IOCountersWithContext(ctx); err == nil {
			out[p.Pid] = max(io.WriteBytes, io.DiskWriteBytes) // macOS has only the second
		}
	}
	return out
}

// Writers are the processes that wrote most between two samples.
func Writers(ctx context.Context, before, now IOSample, n int) []Writer {
	var out []Writer
	for pid, w := range now {
		// A process missing from the sample before started since then (a
		// ransomware run just now): all it wrote counts. A smaller count
		// is a new process that got a used number.
		b, ok := before[pid]
		if !ok || w < b {
			b = 0
		}
		if w <= b {
			continue
		}
		out = append(out, Writer{PID: pid, Bytes: w - b})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Bytes > out[j].Bytes })
	out = out[:min(len(out), n)]
	for i := range out {
		if p, err := process.NewProcessWithContext(ctx, out[i].PID); err == nil {
			out[i].Name, _ = p.NameWithContext(ctx)
		}
	}
	return out
}

// Package sandbox runs a program cut off from the computer: through
// bubblewrap on Linux, with no network, no home folder, no other
// processes, no display or session bus, and only a fresh work folder to
// write in. The program's own folder is there to read.
package sandbox

import (
	"errors"
	"io/fs"
	"path/filepath"
	"sort"
	"time"
)

// ErrNoSandbox: there is no way to run one here.
var ErrNoSandbox = errors.New("no sandbox here: it needs bubblewrap (bwrap) on Linux")

// ErrNoStrace: a trace needs strace.
var ErrNoStrace = errors.New("tracing needs strace in /usr (the strace package)")

// Options say what to run and how.
type Options struct {
	Dir     string   // the program's folder, read-only at /sandbox/in
	Command []string // run in /sandbox/work; a relative program is looked up in /sandbox/in
	Network bool     // let it use the network
	Limit   time.Duration
	Work    string // the folder it may write in, empty: made in the temp folder
	Trace   bool   // trace what it does with strace (CanTrace)
}

// File is one file the program left in its work folder.
type File struct {
	Path string // relative
	Size int64
}

// Result is what happened.
type Result struct {
	Exit     int // -1: killed
	TimedOut bool
	Took     time.Duration
	Output   []byte // stdout and stderr, as they came, cut at OutputMax
	Cut      bool
	Work     string
	Files    []File
	Args     []string // the bwrap command line
	Trace    *Trace   // with Options.Trace
	TraceCut bool     // the trace was longer than TraceMax: the rest is not told
}

// TraceMax is how much of strace's output is read.
const TraceMax = 32 << 20

// OutputMax is how much output is kept.
const OutputMax = 1 << 20

type capped struct {
	b   []byte
	cut bool
	max int // 0: OutputMax
}

func (c *capped) Write(p []byte) (int, error) {
	max := OutputMax
	if c.max > 0 {
		max = c.max
	}
	if room := max - len(c.b); room > 0 {
		if len(p) > room {
			c.b = append(c.b, p[:room]...)
			c.cut = true
		} else {
			c.b = append(c.b, p...)
		}
	} else if len(p) > 0 {
		c.cut = true
	}
	return len(p), nil
}

func listFiles(dir string) []File {
	var out []File
	filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || len(out) >= 10000 {
			return nil
		}
		fi, err := d.Info()
		if err != nil {
			return nil
		}
		rel, _ := filepath.Rel(dir, p)
		out = append(out, File{rel, fi.Size()})
		return nil
	})
	sort.Slice(out, func(i, j int) bool { return out[i].Path < out[j].Path })
	return out
}

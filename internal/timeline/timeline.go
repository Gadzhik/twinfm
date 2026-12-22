// Package timeline lays the files of a folder out in time, as a forensic
// timeline (Sleuthkit's mactime) does: when each was modified (m), read
// (a), had its metadata changed (c) and was created (b, its birth), with
// the stamps that look set by hand (a file modified before it was born,
// or in the future). It writes CSV and Sleuthkit's body file format.
package timeline

import (
	"context"
	"encoding/csv"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"
)

// Stamps are one file's times; a zero one is not known on this system.
type Stamps struct {
	M, A, C, B time.Time
	Inode      uint64
	UID, GID   int64
}

// File is one file or folder.
type File struct {
	Path  string
	Size  int64
	Mode  fs.FileMode
	Times Stamps
	// signs that a stamp was set by hand (timestomping)
	Odd string
}

// Event is a moment: the files whose stamps fall on it, with which.
type Event struct {
	Time  time.Time
	Flags string // "macb", with "." for those not at this moment
	File  *File
}

// Options of a walk.
type Options struct {
	Limit int // files at most (0: 2 million)
	// folders not entered (beside /proc, /sys, /dev, /run when walking /)
	Skip []string
}

// Result is a walk.
type Result struct {
	Root      string
	Files     []*File
	Truncated bool
	Errors    int // entries that could not be read
	Birth     bool
}

var now = time.Now

// Walk gathers the files under root, not following links.
func Walk(ctx context.Context, root string, o Options) (*Result, error) {
	if o.Limit <= 0 {
		o.Limit = 2_000_000
	}
	root = filepath.Clean(root)
	skip := map[string]bool{}
	for _, s := range o.Skip {
		skip[filepath.Clean(s)] = true
	}
	if root == "/" {
		for _, s := range []string{"/proc", "/sys", "/dev", "/run"} {
			skip[s] = true
		}
	}
	r := &Result{Root: root}
	err := filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			r.Errors++
			if d != nil && d.IsDir() {
				return fs.SkipDir
			}
			return nil
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if d.IsDir() && skip[p] && p != root {
			return fs.SkipDir
		}
		if len(r.Files) >= o.Limit {
			r.Truncated = true
			return fs.SkipAll
		}
		f, err := stat(p)
		if err != nil {
			r.Errors++
			return nil
		}
		if !f.Times.B.IsZero() {
			r.Birth = true
		}
		f.Odd = odd(f.Times)
		r.Files = append(r.Files, f)
		return nil
	})
	if err != nil && err != ctx.Err() {
		return r, err
	}
	return r, ctx.Err()
}

// odd tells the stamps that do not happen by themselves.
func odd(t Stamps) string {
	const slack = 2 * time.Second
	switch {
	case !t.B.IsZero() && t.M.Before(t.B.Add(-slack)):
		// copying with cp -p, tar, unzip or rsync -t also does this: a sign, not proof
		return "modified before it was created: the time was set back, or the file was copied keeping its time"
	case t.M.After(now().Add(24 * time.Hour)):
		return "modified in the future"
	case !t.C.IsZero() && t.M.After(t.C.Add(slack)):
		return "modified after its last metadata change: the system never does this"
	}
	return ""
}

// Events lays the files out in time, from from to to (zero: open),
// earliest first; flags keeps only those kinds (some of "macb"; "" all).
func (r *Result) Events(from, to time.Time, kinds string) []Event {
	if kinds == "" {
		kinds = "macb"
	}
	var out []Event
	for _, f := range r.Files {
		ts := [4]time.Time{f.Times.M, f.Times.A, f.Times.C, f.Times.B}
		done := [4]bool{}
		for i, t := range ts {
			if t.IsZero() || done[i] || !strings.ContainsRune(kinds, rune("macb"[i])) {
				continue
			}
			if !from.IsZero() && t.Before(from) || !to.IsZero() && t.After(to) {
				continue
			}
			flags := []byte("....")
			for j, u := range ts {
				if !u.IsZero() && u.Equal(t) && strings.ContainsRune(kinds, rune("macb"[j])) {
					flags[j] = "macb"[j]
					done[j] = true
				}
			}
			out = append(out, Event{t, string(flags), f})
		}
	}
	sort.SliceStable(out, func(i, j int) bool {
		if !out[i].Time.Equal(out[j].Time) {
			return out[i].Time.Before(out[j].Time)
		}
		return out[i].File.Path < out[j].File.Path
	})
	return out
}

// Bucket is how many events fall in a stretch of time.
type Bucket struct {
	Start time.Time
	Count int
}

// Histogram counts events by step (an hour, a day), so a burst shows.
func Histogram(evs []Event, step time.Duration) []Bucket {
	var out []Bucket
	for _, e := range evs {
		t := e.Time.Local()
		var s time.Time
		if step >= 24*time.Hour {
			s = time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, time.Local)
		} else {
			s = t.Truncate(step)
		}
		if n := len(out); n > 0 && out[n-1].Start.Equal(s) {
			out[n-1].Count++
		} else {
			out = append(out, Bucket{s, 1})
		}
	}
	return out
}

// WriteCSV writes the events with a header line.
func WriteCSV(w io.Writer, evs []Event) error {
	cw := csv.NewWriter(w)
	cw.Write([]string{"time", "macb", "size", "mode", "uid", "gid", "inode", "path", "note"})
	for _, e := range evs {
		f := e.File
		cw.Write([]string{e.Time.Local().Format(time.RFC3339Nano), e.Flags, strconv.FormatInt(f.Size, 10), f.Mode.String(),
			strconv.FormatInt(f.Times.UID, 10), strconv.FormatInt(f.Times.GID, 10), strconv.FormatUint(f.Times.Inode, 10), f.Path, f.Odd})
	}
	cw.Flush()
	return cw.Error()
}

// WriteBody writes Sleuthkit's body file (3.x):
// MD5|name|inode|mode_as_string|UID|GID|size|atime|mtime|ctime|crtime,
// the times in seconds, 0 when not known. `mactime -b file` reads it.
func WriteBody(w io.Writer, files []*File) error {
	sec := func(t time.Time) int64 {
		if t.IsZero() {
			return 0
		}
		return t.Unix()
	}
	for _, f := range files {
		name := strings.ReplaceAll(f.Path, "|", "\\|")
		if _, err := fmt.Fprintf(w, "0|%s|%d|%s|%d|%d|%d|%d|%d|%d|%d\n", name, f.Times.Inode, f.Mode.String(), f.Times.UID, f.Times.GID, f.Size,
			sec(f.Times.A), sec(f.Times.M), sec(f.Times.C), sec(f.Times.B)); err != nil {
			return err
		}
	}
	return nil
}

func lstat(p string) (os.FileInfo, error) { return os.Lstat(p) }

// Texts are the notes on odd stamps, for the translations.
var Texts = []string{
	"modified before it was created: the time was set back, or the file was copied keeping its time",
	"modified in the future",
	"modified after its last metadata change: the system never does this",
}

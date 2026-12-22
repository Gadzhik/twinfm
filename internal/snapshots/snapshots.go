// Package snapshots finds the snapshots the system keeps of a disk: btrfs
// snapshots made by snapper on Linux, shadow copies ("Previous versions")
// on Windows, Time Machine backups on macOS, and where a file is in each.
// It only reads them.
package snapshots

import (
	"errors"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

// Snap is one snapshot of a disk (a volume).
type Snap struct {
	ID   string    // "12" (snapper), "3" (shadow copy), "2026-12-22-101010" (Time Machine)
	Time time.Time // when it was made
	Note string    // its description, if it has one
	Kind string    // "snapper", "shadow", "timemachine"
	vol  string    // the volume's root on the disk now
	base string    // where the volume's root is in the snapshot
	alts []string  // Time Machine: the volumes kept in the backup
	raw  bool      // base is a device path (\\?\GLOBALROOT\…): joined as text
}

// Path is where p (on the volume) is in the snapshot.
func (s Snap) Path(p string) string {
	rel, err := filepath.Rel(s.vol, p)
	if err != nil || rel == "." {
		rel = ""
	}
	if s.raw {
		if rel == "" {
			return s.base + `\`
		}
		return s.base + `\` + rel
	}
	if len(s.alts) > 0 {
		for _, a := range s.alts {
			if q := filepath.Join(a, rel); exists(q) {
				return q
			}
		}
		return filepath.Join(s.alts[0], rel)
	}
	return filepath.Join(s.base, rel)
}

func exists(p string) bool {
	_, err := os.Lstat(p)
	return err == nil
}

// Errors that say why no snapshot is shown; Why says what to do.
var (
	ErrNone      = errors.New("no snapshots of this disk")
	ErrNoAccess  = errors.New("the snapshots cannot be read")
	ErrNoSupport = errors.New("this disk has no snapshots")
)

// Problem is an error with the place it is about.
type Problem struct {
	Err   error  // one of the errors above
	Where string // the volume, or the snapshots' folder
	Hint  string // a fixed hint, to be translated
}

func (p *Problem) Error() string { return p.Err.Error() + ": " + p.Where }
func (p *Problem) Unwrap() error { return p.Err }

// For lists the snapshots of the volume p is on, the newest first.
func For(p string) ([]Snap, error) {
	p, err := filepath.Abs(p)
	if err != nil {
		return nil, err
	}
	snaps, err := forOS(p)
	sort.Slice(snaps, func(i, j int) bool { return snaps[i].Time.After(snaps[j].Time) })
	return snaps, err
}

// State is how a file is in one or more snapshots in a row.
type State struct {
	Path        string // in the newest of them
	Size        int64
	MTime       time.Time
	Dir         bool
	First, Last Snap // the oldest and the newest snapshot with it
	Count       int
}

// States are the different states of p in the snapshots, the newest
// first: snapshots in a row where it is the same (size and time) are one.
func States(snaps []Snap, p string) []State {
	var out []State
	for _, s := range snaps { // newest first
		q := s.Path(p)
		fi, err := os.Stat(q)
		if err != nil {
			continue
		}
		if n := len(out); n > 0 {
			o := &out[n-1]
			if o.Size == fi.Size() && o.MTime.Equal(fi.ModTime()) && o.Dir == fi.IsDir() {
				o.First = s
				o.Count++
				continue
			}
		}
		out = append(out, State{Path: q, Size: fi.Size(), MTime: fi.ModTime(), Dir: fi.IsDir(), First: s, Last: s, Count: 1})
	}
	return out
}

func trimAll(s string) string { return strings.TrimSpace(s) }

// Make is a snapshot whose copy of the volume vol is at base (for tests,
// and for snapshots found elsewhere).
func Make(kind, id string, t time.Time, note, vol, base string) Snap {
	return Snap{ID: id, Time: t, Note: note, Kind: kind, vol: vol, base: base}
}

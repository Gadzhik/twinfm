// Package syncthing shows what Syncthing does with a folder: its sync
// state through Syncthing's own REST API, when Syncthing runs here, and
// from the files themselves, whether it runs or not, the conflict copies
// it made (name.sync-conflict-…) and the old versions it kept
// (.stversions).
package syncthing

import (
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"
)

// Root finds the Syncthing folder a path lies in, by the .stfolder
// marker Syncthing keeps at the top of each; "" when there is none.
func Root(path string) string {
	p, err := filepath.Abs(path)
	if err != nil {
		return ""
	}
	for {
		if fi, err := os.Stat(filepath.Join(p, ".stfolder")); err == nil && fi.IsDir() {
			return p
		}
		up := filepath.Dir(p)
		if up == p {
			return ""
		}
		p = up
	}
}

// name.sync-conflict-20261222-130500-ABCDEFG.ext
var conflictRe = regexp.MustCompile(`^(.*)\.sync-conflict-(\d{8}-\d{6})-([A-Z0-9]{7})(\.[^.]*)?$`)

// Conflict is a conflict copy beside the file it is a copy of.
type Conflict struct {
	Path     string    // the conflict copy
	Original string    // the file it conflicts with (may be gone)
	When     time.Time // when Syncthing made it (local time)
	Device   string    // the first letters of the device whose change lost
	Size     int64
}

// ParseConflict tells a conflict copy's original name, time and device.
func ParseConflict(name string) (orig string, when time.Time, device string, ok bool) {
	m := conflictRe.FindStringSubmatch(name)
	if m == nil {
		return "", time.Time{}, "", false
	}
	when, err := time.ParseInLocation("20060102-150405", m[2], time.Local)
	if err != nil {
		return "", time.Time{}, "", false
	}
	return m[1] + m[4], when, m[3], true
}

// MaxConflicts is the most conflicts Conflicts gives.
const MaxConflicts = 1000

// Conflicts lists the conflict copies under dir (not in .stversions),
// newest first.
func Conflicts(dir string) []Conflict {
	var out []Conflict
	filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if d.IsDir() {
			if n := d.Name(); p != dir && (n == ".stversions" || n == ".stfolder" || n == ".git") {
				return filepath.SkipDir
			}
			return nil
		}
		orig, when, dev, ok := ParseConflict(d.Name())
		if !ok {
			return nil
		}
		c := Conflict{Path: p, Original: filepath.Join(filepath.Dir(p), orig), When: when, Device: dev}
		if fi, err := d.Info(); err == nil {
			c.Size = fi.Size()
		}
		out = append(out, c)
		if len(out) >= MaxConflicts {
			return filepath.SkipAll
		}
		return nil
	})
	sort.Slice(out, func(i, j int) bool { return out[i].When.After(out[j].When) })
	return out
}

// Version is an old version Syncthing kept of a file.
type Version struct {
	Path string
	When time.Time // when it was replaced; zero for trash-can versioning
	Size int64
}

// name~20261222-130500.ext
var versionRe = regexp.MustCompile(`^(.*)~(\d{8}-\d{6})(\.[^.]*)?$`)

// Versions lists the old versions of a file of the folder root, newest
// first: name~stamp.ext (simple, staggered versioning) and the file
// under its own name (trash can).
func Versions(root, file string) []Version {
	rel, err := filepath.Rel(root, file)
	if err != nil || strings.HasPrefix(rel, "..") {
		return nil
	}
	dir := filepath.Join(root, ".stversions", filepath.Dir(rel))
	base := filepath.Base(rel)
	es, err := os.ReadDir(dir)
	if err != nil {
		return nil
	}
	var out []Version
	for _, e := range es {
		if e.IsDir() {
			continue
		}
		n := e.Name()
		v := Version{Path: filepath.Join(dir, n)}
		if m := versionRe.FindStringSubmatch(n); m != nil && m[1]+m[3] == base {
			v.When, _ = time.ParseInLocation("20060102-150405", m[2], time.Local)
		} else if n != base {
			continue
		}
		if fi, err := e.Info(); err == nil {
			v.Size = fi.Size()
		}
		out = append(out, v)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].When.After(out[j].When) })
	return out
}

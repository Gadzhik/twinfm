// Package vfs provides a uniform file system abstraction over local disks,
// archives and network (SFTP/FTP) locations.
package vfs

import (
	"errors"
	"io"
	"io/fs"
	"path"
	"sort"
	"strings"
	"time"
)

// ErrReadOnly is returned by file systems that do not support writing.
var ErrReadOnly = errors.New("file system is read-only")

// Entry describes a single directory entry.
type Entry struct {
	Name    string
	Size    int64
	Mode    fs.FileMode
	ModTime time.Time
	IsDir   bool
	IsLink  bool
	// Attrs are the Windows attributes of a local file as "RHSA" with "-"
	// for the ones not set (read-only, hidden, system, archive); empty
	// elsewhere.
	Attrs string
}

// Hidden reports a dot file or, on Windows, a file with the hidden attribute.
func (e Entry) Hidden() bool {
	return strings.HasPrefix(e.Name, ".") || (len(e.Attrs) > 1 && e.Attrs[1] == 'H')
}

// Ext returns the lower-case extension without the dot.
func (e Entry) Ext() string {
	if e.IsDir {
		return ""
	}
	ext := path.Ext(e.Name)
	if ext == "" || ext == e.Name {
		return ""
	}
	return strings.ToLower(ext[1:])
}

// FS is the common interface for all file systems. Paths are always
// slash-separated and absolute within the file system ("/" is the root),
// except for the local FS on Windows where paths look like "C:/dir".
type FS interface {
	// Scheme is a short identifier, e.g. "local", "zip", "sftp".
	Scheme() string
	// ID uniquely identifies this FS instance (used for address bar / equality).
	ID() string
	// Label is a short human readable name for tabs.
	Label() string
	List(dir string) ([]Entry, error)
	Stat(p string) (Entry, error)
	Open(p string) (io.ReadCloser, error)
	Create(p string) (io.WriteCloser, error)
	Mkdir(p string) error
	Remove(p string) error // removes a file or an empty directory
	Rename(from, to string) error
	Join(elem ...string) string
	Parent(p string) string
	Root(p string) string // root of the given path ("/" or "C:/")
	ReadOnly() bool
	Close() error
}

// Chmoder is implemented by file systems that support changing permissions.
type Chmoder interface {
	Chmod(p string, mode fs.FileMode) error
}

// LocalPather is implemented by file systems backed by the local disk.
type LocalPather interface {
	LocalPath(p string) string
}

// SlashJoin joins path elements using forward slashes and cleans the result.
func SlashJoin(elem ...string) string {
	p := path.Join(elem...)
	if p == "" {
		return "/"
	}
	return p
}

// SlashParent returns the parent of a slash-separated path.
func SlashParent(p string) string {
	if p == "/" || p == "" {
		return "/"
	}
	d := path.Dir(strings.TrimSuffix(p, "/"))
	if d == "." {
		return "/"
	}
	return d
}

// Base returns the last element of p.
func Base(p string) string {
	p = strings.TrimSuffix(p, "/")
	if i := strings.LastIndex(p, "/"); i >= 0 {
		return p[i+1:]
	}
	return p
}

// SortMode selects the sort column.
type SortMode int

const (
	SortName SortMode = iota
	SortExt
	SortSize
	SortTime
)

// SortEntries sorts entries with directories first.
func SortEntries(es []Entry, mode SortMode, desc bool) {
	sort.SliceStable(es, func(i, j int) bool {
		a, b := es[i], es[j]
		if a.IsDir != b.IsDir {
			return a.IsDir
		}
		var less, eq bool
		switch mode {
		case SortExt:
			ea, eb := a.Ext(), b.Ext()
			less, eq = ea < eb, ea == eb
		case SortSize:
			less, eq = a.Size < b.Size, a.Size == b.Size
		case SortTime:
			less, eq = a.ModTime.Before(b.ModTime), a.ModTime.Equal(b.ModTime)
		}
		if mode == SortName || eq {
			na, nb := strings.ToLower(a.Name), strings.ToLower(b.Name)
			if na == nb {
				less = a.Name < b.Name
			} else {
				less = na < nb
			}
			if mode != SortName {
				return less // secondary key always ascending
			}
		}
		if desc {
			return !less
		}
		return less
	})
}

// Walk walks the tree rooted at root calling fn for every entry (excluding root).
// If fn returns fs.SkipDir for a directory, its contents are skipped.
func Walk(f FS, root string, fn func(p string, e Entry) error) error {
	entries, err := f.List(root)
	if err != nil {
		return err
	}
	for _, e := range entries {
		p := f.Join(root, e.Name)
		if err := fn(p, e); err != nil {
			if errors.Is(err, fs.SkipDir) {
				continue
			}
			return err
		}
		if e.IsDir && !e.IsLink {
			if err := Walk(f, p, fn); err != nil {
				return err
			}
		}
	}
	return nil
}

// RemoveAll removes p and everything below it.
func RemoveAll(f FS, p string) error {
	e, err := f.Stat(p)
	if err != nil {
		return err
	}
	if e.IsDir && !e.IsLink {
		entries, err := f.List(p)
		if err != nil {
			return err
		}
		for _, c := range entries {
			if err := RemoveAll(f, f.Join(p, c.Name)); err != nil {
				return err
			}
		}
	}
	return f.Remove(p)
}

// MkdirAll creates p and any missing parents.
func MkdirAll(f FS, p string) error {
	if e, err := f.Stat(p); err == nil {
		if e.IsDir {
			return nil
		}
		return errors.New(p + " exists and is not a directory")
	}
	parent := f.Parent(p)
	if parent != p && parent != f.Root(p) {
		if err := MkdirAll(f, parent); err != nil {
			return err
		}
	}
	return f.Mkdir(p)
}

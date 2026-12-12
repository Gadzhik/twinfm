package vfs

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
)

// ProcFS shows a process's /proc folder read-only: its open files (fd/),
// cwd and root as links to follow, and environ and cmdline one entry to a
// line instead of NUL-separated. Paths are the real ones (/proc/PID/…).
type ProcFS struct {
	l    *Local
	pid  int
	name string
}

// NewProcFS is the /proc folder of process pid called name.
func NewProcFS(pid int, name string) *ProcFS { return &ProcFS{l: NewLocal(), pid: pid, name: name} }

// ProcDir is the folder of process pid.
func ProcDir(pid int) string { return fmt.Sprintf("/proc/%d", pid) }

func (f *ProcFS) Scheme() string             { return "proc" }
func (f *ProcFS) ID() string                 { return fmt.Sprintf("proc://%d", f.pid) }
func (f *ProcFS) Label() string              { return f.name }
func (f *ProcFS) ReadOnly() bool             { return true }
func (f *ProcFS) Close() error               { return nil }
func (f *ProcFS) Join(elem ...string) string { return SlashJoin(elem...) }
func (f *ProcFS) Parent(p string) string     { return SlashParent(p) }
func (f *ProcFS) Root(string) string         { return ProcDir(f.pid) }

// nulFiles are the files whose entries are separated by NUL.
var nulFiles = map[string]bool{"environ": true, "cmdline": true}

func (f *ProcFS) List(dir string) ([]Entry, error) {
	es, err := f.l.List(dir)
	if err != nil {
		return nil, procErr(err)
	}
	return es, nil
}

func (f *ProcFS) Stat(p string) (Entry, error) {
	e, err := f.l.Stat(p)
	return e, procErr(err)
}

func (f *ProcFS) Open(p string) (io.ReadCloser, error) {
	r, err := f.l.Open(p)
	if err != nil {
		return nil, procErr(err)
	}
	if !nulFiles[Base(p)] {
		return r, nil
	}
	defer r.Close()
	b, err := io.ReadAll(io.LimitReader(r, 4<<20))
	if err != nil {
		return nil, procErr(err)
	}
	b = bytes.TrimRight(b, "\x00")
	return io.NopCloser(bytes.NewReader(append(bytes.ReplaceAll(b, []byte{0}, []byte{'\n'}), '\n'))), nil
}

// Readlink is where a link points: a file, or "socket:[…]", "pipe:[…]"
// for those.
func (f *ProcFS) Readlink(p string) (string, error) {
	t, err := os.Readlink(p)
	return t, procErr(err)
}

func (f *ProcFS) Create(string) (io.WriteCloser, error) { return nil, ErrReadOnly }
func (f *ProcFS) Mkdir(string) error                    { return ErrReadOnly }
func (f *ProcFS) Remove(string) error                   { return ErrReadOnly }
func (f *ProcFS) Rename(string, string) error           { return ErrReadOnly }

// procErr says why a process's file cannot be read: it belongs to another
// user, or the process has ended.
func procErr(err error) error {
	if err == nil {
		return nil
	}
	switch {
	case errors.Is(err, os.ErrPermission):
		return fmt.Errorf("%w (the process belongs to another user: only root reads this)", err)
	case errors.Is(err, os.ErrNotExist) && strings.HasPrefix(errPath(err), "/proc/"):
		return fmt.Errorf("%w (the process may have ended)", err)
	}
	return err
}

func errPath(err error) string {
	var pe *os.PathError
	if errors.As(err, &pe) {
		return pe.Path
	}
	return ""
}

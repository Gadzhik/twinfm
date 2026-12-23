package vfs

import (
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"runtime"
	"strings"
)

// Local is the local disk file system.
type Local struct{}

// NewLocal returns the local file system.
func NewLocal() *Local { return &Local{} }

func (l *Local) Scheme() string { return "local" }
func (l *Local) ID() string     { return "local" }
func (l *Local) Label() string  { return "local" }
func (l *Local) ReadOnly() bool { return false }
func (l *Local) Close() error   { return nil }

// LocalPath converts a VFS path into an OS path.
func (l *Local) LocalPath(p string) string { return filepath.FromSlash(p) }

// FromOS converts an OS path into a VFS path.
func FromOS(p string) string {
	p = filepath.ToSlash(filepath.Clean(p))
	if runtime.GOOS == "windows" && len(p) == 2 && p[1] == ':' {
		p += "/"
	}
	return p
}

func entryFromInfo(name string, fi fs.FileInfo) Entry {
	return Entry{
		Name:    name,
		Size:    fi.Size(),
		Mode:    fi.Mode(),
		ModTime: fi.ModTime(),
		IsDir:   fi.IsDir(),
		IsLink:  isLink(fi.Mode()),
		Attrs:   fileAttrs(fi),
	}
}

// isLink: a symbolic link, or on Windows another reparse point Go reports
// as irregular, a junction (mklink /J) above all. Taken as a link, it is
// followed to show where it leads but never walked into when a folder is
// deleted, copied or measured.
func isLink(m fs.FileMode) bool {
	return m&fs.ModeSymlink != 0 || (runtime.GOOS == "windows" && m&fs.ModeIrregular != 0)
}

func (l *Local) List(dir string) ([]Entry, error) {
	des, err := os.ReadDir(l.LocalPath(dir))
	if err != nil {
		return nil, err
	}
	out := make([]Entry, 0, len(des))
	for _, de := range des {
		fi, err := de.Info()
		if err != nil {
			continue
		}
		e := entryFromInfo(de.Name(), fi)
		if e.IsLink {
			// follow the link to know whether it points to a directory
			if t, err := os.Stat(filepath.Join(l.LocalPath(dir), de.Name())); err == nil {
				e.IsDir = t.IsDir()
				if !t.IsDir() {
					e.Size = t.Size()
				}
			}
		}
		out = append(out, e)
	}
	return out, nil
}

func (l *Local) Stat(p string) (Entry, error) {
	fi, err := os.Lstat(l.LocalPath(p))
	if err != nil {
		return Entry{}, err
	}
	e := entryFromInfo(Base(p), fi)
	if e.IsLink {
		if t, err := os.Stat(l.LocalPath(p)); err == nil {
			e.IsDir = t.IsDir()
		}
	}
	return e, nil
}

func (l *Local) Open(p string) (io.ReadCloser, error) { return os.Open(l.LocalPath(p)) }

func (l *Local) Create(p string) (io.WriteCloser, error) {
	return os.OpenFile(l.LocalPath(p), os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o644)
}

func (l *Local) Mkdir(p string) error  { return os.Mkdir(l.LocalPath(p), 0o755) }
func (l *Local) Remove(p string) error { return os.Remove(l.LocalPath(p)) }
func (l *Local) Rename(from, to string) error {
	return os.Rename(l.LocalPath(from), l.LocalPath(to))
}
func (l *Local) Chmod(p string, mode fs.FileMode) error { return os.Chmod(l.LocalPath(p), mode) }

func (l *Local) Join(elem ...string) string {
	p := path.Join(elem...)
	return fixDrive(p)
}

func fixDrive(p string) string {
	if len(p) == 2 && p[1] == ':' {
		return p + "/"
	}
	if p == "" {
		return "/"
	}
	return p
}

func (l *Local) Root(p string) string {
	if len(p) >= 2 && p[1] == ':' {
		return strings.ToUpper(p[:1]) + ":/"
	}
	if strings.HasPrefix(p, "//") { // UNC path //server/share
		parts := strings.SplitN(strings.TrimPrefix(p, "//"), "/", 3)
		if len(parts) >= 2 {
			return "//" + parts[0] + "/" + parts[1]
		}
	}
	return "/"
}

func (l *Local) Parent(p string) string {
	root := l.Root(p)
	if strings.EqualFold(strings.TrimSuffix(p, "/"), strings.TrimSuffix(root, "/")) || p == root {
		return root
	}
	return fixDrive(path.Dir(strings.TrimSuffix(p, "/")))
}

// HomeDir returns the user's home directory as a VFS path.
func HomeDir() string {
	h, err := os.UserHomeDir()
	if err != nil {
		return "/"
	}
	return FromOS(h)
}

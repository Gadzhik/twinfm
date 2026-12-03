package vfs

import (
	"archive/tar"
	"archive/zip"
	"compress/bzip2"
	"compress/gzip"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"sort"
	"strings"
)

// IsArchive reports whether the file name looks like a supported archive.
func IsArchive(name string) bool { return archiveKind(name) != "" }

func archiveKind(name string) string {
	n := strings.ToLower(name)
	switch {
	case strings.HasSuffix(n, ".zip"), strings.HasSuffix(n, ".jar"),
		strings.HasSuffix(n, ".apk"), strings.HasSuffix(n, ".docx"),
		strings.HasSuffix(n, ".xlsx"), strings.HasSuffix(n, ".odt"), strings.HasSuffix(n, ".epub"):
		return "zip"
	case strings.HasSuffix(n, ".tar"):
		return "tar"
	case strings.HasSuffix(n, ".tar.gz"), strings.HasSuffix(n, ".tgz"):
		return "tgz"
	case strings.HasSuffix(n, ".tar.bz2"), strings.HasSuffix(n, ".tbz2"), strings.HasSuffix(n, ".tbz"):
		return "tbz"
	}
	return ""
}

type archNode struct {
	entry    Entry
	children map[string]*archNode
	zipFile  *zip.File
	tarName  string // original name inside the tar stream
}

// Archive is a read-only FS over a zip or tar archive.
type Archive struct {
	kind     string
	parentID string
	srcPath  string // path within parent FS (for display)
	local    string // local file with archive data
	tmp      bool   // local is a temporary copy
	zr       *zip.ReadCloser
	root     *archNode
}

// OpenArchive opens the archive at p within the parent file system.
func OpenArchive(parent FS, p string) (*Archive, error) {
	kind := archiveKind(p)
	if kind == "" {
		return nil, errors.New("unsupported archive type")
	}
	a := &Archive{kind: kind, parentID: parent.ID(), srcPath: p}
	if lp, ok := parent.(LocalPather); ok {
		a.local = lp.LocalPath(p)
	} else {
		// fetch to a temporary local file
		rc, err := parent.Open(p)
		if err != nil {
			return nil, err
		}
		tf, err := os.CreateTemp("", "twinfm-arch-*")
		if err != nil {
			rc.Close()
			return nil, err
		}
		_, err = io.Copy(tf, rc)
		rc.Close()
		tf.Close()
		if err != nil {
			os.Remove(tf.Name())
			return nil, err
		}
		a.local, a.tmp = tf.Name(), true
	}
	a.root = &archNode{entry: Entry{Name: "/", IsDir: true, Mode: fs.ModeDir | 0o755}, children: map[string]*archNode{}}
	var err error
	if kind == "zip" {
		err = a.indexZip()
	} else {
		err = a.indexTar()
	}
	if err != nil {
		a.Close()
		return nil, err
	}
	return a, nil
}

func (a *Archive) node(p string, create bool) *archNode {
	p = strings.Trim(path.Clean("/"+p), "/")
	n := a.root
	if p == "" {
		return n
	}
	for _, part := range strings.Split(p, "/") {
		c, ok := n.children[part]
		if !ok {
			if !create {
				return nil
			}
			c = &archNode{entry: Entry{Name: part, IsDir: true, Mode: fs.ModeDir | 0o755}, children: map[string]*archNode{}}
			n.children[part] = c
		}
		n = c
	}
	return n
}

func (a *Archive) add(name string, e Entry) *archNode {
	name = strings.Trim(path.Clean("/"+name), "/")
	if name == "" {
		return a.root
	}
	n := a.node(name, true)
	children := n.children
	e.Name = path.Base(name)
	n.entry = e
	if e.IsDir {
		n.children = children
	}
	return n
}

func (a *Archive) indexZip() error {
	zr, err := zip.OpenReader(a.local)
	if err != nil {
		return err
	}
	a.zr = zr
	for _, f := range zr.File {
		isDir := strings.HasSuffix(f.Name, "/")
		e := Entry{Size: int64(f.UncompressedSize64), Mode: f.Mode(), ModTime: f.Modified, IsDir: isDir}
		if isDir {
			e.Mode |= fs.ModeDir
		}
		n := a.add(f.Name, e)
		if !isDir {
			n.zipFile = f
		}
	}
	return nil
}

func (a *Archive) tarReader() (*tar.Reader, io.Closer, error) {
	f, err := os.Open(a.local)
	if err != nil {
		return nil, nil, err
	}
	var r io.Reader = f
	switch a.kind {
	case "tgz":
		gz, err := gzip.NewReader(f)
		if err != nil {
			f.Close()
			return nil, nil, err
		}
		r = gz
	case "tbz":
		r = bzip2.NewReader(f)
	}
	return tar.NewReader(r), f, nil
}

func (a *Archive) indexTar() error {
	tr, c, err := a.tarReader()
	if err != nil {
		return err
	}
	defer c.Close()
	for {
		h, err := tr.Next()
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return err
		}
		fi := h.FileInfo()
		e := Entry{Size: h.Size, Mode: fi.Mode(), ModTime: h.ModTime, IsDir: h.Typeflag == tar.TypeDir,
			IsLink: h.Typeflag == tar.TypeSymlink}
		n := a.add(h.Name, e)
		n.tarName = h.Name
	}
}

func (a *Archive) Scheme() string { return a.kind }
func (a *Archive) ID() string     { return a.parentID + "!" + a.srcPath }
func (a *Archive) Label() string  { return Base(a.srcPath) }
func (a *Archive) ReadOnly() bool { return true }

// Source returns the parent FS ID and the archive path inside it.
func (a *Archive) Source() (string, string) { return a.parentID, a.srcPath }

func (a *Archive) Close() error {
	if a.zr != nil {
		a.zr.Close()
	}
	if a.tmp {
		os.Remove(a.local)
	}
	return nil
}

func (a *Archive) List(dir string) ([]Entry, error) {
	n := a.node(dir, false)
	if n == nil || !n.entry.IsDir {
		return nil, fs.ErrNotExist
	}
	out := make([]Entry, 0, len(n.children))
	for _, c := range n.children {
		out = append(out, c.entry)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out, nil
}

func (a *Archive) Stat(p string) (Entry, error) {
	n := a.node(p, false)
	if n == nil {
		return Entry{}, fs.ErrNotExist
	}
	return n.entry, nil
}

type multiCloser struct {
	io.Reader
	c io.Closer
}

func (m multiCloser) Close() error { return m.c.Close() }

func (a *Archive) Open(p string) (io.ReadCloser, error) {
	n := a.node(p, false)
	if n == nil {
		return nil, fs.ErrNotExist
	}
	if n.entry.IsDir {
		return nil, fmt.Errorf("%s is a directory", p)
	}
	if a.kind == "zip" {
		return n.zipFile.Open()
	}
	tr, c, err := a.tarReader()
	if err != nil {
		return nil, err
	}
	for {
		h, err := tr.Next()
		if err != nil {
			c.Close()
			if err == io.EOF {
				return nil, fs.ErrNotExist
			}
			return nil, err
		}
		if h.Name == n.tarName {
			return multiCloser{tr, c}, nil
		}
	}
}

func (a *Archive) Create(string) (io.WriteCloser, error) { return nil, ErrReadOnly }
func (a *Archive) Mkdir(string) error                    { return ErrReadOnly }
func (a *Archive) Remove(string) error                   { return ErrReadOnly }
func (a *Archive) Rename(string, string) error           { return ErrReadOnly }
func (a *Archive) Join(elem ...string) string            { return SlashJoin(elem...) }
func (a *Archive) Parent(p string) string                { return SlashParent(p) }
func (a *Archive) Root(string) string                    { return "/" }


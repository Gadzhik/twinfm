package vmdisk

import (
	"errors"
	"fmt"
	"io"
	iofs "io/fs"
	"os"
	"path"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/diskfs/go-diskfs/backend"
	"github.com/diskfs/go-diskfs/filesystem/ext4"
	"github.com/diskfs/go-diskfs/filesystem/fat32"
	"www.velocidex.com/golang/go-ntfs/parser"

	"twinfm/internal/vfs"
)

// Disk is a disk image shown as a read-only folder: a folder for each
// partition ("1 ext4", "2 ntfs Basic data partition"), and in it its files.
type Disk struct {
	parentID, src string
	img           *Image
	vols          []Volume
	names         []string
	mu            sync.Mutex // the readers below are not safe for two at once
	opened        map[int]volFS
	errs          map[int]error
}

type volFS interface {
	list(p string) ([]vfs.Entry, error)
	open(p string) (io.ReadCloser, int64, error)
}

// Open opens the image at a local path. parentID names the file system it
// lies on (for the address).
func Open(parentID, localPath string) (*Disk, error) {
	img, err := OpenImage(localPath)
	if err != nil {
		return nil, err
	}
	vols, err := Volumes(img, img.Size)
	if err != nil {
		img.Close()
		return nil, fmt.Errorf("reading the partition table: %w", err)
	}
	d := &Disk{parentID: parentID, src: localPath, img: img, vols: vols, opened: map[int]volFS{}, errs: map[int]error{}}
	for _, v := range vols {
		n := strconv.Itoa(v.N) + " " + v.FS
		if v.FS == "" {
			n = strconv.Itoa(v.N) + " unknown"
		}
		if name := strings.Map(func(r rune) rune {
			if r == '/' || r == '\\' || r < ' ' {
				return '_'
			}
			return r
		}, strings.TrimSpace(v.Name)); name != "" {
			n += " " + name
		}
		d.names = append(d.names, n)
	}
	return d, nil
}

// Format is the image's format ("qcow2", "raw"…).
func (d *Disk) Format() string { return d.img.Format }

// Volumes lists the partitions found.
func (d *Disk) Volumes() []Volume { return d.vols }

func (d *Disk) Scheme() string { return "vmdisk" }
func (d *Disk) ID() string     { return d.parentID + "!" + d.src }
func (d *Disk) Label() string  { return path.Base(strings.ReplaceAll(d.src, `\`, "/")) }
func (d *Disk) ReadOnly() bool { return true }

// Source gives where the image lies.
func (d *Disk) Source() (string, string) { return d.parentID, d.src }

func (d *Disk) Close() error { return d.img.Close() }

func (d *Disk) Join(elem ...string) string { return vfs.SlashJoin(elem...) }
func (d *Disk) Parent(p string) string {
	p = path.Clean("/" + p)
	if p == "/" {
		return "/"
	}
	return path.Dir(p)
}
func (d *Disk) Root(string) string { return "/" }

func (d *Disk) Create(string) (io.WriteCloser, error) { return nil, vfs.ErrReadOnly }
func (d *Disk) Mkdir(string) error                    { return vfs.ErrReadOnly }
func (d *Disk) Remove(string) error                   { return vfs.ErrReadOnly }
func (d *Disk) Rename(string, string) error           { return vfs.ErrReadOnly }

// split gives the volume a path is in and the path inside it ("." for its top)
func (d *Disk) split(p string) (int, string, error) {
	p = strings.TrimPrefix(path.Clean("/"+p), "/")
	if p == "" {
		return -1, "", nil
	}
	first, rest, _ := strings.Cut(p, "/")
	for i, n := range d.names {
		if n == first {
			if rest == "" {
				rest = "."
			}
			return i, rest, nil
		}
	}
	return 0, "", os.ErrNotExist
}

// ErrUnsupported: the partition holds something whose files cannot be read here.
var ErrUnsupported = errors.New("its files cannot be read here")

// UnsupportedError names what a partition holds that is not read.
type UnsupportedError struct{ FS string }

func (e *UnsupportedError) Error() string {
	why := map[string]string{
		"":          "nothing known was found on it",
		"swap":      "it is swap space, without files",
		"lvm":       "it is an LVM volume group: its volumes are not read",
		"luks":      "it is encrypted (LUKS)",
		"bitlocker": "it is encrypted (BitLocker)",
	}[e.FS]
	if why == "" {
		why = e.FS + " is not read here (ext2/3/4, NTFS and FAT32 are)"
	}
	return "its files cannot be read here: " + why
}

func (e *UnsupportedError) Unwrap() error { return ErrUnsupported }

// DamagedError: a partition of a known kind whose file system could not be
// read (damaged, cut short, or using what the reader does not know).
type DamagedError struct {
	FS  string
	Err error
}

func (e *DamagedError) Error() string { return e.FS + ": " + e.Err.Error() }
func (e *DamagedError) Unwrap() error { return e.Err }

func (d *Disk) vol(i int) (volFS, error) {
	if v, ok := d.opened[i]; ok {
		return v, nil
	}
	if err, ok := d.errs[i]; ok {
		return nil, err
	}
	v := d.vols[i]
	var fs volFS
	var err error
	switch v.FS {
	case "ext2", "ext3", "ext4":
		var e *ext4.FileSystem
		e, err = ext4.Read(&storage{r: d.img, size: d.img.Size}, v.Size, v.Start, sector)
		if err == nil {
			fs = &diskfsVol{fs: e}
		}
	case "fat32":
		var f *fat32.FileSystem
		f, err = fat32.Read(&storage{r: d.img, size: d.img.Size}, v.Size, v.Start, sector)
		if err == nil {
			fs = &diskfsVol{fs: f}
		}
	case "ntfs":
		fs, err = openNTFS(io.NewSectionReader(d.img, v.Start, v.Size))
	default:
		err = &UnsupportedError{FS: v.FS}
	}
	if err != nil {
		if !errors.Is(err, ErrUnsupported) {
			err = &DamagedError{FS: v.FS, Err: err}
		}
		d.errs[i] = err
		return nil, err
	}
	d.opened[i] = fs
	return fs, nil
}

func (d *Disk) List(dir string) ([]vfs.Entry, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	i, p, err := d.split(dir)
	if err != nil {
		return nil, err
	}
	if i < 0 {
		out := make([]vfs.Entry, len(d.vols))
		for j, v := range d.vols {
			out[j] = vfs.Entry{Name: d.names[j], Size: v.Size, IsDir: true, Mode: iofs.ModeDir | 0o555}
		}
		return out, nil
	}
	v, err := d.vol(i)
	if err != nil {
		return nil, err
	}
	return v.list(p)
}

func (d *Disk) Stat(p string) (vfs.Entry, error) {
	parent, name := d.Parent(p), path.Base(path.Clean("/"+p))
	if parent == p || name == "/" {
		return vfs.Entry{Name: "/", IsDir: true, Mode: iofs.ModeDir | 0o555}, nil
	}
	es, err := d.List(parent)
	if err != nil {
		return vfs.Entry{}, err
	}
	for _, e := range es {
		if e.Name == name {
			return e, nil
		}
	}
	return vfs.Entry{}, os.ErrNotExist
}

func (d *Disk) Open(p string) (io.ReadCloser, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	i, rel, err := d.split(p)
	if err != nil {
		return nil, err
	}
	if i < 0 || rel == "." {
		return nil, errors.New("a folder")
	}
	v, err := d.vol(i)
	if err != nil {
		return nil, err
	}
	rc, _, err := v.open(rel)
	if err != nil {
		return nil, err
	}
	return &lockedReader{mu: &d.mu, rc: rc}, nil
}

// lockedReader reads a file while nothing else uses the disk
type lockedReader struct {
	mu *sync.Mutex
	rc io.ReadCloser
}

func (l *lockedReader) Read(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.rc.Read(p)
}

func (l *lockedReader) Close() error {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.rc.Close()
}

// ---------------------------------------------------------------- ext4, FAT32

type dirFS interface {
	ReadDir(p string) ([]iofs.DirEntry, error)
	Open(p string) (iofs.File, error)
}

type diskfsVol struct{ fs dirFS }

func (v *diskfsVol) list(p string) ([]vfs.Entry, error) {
	des, err := v.fs.ReadDir(p)
	if err != nil {
		return nil, err
	}
	out := make([]vfs.Entry, 0, len(des))
	for _, de := range des {
		n := de.Name()
		if n == "." || n == ".." || (p == "." && n == "lost+found") {
			continue
		}
		e := vfs.Entry{Name: n, IsDir: de.IsDir(), IsLink: de.Type()&iofs.ModeSymlink != 0}
		if fi, err := de.Info(); err == nil {
			e.Size, e.ModTime = fi.Size(), fi.ModTime()
		}
		switch {
		case e.IsDir:
			e.Mode, e.Size = iofs.ModeDir|0o555, 0
		case e.IsLink:
			e.Mode = iofs.ModeSymlink | 0o444
		default:
			e.Mode = 0o444
		}
		out = append(out, e)
	}
	return out, nil
}

func (v *diskfsVol) open(p string) (io.ReadCloser, int64, error) {
	f, err := v.fs.Open(p)
	if err != nil {
		return nil, 0, err
	}
	st, err := f.Stat()
	if err != nil {
		f.Close()
		return nil, 0, err
	}
	if st.IsDir() {
		f.Close()
		return nil, 0, errors.New("a folder")
	}
	return f, st.Size(), nil
}

// storage lets go-diskfs read the virtual disk
type storage struct {
	r    io.ReaderAt
	size int64
	off  int64
}

func (s *storage) ReadAt(p []byte, off int64) (int, error) {
	if off >= s.size {
		return 0, io.EOF
	}
	if int64(len(p)) > s.size-off {
		n, err := s.r.ReadAt(p[:s.size-off], off)
		if err == nil {
			err = io.EOF
		}
		return n, err
	}
	return s.r.ReadAt(p, off)
}

func (s *storage) Read(p []byte) (int, error) {
	n, err := s.ReadAt(p, s.off)
	s.off += int64(n)
	return n, err
}

func (s *storage) Seek(off int64, whence int) (int64, error) {
	switch whence {
	case io.SeekCurrent:
		off += s.off
	case io.SeekEnd:
		off += s.size
	}
	if off < 0 {
		return 0, errors.New("seek before the start")
	}
	s.off = off
	return off, nil
}

func (s *storage) Stat() (iofs.FileInfo, error) { return storageInfo{s.size}, nil }
func (s *storage) Close() error                 { return nil }
func (s *storage) Sys() (*os.File, error)       { return nil, errors.New("not a file") }
func (s *storage) Writable() (backend.WritableFile, error) {
	return nil, backend.ErrIncorrectOpenMode
}
func (s *storage) Path() string { return "" }

type storageInfo struct{ size int64 }

func (i storageInfo) Name() string        { return "disk" }
func (i storageInfo) Size() int64         { return i.size }
func (i storageInfo) Mode() iofs.FileMode { return 0o444 }
func (i storageInfo) ModTime() time.Time  { return time.Time{} }
func (i storageInfo) IsDir() bool         { return false }
func (i storageInfo) Sys() any            { return nil }

// ---------------------------------------------------------------- NTFS

type ntfsVol struct {
	ctx  *parser.NTFSContext
	root *parser.MFT_ENTRY
}

// openNTFS reads the volume r holds from its first byte: go-ntfs takes an
// offset for the boot sector only and reads the rest from the image's start.
func openNTFS(r io.ReaderAt) (v *ntfsVol, err error) {
	defer func() { // the parser panics on some damaged volumes
		if p := recover(); p != nil {
			v, err = nil, fmt.Errorf("damaged: %v", p)
		}
	}()
	pr, err := parser.NewPagedReader(r, 4096, 4096)
	if err != nil {
		return nil, err
	}
	ctx, err := parser.GetNTFSContext(pr, 0)
	if err != nil {
		return nil, err
	}
	root, err := ctx.GetMFT(5)
	if err != nil {
		return nil, err
	}
	return &ntfsVol{ctx: ctx, root: root}, nil
}

func (v *ntfsVol) entry(p string) (*parser.MFT_ENTRY, error) {
	if p == "." {
		return v.root, nil
	}
	e, err := v.root.Open(v.ctx, p)
	if err != nil {
		return nil, os.ErrNotExist
	}
	return e, nil
}

func (v *ntfsVol) list(p string) (out []vfs.Entry, err error) {
	defer func() {
		if r := recover(); r != nil {
			out, err = nil, fmt.Errorf("damaged: %v", r)
		}
	}()
	dir, err := v.entry(p)
	if err != nil {
		return nil, err
	}
	seen := map[string]bool{}
	for _, fi := range parser.ListDir(v.ctx, dir) {
		n := fi.Name
		// the folder itself, alternate streams, deleted names in slack,
		// and the volume's own records ($MFT…) at its top
		if n == "" || n == "." || fi.IsSlack || strings.Contains(n, ":") || (p == "." && strings.HasPrefix(n, "$")) || seen[strings.ToLower(n)] {
			continue
		}
		seen[strings.ToLower(n)] = true
		e := vfs.Entry{Name: n, IsDir: fi.IsDir, Size: fi.Size, ModTime: fi.Mtime, Mode: 0o444}
		if e.IsDir {
			e.Mode, e.Size = iofs.ModeDir|0o555, 0
		}
		out = append(out, e)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out, nil
}

func (v *ntfsVol) open(p string) (rc io.ReadCloser, size int64, err error) {
	defer func() {
		if r := recover(); r != nil {
			rc, err = nil, fmt.Errorf("damaged: %v", r)
		}
	}()
	parent, name := path.Dir(p), path.Base(p)
	es, err := v.list(parent)
	if err != nil {
		return nil, 0, err
	}
	found := false
	for _, e := range es {
		if e.Name == name {
			if e.IsDir {
				return nil, 0, errors.New("a folder")
			}
			size, found = e.Size, true
		}
	}
	if !found {
		return nil, 0, os.ErrNotExist
	}
	data, err := parser.GetDataForPath(v.ctx, p)
	if err != nil {
		return nil, 0, err
	}
	return io.NopCloser(io.NewSectionReader(data, 0, size)), size, nil
}

package vfs

import (
	"archive/tar"
	"archive/zip"
	"bufio"
	"compress/bzip2"
	"compress/gzip"
	"errors"
	"fmt"
	"hash/crc32"
	"io"
	"io/fs"
	"os"
	"path"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/bodgit/sevenzip"
	"github.com/nwaples/rardecode/v2"
	"github.com/ulikunitz/xz"

	"twinfm/internal/zipcrypt"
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
	case strings.HasSuffix(n, ".tar.xz"), strings.HasSuffix(n, ".txz"):
		return "txz"
	case strings.HasSuffix(n, ".7z"):
		return "7z"
	case strings.HasSuffix(n, ".rar"):
		return "rar"
	}
	return ""
}

type archNode struct {
	entry    Entry
	children map[string]*archNode
	zipFile  *zip.File
	szFile   *sevenzip.File
	rarFile  *rardecode.File
	tarName  string // original name inside the archive ("" for added entries)
	// tarSeq is the number (from 1) of the tar entry holding the file's
	// data: a name met twice is its last copy (tar -r appends newer ones),
	// a hard link the entry of the file it links to
	tarSeq   int
	staged   string // local file with new contents (written, not yet saved)
	explicit bool   // directory has its own entry (not only implied by paths)
}

// Archive is a file system over an archive. zip and tar (plain, gz, xz)
// archives are writable: changes are kept aside and the archive is
// rewritten by Flush (automatically shortly after the last change).
type Archive struct {
	mu       sync.Mutex
	parent   FS
	kind     string
	parentID string
	srcPath  string // path within parent FS (for display)
	local    string // local file with archive data
	tmp      bool   // local is a temporary copy
	zr       *zip.ReadCloser
	sz       *sevenzip.ReadCloser
	root     *archNode

	password  string // for encrypted entries ("" when not given)
	encrypted bool   // some entries need a password

	stageDir string      // where written files wait until Flush
	dirty    bool        // there are unsaved changes
	busy     int         // open readers and writers (Flush waits)
	timer    *time.Timer // pending automatic flush
	// OnFlush is called after an automatic flush (err != nil on failure).
	OnFlush func(err error)
}

// ErrNeedPassword and ErrBadPassword are returned for archives (or files
// in them) protected by a password, when it is not given or wrong.
var (
	ErrNeedPassword = errors.New("the archive is protected by a password")
	ErrBadPassword  = errors.New("wrong password for the archive")
)

// OpenArchive opens the archive at p within the parent file system.
func OpenArchive(parent FS, p string) (*Archive, error) { return OpenArchivePassword(parent, p, "") }

// OpenArchivePassword opens the archive with a password for its
// encrypted entries; ErrBadPassword when it does not fit. An archive
// whose list itself is encrypted (7z, rar) fails with ErrNeedPassword
// without one; one with only encrypted files opens, and NeedsPassword
// tells.
func OpenArchivePassword(parent FS, p, password string) (*Archive, error) {
	kind := archiveKind(p)
	if kind == "" {
		return nil, errors.New("unsupported archive type")
	}
	a := &Archive{kind: kind, parent: parent, parentID: parent.ID(), srcPath: p, password: password}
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
	if err := a.index(); err != nil {
		a.Close()
		return nil, err
	}
	return a, nil
}

// NeedsPassword tells whether some files need a password not given yet.
func (a *Archive) NeedsPassword() bool { return a.encrypted && a.password == "" }

// Encrypted tells whether some files are protected by a password.
func (a *Archive) Encrypted() bool { return a.encrypted }

// Password is the password the archive was opened with.
func (a *Archive) Password() string { return a.password }

// passwordErr says what is wrong with the password for a failed read.
func (a *Archive) passwordErr() error {
	if a.password == "" {
		return ErrNeedPassword
	}
	return ErrBadPassword
}

// index reads the archive's table of contents.
func (a *Archive) index() error {
	a.root = &archNode{entry: Entry{Name: "/", IsDir: true, Mode: fs.ModeDir | 0o755}, children: map[string]*archNode{}}
	var err error
	switch a.kind {
	case "zip":
		err = a.indexZip()
	case "7z":
		err = a.index7z()
	case "rar":
		err = a.indexRar()
	default:
		err = a.indexTar()
	}
	return err
}

// archPath cleans a name in an archive into a path below its top. A
// backslash separates folders too, as Windows tools write it and as
// Windows reads it: "..\..\x" must not climb out of the folder it is
// extracted into.
func archPath(p string) string {
	return strings.Trim(path.Clean("/"+strings.ReplaceAll(p, `\`, "/")), "/")
}

func (a *Archive) node(p string, create bool) *archNode {
	p = archPath(p)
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
	name = archPath(name)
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

// checkZipPassword tries the password on the first encrypted entry.
func (a *Archive) checkZipPassword() error {
	for _, f := range a.zr.File {
		if zipcrypt.Encrypted(f) {
			ok, err := zipcrypt.Check(f, a.password)
			if err != nil {
				return err
			}
			if !ok {
				return ErrBadPassword
			}
			return nil
		}
	}
	return nil
}

// zipDirName tells a folder's entry: "a/", or a\ as old Windows tools
// write it.
func zipDirName(n string) bool { return strings.HasSuffix(n, "/") || strings.HasSuffix(n, `\`) }

func (a *Archive) indexZip() (err error) {
	zr, err := zip.OpenReader(a.local)
	if err != nil {
		return err
	}
	a.zr = zr
	defer func() {
		if err == nil && a.encrypted && a.password != "" {
			err = a.checkZipPassword()
		}
	}()
	for _, f := range zr.File {
		if zipcrypt.Encrypted(f) {
			a.encrypted = true
		}
		isDir := zipDirName(f.Name)
		e := Entry{Size: int64(f.UncompressedSize64), Mode: f.Mode(), ModTime: f.Modified, IsDir: isDir}
		if isDir {
			e.Mode |= fs.ModeDir
		}
		n := a.add(f.Name, e)
		n.tarName = f.Name
		if !isDir {
			n.zipFile = f
		} else {
			n.explicit = true
		}
	}
	return nil
}

func (a *Archive) index7z() error {
	var rc *sevenzip.ReadCloser
	var err error
	if a.password == "" {
		rc, err = sevenzip.OpenReader(a.local)
		// the list of files encrypted too (7-Zip's -mhe): without a key
		// its decoding fails, and the error does not always say password
		if err != nil && encrypted7z(err) {
			return ErrNeedPassword
		}
	} else {
		// sevenzip computes the key on first use and, doing so, writes
		// over the IV in the archive's parsed properties: every later
		// read of that instance decrypts its first block wrongly. Once
		// the key is in its cache it does not; so a first instance only
		// computes the key.
		if warm, err := sevenzip.OpenReaderWithPassword(a.local, a.password); err == nil {
			perr := probeRead(warm, 1<<20)
			warm.Close()
			if perr != nil && isDataErr(perr) {
				return ErrBadPassword // the files are encrypted, the names not
			}
		}
		rc, err = sevenzip.OpenReaderWithPassword(a.local, a.password)
		if err != nil {
			if isDataErr(err) {
				return ErrBadPassword // the list itself is encrypted
			}
			return err
		}
	}
	if err != nil {
		return err
	}
	a.sz = rc
	defer a.probe7z()
	for _, f := range rc.File {
		mode := f.Mode()
		isDir := mode.IsDir() || strings.HasSuffix(f.Name, "/")
		e := Entry{Size: int64(f.UncompressedSize), Mode: mode, ModTime: f.Modified.Local(), IsDir: isDir} // 7z keeps UTC
		n := a.add(f.Name, e)
		if !isDir {
			n.szFile = f
		}
	}
	return nil
}

func (a *Archive) rarOpts() []rardecode.Option {
	if a.password == "" {
		return nil
	}
	return []rardecode.Option{rardecode.Password(a.password)}
}

func (a *Archive) indexRar() error {
	files, err := rardecode.List(a.local, a.rarOpts()...)
	switch {
	case errors.Is(err, rardecode.ErrArchiveEncrypted):
		return ErrNeedPassword
	case errors.Is(err, rardecode.ErrBadPassword):
		return ErrBadPassword
	case err != nil:
		return err
	}
	var first *rardecode.File
	for _, f := range files {
		if f.Encrypted {
			a.encrypted = true
			if first == nil && !f.IsDir {
				first = f
			}
		}
		e := Entry{Size: f.UnPackedSize, Mode: f.Mode(), ModTime: f.ModificationTime, IsDir: f.IsDir}
		n := a.add(f.Name, e)
		n.tarName = f.Name
		if !f.IsDir {
			n.rarFile = f
		}
	}
	if first != nil && a.password != "" && !first.Solid {
		r, err := first.Open()
		if err != nil {
			if errors.Is(err, rardecode.ErrBadPassword) {
				return ErrBadPassword
			}
			return err
		}
		_, err = r.Read(make([]byte, 1))
		r.Close()
		if errors.Is(err, rardecode.ErrBadPassword) {
			return ErrBadPassword
		}
	}
	return nil
}

// isDataErr tells a decoding failure (what a wrong password gives).
func isDataErr(err error) bool {
	s := strings.ToLower(err.Error())
	for _, w := range []string{"checksum", "crc", "corrupt", "unexpected", "invalid", "data", "incomplete", "lzma", "password"} {
		if strings.Contains(s, w) {
			return true
		}
	}
	return false
}

// encrypted7z tells a read error of encrypted data.
func encrypted7z(err error) bool {
	var re *sevenzip.ReadError
	return (errors.As(err, &re) && re.Encrypted) || strings.Contains(err.Error(), "password")
}

var errChecksum = errors.New("sevenzip: checksum error")

// probeRead reads up to limit bytes of the first file with data; a file
// read to its end has its CRC checked, which a wrong password fails.
func probeRead(rc *sevenzip.ReadCloser, limit int64) error {
	for _, f := range rc.File {
		if f.Mode().IsDir() || f.UncompressedSize == 0 {
			continue
		}
		r, err := f.Open()
		if err != nil {
			return err
		}
		h := crc32.NewIEEE()
		_, err = io.CopyN(h, r, limit)
		r.Close()
		if err == io.EOF {
			err = nil
			if f.CRC32 != 0 && h.Sum32() != f.CRC32 {
				err = errChecksum
			}
		}
		return err
	}
	return nil
}

// probe7z reads the start of the first file: an archive with plain names
// but encrypted files is found out only so.
func (a *Archive) probe7z() {
	if a.password != "" {
		a.encrypted = true // the key is warm: a probe here is harmless, but needless
		return
	}
	// Without a password the library decrypts with an empty one: the
	// garbage that gives may decompress for a while without an error, so
	// one byte is not enough. Up to 1 MiB, and a small file to its end,
	// where a wrong key fails the checksum.
	if err := probeRead(a.sz, 1<<20); err != nil && (encrypted7z(err) || errors.Is(err, errChecksum)) {
		a.encrypted = true
	}
}

// openRarSequential reads a solid archive from the start up to the wanted file.
func (a *Archive) openRarSequential(name string) (io.ReadCloser, error) {
	rc, err := rardecode.OpenReader(a.local, a.rarOpts()...)
	if err != nil {
		return nil, err
	}
	for {
		h, err := rc.Next()
		if err != nil {
			rc.Close()
			if err == io.EOF {
				return nil, fs.ErrNotExist
			}
			return nil, err
		}
		if h.Name == name {
			return multiCloser{rc, rc}, nil
		}
	}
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
	case "txz":
		xr, err := xz.NewReader(bufio.NewReaderSize(f, 1<<16))
		if err != nil {
			f.Close()
			return nil, nil, err
		}
		r = xr
	}
	return tar.NewReader(r), f, nil
}

func (a *Archive) indexTar() error {
	tr, c, err := a.tarReader()
	if err != nil {
		return err
	}
	defer c.Close()
	for seq := 1; ; seq++ {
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
		data := seq
		if h.Typeflag == tar.TypeLink { // its data is that of the file before it
			t := a.node(h.Linkname, false)
			if t == nil || t.entry.IsDir || t.tarSeq == 0 {
				continue // links to nothing in the archive
			}
			e.Size, e.Mode, data = t.entry.Size, t.entry.Mode, t.tarSeq
		}
		n := a.add(h.Name, e)
		n.tarName = h.Name
		n.tarSeq = data
		n.explicit = e.IsDir
	}
}

func (a *Archive) Scheme() string { return a.kind }
func (a *Archive) ID() string     { return a.parentID + "!" + a.srcPath }
func (a *Archive) Label() string  { return Base(a.srcPath) }

// ReadOnly is true for formats TwinFM cannot write (7z, rar, tar.bz2) and
// for archives inside read-only file systems.
func (a *Archive) ReadOnly() bool { return !a.writable() || a.parent.ReadOnly() }

func (a *Archive) writable() bool {
	switch a.kind {
	case "zip", "tar", "tgz", "txz":
		return true
	}
	return false
}

// Source returns the parent FS ID and the archive path inside it.
func (a *Archive) Source() (string, string) { return a.parentID, a.srcPath }

func (a *Archive) Close() error {
	err := a.Flush()
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.timer != nil {
		a.timer.Stop()
	}
	if a.stageDir != "" {
		os.RemoveAll(a.stageDir)
		a.stageDir = ""
	}
	if a.zr != nil {
		a.zr.Close()
	}
	if a.sz != nil {
		a.sz.Close()
	}
	if a.tmp {
		os.Remove(a.local)
	}
	return err
}

func (a *Archive) List(dir string) ([]Entry, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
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
	a.mu.Lock()
	defer a.mu.Unlock()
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
	a.mu.Lock()
	defer a.mu.Unlock()
	rc, err := a.open(p)
	if err != nil {
		return nil, err
	}
	a.busy++
	return &busyCloser{ReadCloser: rc, a: a}, nil
}

func (a *Archive) open(p string) (io.ReadCloser, error) {
	n := a.node(p, false)
	if n == nil {
		return nil, fs.ErrNotExist
	}
	if n.entry.IsDir {
		return nil, fmt.Errorf("%s is a directory", p)
	}
	if n.staged != "" {
		return os.Open(n.staged)
	}
	return a.openOriginal(n)
}

// openOriginal reads an entry's data from the archive file.
func (a *Archive) openOriginal(n *archNode) (io.ReadCloser, error) {
	switch a.kind {
	case "zip":
		if zipcrypt.Encrypted(n.zipFile) && a.password == "" {
			return nil, ErrNeedPassword
		}
		r, err := zipcrypt.Open(n.zipFile, a.password)
		if errors.Is(err, zipcrypt.ErrPassword) {
			return nil, ErrBadPassword
		}
		return r, err
	case "7z":
		if a.encrypted && a.password == "" {
			return nil, ErrNeedPassword
		}
		r, err := n.szFile.Open()
		if err != nil && encrypted7z(err) {
			return nil, a.passwordErr()
		}
		return r, err
	case "rar":
		var r io.ReadCloser
		var err error
		if n.rarFile != nil && !n.rarFile.Solid {
			r, err = n.rarFile.Open()
		} else {
			r, err = a.openRarSequential(n.tarName)
		}
		if errors.Is(err, rardecode.ErrArchivedFileEncrypted) || errors.Is(err, rardecode.ErrArchiveEncrypted) {
			return nil, ErrNeedPassword
		}
		if errors.Is(err, rardecode.ErrBadPassword) {
			return nil, ErrBadPassword
		}
		return r, err
	}
	tr, c, err := a.tarReader()
	if err != nil {
		return nil, err
	}
	for seq := 1; ; seq++ {
		_, err := tr.Next()
		if err != nil {
			c.Close()
			if err == io.EOF {
				return nil, fs.ErrNotExist
			}
			return nil, err
		}
		if seq == n.tarSeq {
			return multiCloser{tr, c}, nil
		}
	}
}

func (a *Archive) Join(elem ...string) string { return SlashJoin(elem...) }
func (a *Archive) Parent(p string) string     { return SlashParent(p) }
func (a *Archive) Root(string) string         { return "/" }

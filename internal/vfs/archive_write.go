package vfs

import (
	"twinfm/internal/zipcrypt"

	"archive/tar"
	"archive/zip"
	"compress/gzip"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/ulikunitz/xz"
)

// flushDelay is how long an archive waits after the last change before it
// is rewritten automatically.
const flushDelay = 500 * time.Millisecond

func (a *Archive) checkWritable() error {
	if !a.writable() {
		return fmt.Errorf("%s archives are read-only in TwinFM: %w", strings.ToUpper(a.kind), ErrReadOnly)
	}
	if a.parent.ReadOnly() {
		return ErrReadOnly
	}
	return nil
}

// busyCloser releases the archive for flushing when a reader/writer closes.
type busyCloser struct {
	io.ReadCloser
	a    *Archive
	done bool
}

func (b *busyCloser) Close() error {
	err := b.ReadCloser.Close()
	b.a.mu.Lock()
	if !b.done {
		b.done = true
		b.a.busy--
	}
	b.a.mu.Unlock()
	return err
}

// stagedWriter writes a new file's contents next to the archive.
type stagedWriter struct {
	*os.File
	a    *Archive
	p    string
	done bool
}

func (w *stagedWriter) Close() error {
	err := w.File.Close()
	a := w.a
	a.mu.Lock()
	defer a.mu.Unlock()
	if w.done {
		return err
	}
	w.done = true
	a.busy--
	if err != nil {
		os.Remove(w.Name())
		return err
	}
	st, serr := os.Stat(w.Name())
	if serr != nil {
		return serr
	}
	n := a.node(w.p, true)
	if n.staged != "" && n.staged != w.Name() {
		os.Remove(n.staged)
	}
	n.staged = w.Name()
	n.entry = Entry{Name: path.Base(strings.Trim(w.p, "/")), Size: st.Size(), Mode: 0o644, ModTime: st.ModTime()}
	n.children = nil
	a.changed()
	return nil
}

// changed marks the archive dirty and schedules an automatic flush (mu held).
func (a *Archive) changed() {
	a.dirty = true
	if a.timer != nil {
		a.timer.Stop()
	}
	a.timer = time.AfterFunc(flushDelay, a.autoFlush)
}

func (a *Archive) autoFlush() {
	a.mu.Lock()
	if a.busy > 0 { // a copy is still running: try again later
		if a.timer != nil {
			a.timer.Reset(flushDelay)
		}
		a.mu.Unlock()
		return
	}
	a.mu.Unlock()
	err := a.Flush()
	if a.OnFlush != nil {
		a.OnFlush(err)
	}
}

// Dirty reports whether there are changes not yet written to the archive.
func (a *Archive) Dirty() bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.dirty
}

func (a *Archive) Create(p string) (io.WriteCloser, error) {
	if err := a.checkWritable(); err != nil {
		return nil, err
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if n := a.node(p, false); n != nil && n.entry.IsDir {
		return nil, fmt.Errorf("%s is a directory", p)
	}
	if dir := a.node(SlashParent(p), false); dir == nil || !dir.entry.IsDir {
		return nil, fs.ErrNotExist
	}
	if a.stageDir == "" {
		d, err := os.MkdirTemp("", "twinfm-stage-*")
		if err != nil {
			return nil, err
		}
		a.stageDir = d
	}
	f, err := os.CreateTemp(a.stageDir, "f-*")
	if err != nil {
		return nil, err
	}
	a.busy++
	if a.timer != nil {
		a.timer.Stop()
	}
	return &stagedWriter{File: f, a: a, p: p}, nil
}

func (a *Archive) Mkdir(p string) error {
	if err := a.checkWritable(); err != nil {
		return err
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.node(p, false) != nil {
		return fs.ErrExist
	}
	if dir := a.node(SlashParent(p), false); dir == nil || !dir.entry.IsDir {
		return fs.ErrNotExist
	}
	n := a.node(p, true)
	n.entry.ModTime = time.Now()
	n.explicit = true
	a.changed()
	return nil
}

// Remove deletes a file or a directory with everything in it.
func (a *Archive) Remove(p string) error {
	if err := a.checkWritable(); err != nil {
		return err
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	name := strings.Trim(path.Clean("/"+p), "/")
	if name == "" {
		return errors.New("cannot remove the archive root")
	}
	dir := a.node(path.Dir(name), false)
	if dir == nil || dir.children[path.Base(name)] == nil {
		return fs.ErrNotExist
	}
	delete(dir.children, path.Base(name))
	if dir != a.root && len(dir.children) == 0 {
		dir.explicit = true // keep the now empty folder
	}
	a.changed()
	return nil
}

func (a *Archive) Rename(from, to string) error {
	if err := a.checkWritable(); err != nil {
		return err
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	fname := strings.Trim(path.Clean("/"+from), "/")
	tname := strings.Trim(path.Clean("/"+to), "/")
	if fname == "" || tname == "" {
		return errors.New("cannot rename the archive root")
	}
	if tname == fname {
		return nil
	}
	if strings.HasPrefix(tname+"/", fname+"/") {
		return errors.New("cannot move a folder into itself")
	}
	src := a.node(path.Dir(fname), false)
	if src == nil || src.children[path.Base(fname)] == nil {
		return fs.ErrNotExist
	}
	dst := a.node(path.Dir(tname), false)
	if dst == nil || !dst.entry.IsDir {
		return fs.ErrNotExist
	}
	if old := dst.children[path.Base(tname)]; old != nil && old.entry.IsDir {
		return fs.ErrExist
	}
	n := src.children[path.Base(fname)]
	delete(src.children, path.Base(fname))
	n.entry.Name = path.Base(tname)
	dst.children[n.entry.Name] = n
	a.changed()
	return nil
}

// ---------------------------------------------------------------- flush

type walked struct {
	path string // new path inside the archive, without leading slash
	n    *archNode
}

// walk lists all nodes with their current paths, parents first.
func (a *Archive) walk() []walked {
	var out []walked
	var rec func(prefix string, n *archNode)
	rec = func(prefix string, n *archNode) {
		names := make([]string, 0, len(n.children))
		for k := range n.children {
			names = append(names, k)
		}
		sort.Strings(names)
		for _, k := range names {
			c := n.children[k]
			p := k
			if prefix != "" {
				p = prefix + "/" + k
			}
			out = append(out, walked{p, c})
			if c.entry.IsDir {
				rec(p, c)
			}
		}
	}
	rec("", a.root)
	return out
}

// Flush writes pending changes into the archive file.
func (a *Archive) Flush() error {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.timer != nil {
		a.timer.Stop()
	}
	if !a.dirty {
		return nil
	}
	if a.busy > 0 {
		return errors.New("archive is busy")
	}
	nodes := a.walk()
	dir := os.TempDir()
	if !a.tmp {
		dir = filepath.Dir(a.local) // same volume: the final rename is atomic
	}
	out, err := os.CreateTemp(dir, ".twinfm-*.tmp")
	if err != nil {
		return err
	}
	if a.kind == "zip" {
		err = a.writeZip(out, nodes)
	} else {
		err = a.writeTar(out, nodes)
	}
	if cerr := out.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		os.Remove(out.Name())
		return err
	}
	// release the old file (Windows cannot replace an open file)
	if a.zr != nil {
		a.zr.Close()
		a.zr = nil
	}
	if a.tmp {
		err = a.upload(out.Name())
		if err == nil {
			os.Remove(a.local)
			a.local = out.Name()
		} else {
			os.Remove(out.Name())
		}
	} else {
		if st, serr := os.Stat(a.local); serr == nil {
			_ = os.Chmod(out.Name(), st.Mode().Perm())
		}
		if err = replaceFile(out.Name(), a.local); err != nil {
			// keep the new archive: the changes are in it
			err = fmt.Errorf("%w\nThe changed archive was kept as %s", err, out.Name())
		}
	}
	if err != nil {
		_ = a.index() // reopen the unchanged archive
		a.dirty = false
		return err
	}
	if a.stageDir != "" {
		os.RemoveAll(a.stageDir)
		a.stageDir = ""
	}
	a.dirty = false
	return a.index()
}

// upload copies the new archive back into a remote parent file system.
func (a *Archive) upload(local string) error {
	f, err := os.Open(local)
	if err != nil {
		return err
	}
	defer f.Close()
	w, err := a.parent.Create(a.srcPath)
	if err != nil {
		return err
	}
	_, err = io.Copy(w, f)
	if cerr := w.Close(); err == nil {
		err = cerr
	}
	if err == nil {
		if p, ok := a.parent.(*Archive); ok { // archive inside an archive
			err = p.Flush()
		}
	}
	return err
}

func (a *Archive) writeZip(out io.Writer, nodes []walked) error {
	zw := zip.NewWriter(out)
	byFile := map[*zip.File]string{}
	byDir := map[string]string{} // original dir entry name -> new path
	for _, w := range nodes {
		if w.n.zipFile != nil && w.n.staged == "" {
			byFile[w.n.zipFile] = w.path
		}
		if w.n.entry.IsDir && w.n.explicit && w.n.tarName != "" {
			byDir[w.n.tarName] = w.path
		}
	}
	// existing entries keep their order (epub/odt need "mimetype" first)
	// and their compressed data
	written := map[string]bool{}
	for _, f := range a.zr.File {
		if np, ok := byFile[f]; ok {
			if np == f.Name {
				if err := zw.Copy(f); err != nil {
					return err
				}
				continue
			}
			h := f.FileHeader
			h.Name = np
			w, err := zw.CreateRaw(&h)
			if err != nil {
				return err
			}
			r, err := f.OpenRaw()
			if err != nil {
				return err
			}
			if _, err := io.Copy(w, r); err != nil {
				return err
			}
			continue
		}
		if np, ok := byDir[f.Name]; ok && zipDirName(f.Name) {
			h := f.FileHeader
			h.Name = np + "/"
			if _, err := zw.CreateHeader(&h); err != nil {
				return err
			}
			written[np] = true
		}
	}
	for _, w := range nodes {
		n := w.n
		switch {
		case n.entry.IsDir && n.explicit && !written[w.path] && n.tarName == "":
			h := &zip.FileHeader{Name: w.path + "/", Modified: n.entry.ModTime}
			h.SetMode(fs.ModeDir | 0o755)
			if _, err := zw.CreateHeader(h); err != nil {
				return err
			}
		case n.staged != "":
			h := &zip.FileHeader{Name: w.path, Method: zip.Deflate, Modified: n.entry.ModTime}
			h.SetMode(0o644)
			if a.password != "" { // an encrypted archive: new files too
				var ew io.WriteCloser
				if err := copyStaged(n.staged, func() (io.Writer, error) {
					var err error
					ew, err = zipcrypt.Create(zw, h, a.password)
					return ew, err
				}); err != nil {
					return err
				}
				if err := ew.Close(); err != nil {
					return err
				}
				continue
			}
			if err := copyStaged(n.staged, func() (io.Writer, error) { return zw.CreateHeader(h) }); err != nil {
				return err
			}
		}
	}
	return zw.Close()
}

// writeTarCopies writes the entry h, its data read from r, under each
// name in ws: a file and the hard links to it become files of their own
// (the file linked to may be gone or renamed).
func writeTarCopies(tw *tar.Writer, h *tar.Header, r io.Reader, ws []walked) error {
	hasData := h.Typeflag == tar.TypeReg || h.Typeflag == tar.TypeRegA
	if hasData && len(ws) > 1 {
		tmp, err := os.CreateTemp("", ".twinfm-tar-*")
		if err != nil {
			return err
		}
		defer func() { tmp.Close(); os.Remove(tmp.Name()) }()
		if _, err := io.Copy(tmp, r); err != nil {
			return err
		}
		for _, w := range ws {
			if _, err := tmp.Seek(0, io.SeekStart); err != nil {
				return err
			}
			hh := *h
			hh.Name = w.path
			if err := tw.WriteHeader(&hh); err != nil {
				return err
			}
			if _, err := io.Copy(tw, tmp); err != nil {
				return err
			}
		}
		return nil
	}
	for _, w := range ws {
		hh := *h
		hh.Name = w.path
		if err := tw.WriteHeader(&hh); err != nil {
			return err
		}
		if hasData {
			if _, err := io.Copy(tw, r); err != nil {
				return err
			}
		}
	}
	return nil
}

func copyStaged(file string, open func() (io.Writer, error)) error {
	f, err := os.Open(file)
	if err != nil {
		return err
	}
	defer f.Close()
	w, err := open()
	if err != nil {
		return err
	}
	_, err = io.Copy(w, f)
	return err
}

func (a *Archive) writeTar(out io.Writer, nodes []walked) error {
	var comp io.WriteCloser
	switch a.kind {
	case "tgz":
		comp = gzip.NewWriter(out)
	case "txz":
		xw, err := xz.NewWriter(out)
		if err != nil {
			return err
		}
		comp = xw
	}
	var dst io.Writer = out
	if comp != nil {
		dst = comp
	}
	tw := tar.NewWriter(dst)
	// the old entries by number: a file's last copy, a hard link's file
	bySeq := map[int][]walked{}
	for _, w := range nodes {
		if w.n.tarSeq > 0 && w.n.staged == "" && !w.n.entry.IsDir {
			bySeq[w.n.tarSeq] = append(bySeq[w.n.tarSeq], w)
		}
	}
	// directories first, then the old entries in their order, then new files
	for _, w := range nodes {
		if w.n.entry.IsDir && w.n.explicit {
			mode := int64(w.n.entry.Mode.Perm())
			if mode == 0 {
				mode = 0o755
			}
			h := &tar.Header{Typeflag: tar.TypeDir, Name: w.path + "/", Mode: mode, ModTime: w.n.entry.ModTime}
			if err := tw.WriteHeader(h); err != nil {
				return err
			}
		}
	}
	tr, c, err := a.tarReader()
	if err != nil {
		return err
	}
	for seq := 1; ; seq++ {
		h, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			c.Close()
			return err
		}
		ws := bySeq[seq]
		if len(ws) == 0 || h.Typeflag == tar.TypeDir {
			continue
		}
		if err := writeTarCopies(tw, h, tr, ws); err != nil {
			c.Close()
			return err
		}
	}
	c.Close()
	for _, w := range nodes {
		if w.n.staged == "" {
			continue
		}
		h := &tar.Header{Typeflag: tar.TypeReg, Name: w.path, Mode: 0o644, Size: w.n.entry.Size, ModTime: w.n.entry.ModTime}
		if err := copyStaged(w.n.staged, func() (io.Writer, error) { return tw, tw.WriteHeader(h) }); err != nil {
			return err
		}
	}
	if err := tw.Close(); err != nil {
		return err
	}
	if comp != nil {
		return comp.Close()
	}
	return nil
}

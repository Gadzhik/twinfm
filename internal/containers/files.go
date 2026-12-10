package containers

import (
	"archive/tar"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path"
	"strconv"
	"strings"
	"time"

	"twinfm/internal/vfs"
)

// FS is the file system inside a running container: listing and the
// small changes go through `exec` (a shell is needed for listing), file
// contents through `cp`, which also works without one.
type FS struct {
	e    Engine
	id   string
	name string
}

// Files returns the file system of container c.
func (e Engine) Files(c Container) *FS {
	name := c.Name
	if name == "" {
		name = c.ID
	}
	return &FS{e: e, id: c.ID, name: name}
}

func (f *FS) Scheme() string                      { return "container" }
func (f *FS) ID() string                          { return f.e.Name + "://" + f.id }
func (f *FS) Label() string                       { return f.name }
func (f *FS) ReadOnly() bool                      { return false }
func (f *FS) Close() error                        { return nil }
func (f *FS) Join(elem ...string) string          { return vfs.SlashJoin(elem...) }
func (f *FS) Parent(p string) string              { return vfs.SlashParent(p) }
func (f *FS) Root(string) string                  { return "/" }
func (f *FS) Home() string                        { return "/" }
func (f *FS) exec(args ...string) ([]byte, error) { return f.execIn(nil, args...) }

func (f *FS) execIn(in io.Reader, args ...string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	a := []string{"exec"}
	if in != nil {
		a = append(a, "-i")
	}
	cmd := f.e.command(ctx, append(append(a, f.id), args...)...)
	cmd.Stdin = in
	var errb bytes.Buffer
	cmd.Stderr = &errb
	out, err := cmd.Output()
	if err != nil {
		msg := strings.TrimSpace(errb.String())
		if msg == "" {
			msg = err.Error()
		}
		if strings.Contains(msg, "No such file") || strings.Contains(msg, "can't stat") || strings.Contains(msg, "cannot stat") {
			return out, fmt.Errorf("%s: %w", msg, fs.ErrNotExist)
		}
		if strings.Contains(msg, "is not running") {
			return out, fmt.Errorf("%s: %s", f.name, "the container is not running: start it to see its files")
		}
		return out, errors.New(msg)
	}
	return out, nil
}

// listScript prints "size hexmode mtime name" for the entries of $1
// (links followed), then the names of the links.
const listScript = `cd -- "$1" || exit 1
set -- * .*
stat -L -c '%s %f %Y %n' -- "$@" 2>/dev/null
echo //links
for f in "$@"; do [ -L "$f" ] && printf '%s\n' "$f"; done
true`

func (f *FS) List(dir string) ([]vfs.Entry, error) {
	out, err := f.exec("sh", "-c", listScript, "sh", dir)
	if err != nil {
		if strings.Contains(err.Error(), "executable file not found") || strings.Contains(err.Error(), "no such file or directory") {
			return nil, fmt.Errorf("%s has no shell to list its files with", f.name)
		}
		return nil, err
	}
	return parseList(string(out)), nil
}

func parseList(out string) []vfs.Entry {
	stats, links, _ := strings.Cut(out, "//links\n")
	var es []vfs.Entry
	seen := map[string]int{}
	for _, l := range strings.Split(stats, "\n") {
		e, ok := parseStat(l)
		if !ok || e.Name == "." || e.Name == ".." || e.Name == "*" && e.Size == 0 && e.ModTime.IsZero() {
			continue
		}
		seen[e.Name] = len(es)
		es = append(es, e)
	}
	for _, n := range strings.Split(links, "\n") {
		if n == "" || n == "." || n == ".." {
			continue
		}
		if i, ok := seen[n]; ok {
			es[i].IsLink = true
		} else { // a link to nothing
			es = append(es, vfs.Entry{Name: n, IsLink: true, Mode: fs.ModeSymlink | 0o777})
		}
	}
	return es
}

// parseStat reads "size hexmode mtime name".
func parseStat(l string) (vfs.Entry, bool) {
	p := strings.SplitN(l, " ", 4)
	if len(p) != 4 {
		return vfs.Entry{}, false
	}
	size, err1 := strconv.ParseInt(p[0], 10, 64)
	raw, err2 := strconv.ParseUint(p[1], 16, 32)
	mt, err3 := strconv.ParseInt(p[2], 10, 64)
	if err1 != nil || err2 != nil || err3 != nil {
		return vfs.Entry{}, false
	}
	mode := fs.FileMode(raw & 0o777)
	switch raw & 0o170000 {
	case 0o040000:
		mode |= fs.ModeDir
	case 0o120000:
		mode |= fs.ModeSymlink
	}
	name := p[3]
	if i := strings.LastIndex(name, "/"); i >= 0 && i < len(name)-1 {
		name = name[i+1:]
	}
	return vfs.Entry{Name: name, Size: size, Mode: mode, ModTime: time.Unix(mt, 0), IsDir: mode.IsDir()}, true
}

func (f *FS) Stat(p string) (vfs.Entry, error) {
	out, err := f.exec("stat", "-L", "-c", "%s %f %Y %n", "--", p)
	if err != nil {
		if out2, err2 := f.exec("stat", "-c", "%s %f %Y %n", "--", p); err2 == nil { // a link to nothing
			out, err = out2, nil
		}
	}
	if err != nil {
		return vfs.Entry{}, err
	}
	e, ok := parseStat(strings.TrimSpace(string(out)))
	if !ok {
		return vfs.Entry{}, fmt.Errorf("stat %s: %q", p, out)
	}
	e.Name = vfs.Base(p)
	return e, nil
}

// cpReader is a file read out of a `cp ctr:path -` tar stream.
type cpReader struct {
	io.Reader
	cmd    *exec.Cmd
	cancel context.CancelFunc
}

func (r *cpReader) Close() error {
	r.cancel()
	_ = r.cmd.Wait()
	return nil
}

func (f *FS) Open(p string) (io.ReadCloser, error) { return f.open(p, 0) }

// open reads p; a link (cp hands over the link, not what it points to)
// is followed, a few times at most.
func (f *FS) open(p string, depth int) (io.ReadCloser, error) {
	ctx, cancel := context.WithCancel(context.Background())
	cmd := f.e.command(ctx, "cp", f.id+":"+p, "-")
	var errb bytes.Buffer
	cmd.Stderr = &errb
	out, err := cmd.StdoutPipe()
	if err == nil {
		err = cmd.Start()
	}
	if err != nil {
		cancel()
		return nil, err
	}
	tr := tar.NewReader(out)
	h, err := tr.Next()
	if err != nil {
		cancel()
		_ = cmd.Wait()
		if msg := strings.TrimSpace(errb.String()); msg != "" {
			if strings.Contains(msg, "No such") || strings.Contains(msg, "Could not find") {
				return nil, fmt.Errorf("%s: %w", msg, fs.ErrNotExist)
			}
			return nil, errors.New(msg)
		}
		return nil, err
	}
	if h.Typeflag == tar.TypeSymlink {
		cancel()
		_ = cmd.Wait()
		if depth >= 8 {
			return nil, fmt.Errorf("%s: too many links", p)
		}
		target := h.Linkname
		if !strings.HasPrefix(target, "/") {
			target = vfs.SlashJoin(vfs.SlashParent(p), target)
		}
		return f.open(path.Clean(target), depth+1)
	}
	if h.Typeflag == tar.TypeDir {
		cancel()
		_ = cmd.Wait()
		return nil, fmt.Errorf("%s is a folder", p)
	}
	return &cpReader{Reader: tr, cmd: cmd, cancel: cancel}, nil
}

// cpWriter collects a file in a temporary file and puts it into the
// container on Close (a tar entry needs its size up front).
type cpWriter struct {
	f    *FS
	path string
	tmp  *os.File
}

func (w *cpWriter) Write(b []byte) (int, error) { return w.tmp.Write(b) }

func (w *cpWriter) Close() error {
	defer os.Remove(w.tmp.Name())
	defer w.tmp.Close()
	size, err := w.tmp.Seek(0, io.SeekCurrent)
	if err != nil {
		return err
	}
	if _, err := w.tmp.Seek(0, io.SeekStart); err != nil {
		return err
	}
	mode := int64(0o644)
	if e, err := w.f.Stat(w.path); err == nil { // keep the mode of a file replaced
		mode = int64(e.Mode.Perm())
	}
	pr, pw := io.Pipe()
	go func() {
		tw := tar.NewWriter(pw)
		err := tw.WriteHeader(&tar.Header{Name: vfs.Base(w.path), Mode: mode, Size: size, ModTime: time.Now(), Typeflag: tar.TypeReg})
		if err == nil {
			_, err = io.Copy(tw, w.tmp)
		}
		if err == nil {
			err = tw.Close()
		}
		pw.CloseWithError(err)
	}()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Minute)
	defer cancel()
	cmd := w.f.e.command(ctx, "cp", "-", w.f.id+":"+vfs.SlashParent(w.path))
	cmd.Stdin = pr
	var errb bytes.Buffer
	cmd.Stderr = &errb
	if err := cmd.Run(); err != nil {
		pr.CloseWithError(err)
		if msg := strings.TrimSpace(errb.String()); msg != "" {
			return errors.New(msg)
		}
		return err
	}
	return nil
}

func (f *FS) Create(p string) (io.WriteCloser, error) {
	tmp, err := os.CreateTemp("", "twinfm-ctr-*")
	if err != nil {
		return nil, err
	}
	return &cpWriter{f: f, path: p, tmp: tmp}, nil
}

func (f *FS) Mkdir(p string) error {
	_, err := f.exec("mkdir", "--", p)
	return err
}

func (f *FS) Remove(p string) error {
	e, err := f.Stat(p)
	if err == nil && e.IsDir && !e.IsLink {
		_, err = f.exec("rmdir", "--", p)
		return err
	}
	_, err = f.exec("rm", "-f", "--", p)
	return err
}

func (f *FS) Rename(from, to string) error {
	_, err := f.exec("mv", "--", from, to)
	return err
}

func (f *FS) Chmod(p string, mode fs.FileMode) error {
	_, err := f.exec("chmod", strconv.FormatUint(uint64(mode.Perm()), 8), "--", p)
	return err
}

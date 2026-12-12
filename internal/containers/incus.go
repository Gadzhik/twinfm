package containers

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os/exec"
	"strconv"
	"strings"
	"time"

	"twinfm/internal/vfs"
)

// InstanceFS is the file system inside a running Incus or LXD instance
// (a system container or a virtual machine with its agent): everything
// goes through `incus exec` (`lxc exec`), file contents through cat, so
// any size streams both ways.
type InstanceFS struct {
	bin  string // incus or lxc
	kind string // "incus" or "lxd": the address scheme
	name string
}

// InstanceFiles returns the files of instance name, run through bin
// (incus or lxc); kind names it in addresses (incus://name/path).
func InstanceFiles(bin, kind, name string) *InstanceFS {
	return &InstanceFS{bin: bin, kind: kind, name: name}
}

func (f *InstanceFS) Scheme() string             { return "container" }
func (f *InstanceFS) ID() string                 { return f.kind + "://" + f.name }
func (f *InstanceFS) Label() string              { return f.name }
func (f *InstanceFS) ReadOnly() bool             { return false }
func (f *InstanceFS) Close() error               { return nil }
func (f *InstanceFS) Join(elem ...string) string { return vfs.SlashJoin(elem...) }
func (f *InstanceFS) Parent(p string) string     { return vfs.SlashParent(p) }
func (f *InstanceFS) Root(string) string         { return "/" }
func (f *InstanceFS) Home() string               { return "/" }

func (f *InstanceFS) command(ctx context.Context, args ...string) *exec.Cmd {
	a := append([]string{"exec", f.name, "--mode=non-interactive", "--"}, args...)
	cmd := exec.CommandContext(ctx, f.bin, a...)
	hideWindow(cmd)
	return cmd
}

// instanceErr turns incus's complaints into the errors the panels know.
func (f *InstanceFS) instanceErr(msg string, err error) error {
	if msg == "" {
		msg = err.Error()
	}
	switch {
	case strings.Contains(msg, "No such file") || strings.Contains(msg, "can't stat") || strings.Contains(msg, "cannot stat"):
		return fmt.Errorf("%s: %w", msg, fs.ErrNotExist)
	case strings.Contains(msg, "not running") || strings.Contains(msg, "Instance is not running"):
		return fmt.Errorf("%s: the instance is not running: start it to see its files", f.name)
	case strings.Contains(msg, "VM agent isn't currently running") || strings.Contains(msg, "VM agent"):
		return fmt.Errorf("%s: %s (a virtual machine shows its files through its incus agent)", f.name, msg)
	}
	return errors.New(msg)
}

func (f *InstanceFS) exec(args ...string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	cmd := f.command(ctx, args...)
	var errb bytes.Buffer
	cmd.Stderr = &errb
	out, err := cmd.Output()
	if err != nil {
		return out, f.instanceErr(strings.TrimSpace(errb.String()), err)
	}
	return out, nil
}

func (f *InstanceFS) List(dir string) ([]vfs.Entry, error) {
	out, err := f.exec("sh", "-c", listScript, "sh", dir)
	if err != nil {
		return nil, err
	}
	return parseList(string(out)), nil
}

func (f *InstanceFS) Stat(p string) (vfs.Entry, error) {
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

// streamCmd is a running cat whose output or input is the file.
type streamCmd struct {
	io.Reader
	io.WriteCloser
	cmd    *exec.Cmd
	cancel context.CancelFunc
	errb   *bytes.Buffer
	f      *InstanceFS
	write  bool
}

func (s *streamCmd) Close() error {
	if s.write {
		_ = s.WriteCloser.Close()
	} else {
		s.cancel() // the reader may stop early
	}
	err := s.cmd.Wait()
	s.cancel()
	if s.write && err != nil {
		return s.f.instanceErr(strings.TrimSpace(s.errb.String()), err)
	}
	return nil
}

func (f *InstanceFS) Open(p string) (io.ReadCloser, error) {
	e, err := f.Stat(p)
	if err != nil {
		return nil, err
	}
	if e.IsDir {
		return nil, fmt.Errorf("%s is a folder", p)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cmd := f.command(ctx, "cat", "--", p)
	errb := &bytes.Buffer{}
	cmd.Stderr = errb
	out, err := cmd.StdoutPipe()
	if err == nil {
		err = cmd.Start()
	}
	if err != nil {
		cancel()
		return nil, err
	}
	return &streamCmd{Reader: out, cmd: cmd, cancel: cancel, errb: errb, f: f}, nil
}

func (f *InstanceFS) Create(p string) (io.WriteCloser, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Minute)
	cmd := f.command(ctx, "sh", "-c", `cat > "$1"`, "sh", p)
	errb := &bytes.Buffer{}
	cmd.Stderr = errb
	in, err := cmd.StdinPipe()
	if err == nil {
		err = cmd.Start()
	}
	if err != nil {
		cancel()
		return nil, err
	}
	return &streamCmd{WriteCloser: in, cmd: cmd, cancel: cancel, errb: errb, f: f, write: true}, nil
}

func (f *InstanceFS) Mkdir(p string) error {
	_, err := f.exec("mkdir", "--", p)
	return err
}

func (f *InstanceFS) Remove(p string) error {
	e, err := f.Stat(p)
	if err == nil && e.IsDir && !e.IsLink {
		_, err = f.exec("rmdir", "--", p)
		return err
	}
	_, err = f.exec("rm", "-f", "--", p)
	return err
}

func (f *InstanceFS) Rename(from, to string) error {
	_, err := f.exec("mv", "--", from, to)
	return err
}

func (f *InstanceFS) Chmod(p string, mode fs.FileMode) error {
	_, err := f.exec("chmod", strconv.FormatUint(uint64(mode.Perm()), 8), "--", p)
	return err
}

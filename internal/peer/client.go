package peer

import (
	"context"
	"crypto/hmac"
	"crypto/tls"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net"
	"strings"
	"sync"
	"time"

	"twinfm/internal/vfs"
)

// DefaultPort is where TwinFM listens when not told otherwise.
const DefaultPort = 47390

// WithPort adds the default port to an address without one.
func WithPort(addr string) string {
	addr = strings.TrimSpace(addr)
	if _, _, err := net.SplitHostPort(addr); err == nil {
		return addr
	}
	return net.JoinHostPort(strings.Trim(addr, "[]"), fmt.Sprint(DefaultPort))
}

// Dialer makes the connections (direct TCP now; through a relay later).
type Dialer func(ctx context.Context, addr string) (net.Conn, error)

func directDial(ctx context.Context, addr string) (net.Conn, error) {
	var d net.Dialer
	return d.DialContext(ctx, "tcp", addr)
}

func connect(ctx context.Context, dial Dialer, addr string, cfg *tls.Config) (*tls.Conn, error) {
	if dial == nil {
		dial = directDial
	}
	raw, err := dial(ctx, addr)
	if err != nil {
		return nil, err
	}
	c := tls.Client(raw, cfg)
	if err := c.HandshakeContext(ctx); err != nil {
		raw.Close()
		return nil, err
	}
	return c, nil
}

// Paired is what pairing gives: the other computer's key and name.
type Paired struct {
	Key  string
	Name string
}

// ErrWrongCode: the code typed is not the one shown there (or it ran out).
var ErrWrongCode = errors.New("wrong code, or that computer is not waiting for a pairing")

// Pair pairs with the computer at addr, with the code it shows.
func Pair(ctx context.Context, id *Identity, dial Dialer, addr, code, myName string) (Paired, error) {
	if len(normCode(code)) != 16 {
		return Paired{}, errors.New("the code is 16 letters and digits")
	}
	c, err := connect(ctx, dial, addr, id.clientTLS(""))
	if err != nil {
		return Paired{}, err
	}
	defer c.Close()
	if dl, ok := ctx.Deadline(); ok {
		c.SetDeadline(dl)
	}
	srv, err := peerKey(c.ConnectionState())
	if err != nil {
		return Paired{}, err
	}
	if err := writeMsg(c, request{Op: "pair", Name: myName, Ver: protoVersion,
		Proof: pairProof(code, "client", srv, id.ID())}); err != nil {
		return Paired{}, err
	}
	var r response
	if err := readMsg(c, &r); err != nil {
		return Paired{}, err
	}
	if r.Err != "" {
		if r.Err == "wrong code" {
			return Paired{}, ErrWrongCode
		}
		return Paired{}, errors.New(r.Err)
	}
	// the other side proves it knew the code too: it is not someone in between
	if !hmac.Equal(r.Proof, pairProof(code, "server", srv, id.ID())) {
		return Paired{}, errors.New("the other computer did not prove it knows the code: it is not the one that showed it")
	}
	return Paired{Key: srv, Name: r.Name}, nil
}

// FS is a paired computer's shared folders, opened in a panel. "/" lists
// the shares; "/name/..." is inside one.
type FS struct {
	id    *Identity
	dial  Dialer
	addr  string
	key   string
	name  string
	label string

	mu     sync.Mutex
	c      *tls.Conn
	shares []ShareDoc
}

// Open connects to a paired computer.
func Open(ctx context.Context, id *Identity, dial Dialer, addr, key, label string) (*FS, error) {
	f := &FS{id: id, dial: dial, addr: addr, key: key, label: label}
	if err := f.hello(ctx); err != nil {
		return nil, err
	}
	return f, nil
}

func (f *FS) hello(ctx context.Context) error {
	c, err := connect(ctx, f.dial, f.addr, f.id.clientTLS(f.key))
	if err != nil {
		return err
	}
	c.SetDeadline(time.Now().Add(20 * time.Second))
	if err := writeMsg(c, request{Op: "hello", Name: f.label, Ver: protoVersion}); err != nil {
		c.Close()
		return err
	}
	var r response
	if err := readMsg(c, &r); err != nil {
		c.Close()
		return err
	}
	if r.Err != "" {
		c.Close()
		return remoteErr(r)
	}
	c.SetDeadline(time.Time{})
	f.c, f.name, f.shares = c, r.Name, r.Shares
	return nil
}

// Name is what the other computer calls itself.
func (f *FS) Name() string { return f.name }

// Shares are its shared folders, as they were when connected.
func (f *FS) Shares() []ShareDoc { return f.shares }

// call sends a request on the kept connection, connecting again once if
// it was dropped.
func (f *FS) call(req request) (response, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for try := 0; ; try++ {
		if f.c == nil {
			ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
			err := f.hello(ctx)
			cancel()
			if err != nil {
				return response{}, err
			}
		}
		f.c.SetDeadline(time.Now().Add(60 * time.Second))
		err := writeMsg(f.c, req)
		var r response
		if err == nil {
			err = readMsg(f.c, &r)
		}
		if err == nil {
			f.c.SetDeadline(time.Time{})
			if r.Err != "" {
				return r, remoteErr(r)
			}
			return r, nil
		}
		f.c.Close()
		f.c = nil
		if try > 0 {
			return response{}, err
		}
	}
}

func remoteErr(r response) error {
	switch r.Code {
	case "notfound":
		return fmt.Errorf("%s: %w", r.Err, fs.ErrNotExist)
	case "exists":
		return fmt.Errorf("%s: %w", r.Err, fs.ErrExist)
	case "denied":
		return fmt.Errorf("%s: %w", r.Err, fs.ErrPermission)
	case "readonly":
		return fmt.Errorf("%s: %w", r.Err, vfs.ErrReadOnly)
	}
	return errors.New(r.Err)
}

func fromEntry(e entry) vfs.Entry {
	m := fs.FileMode(e.Mode)
	if e.Dir {
		m |= fs.ModeDir
	}
	return vfs.Entry{Name: e.Name, Size: e.Size, Mode: m, ModTime: e.MTime, IsDir: e.Dir, IsLink: e.Link}
}

func (f *FS) Scheme() string { return "twinfm" }
func (f *FS) ID() string     { return "twinfm://" + f.key }
func (f *FS) Label() string {
	if f.label != "" {
		return f.label
	}
	return f.name
}

func (f *FS) List(dir string) ([]vfs.Entry, error) {
	r, err := f.call(request{Op: "list", Path: dir})
	if err != nil {
		return nil, err
	}
	out := make([]vfs.Entry, 0, len(r.Entries))
	for _, e := range r.Entries {
		if e.Name == "" || e.Name == "." || e.Name == ".." || strings.ContainsAny(e.Name, "/\\") {
			continue // never a name that walks elsewhere
		}
		out = append(out, fromEntry(e))
	}
	return out, nil
}

func (f *FS) Stat(p string) (vfs.Entry, error) {
	r, err := f.call(request{Op: "stat", Path: p})
	if err != nil {
		return vfs.Entry{}, err
	}
	if r.Entry == nil {
		return vfs.Entry{}, errors.New("no answer")
	}
	return fromEntry(*r.Entry), nil
}

func (f *FS) stream(op, p string) (*tls.Conn, response, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	c, err := connect(ctx, f.dial, f.addr, f.id.clientTLS(f.key))
	if err != nil {
		return nil, response{}, err
	}
	c.SetDeadline(time.Now().Add(60 * time.Second))
	err = writeMsg(c, request{Op: op, Path: p, Ver: protoVersion})
	var r response
	if err == nil {
		err = readMsg(c, &r)
	}
	if err == nil && r.Err != "" {
		err = remoteErr(r)
	}
	if err != nil {
		c.Close()
		return nil, r, err
	}
	c.SetDeadline(time.Time{})
	return c, r, nil
}

type reader struct {
	c    *tls.Conn
	left int64
}

func (r *reader) Read(p []byte) (int, error) {
	if r.left <= 0 {
		return 0, io.EOF
	}
	if int64(len(p)) > r.left {
		p = p[:r.left]
	}
	r.c.SetReadDeadline(time.Now().Add(5 * time.Minute))
	n, err := r.c.Read(p)
	r.left -= int64(n)
	if err != nil && n == 0 {
		return 0, unexpected(err)
	}
	return n, nil
}

func (r *reader) Close() error { return r.c.Close() }

func (f *FS) Open(p string) (io.ReadCloser, error) {
	c, r, err := f.stream("read", p)
	if err != nil {
		return nil, err
	}
	return &reader{c: c, left: r.Size}, nil
}

type writer struct {
	c   *tls.Conn
	cw  *chunkWriter
	err error
}

func (w *writer) Write(p []byte) (int, error) {
	if w.err != nil {
		return 0, w.err
	}
	w.c.SetWriteDeadline(time.Now().Add(5 * time.Minute))
	n, err := w.cw.Write(p)
	w.err = err
	return n, err
}

// Close ends the file and waits for the other side to have it in place.
func (w *writer) Close() error {
	defer w.c.Close()
	if w.err != nil {
		return w.err
	}
	w.c.SetDeadline(time.Now().Add(5 * time.Minute))
	if err := w.cw.finish(); err != nil {
		return err
	}
	var r response
	if err := readMsg(w.c, &r); err != nil {
		return err
	}
	if r.Err != "" {
		return remoteErr(r)
	}
	return nil
}

func (f *FS) Create(p string) (io.WriteCloser, error) {
	c, _, err := f.stream("write", p)
	if err != nil {
		return nil, err
	}
	return &writer{c: c, cw: &chunkWriter{w: c}}, nil
}

func (f *FS) Mkdir(p string) error {
	_, err := f.call(request{Op: "mkdir", Path: p})
	return err
}

func (f *FS) Remove(p string) error {
	_, err := f.call(request{Op: "remove", Path: p})
	return err
}

func (f *FS) Rename(from, to string) error {
	_, err := f.call(request{Op: "rename", Path: from, To: to})
	return err
}

func (f *FS) Join(elem ...string) string { return vfs.SlashJoin(elem...) }
func (f *FS) Parent(p string) string     { return vfs.SlashParent(p) }
func (f *FS) Root(string) string         { return "/" }
func (f *FS) ReadOnly() bool             { return false }

func (f *FS) Close() error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.c != nil {
		f.c.Close()
		f.c = nil
	}
	return nil
}

var _ vfs.FS = (*FS)(nil)

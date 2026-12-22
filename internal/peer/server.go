package peer

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"encoding/hex"
	"errors"
	"io"
	"io/fs"
	"net"
	"os"
	"path"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"
)

// Share is a folder this computer lets paired computers open.
type Share struct {
	Name     string
	Path     string
	ReadOnly bool
}

// Server answers paired TwinFM.
type Server struct {
	ID   *Identity
	Name string // this computer's name, as the others see it
	// Shares gives the folders shared now (read on each request).
	Shares func() []Share
	// Allowed tells whether a key was paired, and its name.
	Allowed func(key string) (name string, ok bool)
	// OnPaired keeps a newly paired computer.
	OnPaired func(key, name string)
	// OnEvent hears connections and refusals, for the user to see.
	OnEvent func(Event)

	mu       sync.Mutex
	code     string
	expires  time.Time
	tries    int
	ln       []net.Listener
	conns    map[net.Conn]bool
	closed   bool
	stopWait sync.WaitGroup
}

// Event is something the user may want to know of.
type Event struct {
	Kind string // connected, refused, paired, wrongcode
	Key  string
	Name string
	Addr string
}

func (s *Server) event(e Event) {
	if s.OnEvent != nil {
		s.OnEvent(e)
	}
}

// PairingTries is how many wrong codes end a pairing.
const PairingTries = 5

// StartPairing makes a new one-time code, good for d or one pairing.
func (s *Server) StartPairing(d time.Duration) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.code, s.expires, s.tries = NewCode(), time.Now().Add(d), 0
	return s.code
}

// StopPairing ends a pairing not used.
func (s *Server) StopPairing() {
	s.mu.Lock()
	s.code = ""
	s.mu.Unlock()
}

// Pairing tells whether a code waits now.
func (s *Server) Pairing() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.code != "" && time.Now().Before(s.expires)
}

// Serve answers on a listener until Close.
func (s *Server) Serve(l net.Listener) error {
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		l.Close()
		return net.ErrClosed
	}
	s.ln = append(s.ln, l)
	if s.conns == nil {
		s.conns = map[net.Conn]bool{}
	}
	s.mu.Unlock()
	for {
		c, err := l.Accept()
		if err != nil {
			return err
		}
		s.mu.Lock()
		if s.closed {
			s.mu.Unlock()
			c.Close()
			return net.ErrClosed
		}
		s.conns[c] = true
		s.stopWait.Add(1)
		s.mu.Unlock()
		go func() {
			defer s.stopWait.Done()
			s.handle(c)
			s.mu.Lock()
			delete(s.conns, c)
			s.mu.Unlock()
		}()
	}
}

// Close stops listening and ends every connection.
func (s *Server) Close() error {
	s.mu.Lock()
	s.closed = true
	for _, l := range s.ln {
		l.Close()
	}
	for c := range s.conns {
		c.Close()
	}
	s.mu.Unlock()
	s.stopWait.Wait()
	return nil
}

func pairProof(code, label, serverKey, clientKey string) []byte {
	m := hmac.New(sha256.New, []byte(normCode(code)))
	io.WriteString(m, "twinfm pair "+label+"\n"+serverKey+"\n"+clientKey)
	return m.Sum(nil)
}

func (s *Server) handle(raw net.Conn) {
	defer raw.Close()
	c := tls.Server(raw, s.ID.serverTLS())
	raw.SetDeadline(time.Now().Add(15 * time.Second))
	if err := c.Handshake(); err != nil {
		return
	}
	key, err := peerKey(c.ConnectionState())
	if err != nil {
		return
	}
	var req request
	if err := readMsg(c, &req); err != nil {
		return
	}
	addr := raw.RemoteAddr().String()
	if req.Op == "pair" {
		s.pair(c, key, addr, req)
		return
	}
	name, ok := "", false
	if s.Allowed != nil {
		name, ok = s.Allowed(key)
	}
	if !ok {
		s.event(Event{Kind: "refused", Key: key, Addr: addr})
		writeMsg(c, response{Err: "this computer is not paired here", Code: "denied"})
		return
	}
	switch req.Op {
	case "read":
		raw.SetDeadline(time.Time{})
		s.read(c, req)
		return
	case "write":
		raw.SetDeadline(time.Time{})
		s.write(c, req)
		return
	case "hello":
		s.event(Event{Kind: "connected", Key: key, Name: name, Addr: addr})
		raw.SetDeadline(time.Time{})
		if writeMsg(c, response{Name: s.Name, Shares: s.shareDocs()}) != nil {
			return
		}
	default:
		return
	}
	for {
		raw.SetReadDeadline(time.Now().Add(30 * time.Minute))
		var r request
		if err := readMsg(c, &r); err != nil {
			return
		}
		// unpaired while connected: no more answers
		if _, ok := s.Allowed(key); !ok {
			writeMsg(c, response{Err: "this computer is not paired here", Code: "denied"})
			return
		}
		if writeMsg(c, s.do(r)) != nil {
			return
		}
	}
}

func (s *Server) pair(c *tls.Conn, key, addr string, req request) {
	s.mu.Lock()
	code := s.code
	if code == "" || time.Now().After(s.expires) {
		s.mu.Unlock()
		writeMsg(c, response{Err: "this computer is not waiting for a pairing now: start one there", Code: "denied"})
		return
	}
	if !hmac.Equal(req.Proof, pairProof(code, "client", s.ID.ID(), key)) {
		s.tries++
		if s.tries >= PairingTries {
			s.code = ""
		}
		s.mu.Unlock()
		s.event(Event{Kind: "wrongcode", Key: key, Name: req.Name, Addr: addr})
		writeMsg(c, response{Err: "wrong code", Code: "denied"})
		return
	}
	s.code = "" // one pairing per code
	s.mu.Unlock()
	name := strings.TrimSpace(req.Name)
	if name == "" {
		name = "TwinFM"
	}
	if len(name) > 64 {
		name = name[:64]
	}
	if s.OnPaired != nil {
		s.OnPaired(key, name)
	}
	s.event(Event{Kind: "paired", Key: key, Name: name, Addr: addr})
	writeMsg(c, response{Name: s.Name, Proof: pairProof(code, "server", s.ID.ID(), key)})
}

func (s *Server) shares() []Share {
	if s.Shares == nil {
		return nil
	}
	return s.Shares()
}

func (s *Server) shareDocs() []ShareDoc {
	var out []ShareDoc
	for _, sh := range s.shares() {
		out = append(out, ShareDoc{Name: sh.Name, ReadOnly: sh.ReadOnly})
	}
	return out
}

var (
	errDenied   = errors.New("outside the shared folders")
	errReadOnly = errors.New("this folder is shared read-only")
)

func fail(err error) response {
	r := response{Err: err.Error()}
	switch {
	case errors.Is(err, fs.ErrNotExist):
		r.Code = "notfound"
	case errors.Is(err, fs.ErrExist):
		r.Code = "exists"
	case errors.Is(err, errReadOnly):
		r.Code = "readonly"
	case errors.Is(err, errDenied), errors.Is(err, fs.ErrPermission):
		r.Code = "denied"
	}
	// no paths of this computer in what the other side is told
	r.Err = scrub(r.Err)
	return r
}

// scrub leaves only the reason of an *fs.PathError
func scrub(s string) string {
	if i := strings.LastIndex(s, ": "); i >= 0 && strings.ContainsAny(s[:i], `/\`) {
		return s[i+2:]
	}
	return s
}

// target is a path of the protocol on this computer.
type target struct {
	share Share
	rel   string // "" for the share's top
	full  string
}

func (s *Server) locate(p string) (*target, error) { return locateIn(s.shares(), p) }

// Target is a path among shares, on this computer.
type Target = target

// Share of the target, its path in the share ("" for the top) and on disk.
func (t *target) Share() Share { return t.share }
func (t *target) Rel() string  { return t.rel }
func (t *target) Full() string { return t.full }

// Locate finds "/share/rel" among the shares: nil for "/" (the list of
// shares), fs.ErrNotExist for no such share. Then Inside before use.
func Locate(shares []Share, p string) (*Target, error) { return locateIn(shares, p) }

// Inside makes sure the target, its links followed (all of them when
// follow, else all but its last part), stays in its share.
func Inside(t *Target, follow bool) error { return inside(t, follow) }

// ErrDenied: outside the shares, or a share itself where a file is meant.
var ErrDenied = errDenied

// ErrReadOnlyShare: the share is read-only.
var ErrReadOnlyShare = errReadOnly

func locateIn(shares []Share, p string) (*target, error) {
	// on Windows a backslash is a separator: "a\..\.." would walk up
	if runtime.GOOS == "windows" && strings.ContainsAny(p, `\:`) {
		return nil, errDenied
	}
	p = strings.TrimPrefix(path.Clean("/"+p), "/")
	if p == "" {
		return nil, nil // the list of shares
	}
	first, rest, _ := strings.Cut(p, "/")
	for _, sh := range shares {
		if sh.Name == first {
			return &target{share: sh, rel: rest, full: filepath.Join(sh.Path, filepath.FromSlash(rest))}, nil
		}
	}
	return nil, fs.ErrNotExist
}

// inside makes sure a path, its links followed (all of them when follow,
// else all but the last part), stays in its share.
func inside(t *target, follow bool) error {
	root, err := filepath.EvalSymlinks(t.share.Path)
	if err != nil {
		return err
	}
	p := t.full
	if !follow {
		if t.rel == "" {
			return nil
		}
		dir, err := filepath.EvalSymlinks(filepath.Dir(p))
		if err != nil {
			return err
		}
		p = filepath.Join(dir, filepath.Base(p))
	} else if p, err = filepath.EvalSymlinks(p); err != nil {
		return err
	}
	if !under(p, root) {
		return errDenied
	}
	return nil
}

func under(p, root string) bool {
	if runtime.GOOS == "windows" || runtime.GOOS == "darwin" {
		p, root = strings.ToLower(p), strings.ToLower(root)
	}
	if p == root {
		return true
	}
	return strings.HasPrefix(p, strings.TrimSuffix(root, string(filepath.Separator))+string(filepath.Separator))
}

func toEntry(name, full string, fi fs.FileInfo) entry {
	e := entry{Name: name, Size: fi.Size(), Dir: fi.IsDir(), Mode: uint32(fi.Mode().Perm()), MTime: fi.ModTime()}
	if fi.Mode()&fs.ModeSymlink != 0 {
		e.Link = true
		if st, err := os.Stat(full); err == nil {
			e.Dir, e.Size = st.IsDir(), st.Size()
		}
	}
	if e.Dir {
		e.Size = 0
	}
	return e
}

func (s *Server) do(r request) response {
	switch r.Op {
	case "list":
		t, err := s.locate(r.Path)
		if err != nil {
			return fail(err)
		}
		if t == nil {
			var out []entry
			for _, sh := range s.shares() {
				e := entry{Name: sh.Name, Dir: true, Mode: 0o755}
				if fi, err := os.Stat(sh.Path); err == nil {
					e.MTime = fi.ModTime()
				}
				out = append(out, e)
			}
			return response{Entries: out}
		}
		if err := inside(t, true); err != nil {
			return fail(err)
		}
		des, err := os.ReadDir(t.full)
		if err != nil {
			return fail(err)
		}
		out := make([]entry, 0, len(des))
		for _, de := range des {
			fi, err := de.Info()
			if err != nil {
				continue
			}
			out = append(out, toEntry(de.Name(), filepath.Join(t.full, de.Name()), fi))
		}
		return response{Entries: out}
	case "stat":
		t, err := s.locate(r.Path)
		if err != nil {
			return fail(err)
		}
		if t == nil {
			return response{Entry: &entry{Name: "/", Dir: true}}
		}
		if err := inside(t, false); err != nil {
			return fail(err)
		}
		fi, err := os.Lstat(t.full)
		if err != nil {
			return fail(err)
		}
		e := toEntry(path.Base("/"+r.Path), t.full, fi)
		if t.rel == "" {
			e.Name = t.share.Name
		}
		return response{Entry: &e}
	case "mkdir", "remove":
		t, err := s.writable(r.Path)
		if err != nil {
			return fail(err)
		}
		if r.Op == "mkdir" {
			err = os.Mkdir(t.full, 0o755)
		} else {
			if t.rel == "" {
				return fail(errDenied)
			}
			err = os.Remove(t.full)
		}
		if err != nil {
			return fail(err)
		}
		return response{}
	case "rename":
		from, err := s.writable(r.Path)
		if err != nil {
			return fail(err)
		}
		to, err := s.writable(r.To)
		if err != nil {
			return fail(err)
		}
		if from.rel == "" || to.rel == "" {
			return fail(errDenied)
		}
		if _, err := os.Lstat(to.full); err == nil {
			return fail(fs.ErrExist)
		}
		if err := os.Rename(from.full, to.full); err != nil {
			return fail(err)
		}
		return response{}
	}
	return response{Err: "unknown request " + r.Op}
}

// writable finds a path that may be changed: in a share not read-only,
// and inside it (its last part not followed).
func (s *Server) writable(p string) (*target, error) {
	t, err := s.locate(p)
	if err != nil {
		return nil, err
	}
	if t == nil {
		return nil, errDenied
	}
	if t.share.ReadOnly {
		return nil, errReadOnly
	}
	if err := inside(t, false); err != nil {
		return nil, err
	}
	return t, nil
}

func (s *Server) read(c *tls.Conn, r request) {
	t, err := s.locate(r.Path)
	if err == nil && t == nil {
		err = errDenied
	}
	if err == nil {
		err = inside(t, true)
	}
	var f *os.File
	var fi fs.FileInfo
	if err == nil {
		f, err = os.Open(t.full)
	}
	if err == nil {
		defer f.Close()
		fi, err = f.Stat()
		if err == nil && !fi.Mode().IsRegular() {
			err = errors.New("not a file")
		}
	}
	if err == nil && r.Offset > 0 {
		_, err = f.Seek(r.Offset, io.SeekStart)
	}
	if err != nil {
		writeMsg(c, fail(err))
		return
	}
	size := fi.Size() - r.Offset
	if writeMsg(c, response{Size: size}) != nil {
		return
	}
	io.Copy(c, io.LimitReader(f, size))
	c.CloseWrite()
}

// write takes a file into a part file next to it, put in place once all
// of it came.
func (s *Server) write(c *tls.Conn, r request) {
	t, err := s.writable(r.Path)
	if err == nil && t.rel == "" {
		err = errDenied
	}
	if err == nil {
		if fi, lerr := os.Lstat(t.full); lerr == nil && fi.Mode()&fs.ModeSymlink != 0 {
			err = errors.New("writing through a link is not done")
		} else if lerr == nil && fi.IsDir() {
			err = errors.New("a folder of that name is there")
		}
	}
	var part string
	var f *os.File
	if err == nil {
		b := make([]byte, 6)
		rand.Read(b)
		part = filepath.Join(filepath.Dir(t.full), "."+filepath.Base(t.full)+".twinfm-part-"+hex.EncodeToString(b))
		f, err = os.OpenFile(part, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o644)
	}
	if err != nil {
		writeMsg(c, fail(err))
		return
	}
	if writeMsg(c, response{}) != nil {
		f.Close()
		os.Remove(part)
		return
	}
	_, err = io.Copy(f, &chunkReader{r: c})
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err == nil {
		err = os.Rename(part, t.full)
	}
	if err != nil {
		os.Remove(part)
		writeMsg(c, fail(err))
		return
	}
	writeMsg(c, response{})
}

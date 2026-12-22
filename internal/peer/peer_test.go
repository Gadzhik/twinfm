package peer

import (
	"bytes"
	"context"
	"crypto/rand"
	"errors"
	"io"
	"io/fs"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"twinfm/internal/vfs"
)

type side struct {
	srv     *Server
	addr    string
	mu      sync.Mutex
	paired  map[string]string
	events  []Event
	shares  []Share
	readyDB chan struct{}
}

func newSide(t *testing.T, shares ...Share) *side {
	t.Helper()
	id, err := NewIdentity()
	if err != nil {
		t.Fatal(err)
	}
	s := &side{paired: map[string]string{}, shares: shares}
	s.srv = &Server{ID: id, Name: "home",
		Shares: func() []Share { s.mu.Lock(); defer s.mu.Unlock(); return s.shares },
		Allowed: func(k string) (string, bool) {
			s.mu.Lock()
			defer s.mu.Unlock()
			n, ok := s.paired[k]
			return n, ok
		},
		OnPaired: func(k, n string) { s.mu.Lock(); s.paired[k] = n; s.mu.Unlock() },
		OnEvent:  func(e Event) { s.mu.Lock(); s.events = append(s.events, e); s.mu.Unlock() },
	}
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	s.addr = l.Addr().String()
	go s.srv.Serve(l)
	t.Cleanup(func() { s.srv.Close() })
	return s
}

func ctx(t *testing.T) context.Context {
	c, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	t.Cleanup(cancel)
	return c
}

func pairUp(t *testing.T, s *side) (*Identity, Paired) {
	t.Helper()
	me, _ := NewIdentity()
	code := s.srv.StartPairing(time.Minute)
	p, err := Pair(ctx(t), me, nil, s.addr, strings.ToLower(code), "work")
	if err != nil {
		t.Fatal(err)
	}
	if p.Key != s.srv.ID.ID() || p.Name != "home" {
		t.Fatalf("%+v", p)
	}
	return me, p
}

func TestCode(t *testing.T) {
	a, b := NewCode(), NewCode()
	if a == b || len(a) != 19 || len(normCode(a)) != 16 {
		t.Fatal(a, b)
	}
	if normCode("abcd-0018 xyz") != "ABCDOOIBXYZ" {
		t.Error(normCode("abcd-0018 xyz"))
	}
	id, _ := NewIdentity()
	id2, err := FromKey(id.Seed())
	if err != nil || id2.ID() != id.ID() {
		t.Fatal("a kept key is not the same key")
	}
	if Short(id.ID()) == Short(id2.ID()+"x") || len(Short(id.ID())) != 19 {
		t.Error(Short(id.ID()))
	}
}

func TestPairing(t *testing.T) {
	s := newSide(t)
	me, _ := NewIdentity()

	// not waiting
	if _, err := Pair(ctx(t), me, nil, s.addr, NewCode(), "work"); err == nil {
		t.Fatal("paired with no code shown")
	}
	// wrong codes end the pairing
	code := s.srv.StartPairing(time.Minute)
	for i := 0; i < PairingTries; i++ {
		if _, err := Pair(ctx(t), me, nil, s.addr, NewCode(), "work"); !errors.Is(err, ErrWrongCode) {
			t.Fatal(i, err)
		}
	}
	if s.srv.Pairing() {
		t.Fatal("still waiting after too many wrong codes")
	}
	if _, err := Pair(ctx(t), me, nil, s.addr, code, "work"); err == nil {
		t.Fatal("the right code worked after the pairing ended")
	}
	// a code works once
	code = s.srv.StartPairing(time.Minute)
	if _, err := Pair(ctx(t), me, nil, s.addr, code, "work"); err != nil {
		t.Fatal(err)
	}
	other, _ := NewIdentity()
	if _, err := Pair(ctx(t), other, nil, s.addr, code, "x"); err == nil {
		t.Fatal("a code worked twice")
	}
	if n, ok := s.srv.Allowed(me.ID()); !ok || n != "work" {
		t.Fatal(n, ok)
	}
	// it runs out
	code = s.srv.StartPairing(time.Millisecond)
	time.Sleep(5 * time.Millisecond)
	if _, err := Pair(ctx(t), other, nil, s.addr, code, "x"); err == nil {
		t.Fatal("an old code worked")
	}
	if _, err := Pair(ctx(t), me, nil, s.addr, "short", "work"); err == nil {
		t.Fatal("a short code")
	}
}

func TestNotPairedAndWrongKey(t *testing.T) {
	s := newSide(t, Share{Name: "a", Path: t.TempDir()})
	stranger, _ := NewIdentity()
	if _, err := Open(ctx(t), stranger, nil, s.addr, s.srv.ID.ID(), ""); !errors.Is(err, fs.ErrPermission) {
		t.Fatal("a computer not paired was let in:", err)
	}
	// someone else answers at the address
	me, p := pairUp(t, s)
	impostor := newSide(t)
	impostor.srv.Allowed = func(string) (string, bool) { return "", true }
	if _, err := Open(ctx(t), me, nil, impostor.addr, p.Key, ""); err == nil || !strings.Contains(err.Error(), "not the one paired") {
		t.Fatal("talked to another computer:", err)
	}
	if _, err := Open(ctx(t), me, nil, s.addr, p.Key, ""); err != nil {
		t.Fatal(err)
	}
}

func TestFiles(t *testing.T) {
	dir, ro := t.TempDir(), t.TempDir()
	os.MkdirAll(filepath.Join(dir, "sub"), 0o755)
	os.WriteFile(filepath.Join(dir, "sub", "a.txt"), []byte("hello"), 0o644)
	os.WriteFile(filepath.Join(ro, "r.txt"), []byte("keep"), 0o644)
	s := newSide(t, Share{Name: "docs", Path: dir}, Share{Name: "photos", Path: ro, ReadOnly: true})
	me, p := pairUp(t, s)
	f, err := Open(ctx(t), me, nil, s.addr, p.Key, "home PC")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	var _ vfs.FS = f
	if len(f.Shares()) != 2 || !f.Shares()[1].ReadOnly || f.Label() != "home PC" {
		t.Fatal(f.Shares())
	}

	es, err := f.List("/")
	if err != nil || len(es) != 2 || es[0].Name != "docs" || !es[0].IsDir {
		t.Fatal(es, err)
	}
	es, err = f.List("/docs/sub")
	if err != nil || len(es) != 1 || es[0].Name != "a.txt" || es[0].Size != 5 {
		t.Fatal(es, err)
	}
	rc, err := f.Open("/docs/sub/a.txt")
	if err != nil {
		t.Fatal(err)
	}
	b, err := io.ReadAll(rc)
	rc.Close()
	if err != nil || string(b) != "hello" {
		t.Fatal(string(b), err)
	}

	// a big file both ways, in more chunks than one
	big := make([]byte, 3*chunkSize+123)
	rand.Read(big)
	w, err := f.Create("/docs/big.bin")
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < len(big); i += 70000 {
		w.Write(big[i:min(i+70000, len(big))])
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	if got, _ := os.ReadFile(filepath.Join(dir, "big.bin")); !bytes.Equal(got, big) {
		t.Fatal("written file differs")
	}
	rc, _ = f.Open("/docs/big.bin")
	got, err := io.ReadAll(rc)
	rc.Close()
	if err != nil || !bytes.Equal(got, big) {
		t.Fatal("read file differs", err)
	}
	if ents, _ := os.ReadDir(dir); len(ents) != 2 {
		t.Error("a part file is left:", ents)
	}

	if err := f.Mkdir("/docs/new"); err != nil {
		t.Fatal(err)
	}
	if err := f.Rename("/docs/big.bin", "/docs/new/big.bin"); err != nil {
		t.Fatal(err)
	}
	if err := f.Rename("/docs/sub/a.txt", "/docs/new/big.bin"); !errors.Is(err, fs.ErrExist) {
		t.Fatal("rename wrote over a file:", err)
	}
	if err := f.Remove("/docs/new/big.bin"); err != nil {
		t.Fatal(err)
	}
	if _, err := f.Stat("/docs/new/big.bin"); !errors.Is(err, fs.ErrNotExist) {
		t.Fatal(err)
	}
	if e, err := f.Stat("/docs"); err != nil || !e.IsDir || e.Name != "docs" {
		t.Fatal(e, err)
	}

	// read-only share
	if _, err := f.Create("/photos/x.txt"); !errors.Is(err, vfs.ErrReadOnly) {
		t.Fatal(err)
	}
	if err := f.Remove("/photos/r.txt"); !errors.Is(err, vfs.ErrReadOnly) {
		t.Fatal(err)
	}
	if err := f.Rename("/docs/sub/a.txt", "/photos/a.txt"); !errors.Is(err, vfs.ErrReadOnly) {
		t.Fatal(err)
	}
	// shares themselves stay
	if err := f.Remove("/docs"); err == nil {
		t.Fatal("removed a share")
	}
	if _, err := os.Stat(dir); err != nil {
		t.Fatal(err)
	}
	if err := f.Mkdir("/newshare"); err == nil {
		t.Fatal("made a folder among the shares")
	}

	// nothing outside the shares
	secret := filepath.Join(filepath.Dir(dir), "secret.txt")
	os.WriteFile(secret, []byte("no"), 0o644)
	defer os.Remove(secret)
	for _, p := range []string{"/docs/../secret.txt", "/../" + filepath.Base(filepath.Dir(dir)) + "/secret.txt", "/nope/x"} {
		if rc, err := f.Open(p); err == nil {
			b, _ := io.ReadAll(rc)
			rc.Close()
			t.Fatalf("%s read: %q", p, b)
		}
	}
	if runtime.GOOS != "windows" {
		os.Symlink(secret, filepath.Join(dir, "link.txt"))
		os.Symlink(filepath.Dir(dir), filepath.Join(dir, "up"))
		if _, err := f.Open("/docs/link.txt"); !errors.Is(err, fs.ErrPermission) {
			t.Fatal("followed a link out of the share:", err)
		}
		if _, err := f.List("/docs/up"); !errors.Is(err, fs.ErrPermission) {
			t.Fatal("listed through a link out of the share:", err)
		}
		if _, err := f.Create("/docs/up/evil.txt"); err == nil {
			t.Fatal("wrote through a link out of the share")
		}
		if _, err := f.Create("/docs/link.txt"); err == nil {
			t.Fatal("wrote through a link")
		}
		// the link itself may go
		if err := f.Remove("/docs/link.txt"); err != nil {
			t.Fatal(err)
		}
		if _, err := os.Stat(secret); err != nil {
			t.Fatal("removing the link removed its target")
		}
	}
	// a share taken away is gone at once
	s.mu.Lock()
	s.shares = s.shares[:1]
	s.mu.Unlock()
	if _, err := f.List("/photos"); !errors.Is(err, fs.ErrNotExist) {
		t.Fatal(err)
	}
	// errors do not tell the other side this computer's paths
	_, err = f.Stat("/docs/missing")
	if err == nil || strings.Contains(err.Error(), dir) {
		t.Fatal(err)
	}
}

// a write cut off before its end leaves nothing
func TestCutWrite(t *testing.T) {
	dir := t.TempDir()
	s := newSide(t, Share{Name: "d", Path: dir})
	me, p := pairUp(t, s)
	f, err := Open(ctx(t), me, nil, s.addr, p.Key, "")
	if err != nil {
		t.Fatal(err)
	}
	w, err := f.Create("/d/cut.bin")
	if err != nil {
		t.Fatal(err)
	}
	w.Write(make([]byte, chunkSize+10))
	w.(*writer).c.Close() // the connection drops before the end
	time.Sleep(300 * time.Millisecond)
	if ents, _ := os.ReadDir(dir); len(ents) != 0 {
		t.Fatal("left after a cut write:", ents)
	}
}

func TestReconnect(t *testing.T) {
	dir := t.TempDir()
	s := newSide(t, Share{Name: "d", Path: dir})
	me, p := pairUp(t, s)
	f, _ := Open(ctx(t), me, nil, s.addr, p.Key, "")
	f.c.Close() // dropped (sleep, network change)
	if _, err := f.List("/d"); err != nil {
		t.Fatal("did not connect again:", err)
	}
	// a connection is refused once its computer is unpaired
	s.mu.Lock()
	delete(s.paired, me.ID())
	s.mu.Unlock()
	// on the connection open now, and on a new one
	if _, err := f.List("/d"); !errors.Is(err, fs.ErrPermission) {
		t.Fatal(err)
	}
	f.c.Close()
	if _, err := f.List("/d"); !errors.Is(err, fs.ErrPermission) {
		t.Fatal(err)
	}
	var kinds []string
	s.mu.Lock()
	for _, e := range s.events {
		kinds = append(kinds, e.Kind)
	}
	s.mu.Unlock()
	if strings.Join(kinds, ",") != "paired,connected,connected,refused" {
		t.Error(kinds)
	}
}

func TestWithPort(t *testing.T) {
	for in, want := range map[string]string{"10.0.0.2": "10.0.0.2:47390", "pc:22": "pc:22", "fe80::1": "[fe80::1]:47390", "[::1]": "[::1]:47390", " h ": "h:47390"} {
		if got := WithPort(in); got != want {
			t.Errorf("%q: %q", in, got)
		}
	}
}

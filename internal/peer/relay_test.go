package peer

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"encoding/hex"
	"errors"
	"io"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

// spyListener keeps every byte the relay receives.
type spyListener struct {
	net.Listener
	mu  sync.Mutex
	all bytes.Buffer
}

type spyConn struct {
	net.Conn
	s *spyListener
}

func (c spyConn) Read(p []byte) (int, error) {
	n, err := c.Conn.Read(p)
	c.s.mu.Lock()
	c.s.all.Write(p[:n])
	c.s.mu.Unlock()
	return n, err
}

func (c spyConn) CloseWrite() error {
	if t, ok := c.Conn.(*net.TCPConn); ok {
		return t.CloseWrite()
	}
	return c.Conn.Close()
}

func (s *spyListener) Accept() (net.Conn, error) {
	c, err := s.Listener.Accept()
	if err != nil {
		return nil, err
	}
	return spyConn{c, s}, nil
}

func startRelay(t *testing.T, secret string) (string, *spyListener) {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	spy := &spyListener{Listener: l}
	r := &Relay{Secret: secret}
	go r.Serve(spy)
	t.Cleanup(func() { r.Close() })
	return l.Addr().String(), spy
}

// a sharing computer with no open port at all: only the relay
func relaySide(t *testing.T, relay, secret string, shares ...Share) (*side, *RelayListener) {
	t.Helper()
	id, _ := NewIdentity()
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
	}
	rl := ListenRelay(relay, secret, id)
	go s.srv.Serve(rl)
	t.Cleanup(func() { s.srv.Close() })
	deadline := time.Now().Add(5 * time.Second)
	for rl.State() != nil {
		if time.Now().After(deadline) {
			t.Fatal("not at the relay:", rl.State())
		}
		time.Sleep(10 * time.Millisecond)
	}
	return s, rl
}

func TestRelay(t *testing.T) {
	const secret = "relay pass"
	relay, spy := startRelay(t, secret)
	dir := t.TempDir()
	content := []byte("the secret plan of the project, never seen by the relay")
	os.WriteFile(filepath.Join(dir, "plan.txt"), content, 0o644)
	s, rl := relaySide(t, relay, secret, Share{Name: "work", Path: dir})
	key := s.srv.ID.ID()

	// pairing through the relay, met by the code
	me, _ := NewIdentity()
	code := s.srv.StartPairing(time.Minute)
	rl.SetPairing(code)
	time.Sleep(100 * time.Millisecond) // the ALSO line reaches the relay
	p, err := Pair(ctx(t), me, RelayDialer(relay, secret, PairRendezvous(code)), "", code, "laptop")
	if err != nil {
		t.Fatal(err)
	}
	if p.Key != key {
		t.Fatal("paired with another key")
	}
	rl.SetPairing("")
	time.Sleep(100 * time.Millisecond)
	if _, err := Pair(ctx(t), me, RelayDialer(relay, secret, PairRendezvous(code)), "", code, "x"); !errors.Is(err, ErrNotAtRelay) {
		t.Fatal("the pairing meeting point stayed:", err)
	}

	// files through the relay
	f, err := Open(ctx(t), me, RelayDialer(relay, secret, key), "", key, "home")
	if err != nil {
		t.Fatal(err)
	}
	rc, err := f.Open("/work/plan.txt")
	if err != nil {
		t.Fatal(err)
	}
	b, _ := io.ReadAll(rc)
	rc.Close()
	if !bytes.Equal(b, content) {
		t.Fatalf("%q", b)
	}
	w, _ := f.Create("/work/up.txt")
	w.Write(bytes.Repeat([]byte("upload through the relay "), 20000))
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	f.Close()
	got, _ := os.ReadFile(filepath.Join(dir, "up.txt"))
	if len(got) != 25*20000 {
		t.Fatal(len(got))
	}
	// the relay saw no file, no name of a file, no code
	spy.mu.Lock()
	seen := spy.all.String()
	spy.mu.Unlock()
	for _, w := range []string{"secret plan", "plan.txt", "upload through", "laptop", normCode(code), code} {
		if strings.Contains(seen, w) {
			t.Errorf("the relay saw %q", w)
		}
	}

	// a stranger reaches the computer through the relay, and is refused by it
	stranger, _ := NewIdentity()
	if _, err := Open(ctx(t), stranger, RelayDialer(relay, secret, key), "", key, ""); err == nil {
		t.Fatal("a stranger was let in")
	}
	// wrong relay password
	if _, err := Open(ctx(t), me, RelayDialer(relay, "nope", key), "", key, ""); err == nil || !strings.Contains(err.Error(), "password") {
		t.Fatal(err)
	}
	// nobody there
	other, _ := NewIdentity()
	if _, err := Open(ctx(t), me, RelayDialer(relay, secret, other.ID()), "", other.ID(), ""); !errors.Is(err, ErrNotAtRelay) {
		t.Fatal(err)
	}
}

// Nobody takes a computer's place at the relay without its key.
func TestRelayImpostor(t *testing.T) {
	relay, _ := startRelay(t, "")
	victim, _ := NewIdentity()
	thief, _ := NewIdentity()
	_, err := relayOpen(ctx(t), relay, "", func(nonce string) string {
		sig := ed25519.Sign(thief.Priv, []byte("twinfm relay listen\n"+nonce))
		return "LISTEN " + victim.ID() + " " + hex.EncodeToString(sig)
	})
	if err == nil || !strings.Contains(err.Error(), "not proven") {
		t.Fatal("listened as another computer:", err)
	}
	// an old signature is no good: the nonce is new each time
	var old string
	relayOpen(ctx(t), relay, "", func(nonce string) string {
		old = hex.EncodeToString(ed25519.Sign(victim.Priv, []byte("twinfm relay listen\n"+nonce)))
		return "LISTEN " + victim.ID() + " " + old
	})
	if _, err := relayOpen(ctx(t), relay, "", func(string) string { return "LISTEN " + victim.ID() + " " + old }); err == nil {
		t.Fatal("a replayed signature was taken")
	}
	// a pairing point taken by another listener stays its first owner's
	s, rl := relaySide(t, relay, "")
	code := s.srv.StartPairing(time.Minute)
	rl.SetPairing(code)
	time.Sleep(100 * time.Millisecond)
	_, rl2 := relaySide(t, relay, "")
	rl2.SetPairing(code) // someone who saw the code too late
	time.Sleep(100 * time.Millisecond)
	me, _ := NewIdentity()
	p, err := Pair(ctx(t), me, RelayDialer(relay, "", PairRendezvous(code)), "", code, "me")
	if err != nil || p.Key != s.srv.ID.ID() {
		t.Fatal("the pairing went elsewhere:", p, err)
	}
}

// The sharing computer comes back by itself when the relay restarts.
func TestRelayReconnect(t *testing.T) {
	l, _ := net.Listen("tcp", "127.0.0.1:0")
	addr := l.Addr().String()
	r := &Relay{}
	go r.Serve(l)
	s, rl := relaySide(t, addr, "")
	r.Close()
	deadline := time.Now().Add(5 * time.Second)
	for rl.State() == nil && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if rl.State() == nil {
		t.Fatal("still says connected")
	}
	l2, err := net.Listen("tcp", addr)
	if err != nil {
		t.Skip("the port was taken meanwhile")
	}
	r2 := &Relay{}
	go r2.Serve(l2)
	defer r2.Close()
	deadline = time.Now().Add(10 * time.Second)
	for rl.State() != nil {
		if time.Now().After(deadline) {
			t.Fatal("did not come back:", rl.State())
		}
		time.Sleep(20 * time.Millisecond)
	}
	me, _ := NewIdentity()
	s.mu.Lock()
	s.paired[me.ID()] = "me"
	s.mu.Unlock()
	if _, err := Open(context.Background(), me, RelayDialer(addr, "", s.srv.ID.ID()), "", s.srv.ID.ID(), ""); err != nil {
		t.Fatal(err)
	}
}

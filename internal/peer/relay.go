package peer

import (
	"context"
	"crypto/ed25519"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base32"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"strings"
	"sync"
	"time"
)

// The relay joins two TwinFM that cannot reach each other: both connect
// out to it. It passes bytes on and sees only the TLS between the two
// (who is who is still checked at the ends, by their keys).
//
// Every connection starts with the relay's line "TWINFM-RELAY/1 nonce";
// the computer answers with one line, ended by an HMAC of the nonce and
// the line under the relay's secret (the secret itself is never sent):
//
//	LISTEN key signature mac   a sharing computer, its key proven by an
//	                           Ed25519 signature of the nonce; this stays
//	                           open: the relay writes "CONN token" on it
//	                           for each computer that wants in, and PING;
//	                           the computer may write "ALSO id" / "DROP id"
//	                           (a pairing's meeting point) and PONG
//	DIAL id mac                to the computer listening as id
//	ACCEPT token mac           the sharing computer's side of one CONN
//
// The relay answers "OK" or "ERR reason"; after OK of DIAL / ACCEPT the
// connection is the other computer's.

const relayHello = "TWINFM-RELAY/1"

// DefaultRelayPort is where twinfm-relay listens when not told.
const DefaultRelayPort = 47391

func relayMAC(secret, nonce, line string) string {
	m := hmac.New(sha256.New, []byte(secret))
	io.WriteString(m, nonce+"\n"+line)
	return hex.EncodeToString(m.Sum(nil))
}

// readLine reads one line byte by byte (nothing after it is taken from
// the connection: the TLS that follows is not the relay's).
func readLine(c net.Conn) (string, error) {
	var b []byte
	one := make([]byte, 1)
	for len(b) < 512 {
		if _, err := c.Read(one); err != nil {
			return "", err
		}
		if one[0] == '\n' {
			return string(b), nil
		}
		b = append(b, one[0])
	}
	return "", errors.New("line too long")
}

// PairRendezvous is where a pairing meets at a relay: made of the code,
// so only who has the code finds it (and the relay cannot read the code
// back from it).
func PairRendezvous(code string) string {
	h := sha256.Sum256([]byte("twinfm pairing\n" + normCode(code)))
	return "pair-" + hex.EncodeToString(h[:16])
}

// ---------------------------------------------------------------- the relay server

// Relay is the server of twinfm-relay.
type Relay struct {
	Secret string      // "" lets anyone use it
	Log    *log.Logger // nil: quiet

	mu        sync.Mutex
	listeners map[string]*relayListener // by id
	pending   map[string]chan net.Conn  // by token
	ln        net.Listener
	closed    bool
}

type relayListener struct {
	key  string
	c    net.Conn
	wmu  sync.Mutex
	ids  map[string]bool
	open int // connections waiting for its ACCEPT
}

func (l *relayListener) send(s string) error {
	l.wmu.Lock()
	defer l.wmu.Unlock()
	l.c.SetWriteDeadline(time.Now().Add(10 * time.Second))
	_, err := io.WriteString(l.c, s+"\n")
	return err
}

func (r *Relay) logf(f string, a ...any) {
	if r.Log != nil {
		r.Log.Printf(f, a...)
	}
}

// Serve answers on l until Close.
func (r *Relay) Serve(l net.Listener) error {
	r.mu.Lock()
	r.ln = l
	if r.listeners == nil {
		r.listeners, r.pending = map[string]*relayListener{}, map[string]chan net.Conn{}
	}
	r.mu.Unlock()
	for {
		c, err := l.Accept()
		if err != nil {
			return err
		}
		go r.handle(c)
	}
}

// Close stops the relay and ends the sharing computers' connections.
func (r *Relay) Close() error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.closed = true
	if r.ln != nil {
		r.ln.Close()
	}
	for _, l := range r.listeners {
		l.c.Close()
	}
	return nil
}

func token() string {
	b := make([]byte, 16)
	rand.Read(b)
	return hex.EncodeToString(b)
}

func (r *Relay) handle(c net.Conn) {
	keep := false
	defer func() {
		if !keep {
			c.Close()
		}
	}()
	nonce := token()
	c.SetDeadline(time.Now().Add(15 * time.Second))
	if _, err := io.WriteString(c, relayHello+" "+nonce+"\n"); err != nil {
		return
	}
	line, err := readLine(c)
	if err != nil {
		return
	}
	f := strings.Fields(line)
	if len(f) < 2 {
		return
	}
	mac := f[len(f)-1]
	body := strings.Join(f[:len(f)-1], " ")
	if !hmac.Equal([]byte(mac), []byte(relayMAC(r.Secret, nonce, body))) {
		io.WriteString(c, "ERR wrong relay password\n")
		r.logf("%s: wrong password", c.RemoteAddr())
		return
	}
	switch {
	case f[0] == "LISTEN" && len(f) == 4:
		keep = r.listen(c, f[1], f[2], nonce)
	case f[0] == "DIAL" && len(f) == 3:
		keep = r.dial(c, f[1])
	case f[0] == "ACCEPT" && len(f) == 3:
		keep = r.accept(c, f[1])
	default:
		io.WriteString(c, "ERR unknown request\n")
	}
}

func (r *Relay) listen(c net.Conn, key, sig, nonce string) bool {
	pub, err := base32.StdEncoding.WithPadding(base32.NoPadding).DecodeString(key)
	s, err2 := hex.DecodeString(sig)
	if err != nil || err2 != nil || len(pub) != ed25519.PublicKeySize || !ed25519.Verify(pub, []byte("twinfm relay listen\n"+nonce), s) {
		io.WriteString(c, "ERR the key is not proven\n")
		return false
	}
	l := &relayListener{key: key, c: c, ids: map[string]bool{key: true}}
	r.mu.Lock()
	if r.closed {
		r.mu.Unlock()
		return false
	}
	if old := r.listeners[key]; old != nil {
		old.c.Close() // the same computer again (it lost the old connection)
	}
	r.listeners[key] = l
	r.mu.Unlock()
	if l.send("OK") != nil {
		r.drop(l)
		return false
	}
	r.logf("%s: listening as %s", c.RemoteAddr(), Short(key))
	go r.control(l)
	return true
}

// control reads the sharing computer's lines and pings it.
func (r *Relay) control(l *relayListener) {
	defer r.drop(l)
	stop := make(chan struct{})
	defer close(stop)
	go func() {
		t := time.NewTicker(30 * time.Second)
		defer t.Stop()
		for {
			select {
			case <-stop:
				return
			case <-t.C:
				if l.send("PING") != nil {
					l.c.Close()
					return
				}
			}
		}
	}()
	for {
		l.c.SetReadDeadline(time.Now().Add(90 * time.Second))
		line, err := readLine(l.c)
		if err != nil {
			return
		}
		f := strings.Fields(line)
		switch {
		case len(f) == 2 && f[0] == "ALSO" && strings.HasPrefix(f[1], "pair-") && len(f[1]) == 37:
			r.mu.Lock()
			if o := r.listeners[f[1]]; o == nil || o == l {
				r.listeners[f[1]] = l
				l.ids[f[1]] = true
			}
			r.mu.Unlock()
		case len(f) == 2 && f[0] == "DROP" && f[1] != l.key:
			r.mu.Lock()
			if r.listeners[f[1]] == l {
				delete(r.listeners, f[1])
				delete(l.ids, f[1])
			}
			r.mu.Unlock()
		}
	}
}

func (r *Relay) drop(l *relayListener) {
	l.c.Close()
	r.mu.Lock()
	for id := range l.ids {
		if r.listeners[id] == l {
			delete(r.listeners, id)
		}
	}
	r.mu.Unlock()
}

// maxWaiting is how many computers may wait for one sharing computer.
const maxWaiting = 32

func (r *Relay) dial(c net.Conn, id string) bool {
	r.mu.Lock()
	l := r.listeners[id]
	if l == nil {
		r.mu.Unlock()
		io.WriteString(c, "ERR not-there\n")
		return false
	}
	if l.open >= maxWaiting {
		r.mu.Unlock()
		io.WriteString(c, "ERR busy\n")
		return false
	}
	l.open++
	tok := token()
	ch := make(chan net.Conn, 1)
	r.pending[tok] = ch
	r.mu.Unlock()
	defer func() {
		r.mu.Lock()
		delete(r.pending, tok)
		l.open--
		r.mu.Unlock()
	}()
	if l.send("CONN "+tok) != nil {
		io.WriteString(c, "ERR not-there\n")
		return false
	}
	select {
	case other := <-ch:
		c.SetDeadline(time.Time{})
		if _, err := io.WriteString(c, "OK\n"); err != nil {
			other.Close()
			return false
		}
		go splice(c, other)
		return true
	case <-time.After(15 * time.Second):
		io.WriteString(c, "ERR no answer\n")
		return false
	}
}

func (r *Relay) accept(c net.Conn, tok string) bool {
	r.mu.Lock()
	ch := r.pending[tok]
	delete(r.pending, tok)
	r.mu.Unlock()
	if ch == nil {
		io.WriteString(c, "ERR too late\n")
		return false
	}
	c.SetDeadline(time.Time{})
	if _, err := io.WriteString(c, "OK\n"); err != nil {
		return false
	}
	ch <- c
	return true
}

func splice(a, b net.Conn) {
	done := make(chan struct{}, 2)
	cp := func(dst, src net.Conn) {
		io.Copy(dst, src)
		if tc, ok := dst.(interface{ CloseWrite() error }); ok {
			tc.CloseWrite()
		} else {
			dst.Close()
		}
		done <- struct{}{}
	}
	go cp(a, b)
	go cp(b, a)
	<-done
	<-done
	a.Close()
	b.Close()
}

// ---------------------------------------------------------------- the computers' side

// relayOpen connects to the relay and sends one request line.
func relayOpen(ctx context.Context, relay, secret string, line func(nonce string) string) (net.Conn, error) {
	var d net.Dialer
	c, err := d.DialContext(ctx, "tcp", relay)
	if err != nil {
		return nil, fmt.Errorf("the relay %s is not reached: %w", relay, err)
	}
	if dl, ok := ctx.Deadline(); ok {
		c.SetDeadline(dl)
	} else {
		c.SetDeadline(time.Now().Add(20 * time.Second))
	}
	hello, err := readLine(c)
	f := strings.Fields(hello)
	if err != nil || len(f) != 2 || f[0] != relayHello {
		c.Close()
		return nil, fmt.Errorf("%s is not a TwinFM relay", relay)
	}
	body := line(f[1])
	if _, err := io.WriteString(c, body+" "+relayMAC(secret, f[1], body)+"\n"); err != nil {
		c.Close()
		return nil, err
	}
	ans, err := readLine(c)
	if err != nil {
		c.Close()
		return nil, err
	}
	if ans != "OK" {
		c.Close()
		return nil, relayError(strings.TrimPrefix(ans, "ERR "))
	}
	c.SetDeadline(time.Time{})
	return c, nil
}

// ErrNotAtRelay: the computer is not connected to the relay now.
var ErrNotAtRelay = errors.New("that computer is not connected to the relay now (is TwinFM running there with sharing on?)")

func relayError(s string) error {
	switch s {
	case "not-there":
		return ErrNotAtRelay
	case "wrong relay password":
		return errors.New("the relay refused the password")
	}
	return errors.New("relay: " + s)
}

// RelayDialer connects through the relay to the computer of the given
// key (or pairing meeting point), whatever address is asked.
func RelayDialer(relay, secret, id string) Dialer {
	return func(ctx context.Context, _ string) (net.Conn, error) {
		return relayOpen(ctx, relay, secret, func(string) string { return "DIAL " + id })
	}
}

// RelayListener is a sharing computer's place at the relay: a
// net.Listener of the computers coming through it. It connects again by
// itself when the connection drops.
type RelayListener struct {
	relay, secret string
	id            *Identity

	mu      sync.Mutex
	ctrl    net.Conn
	pairing string
	state   error // nil: connected
	conns   chan net.Conn
	done    chan struct{}
	closed  bool
}

// ListenRelay takes this computer's place at the relay.
func ListenRelay(relay, secret string, id *Identity) *RelayListener {
	l := &RelayListener{relay: relay, secret: secret, id: id, conns: make(chan net.Conn), done: make(chan struct{}),
		state: errors.New("connecting")}
	go l.run()
	return l
}

// State is nil when connected to the relay, else why not.
func (l *RelayListener) State() error {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.state
}

func (l *RelayListener) run() {
	wait := time.Second
	for {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		c, err := relayOpen(ctx, l.relay, l.secret, func(nonce string) string {
			sig := ed25519.Sign(l.id.Priv, []byte("twinfm relay listen\n"+nonce))
			return "LISTEN " + l.id.ID() + " " + hex.EncodeToString(sig)
		})
		cancel()
		l.mu.Lock()
		if l.closed {
			l.mu.Unlock()
			if c != nil {
				c.Close()
			}
			return
		}
		l.state, l.ctrl = err, c
		pairing := l.pairing
		l.mu.Unlock()
		if err == nil {
			wait = time.Second
			if pairing != "" {
				io.WriteString(c, "ALSO "+pairing+"\n")
			}
			l.read(c)
			l.mu.Lock()
			l.ctrl = nil
			if !l.closed {
				l.state = errors.New("connection to the relay lost: connecting again")
			}
			l.mu.Unlock()
		}
		select {
		case <-l.done:
			return
		case <-time.After(wait):
		}
		wait = min(wait*2, 30*time.Second)
	}
}

func (l *RelayListener) read(c net.Conn) {
	defer c.Close()
	for {
		c.SetReadDeadline(time.Now().Add(90 * time.Second))
		line, err := readLine(c)
		if err != nil {
			return
		}
		f := strings.Fields(line)
		switch {
		case len(f) == 1 && f[0] == "PING":
			l.mu.Lock()
			io.WriteString(c, "PONG\n")
			l.mu.Unlock()
		case len(f) == 2 && f[0] == "CONN":
			go l.take(f[1])
		}
	}
}

func (l *RelayListener) take(tok string) {
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	c, err := relayOpen(ctx, l.relay, l.secret, func(string) string { return "ACCEPT " + tok })
	if err != nil {
		return
	}
	select {
	case l.conns <- c:
	case <-l.done:
		c.Close()
	}
}

// SetPairing makes the relay send who has the code here ("" ends it).
func (l *RelayListener) SetPairing(code string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	old := l.pairing
	l.pairing = ""
	if code != "" {
		l.pairing = PairRendezvous(code)
	}
	if l.ctrl == nil {
		return
	}
	if old != "" {
		io.WriteString(l.ctrl, "DROP "+old+"\n")
	}
	if l.pairing != "" {
		io.WriteString(l.ctrl, "ALSO "+l.pairing+"\n")
	}
}

// Accept gives the next computer that came through the relay.
func (l *RelayListener) Accept() (net.Conn, error) {
	select {
	case c := <-l.conns:
		return c, nil
	case <-l.done:
		return nil, net.ErrClosed
	}
}

func (l *RelayListener) Close() error {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.closed {
		return nil
	}
	l.closed = true
	close(l.done)
	if l.ctrl != nil {
		l.ctrl.Close()
	}
	return nil
}

func (l *RelayListener) Addr() net.Addr { return relayAddr(l.relay) }

type relayAddr string

func (a relayAddr) Network() string { return "twinfm-relay" }
func (a relayAddr) String() string  { return string(a) }

// Package tunnels forwards ports through SSH, as ssh -L and ssh -R do:
// a local port to a place the server reaches, or a port of the server
// to a place this computer reaches.
package tunnels

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"strconv"
	"sync"
	"sync/atomic"
	"time"

	"golang.org/x/crypto/ssh"
)

// Kind of forwarding.
type Kind string

const (
	Local  Kind = "L" // listen here, connect from the server
	Remote Kind = "R" // listen on the server, connect from here
)

// Spec says what to forward.
type Spec struct {
	Kind   Kind
	Bind   string // [address:]port that listens: here (L) or on the server (R)
	Target string // host:port connected to: by the server (L) or by this computer (R)
}

func (s Spec) String() string {
	if s.Kind == Remote {
		return fmt.Sprintf("server %s → here %s", s.Bind, s.Target)
	}
	return fmt.Sprintf("here %s → server's %s", s.Bind, s.Target)
}

// BindAddr gives host:port for a bind of "port" or "host:port"; a port
// alone listens on localhost only, as ssh does without GatewayPorts.
func BindAddr(b string) (string, error) {
	if _, err := strconv.Atoi(b); err == nil {
		return net.JoinHostPort("localhost", b), nil
	}
	h, p, err := net.SplitHostPort(b)
	if err != nil {
		return "", fmt.Errorf("%q is not [address:]port", b)
	}
	if _, err := strconv.Atoi(p); err != nil {
		return "", fmt.Errorf("%q has no port number", b)
	}
	if h == "" || h == "*" {
		h = "0.0.0.0"
	}
	return net.JoinHostPort(h, p), nil
}

// Check says what is wrong in a spec, before it runs.
func (s Spec) Check() error {
	if s.Kind != Local && s.Kind != Remote {
		return errors.New("the kind is L or R")
	}
	if _, err := BindAddr(s.Bind); err != nil {
		return err
	}
	if _, p, err := net.SplitHostPort(s.Target); err != nil {
		return fmt.Errorf("%q is not host:port", s.Target)
	} else if _, err := strconv.Atoi(p); err != nil {
		return fmt.Errorf("%q has no port number", s.Target)
	}
	return nil
}

// Tunnel is one running forwarding.
type Tunnel struct {
	Spec
	client *ssh.Client
	ln     net.Listener
	Addr   string // what really listens (the port chosen for port 0)

	Active            atomic.Int64 // connections open now
	Total             atomic.Int64 // connections since the start
	BytesIn, BytesOut atomic.Int64

	mu      sync.Mutex
	lastErr string
	done    chan struct{}
}

// LastError is the latest failure of a connection through the tunnel.
func (t *Tunnel) LastError() string {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.lastErr
}

func (t *Tunnel) fail(err error) {
	t.mu.Lock()
	t.lastErr = time.Now().Format("15:04:05") + " " + err.Error()
	t.mu.Unlock()
}

// Start begins forwarding over client. The client stays the caller's:
// Stop closes the listener, not the connection.
func Start(client *ssh.Client, s Spec) (*Tunnel, error) {
	if err := s.Check(); err != nil {
		return nil, err
	}
	bind, _ := BindAddr(s.Bind)
	t := &Tunnel{Spec: s, client: client, done: make(chan struct{})}
	var err error
	if s.Kind == Local {
		t.ln, err = net.Listen("tcp", bind)
	} else {
		t.ln, err = client.Listen("tcp", bind)
	}
	if err != nil {
		if s.Kind == Remote {
			return nil, fmt.Errorf("the server does not listen on %s (taken, or AllowTcpForwarding / GatewayPorts forbid it): %w", bind, err)
		}
		return nil, fmt.Errorf("cannot listen on %s here (is the port taken?): %w", bind, err)
	}
	t.Addr = t.ln.Addr().String()
	go t.accept()
	return t, nil
}

func (t *Tunnel) accept() {
	defer close(t.done)
	for {
		c, err := t.ln.Accept()
		if err != nil {
			return
		}
		go t.handle(c)
	}
}

func (t *Tunnel) handle(c net.Conn) {
	t.Total.Add(1)
	t.Active.Add(1)
	defer t.Active.Add(-1)
	var other net.Conn
	var err error
	if t.Kind == Local {
		other, err = t.client.Dial("tcp", t.Target)
	} else {
		d := net.Dialer{Timeout: 10 * time.Second}
		other, err = d.DialContext(context.Background(), "tcp", t.Target)
	}
	if err != nil {
		t.fail(err)
		c.Close()
		return
	}
	var wg sync.WaitGroup
	wg.Add(2)
	cp := func(dst, src net.Conn, n *atomic.Int64) {
		defer wg.Done()
		io.Copy(counting{dst, n}, src) // counted as it goes: a kept-alive connection stays open
		if cw, ok := dst.(interface{ CloseWrite() error }); ok {
			cw.CloseWrite()
		} else {
			dst.Close()
		}
	}
	go cp(other, c, &t.BytesOut)
	go cp(c, other, &t.BytesIn)
	wg.Wait()
	c.Close()
	other.Close()
}

type counting struct {
	w io.Writer
	n *atomic.Int64
}

func (c counting) Write(b []byte) (int, error) {
	m, err := c.w.Write(b)
	c.n.Add(int64(m))
	return m, err
}

// Stop stops listening; open connections run to their end.
func (t *Tunnel) Stop() {
	t.ln.Close()
	<-t.done
}

// Done is closed when the tunnel stops (also when its connection drops).
func (t *Tunnel) Done() <-chan struct{} { return t.done }

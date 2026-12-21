package tunnels

import (
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"

	"twinfm/internal/vfs"
	"twinfm/internal/vfs/sshtest"
)

func client(t *testing.T) (*ssh.Client, *sshtest.Server) {
	home := t.TempDir() // never the user's known_hosts, keys or agent
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("SSH_AUTH_SOCK", "")
	srv, err := sshtest.Start("u", "pw")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { srv.Close() })
	c, err := vfs.DialSSH(vfs.ConnParams{Host: "127.0.0.1", Port: srv.Port(), User: "u", Password: "pw"},
		func(string, string, bool) bool { return true })
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { c.Close() })
	return c, srv
}

func get(t *testing.T, addr string) string {
	t.Helper()
	cl := http.Client{Timeout: 5 * time.Second}
	r, err := cl.Get("http://" + addr + "/hello")
	if err != nil {
		t.Fatal(err)
	}
	defer r.Body.Close()
	b, _ := io.ReadAll(r.Body)
	return string(b)
}

func TestLocal(t *testing.T) {
	c, srv := client(t)
	web := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { fmt.Fprint(w, "from the server side "+r.URL.Path) }))
	defer web.Close()
	target := strings.TrimPrefix(web.URL, "http://")
	tn, err := Start(c, Spec{Kind: Local, Bind: "127.0.0.1:0", Target: target})
	if err != nil {
		t.Fatal(err)
	}
	if got := get(t, tn.Addr); got != "from the server side /hello" {
		t.Errorf("%q", got)
	}
	if d := srv.Dials(); len(d) != 1 || d[0] != target {
		t.Errorf("the server dialled %v", d)
	}
	// the copying goroutines count after the bytes are passed on
	for end := time.Now().Add(2 * time.Second); time.Now().Before(end) && (tn.BytesIn.Load() == 0 || tn.BytesOut.Load() == 0); {
		time.Sleep(10 * time.Millisecond)
	}
	if tn.Total.Load() != 1 || tn.BytesIn.Load() == 0 || tn.BytesOut.Load() == 0 {
		t.Errorf("counts %d %d %d", tn.Total.Load(), tn.BytesIn.Load(), tn.BytesOut.Load())
	}
	tn.Stop()
	if _, err := net.DialTimeout("tcp", tn.Addr, time.Second); err == nil {
		t.Error("still listening after Stop")
	}
}

func TestLocalTargetDown(t *testing.T) {
	c, _ := client(t)
	ln, _ := net.Listen("tcp", "127.0.0.1:0")
	dead := ln.Addr().String()
	ln.Close() // nothing listens there now
	tn, err := Start(c, Spec{Kind: Local, Bind: "127.0.0.1:0", Target: dead})
	if err != nil {
		t.Fatal(err)
	}
	defer tn.Stop()
	conn, err := net.Dial("tcp", tn.Addr)
	if err != nil {
		t.Fatal(err)
	}
	conn.SetReadDeadline(time.Now().Add(5 * time.Second))
	io.ReadAll(conn) // closed when the server cannot connect
	conn.Close()
	deadline := time.Now().Add(3 * time.Second)
	for tn.LastError() == "" && time.Now().Before(deadline) {
		time.Sleep(20 * time.Millisecond)
	}
	if tn.LastError() == "" {
		t.Error("no error kept")
	}
}

func TestRemote(t *testing.T) {
	c, _ := client(t)
	web := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { fmt.Fprint(w, "from this computer") }))
	defer web.Close()
	tn, err := Start(c, Spec{Kind: Remote, Bind: "0", Target: strings.TrimPrefix(web.URL, "http://")})
	if err != nil {
		t.Fatal(err)
	}
	defer tn.Stop()
	// the test server listens on 127.0.0.1 at the port it chose
	_, port, _ := net.SplitHostPort(tn.Addr)
	if got := get(t, "127.0.0.1:"+port); got != "from this computer" {
		t.Errorf("%q", got)
	}
}

func TestSpecs(t *testing.T) {
	for _, s := range []Spec{{Local, "8080", "db:5432"}, {Local, "127.0.0.1:8080", "[::1]:80"}, {Remote, "*:9000", "localhost:3000"}} {
		if err := s.Check(); err != nil {
			t.Errorf("%+v: %v", s, err)
		}
	}
	for _, s := range []Spec{{Local, "port", "db:5432"}, {Local, "8080", "db"}, {"X", "1", "a:1"}, {Remote, "1", "a:b"}} {
		if s.Check() == nil {
			t.Errorf("%+v taken", s)
		}
	}
	if a, _ := BindAddr("8080"); a != "localhost:8080" {
		t.Error(a)
	}
	if a, _ := BindAddr("*:8080"); a != "0.0.0.0:8080" {
		t.Error(a)
	}
	// a port taken here is said so
	ln, _ := net.Listen("tcp", "127.0.0.1:0")
	defer ln.Close()
	c, _ := client(t)
	if _, err := Start(c, Spec{Kind: Local, Bind: ln.Addr().String(), Target: "a:1"}); err == nil || !strings.Contains(err.Error(), "taken") {
		t.Errorf("%v", err)
	}
}

package osint

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
)

// A site whose first connection is dropped is tried again: the report is
// not empty because of one reset.
func TestWebsiteRetriesDrop(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	var n atomic.Int32
	drop := &dropFirst{Listener: ln, n: &n}
	srv := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, "<title>Made-up shop</title>")
	})}
	go srv.Serve(drop)
	defer srv.Close()
	old := siteURL
	siteURL = func(domain, scheme string) string { return "http://" + ln.Addr().String() }
	defer func() { siteURL = old }()
	sec := websiteSection(context.Background(), "example.test")
	if sec.Err != "" || !strings.Contains(strings.Join(sec.Lines, "\n"), "Made-up shop") {
		t.Errorf("err %q, lines %q", sec.Err, sec.Lines)
	}
}

// dropFirst resets the first connection and each one of the HTTP retry
// (two in all), then serves.
type dropFirst struct {
	net.Listener
	n *atomic.Int32
}

func (d *dropFirst) Accept() (net.Conn, error) {
	for {
		c, err := d.Listener.Accept()
		if err != nil {
			return nil, err
		}
		if d.n.Add(1) > 2 {
			return c, nil
		}
		if tc, ok := c.(*net.TCPConn); ok {
			tc.SetLinger(0) // a reset, not a polite close
		}
		buf := make([]byte, 1)
		c.Read(buf)
		c.Close()
	}
}

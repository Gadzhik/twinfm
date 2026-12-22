package ports

import (
	"context"
	"net"
	"os"
	"os/exec"
	"runtime"
	"strconv"
	"strings"
	"testing"
)

func find(ls []Listener, proto string, port int) (Listener, bool) {
	for _, l := range ls {
		if l.Proto == proto && int(l.Port) == port {
			return l, true
		}
	}
	return Listener{}, false
}

// Listeners opened here are found with this process and the right reach.
func TestList(t *testing.T) {
	loc, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer loc.Close()
	u, err := net.ListenPacket("udp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer u.Close()
	type want struct {
		proto string
		addr  net.Addr
		reach Reach
	}
	cases := []want{{"tcp", loc.Addr(), Local}, {"udp", u.LocalAddr(), Local}}
	// every address: on a Windows desktop the firewall would ask about
	// each new test build, so there only in CI
	if runtime.GOOS != "windows" || os.Getenv("CI") != "" {
		all, err := net.Listen("tcp4", "0.0.0.0:0")
		if err != nil {
			t.Fatal(err)
		}
		defer all.Close()
		cases = append(cases, want{"tcp", all.Addr(), Everyone})
	}
	ls, err := List(context.Background())
	if err != nil {
		t.Skip("connections not readable here:", err)
	}
	me := int32(os.Getpid())
	for _, c := range cases {
		_, ps, _ := net.SplitHostPort(c.addr.String())
		port, _ := strconv.Atoi(ps)
		l, ok := find(ls, c.proto, port)
		if !ok {
			t.Errorf("%s %d not found", c.proto, port)
			continue
		}
		if l.PID != me || l.Reach != c.reach || l.Program == "" {
			t.Errorf("%s %d: %+v (pid %d)", c.proto, port, l, me)
		}
	}
	// the system's ss sees the same TCP listeners (the ones readable here);
	// other tests open and close ports meanwhile, so only those ss sees
	// both before and after count
	if runtime.GOOS == "linux" {
		before := ssPorts()
		ls, _ = List(context.Background())
		after := ssPorts()
		for port := range before {
			if !after[port] {
				continue
			}
			if _, ok := find(ls, "tcp", port); !ok {
				t.Errorf("ss lists tcp %d, not found", port)
			}
		}
	}
}

func ssPorts() map[int]bool {
	out, err := exec.Command("ss", "-tlnH").Output()
	m := map[int]bool{}
	if err != nil {
		return m
	}
	for _, line := range strings.Split(strings.TrimSpace(string(out)), "\n") {
		f := strings.Fields(line)
		if len(f) < 4 {
			continue
		}
		i := strings.LastIndex(f[3], ":")
		port, _ := strconv.Atoi(f[3][i+1:])
		m[port] = true
	}
	return m
}

func TestReach(t *testing.T) {
	for a, want := range map[string]Reach{"0.0.0.0": Everyone, "::": Everyone, "127.0.0.1": Local, "::1": Local, "192.168.0.32": Specific, "127.0.0.53": Local} {
		if got := reach(a); got != want {
			t.Errorf("%s: %v", a, got)
		}
	}
}

//go:build linux

package sandbox

import (
	"context"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

func need(t *testing.T) {
	if !Available() {
		t.Skip("no bwrap")
	}
	if _, err := exec.LookPath("bash"); err != nil {
		t.Skip("no bash")
	}
	// user namespaces may be off (some containers)
	if err := exec.Command("bwrap", "--ro-bind", "/", "/", "--unshare-all", "true").Run(); err != nil {
		t.Skip("bwrap cannot run here:", err)
	}
}

func run(t *testing.T, o Options) *Result {
	t.Helper()
	if o.Work == "" {
		o.Work = t.TempDir()
	}
	r, err := Run(context.Background(), o)
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func TestIsolation(t *testing.T) {
	need(t)
	in := t.TempDir()
	os.WriteFile(filepath.Join(in, "prog.sh"), []byte("#!/bin/sh\necho from-prog \"$@\"\necho made > made.txt\nmkdir -p sub && echo x > sub/y\n"), 0o755)
	os.WriteFile(filepath.Join(in, "data.txt"), []byte("input"), 0o644)
	home, _ := os.UserHomeDir()

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			c.Close()
		}
	}()
	port := strconv.Itoa(ln.Addr().(*net.TCPAddr).Port)
	probe := `cat /proc/net/dev | tail -n +3 | cut -d: -f1 | tr -d ' '
ls ` + home + ` >/dev/null 2>&1 && echo HOME-SEEN || echo home-hidden
echo > /dev/tcp/127.0.0.1/` + port + ` 2>/dev/null && echo NET-OPEN || echo net-blocked
touch /sandbox/in/new 2>/dev/null && echo IN-WRITABLE || echo in-read-only
cat /sandbox/in/data.txt; echo
echo pids $(ls /proc | grep -c '^[0-9]')
echo home=$HOME pwd=$(pwd)
env | grep -c . 
./prog.sh a b 2>&1 || /sandbox/in/prog.sh a b`
	r := run(t, Options{Dir: in, Command: []string{"bash", "-c", probe}, Limit: 20 * time.Second})
	out := string(r.Output)
	for _, w := range []string{"lo\n", "home-hidden", "net-blocked", "in-read-only", "input\n", "home=/sandbox/work pwd=/sandbox/work", "from-prog a b"} {
		if !strings.Contains(out, w) {
			t.Errorf("no %q in\n%s", w, out)
		}
	}
	if strings.Contains(out, "wl") || strings.Contains(out, "eth") || strings.Contains(out, "docker") {
		t.Errorf("host interfaces seen:\n%s", out)
	}
	if r.Exit != 0 || r.TimedOut || len(r.Files) != 2 || r.Files[0].Path != "made.txt" || r.Files[1].Path != filepath.Join("sub", "y") {
		t.Errorf("%+v", r)
	}
	if _, err := os.Stat(filepath.Join(in, "new")); err == nil {
		t.Error("wrote into the program's folder")
	}
	// a program by name from its folder, and files of it as arguments
	r = run(t, Options{Dir: in, Command: []string{"prog.sh", "c"}, Limit: 20 * time.Second})
	if !strings.Contains(string(r.Output), "from-prog c") {
		t.Errorf("%s", r.Output)
	}
	r = run(t, Options{Dir: in, Command: []string{"sh", "./prog.sh", "--x", "data.txt", "missing"}, Limit: 20 * time.Second})
	if !strings.Contains(string(r.Output), "from-prog --x /sandbox/in/data.txt missing") {
		t.Errorf("%s", r.Output)
	}

	// with the network
	r = run(t, Options{Dir: in, Command: []string{"bash", "-c", "echo > /dev/tcp/127.0.0.1/" + port + " && echo net-open"}, Network: true, Limit: 20 * time.Second})
	if !strings.Contains(string(r.Output), "net-open") {
		t.Errorf("%s", r.Output)
	}
}

func TestLimitAndExit(t *testing.T) {
	need(t)
	in := t.TempDir()
	start := time.Now()
	r := run(t, Options{Dir: in, Command: []string{"bash", "-c", "echo started; exec sleep 31.5"}, Limit: time.Second})
	if !r.TimedOut || time.Since(start) > 6*time.Second || !strings.Contains(string(r.Output), "started") {
		t.Errorf("%+v %v", r, time.Since(start))
	}
	time.Sleep(300 * time.Millisecond)
	if out, _ := exec.Command("pgrep", "-f", "sleep 31.5").Output(); len(out) > 0 {
		t.Errorf("still running: %s", out)
	}
	r = run(t, Options{Dir: in, Command: []string{"bash", "-c", "exit 7"}})
	if r.Exit != 7 || r.TimedOut {
		t.Errorf("%+v", r)
	}
	r = run(t, Options{Dir: in, Command: []string{"bash", "-c", "head -c 3000000 /dev/zero"}})
	if !r.Cut || len(r.Output) != OutputMax {
		t.Errorf("%d %v", len(r.Output), r.Cut)
	}
}

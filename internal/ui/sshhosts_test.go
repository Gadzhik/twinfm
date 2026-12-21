package ui

import (
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"twinfm/internal/sshconf"
	"twinfm/internal/vfs/sshtest"
)

func useSSHConfig(t *testing.T, text string) *sshconf.Config {
	t.Helper()
	f := filepath.Join(t.TempDir(), "config")
	os.WriteFile(f, []byte(text), 0o600)
	c, err := sshconf.Parse(f)
	if err != nil {
		t.Fatal(err)
	}
	old := sshConfig
	sshConfig = func() *sshconf.Config { return c }
	t.Cleanup(func() { sshConfig = old })
	return c
}

// A jump host named in ProxyJump is looked up in the configuration too.
func TestSSHParams(t *testing.T) {
	c := useSSHConfig(t, "Host bastion\n  HostName 203.0.113.1\n  User gate\n  Port 2201\nHost app\n  HostName 10.0.0.5\n  User deploy\n  ProxyJump bastion,ops@198.51.100.9:2222\n")
	p := sshParams(c, "app")
	if p.Host != "10.0.0.5" || p.User != "deploy" || p.Proto != "sftp" || len(p.Jumps) != 2 {
		t.Fatalf("%+v", p)
	}
	if j := p.Jumps[0]; j.Host != "203.0.113.1" || j.User != "gate" || j.Port != 2201 {
		t.Errorf("first hop %+v", j)
	}
	if j := p.Jumps[1]; j.Host != "198.51.100.9" || j.User != "ops" || j.Port != 2222 {
		t.Errorf("second hop %+v", j)
	}
}

// A LocalForward of ~/.ssh/config, switched on in the window: the host
// key is trusted, the host wants a password, then the web page behind
// the server is reached through the tunnel; off again stops it.
func TestTunnelsWindow(t *testing.T) {
	home := t.TempDir() // never the user's keys, agent or known_hosts
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("SSH_AUTH_SOCK", "")
	srv, err := sshtest.Start("u", "pw")
	if err != nil {
		t.Fatal(err)
	}
	defer srv.Close()
	web := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { fmt.Fprint(w, "behind the server") }))
	defer web.Close()
	useSSHConfig(t, fmt.Sprintf("Host box\n  HostName 127.0.0.1\n  Port %d\n  User u\n  LocalForward 127.0.0.1:0 %s\n", srv.Port(), strings.TrimPrefix(web.URL, "http://")))

	a := duApp(t, t.TempDir())
	uiDoWait(func() { a.runAction("tunnels") })
	var v *tunnelsView
	waitFor(t, func() bool {
		uiDoWait(func() {
			if d := a.panels[1].doc; d != nil {
				v, _ = d.owner.(*tunnelsView)
			}
		})
		return v != nil
	})
	uiDoWait(func() {
		if len(v.rows) != 1 || v.rows[0].host != "box" || v.rows[0].own {
			t.Fatalf("rows %+v", v.rows)
		}
		v.toggleSel()
	})
	tapButton(t, a, "Trust")                                       // the host key: checked before any login, asked once
	waitFor(t, func() bool { return len(overlayEntries(a)) == 1 }) // then the password
	uiDoWait(func() { overlayEntries(a)[0].SetText("pw") })
	tapButton(t, a, "Connect")
	var addr string
	waitFor(t, func() bool {
		uiDoWait(func() {
			if tn := a.tunnelSet().get(v.rows[0].key()); tn != nil {
				addr = tn.Addr
			}
		})
		return addr != ""
	})
	cl := http.Client{Timeout: 5 * time.Second}
	r, err := cl.Get("http://" + addr + "/")
	if err != nil {
		t.Fatal(err)
	}
	b, _ := io.ReadAll(r.Body)
	r.Body.Close()
	if string(b) != "behind the server" {
		t.Errorf("%q", b)
	}
	uiDoWait(func() {
		it := newTunnelItem()
		it.set(v, v.rows[0])
		if !strings.Contains(it.state.Text, "on "+addr) || !strings.Contains(it.state.Text, "1 in all") {
			t.Errorf("state %q", it.state.Text)
		}
		if !strings.Contains(it.what.Text, "box:  here 127.0.0.1:0 → server's") {
			t.Errorf("what %q", it.what.Text)
		}
		v.toggleSel() // off
		if a.tunnelSet().get(v.rows[0].key()) != nil {
			t.Error("still running")
		}
		v.frame.Close()
	})
	if _, err := cl.Get("http://" + addr + "/"); err == nil {
		t.Error("the port still answers")
	}
}

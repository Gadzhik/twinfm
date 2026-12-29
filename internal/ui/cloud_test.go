package ui

import (
	"github.com/zalando/go-keyring"
	"twinfm/internal/containers/containerstest"
	"twinfm/internal/devices/devicestest"
	"twinfm/internal/osint"
	"twinfm/internal/services/servicestest"
	"twinfm/internal/share"

	"os"
	"path/filepath"
	"testing"
	"time"

	"twinfm/internal/vfs"
	"twinfm/internal/vfs/rclonetest"
)

func TestMain(m *testing.M) {
	os.Setenv("TWINFM_LANG", "en") // tests compare English texts
	keyring.MockInit()             // tests never touch the system keyring
	kdir, err := os.MkdirTemp("", "twinfm-knowledge")
	if err != nil {
		panic(err)
	}
	knowledgeDir = func() string { return kdir } // never the user's knowledge base
	osint.AccountsBase = "http://127.0.0.1:9"
	// listen on the loopback only: on Windows a test listening on every
	// address makes the firewall ask, again for each build
	lsBind, peerBind, webBind = "127.0.0.1", "127.0.0.1", "127.0.0.1"
	lsMulticast = false
	firewallPorts = func(...int) (string, string) { return "", "" } // the same text on every machine
	share.ListenAddr = "127.0.0.1:0"
	osint.GravatarBase, osint.OpenPGPBase = "http://127.0.0.1:9", "http://127.0.0.1:9" // never the real sites: a closed port, "not checked"
	// started by TestCloud as "rclone rcd …"
	if os.Getenv("FAKE_RCLONE_DIR") != "" && rclonetest.Main(os.Args[1:]) {
		return
	}
	if devicestest.Main(os.Args[1:]) {
		return
	}
	if servicestest.Main(os.Args[1:]) { // copied as systemctl / journalctl by TestServices
		return
	}
	if containerstest.Main(os.Args[1:]) { // started as "docker …" by TestContainers
		return
	}
	code := m.Run()
	os.RemoveAll(kdir)
	os.Exit(code)
}

func TestCloud(t *testing.T) {
	clouds := t.TempDir()
	put(t, filepath.Join(clouds, "cloud", "Docs", "report.txt"), []byte("quarterly\n"))
	put(t, filepath.Join(clouds, "cloud", "photo.jpg"), []byte("jpeg"))
	os.MkdirAll(filepath.Join(clouds, "backup"), 0o755)
	t.Setenv("FAKE_RCLONE_DIR", clouds)
	exe, _ := os.Executable()

	a := duApp(t, t.TempDir())
	defer vfs.StopRclone()
	l := a.panels[0]
	// rclone missing: the dialog says how to get it
	vfs.RclonePath = filepath.Join(t.TempDir(), "no-rclone")
	if vfs.RcloneAvailable() {
		t.Fatal("missing rclone found")
	}
	uiDoWait(func() { a.cfg.RclonePath = exe; vfs.RclonePath = exe })

	uiDoWait(func() { a.runAction("cloud") })
	waitFor(t, func() bool { ok := false; uiDoWait(func() { ok = len(a.cloudRemotes) == 2 }); return ok })
	uiDoWait(func() {
		if a.cloudRemotes[0] != "backup" || a.cloudRemotes[1] != "cloud" {
			t.Errorf("remotes %v", a.cloudRemotes)
		}
		if n := len(a.cloudMenuItems(l)); n != 3 {
			t.Errorf("menu items %d", n)
		}
		a.openCloud(l, "cloud", "/")
	})
	waitFor(t, func() bool {
		ok := false
		uiDoWait(func() { ok = l.tab().fs.Scheme() == "rclone" && !l.tab().loading && len(l.tab().items) == 2 })
		return ok
	})
	// into a folder, then read a file through the panel's file system
	uiDoWait(func() {
		if got := l.tab().title(); got != "cloud:/" {
			t.Errorf("tab title %q", got)
		}
	})
	uiDoWait(func() { l.navigate(l.tab().fs, "/Docs", nil, "") })
	waitLoaded(t, l)
	uiDoWait(func() {
		if got := l.tab().title(); got != "cloud:Docs" {
			t.Errorf("tab title %q", got)
		}
	})
	f := l.tab().fs
	r, err := f.Open("/Docs/report.txt")
	if err != nil {
		t.Fatal(err)
	}
	b := make([]byte, 64)
	n, _ := r.Read(b)
	r.Close()
	if string(b[:n]) != "quarterly\n" {
		t.Fatalf("read %q", b[:n])
	}
	// a bookmark in the cloud opens again after the connection is gone
	uiDoWait(func() {
		id := f.ID()
		if id != "rclone:cloud:" {
			t.Errorf("id %q", id)
		}
		delete(a.conns, id)
		l.navigate(a.local, vfs.FromOS(t.TempDir()), nil, "")
	})
	waitLoaded(t, l)
	uiDoWait(func() { a.gotoBookmark(l, "/Docs", "rclone:cloud:") })
	waitFor(t, func() bool {
		ok := false
		uiDoWait(func() { ok = l.tab().fs.Scheme() == "rclone" && l.tab().path == "/Docs" && !l.tab().loading })
		return ok
	})
	vfs.StopRclone()
	time.Sleep(200 * time.Millisecond)
	if _, err := vfs.RcloneRemotes(); err != nil { // starts a new one on demand
		t.Fatal(err)
	}
}

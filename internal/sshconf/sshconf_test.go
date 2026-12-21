package sshconf

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

func TestResolve(t *testing.T) {
	dir := t.TempDir()
	os.MkdirAll(filepath.Join(dir, "conf.d"), 0o700)
	os.WriteFile(filepath.Join(dir, "conf.d", "work.conf"), []byte(`
Host build
    HostName 203.0.113.20
    User ci
`), 0o600)
	cfg := filepath.Join(dir, "config")
	os.WriteFile(cfg, []byte(`# my servers
Include conf.d/*.conf

Host web web2
    HostName %h.example.net
    User deploy
    Port 2222
    IdentityFile ~/.ssh/deploy_key
    LocalForward 8080 localhost:80
    LocalForward 127.0.0.1:5433 db.internal:5432
    RemoteForward 9000 localhost:3000

Host db
    HostName=198.51.100.5   # the database
    ProxyJump deploy@web:2222
    User "postgres admin"

Match host db exec "false"
    User wrong

Host *.example.net !web2
    Port 22

Host *
    User fallback
    Port 2200
    IdentityFile ~/.ssh/id_ed25519
`), 0o600)
	c, err := Parse(cfg)
	if err != nil {
		t.Fatal(err)
	}
	if got := c.Hosts(); !reflect.DeepEqual(got, []string{"build", "web", "web2", "db"}) {
		t.Errorf("hosts %v", got)
	}
	home, _ := os.UserHomeDir()
	web := c.Resolve("web")
	want := Host{Alias: "web", HostName: "web.example.net", User: "deploy", Port: 2222,
		IdentityFiles:  []string{filepath.Join(home, ".ssh", "deploy_key"), filepath.Join(home, ".ssh", "id_ed25519")},
		LocalForwards:  []Forward{{"localhost:8080", "localhost:80"}, {"127.0.0.1:5433", "db.internal:5432"}},
		RemoteForwards: []Forward{{"localhost:9000", "localhost:3000"}}}
	if !reflect.DeepEqual(web, want) {
		t.Errorf("web:\n%+v\n%+v", web, want)
	}
	db := c.Resolve("db")
	if db.HostName != "198.51.100.5" || db.User != "postgres admin" || db.Port != 2200 || db.ProxyJump != "deploy@web:2222" {
		t.Errorf("db %+v", db)
	}
	if b := c.Resolve("build"); b.HostName != "203.0.113.20" || b.User != "ci" {
		t.Errorf("included %+v", b)
	}
	// not in any Host line: the defaults, its own name
	if x := c.Resolve("other.example.net"); x.Port != 22 || x.User != "fallback" || x.HostName != "other.example.net" {
		t.Errorf("pattern %+v", x)
	}
}

func TestMissingAndLoops(t *testing.T) {
	c, err := Parse(filepath.Join(t.TempDir(), "none"))
	if err != nil || len(c.Hosts()) != 0 {
		t.Fatalf("%v %v", c, err)
	}
	dir := t.TempDir()
	f := filepath.Join(dir, "config")
	os.WriteFile(f, []byte("Include config\nHost a\n"), 0o600)
	c, err = Parse(f)
	if err != nil || len(c.Hosts()) != 1 {
		t.Errorf("loop: %v %v", c.Hosts(), err)
	}
}

package ui

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"twinfm/internal/firewall"
)

func TestFirewallFile(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("rule files are loaded in a Linux namespace")
	}
	if _, err := exec.LookPath("nft"); err != nil {
		t.Skip("no nft")
	}
	if _, err := firewall.File(context.Background(), filepath.Join("..", "firewall", "testdata", "arch.nft")); err != nil && strings.Contains(err.Error(), "namespace") {
		t.Skip(err)
	}
	dir := t.TempDir()
	b, err := os.ReadFile(filepath.Join("..", "firewall", "testdata", "arch.nft"))
	if err != nil {
		t.Fatal(err)
	}
	os.WriteFile(filepath.Join(dir, "nftables.conf"), b, 0o644)
	app := duApp(t, dir)
	cursorOn(t, app.panels[0], "nftables.conf")
	uiDoWait(func() { app.runAction("firewall") })
	waitFor(t, func() bool { return app.panels[1].doc != nil && strings.Contains(docText(app), "Firewall rules") })
	rows := listRows(app, 1)
	if strings.Contains(rows, "namespace") {
		t.Skip(rows)
	}
	for _, w := range []string{
		"i  IPv4: new connections are kept out unless a rule lets them in",
		"TCP 22 — IPv4: let in, IPv6: let in",
		"Chain input (table inet filter): packets coming to this computer; when no rule decides: drop it without an answer",
		"5.  If it goes to port 22: let it through.  · allow sshd",
		"7.  Every packet: go on with the next rule.",
		"Chain forward (table inet filter): packets passing through it to other computers; when no rule decides: drop it without an answer",
	} {
		if !strings.Contains(rows, w) {
			t.Errorf("no %q in\n%s", w, rows)
		}
	}
	if strings.Contains(rows, "nothing listens") {
		t.Error("listening told for a file")
	}
}

func TestFirewallLive(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip()
	}
	oa, ol := fwAdmin, fwListening
	t.Cleanup(func() { fwAdmin, fwListening = oa, ol })
	asked := 0
	fwAdmin = func(_ context.Context, script string) ([]byte, error) {
		asked++
		if script != firewall.LiveScript {
			t.Error(script)
		}
		sep := "@@TWINFM-SEPARATOR@@\n"
		js := `{"nftables": [{"table": {"family": "inet", "name": "f"}}, {"chain": {"family": "inet", "table": "f", "name": "input", "type": "filter", "hook": "input", "prio": 0, "policy": "accept"}}]}`
		return []byte(js + "\n" + sep + sep + sep + "iptables v1.8.13 (legacy)\n"), nil
	}
	fwListening = func(context.Context) []firewall.Listen {
		return []firewall.Listen{{Proto: "tcp", Port: 6379, Program: "redis-server"}, {Proto: "tcp", Port: 22}}
	}
	app := duApp(t, t.TempDir())
	uiDoWait(func() { app.runAction("firewall") })
	if asked != 0 {
		t.Fatal("read before asking")
	}
	tapButton(t, app, "Read")
	waitFor(t, func() bool {
		return app.panels[1].doc != nil && strings.Contains(docText(app), "the rules of this computer")
	})
	rows := listRows(app, 1)
	for _, w := range []string{
		"✗  IPv4: a new connection to a port no rule names comes in",
		"!  iptables works in its legacy mode here",
		"!  TCP port 6379 (Redis) is open to the network and redis-server listens on it",
		"TCP 22 — IPv4: let in, IPv6: let in  · listening: a program of another user",
		"Chain input (table inet f): packets coming to this computer; when no rule decides: let it through",
	} {
		if !strings.Contains(rows, w) {
			t.Errorf("no %q in\n%s", w, rows)
		}
	}
	if asked != 1 {
		t.Error(asked)
	}
}

func TestIsRuleFile(t *testing.T) {
	for n, want := range map[string]bool{"nftables.conf": true, "rules.v4": true, "x.nft": true, "user.rules": true, "ruleset.json": true, "notes.txt": false, "photo.jpg": false, "package.json": false, "iptables-save.txt": true} {
		if isRuleFile(n) != want {
			t.Error(n)
		}
	}
}

package ui

import (
	"strings"
	"testing"
)

func TestFirewallNote(t *testing.T) {
	old := firewallPorts
	defer func() { firewallPorts = old }()
	firewallPorts = func(p ...int) (string, string) { return "ufw", "sudo ufw allow 47391/tcp" }
	s := firewallNote(47391)
	if !strings.Contains(s, "(ufw) is on: unless it allows this port") || !strings.HasSuffix(s, "\nsudo ufw allow 47391/tcp") {
		t.Errorf("%q", s)
	}
	firewallPorts = func(...int) (string, string) { return "", "" }
	if s := firewallNote(1); s != "" {
		t.Errorf("no firewall: %q", s)
	}
}

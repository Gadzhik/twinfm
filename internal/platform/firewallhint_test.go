package platform

import (
	"runtime"
	"testing"
)

func TestFirewallOpen(t *testing.T) {
	if runtime.GOOS != "linux" {
		if n, c := FirewallOpen(1); n != "" || c != "" {
			t.Fatal(n, c)
		}
		return
	}
	old := unitActive
	defer func() { unitActive = old }()
	on := ""
	unitActive = func(u string) bool { return u == on }
	if n, _ := FirewallOpen(47391); n != "" {
		t.Error("none on:", n)
	}
	on = "ufw"
	if n, c := FirewallOpen(47391, 47392); n != "ufw" || c != "sudo ufw allow 47391/tcp && sudo ufw allow 47392/tcp" {
		t.Error(n, c)
	}
	on = "firewalld"
	if n, c := FirewallOpen(47391); n != "firewalld" || c != "sudo firewall-cmd --permanent --add-port=47391/tcp && sudo firewall-cmd --reload" {
		t.Error(n, c)
	}
}

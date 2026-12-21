package logins

import (
	"testing"
	"time"
)

var t0 = time.Date(2026, 12, 21, 10, 0, 0, 0, time.UTC)

func TestParse(t *testing.T) {
	for _, c := range []struct {
		ident, msg string
		want       Event
		ok         bool
	}{
		// the shapes of this machine's journal, names made up
		{"sudo", " alice : TTY=pts/1 ; PWD=/home/alice ; USER=root ; COMMAND=/usr/bin/smartctl -a /dev/nvme0n1", Event{Kind: Sudo, Service: "sudo", User: "alice", As: "root", Detail: "/usr/bin/smartctl -a /dev/nvme0n1"}, true},
		{"sudo", " alice : a password is required ; PWD=/home/alice ; USER=root ; COMMAND=/usr/bin/true", Event{Kind: Refused, Service: "sudo", User: "alice", As: "root", Detail: "/usr/bin/true"}, true},
		{"sudo", "pam_unix(sudo:auth): authentication failure; logname=alice uid=1000 euid=0 tty=/dev/pts/1 ruser=alice rhost=  user=alice", Event{Kind: Failed, Service: "sudo", User: "alice"}, true},
		{"sudo", "pam_unix(sudo:session): session opened for user root(uid=0) by alice(uid=1000)", Event{}, false},
		{"sudo", " alice : (command continued) more", Event{}, false},
		{"pkexec", "alice: Executing command [USER=root] [TTY=unknown] [CWD=/home/alice] [COMMAND=/usr/bin/true]", Event{Kind: Elevated, Service: "pkexec", User: "alice", As: "root", Detail: "/usr/bin/true"}, true},
		{"polkit-agent-helper-1", "pam_unix(polkit-1:auth): authentication failure; logname= uid=1000 euid=0 tty= ruser=alice rhost=  user=alice", Event{Kind: Failed, Service: "polkit-1", User: "alice"}, true},
		{"su", "pam_unix(su-l:session): session opened for user root(uid=0) by alice(uid=1000)", Event{Kind: Elevated, Service: "su-l", User: "alice", As: "root"}, true},
		{"sudo", " alice : 3 incorrect password attempts ; TTY=pts/1 ; PWD=/ ; USER=root ; COMMAND=/bin/sh", Event{Kind: Failed, Service: "sudo", User: "alice", Detail: "3 wrong passwords"}, true},
		// OpenSSH's messages
		{"sshd", "Accepted publickey for alice from 203.0.113.5 port 52114 ssh2: ED25519 SHA256:abc", Event{Kind: Login, Service: "sshd", User: "alice", From: "203.0.113.5", Detail: "publickey"}, true},
		{"sshd", "Failed password for invalid user admin from 198.51.100.9 port 40000 ssh2", Event{Kind: Failed, Service: "sshd", User: "admin", From: "198.51.100.9", Detail: "password"}, true},
		{"sshd", "Invalid user oracle from 198.51.100.9 port 40002", Event{Kind: Failed, Service: "sshd", User: "oracle", From: "198.51.100.9", Detail: "unknown user"}, true},
		{"sshd", "pam_unix(sshd:auth): authentication failure; logname= uid=0 euid=0 tty=ssh ruser= rhost=198.51.100.9  user=alice", Event{Kind: Failed, Service: "sshd", User: "alice", From: "198.51.100.9"}, true},
	} {
		got, ok := Parse(t0, c.ident, c.msg)
		c.want.Time = t0
		if ok != c.ok || (ok && got != c.want) {
			t.Errorf("%q:\n got %+v %v\nwant %+v", c.msg, got, ok, c.want)
		}
	}
}

func TestSummarize(t *testing.T) {
	es := []Event{{Kind: Failed, User: "a", From: "198.51.100.9"}, {Kind: Failed, User: "b", From: "198.51.100.9"}, {Kind: Failed, User: "a"},
		{Kind: Login, From: "203.0.113.5"}, {Kind: Login, From: ":0"}, {Kind: Login, From: "wayland-1"}, {Kind: Sudo}}
	s := Summarize(es)
	if s.Failed != 3 || s.FailedBy["198.51.100.9"] != 2 || s.FailedBy["a"] != 1 || s.Remote != 1 || s.Logins != 3 || s.Sudo != 1 {
		t.Errorf("%+v", s)
	}
}

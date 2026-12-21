package ui

import (
	"strings"
	"testing"
	"time"

	"twinfm/internal/logins"
)

func TestLoginsView(t *testing.T) {
	old := loginsRead
	defer func() { loginsRead = old }()
	now := time.Now()
	loginsRead = func(time.Time) ([]logins.Event, []string) {
		return []logins.Event{
			{Time: now.Add(-3 * time.Hour), Kind: logins.Login, User: "alice", Service: "tty1"},
			{Time: now.Add(-2 * time.Hour), Kind: logins.Failed, User: "root", Service: "sshd", From: "198.51.100.9", Detail: "password"},
			{Time: now.Add(-time.Hour), Kind: logins.Sudo, User: "alice", As: "root", Service: "sudo", Detail: "/usr/bin/true"},
		}, nil
	}
	app := duApp(t, t.TempDir())
	uiDoWait(func() { app.runAction("logins") })
	var v *loginsView
	waitFor(t, func() bool {
		ok := false
		uiDoWait(func() { v, _ = app.panels[1].doc.owner.(*loginsView); ok = v != nil && len(v.shown) == 3 })
		return ok
	})
	uiDoWait(func() {
		if !strings.Contains(v.summary.Text, "1 failed attempts, 1 sign-ins (0 from the network), sudo 1 times") || !strings.Contains(v.summary.Text, "198.51.100.9 ×1") {
			t.Errorf("%q", v.summary.Text)
		}
		if l := loginLine(v.shown[0]); !strings.Contains(l, "sudo  ·  alice → root  ·  sudo  ·  /usr/bin/true") {
			t.Errorf("%q", l)
		}
		v.only.SetChecked(true)
		if len(v.shown) != 1 || v.shown[0].Kind != logins.Failed {
			t.Errorf("%+v", v.shown)
		}
	})
}

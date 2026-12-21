package ui

import (
	"context"
	"strings"
	"testing"

	"fyne.io/fyne/v2/widget"

	"twinfm/internal/ports"
)

func TestPortsView(t *testing.T) {
	old := portsList
	defer func() { portsList = old }()
	portsList = func(context.Context) ([]ports.Listener, error) {
		return []ports.Listener{
			{Proto: "tcp", Addr: "0.0.0.0", Port: 6379, Program: "redis-server", PID: 42, Reach: ports.Everyone, Service: "Redis", Risky: true},
			{Proto: "tcp", Addr: "::", Port: 22, Reach: ports.Everyone, Service: "SSH"},
			{Proto: "tcp", Addr: "127.0.0.1", Port: 1234, Program: "lms", PID: 7, Reach: ports.Local, Service: "LM Studio", Risky: true},
		}, nil
	}
	app := duApp(t, t.TempDir())
	uiDoWait(func() { app.runAction("ports") })
	var v *portsView
	waitFor(t, func() bool {
		ok := false
		uiDoWait(func() { v, _ = app.panels[1].doc.owner.(*portsView); ok = v != nil && len(v.items) == 3 })
		return ok
	})
	uiDoWait(func() {
		if !strings.Contains(v.summary.Text, "3 listening, 2 reachable from a network, 1 of them") || !strings.Contains(v.summary.Text, "1 belong to other users") {
			t.Errorf("%q", v.summary.Text)
		}
		if l := portLine(v.items[1]); l != "tcp [::]:22 (SSH)  —  open to every network this computer is on  ·  another user's or the system's program" {
			t.Errorf("%q", l)
		}
		row := v.list.CreateItem()
		v.list.UpdateItem(0, row)
		if row.(*widget.Label).Importance != widget.DangerImportance {
			t.Error("an open Redis not red")
		}
	})
}

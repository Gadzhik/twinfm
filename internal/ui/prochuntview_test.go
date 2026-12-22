package ui

import (
	"context"
	"strings"
	"testing"

	"twinfm/internal/prochunt"
)

func TestProcHuntView(t *testing.T) {
	old, oldKill := prochuntScan, prochuntKill
	var killed int32
	prochuntScan = func(context.Context) (*prochunt.Result, error) {
		return &prochunt.Result{Scanned: 40, Unreadable: 3, HiddenDone: true, Findings: []prochunt.Finding{
			{PID: 4242, Name: "sh", Exe: "/usr/bin/bash", User: "me", Status: prochunt.Bad, Kind: "Shell wired to the network",
				Detail: "%s reads and writes a network connection to %s: this is how a reverse shell looks", Args: []any{"sh", "203.0.113.9:4444"}},
		}}, nil
	}
	prochuntKill = func(_ context.Context, pid int32, _ bool) error { killed = pid; return nil }
	t.Cleanup(func() { prochuntScan, prochuntKill = old, oldKill })
	app := duApp(t, t.TempDir())
	uiDoWait(func() { app.runAction("prochunt") })
	waitFor(t, func() bool { return app.panels[1].doc != nil })
	txt := docText(app)
	if !strings.Contains(txt, "40 processes looked at: 1 serious signs, 0 to look at.") || !strings.Contains(txt, "No hidden processes.") {
		t.Errorf("%s", txt)
	}
	_, line := prochuntLine(prochunt.Finding{PID: 4242, Name: "sh", User: "me", Status: prochunt.Bad, Kind: "Shell wired to the network",
		Detail: "%s reads and writes a network connection to %s: this is how a reverse shell looks", Args: []any{"sh", "203.0.113.9:4444"}})
	if line != "✗  4242 sh (me) · Shell wired to the network: sh reads and writes a network connection to 203.0.113.9:4444: this is how a reverse shell looks" {
		t.Errorf("%q", line)
	}
	uiDoWait(func() { app.panels[1].doc.onRune('k') })
	tapButton(t, app, "End")
	if killed != 4242 {
		t.Errorf("killed %d", killed)
	}
	// the ended process leaves the list
	var n int
	uiDoWait(func() { n = app.panels[1].doc.owner.(*docList).Length() })
	if n != 0 {
		t.Errorf("%d lines left", n)
	}
}

package services

import (
	"context"
	"strings"
	"testing"
)

// Windows services come from the Service Control Manager, as any user.
func TestWindowsServices(t *testing.T) {
	if _, ok := Find(true); ok {
		t.Error("Windows has no user scope")
	}
	m, ok := Find(false)
	if !ok || !m.Windows() {
		t.Fatal("no Windows manager")
	}
	ctx := context.Background()
	list, err := m.List(ctx)
	if err != nil {
		t.Fatal(err)
	}
	var ev *Service
	for i, s := range list {
		if strings.EqualFold(s.Unit, "EventLog") {
			ev = &list[i]
		}
	}
	if ev == nil || !ev.Running() || ev.Enabled != "enabled" || ev.Description == "" {
		t.Fatalf("EventLog: %+v (of %d)", ev, len(list))
	}
	if st := m.Status(ctx, "EventLog"); !strings.Contains(st, "Display name:") || !strings.Contains(st, "running") {
		t.Errorf("status:\n%s", st)
	}
	if err := m.Do(ctx, "reload", "EventLog"); err == nil {
		t.Error("reload has no Windows meaning")
	}
	j, err := m.Journal(ctx, "EventLog", 5)
	if err != nil || strings.TrimSpace(j) == "" {
		t.Errorf("event log: %q %v", j, err)
	}
}

func TestQuoting(t *testing.T) {
	if got := psQuote("it's"); got != "'it''s'" {
		t.Error(got)
	}
	if got := xpathLit("a<b"); got != "'a&lt;b'" {
		t.Error(got)
	}
	if got := xpathLit(`it's "x"`); got != `"it's x"` {
		t.Error(got)
	}
}

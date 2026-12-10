package services

import (
	"context"
	"os"
	"strings"
	"testing"

	"twinfm/internal/services/servicestest"
)

func TestMain(m *testing.M) {
	if servicestest.Main(os.Args[1:]) {
		return
	}
	os.Exit(m.Run())
}

// fake points the package at copies of the test binary acting as
// systemctl and journalctl.
func fake(t *testing.T) string {
	dir := t.TempDir()
	t.Setenv("FAKE_SYSTEMD_DIR", dir)
	sc, jc, err := servicestest.Install(dir)
	if err != nil {
		t.Fatal(err)
	}
	TestSystemctl, TestJournalctl = sc, jc
	t.Cleanup(func() { TestSystemctl, TestJournalctl = "", "" })
	servicestest.Setup(dir, []servicestest.Unit{
		// only unit files, listed first: more than the list has room for
		{Unit: "atd.service", Enabled: "disabled"},
		{Unit: "acpid.service", Enabled: "disabled"},
		{Unit: "anacron.service", Enabled: "disabled"},
		{Unit: "nginx.service", Description: "Web server", Active: "active", Sub: "running", Enabled: "enabled", Journal: []string{"started nginx"}},
		{Unit: "backup.service", Description: "Backup", Active: "failed", Sub: "failed", Enabled: "enabled"},
		{Unit: "cups.service", Description: "Printing", Active: "inactive", Sub: "dead", Enabled: "disabled"},
		{Unit: "sshd.service", Enabled: "disabled"}, // only a unit file
		{Unit: "getty@.service", Enabled: "static"},
	})
	return dir
}

func TestServices(t *testing.T) {
	dir := fake(t)
	m, ok := Find(false)
	if !ok {
		t.Fatal("no systemctl")
	}
	ctx := context.Background()
	list, err := m.List(ctx)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, s := range list {
		names = append(names, s.Name()+":"+s.Active+":"+s.Enabled)
	}
	if got := strings.Join(names, ","); got != "backup:failed:enabled,nginx:active:enabled,acpid:inactive:disabled,anacron:inactive:disabled,atd:inactive:disabled,cups:inactive:disabled,sshd:inactive:disabled" {
		t.Fatal(got)
	}
	if err := m.Do(ctx, "start", "cups.service"); err != nil {
		t.Fatal(err)
	}
	if err := m.Do(ctx, "start", "nope.service"); err == nil || !strings.Contains(err.Error(), "not found") {
		t.Fatalf("missing unit: %v", err)
	}
	if err := m.Do(ctx, "mask", "x"); err == nil {
		t.Fatal("unknown verb accepted")
	}
	if st := m.Status(ctx, "cups.service"); !strings.Contains(st, "Active: active (running)") {
		t.Fatalf("status %q", st)
	}
	if j, err := m.Journal(ctx, "nginx.service", 50); err != nil || !strings.Contains(j, "started nginx") {
		t.Fatalf("journal %q %v", j, err)
	}
	u, _ := Find(true)
	u.Journal(ctx, "nginx.service", 5)
	calls := strings.Join(servicestest.Calls(dir), " ")
	if !strings.Contains(calls, "journalctl_--no-pager_-o_short-iso_-n_5_--user-unit_nginx.service") {
		t.Fatalf("user journal call: %s", calls)
	}
}

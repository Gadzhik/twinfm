package ui

import (
	"strings"
	"testing"

	"fyne.io/fyne/v2"

	"twinfm/internal/services"
	"twinfm/internal/services/servicestest"
)

func TestServicesView(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("FAKE_SYSTEMD_DIR", dir)
	sc, jc, err := servicestest.Install(dir)
	if err != nil {
		t.Fatal(err)
	}
	services.TestSystemctl, services.TestJournalctl = sc, jc
	defer func() { services.TestSystemctl, services.TestJournalctl = "", "" }()
	servicestest.Setup(dir, []servicestest.Unit{
		{Unit: "nginx.service", Description: "Web server", Active: "active", Sub: "running", Enabled: "enabled", Journal: []string{"started", "error: bind failed"}},
		{Unit: "backup.service", Description: "Nightly backup", Active: "failed", Sub: "failed", Enabled: "enabled"},
		{Unit: "cups.service", Description: "Printing", Active: "inactive", Sub: "dead", Enabled: "disabled"},
	})
	a := duApp(t, t.TempDir())
	mgr, _ := services.Find(false)
	var v *svcView
	uiDoWait(func() { v = a.openServices(mgr) })
	shown := func() string {
		var s []string
		uiDoWait(func() {
			for _, x := range v.items {
				s = append(s, x.Name()+":"+x.Active)
			}
		})
		return strings.Join(s, ",")
	}
	waitFor(t, func() bool { return shown() == "backup:failed,nginx:active,cups:inactive" })

	// typing filters by name and description
	uiDoWait(func() {
		for _, r := range "print" {
			v.frame.onRune(r)
		}
	})
	if got := shown(); got != "cups:inactive" {
		t.Fatalf("filtered %s", got)
	}
	// Ctrl+S starts it, Ctrl+E enables it; the filter and cursor stay
	uiDoWait(func() { v.frame.shortcuts["Ctrl+S"]() })
	waitFor(t, func() bool { return shown() == "cups:active" })
	uiDoWait(func() { v.frame.shortcuts["Ctrl+E"]() })
	waitFor(t, func() bool {
		var en string
		uiDoWait(func() { s, _ := v.current(); en = s.Enabled })
		return en == "enabled"
	})
	// Esc clears the filter first; stopping asks first
	uiDoWait(func() { v.key(&fyne.KeyEvent{Name: fyne.KeyEscape}) })
	if v.frame.closed || len(strings.Split(shown(), ",")) != 3 {
		t.Fatalf("after Esc: closed %v, %s", v.frame.closed, shown())
	}
	uiDoWait(func() { v.list.Select(0); v.frame.shortcuts["Ctrl+S"]() }) // backup: failed, not running → start
	waitFor(t, func() bool {
		return strings.HasPrefix(shown(), "backup:active") || strings.Contains(shown(), ",backup:active")
	})

	// Enter: the journal followed
	var lv *logView
	uiDoWait(func() {
		for i, s := range v.items {
			if s.Name() == "nginx" {
				v.list.Select(i)
			}
		}
		lv = v.journal()
	})
	waitFor(t, func() bool {
		var n, errs int
		uiDoWait(func() { n, errs = len(lv.lines), lv.errs })
		return n >= 3 && errs == 1
	})
	uiDoWait(func() { lv.frame.Close() })

	// the user's services: --user goes to systemctl
	uiDoWait(func() { v.frame.shortcuts["Ctrl+U"]() })
	waitFor(t, func() bool {
		for _, c := range servicestest.Calls(dir) {
			if strings.HasPrefix(c, "systemctl_--user_list-units") {
				return true
			}
		}
		return false
	})
	if !strings.Contains(v.title.Text, "user") {
		t.Errorf("title %q", v.title.Text)
	}
	uiDoWait(func() { v.key(&fyne.KeyEvent{Name: fyne.KeyF10}) })
	if v.ctx.Err() == nil {
		t.Error("still polling after close")
	}
}

package ui

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"twinfm/internal/services"
	"twinfm/internal/services/servicestest"
)

func logTexts(v *logView) []string {
	var out []string
	uiDoWait(func() {
		for _, i := range v.shown {
			out = append(out, v.lines[i].text)
		}
	})
	return out
}

func waitLogLines(t *testing.T, v *logView, want ...string) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if strings.Join(logTexts(v), "|") == strings.Join(want, "|") {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("lines %q, want %q", logTexts(v), want)
}

func TestFollowSeveralLogs(t *testing.T) {
	dir := t.TempDir()
	a1, b1 := filepath.Join(dir, "a.log"), filepath.Join(dir, "b.log")
	put(t, a1, []byte("INFO a started\n"))
	put(t, b1, []byte("ERROR b broke\n"))
	a := duApp(t, dir)
	p := a.panels[0]
	var v *logView
	uiDoWait(func() {
		p.tab().sel["a.log"], p.tab().sel["b.log"] = true, true
		a.followLog()
		v = a.panels[1].doc.owner.(*logView)
		v.every = 20 * time.Millisecond
	})
	waitLogLines(t, v, "a.log: INFO a started", "b.log: ERROR b broke")

	// the level: errors only, then all again
	uiDoWait(func() { v.level = logError; v.refilter() })
	waitLogLines(t, v, "b.log: ERROR b broke")
	uiDoWait(func() { v.level = logNormal; v.refilter(); v.clear() })

	// rotated by renaming: the new file is read from its start, even
	// when it is already longer than the old one was read
	os.Rename(a1, a1+".1")
	put(t, a1, []byte("INFO a new file with a longer first line than before\nsecond\n"))
	// a poll between the rename and the new file sees the file gone and
	// back (slow file systems, Windows); either way it is read from its start
	rotated := []string{"— a.log: a new file in its place (rotated): reading it from the start —",
		"a.log: INFO a new file with a longer first line than before", "a.log: second"}
	goneBack := []string{"— a.log: the file is gone; waiting for it to come back —", "— a.log: the file is back —",
		"a.log: INFO a new file with a longer first line than before", "a.log: second"}
	deadline := time.Now().Add(3 * time.Second)
	for got := ""; ; time.Sleep(20 * time.Millisecond) {
		got = strings.Join(logTexts(v), "|")
		if got == strings.Join(rotated, "|") || got == strings.Join(goneBack, "|") {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("lines %q, want %q or %q", logTexts(v), rotated, goneBack)
		}
	}
	uiDoWait(v.frame.Close)
}

func TestSystemJournal(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("FAKE_SYSTEMD_DIR", dir)
	sc, jc, err := servicestest.Install(dir)
	if err != nil {
		t.Fatal(err)
	}
	services.TestSystemctl, services.TestJournalctl = sc, jc
	defer func() { services.TestSystemctl, services.TestJournalctl = "", "" }()
	servicestest.Setup(dir, []servicestest.Unit{
		{Unit: "nginx.service", Journal: []string{"nginx up"}},
		{Unit: "cron.service", Journal: []string{"cron ran"}},
	})
	a := duApp(t, t.TempDir())
	uiDoWait(func() { a.showJournal() })
	tapButton(t, a, "Follow")
	var v *logView
	waitFor(t, func() bool {
		uiDoWait(func() {
			if d := a.panels[1].doc; d != nil {
				v, _ = d.owner.(*logView)
			}
		})
		return v != nil
	})
	waitFor(t, func() bool {
		s := strings.Join(logTexts(v), "|")
		return strings.Contains(s, "nginx.service: nginx up|cron.service: cron ran|journal tick")
	})
	uiDoWait(v.frame.Close)

	// a unit, errors only, this boot, my session
	m, _ := services.Find(false)
	m.User = true
	uiDoWait(func() {
		v = a.followJournal(m, services.JournalQuery{Unit: "nginx", Priority: "err", Boot: true, Lines: 50}, nil)
	})
	waitFor(t, func() bool { return strings.Contains(strings.Join(logTexts(v), "|"), "nginx up|journal tick") })
	uiDoWait(v.frame.Close)
	calls := strings.Join(servicestest.Calls(dir), "\n")
	for _, want := range []string{"journalctl_--no-pager_-o_short-iso_-n_500_-f",
		"journalctl_--no-pager_-o_short-iso_-n_50_--user_-u_nginx.service_-p_err_-b_-f"} {
		if !strings.Contains(calls, want) {
			t.Errorf("no call %s in\n%s", want, calls)
		}
	}
}

package osint

import (
	"strings"
	"testing"
	"time"
)

// TestWatch: a second lookup of a watched target says what is new and
// what is gone; a section that failed is not "all gone", the archive is
// not watched, and the list shows when it changed.
func TestWatch(t *testing.T) {
	w := WatchList{Dir: t.TempDir()}
	day1 := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	r1 := &Report{Kind: KindDomain, Target: "shop-example.net", Sections: []Section{
		{Title: "DNS", Lines: []string{"address: 203.0.113.10", "name server: ns1.dns-example.net"}},
		{Title: "Mail", Lines: []string{"MX: mx.shop-example.net"}},
		{Title: "Internet Archive", Lines: []string{"last saved: 2026-11-30"}},
	}}
	if _, _, ok, _ := w.Update(r1, day1); ok {
		t.Fatal("not watched, yet compared")
	}
	if err := w.Put(Watch{Snapshot: SnapshotOf(r1, day1), Since: day1}); err != nil {
		t.Fatal(err)
	}
	day2 := day1.Add(24 * time.Hour)
	r2 := &Report{Kind: KindDomain, Target: "shop-example.net", Sections: []Section{
		{Title: "DNS", Lines: []string{"address: 198.51.100.66", "name server: ns1.dns-example.net"}},
		{Title: "Mail", Err: "timeout"},
		{Title: "Internet Archive", Lines: []string{"last saved: 2026-12-01"}},
	}}
	old, cs, ok, err := w.Update(r2, day2)
	if !ok || err != nil || !old.Taken.Equal(day1) {
		t.Fatalf("update: %v %v %v", ok, err, old.Taken)
	}
	if len(cs) != 1 || cs[0].Section != "DNS" || cs[0].Added[0] != "address: 198.51.100.66" || cs[0].Removed[0] != "address: 203.0.113.10" {
		t.Errorf("changes: %+v", cs)
	}
	md := ChangesMarkdown(old, cs)
	for _, want := range []string{"## Changes", "- **new** in DNS: address: 198.51.100.66", "- **gone** from DNS: address: 203.0.113.10"} {
		if !strings.Contains(md, want) {
			t.Errorf("no %q in\n%s", want, md)
		}
	}
	// Mail did not answer: its last lines are kept, so the next time it
	// answers the same, nothing is new
	r3 := &Report{Kind: KindDomain, Target: "SHOP-example.net", Sections: []Section{
		{Title: "DNS", Lines: []string{"name server: ns1.dns-example.net", "address: 198.51.100.66"}},
		{Title: "Mail", Lines: []string{"MX: mx.shop-example.net"}},
	}}
	prev, cs, ok, _ := w.Update(r3, day2.Add(time.Hour))
	if !ok || len(cs) != 0 {
		t.Errorf("the same again: %v %+v", ok, cs)
	}
	if !strings.Contains(ChangesMarkdown(old, nil), "- nothing changed") {
		t.Error("no change not said")
	}
	// the daily check found the change and kept the new look-up: the
	// panel opened on it finds nothing new, and says what the check found
	md = ChangesMarkdown(prev, cs)
	for _, want := range []string{"- nothing changed", "_the last change, found " + day2.Local().Format("2006-01-02 15:04") + "_", "- **gone** from DNS: address: 203.0.113.10"} {
		if !strings.Contains(md, want) {
			t.Errorf("after the daily check: no %q in\n%s", want, md)
		}
	}
	if ChangedLines(prev.Last) != 2 {
		t.Errorf("lines: %d", ChangedLines(prev.Last))
	}
	all := w.All()
	if len(all) != 1 || !all[0].Changed.Equal(day2) {
		t.Fatalf("all: %+v", all)
	}
	list := WatchedMarkdown(all)
	if !strings.Contains(list, "- shop-example.net (domain): looked up") || !strings.Contains(list, "**changed 2026-12-02** (2 lines)") {
		t.Errorf("list:\n%s", list)
	}
	if strings.Contains(WithTimeline(list+list[len("# "+WatchedTitle+"\n"):], day2), TimelineTitle) {
		t.Error("a timeline under the watched list")
	}
	if err := w.Remove(KindDomain, "shop-example.net"); err != nil || len(w.All()) != 0 {
		t.Errorf("remove: %v %d", err, len(w.All()))
	}
	if err := w.Remove(KindDomain, "shop-example.net"); err != nil {
		t.Errorf("remove again: %v", err)
	}
	// the changes are not dated in the timeline
	if strings.Contains(WithTimeline("# x\n\n## DNS\n- created: 2020-01-01\n"+ChangesMarkdown(old, []Change{{Section: "RDAP", Added: []string{"last changed: 2026-12-02"}}}), day2), "2026-12-02 — ") {
		t.Error("a change went into the timeline")
	}
}

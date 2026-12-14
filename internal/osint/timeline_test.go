package osint

import (
	"strings"
	"testing"
	"time"
)

var tlToday = time.Date(2026, 12, 13, 12, 0, 0, 0, time.UTC)

func TestTimelineDomain(t *testing.T) {
	md := `# shop-example.net (domain)

## Registration (RDAP)
_rdap.org → the registry_

- registration: 2025-11-02
- expiration: 2027-11-02
- registrar: Example Registrar LLC

## Internet Archive
_web.archive.org_

- First saved: 2014-03-09
- Last saved: 2026-12-01

## Website

- Certificate: for shop-example.net, issued by Example CA, valid 2026-10-01 to 2027-01-01

## Output: Sherlock (x)

` + "```\n- Created: 2001-01-01\n```\n"
	got := WithTimeline(md, tlToday)
	for _, want := range []string{
		"## Timeline\n_the dates above, oldest first_\n\n- 2014-03-09 — First saved (Internet Archive)\n",
		"- **2025-11-02 — registration (Registration (RDAP))** — does not fit: after First saved (2014-03-09): the domain was registered again",
		"- 2026-10-01 — Certificate (from) (Website)\n",
		"- 2027-01-01 — Certificate (until) (Website)\n",
		"- 2027-11-02 — expiration (Registration (RDAP))\n", // an expiry in the future fits
	} {
		if !strings.Contains(got, want) {
			t.Errorf("no %q in\n%s", want, got)
		}
	}
	if strings.Contains(got[strings.Index(got, "## Timeline"):], "2001-01-01") {
		t.Error("read a date in tool output")
	}
	if again := WithTimeline(got, tlToday); again != got {
		t.Errorf("not the same the second time:\n%s", again)
	}
	if strings.Count(WithTimeline(got+"\n## More\n\n- x\n", tlToday), "## Timeline") != 1 {
		t.Error("two timelines")
	}
}

func TestTimelineOdd(t *testing.T) {
	for name, c := range map[string]struct{ md, odd string }{
		"modified before created": {"## Document metadata\n\n- Created: 2024-03-10T10:00:00Z\n- Modified: 2024-03-01T09:00:00Z\n", "before it was created (2024-03-10)"},
		"taken in the future":     {"## Photo\n\n- Taken: 2031-07-14 18:05:00\n- Modified: 2025-07-14\n", "a date in the future"},
		"date far from the route": {"## Sender and replies\n\n- Date: Mon, 01 Jan 2024 10:00:00 +0000\n\n## Route (oldest first)\n\n- Hop 1: mail.example.org [192.0.2.1] → mx.example.net, 2024-03-01 10:00:00 UTC\n- Hop 2: (within the receiving service) → mx2.example.net, 2024-03-01 10:00:05 UTC (+5s)\n", "60 days from the route's first server"},
	} {
		got := WithTimeline(c.md, tlToday)
		if !strings.Contains(got, "does not fit: "+c.odd) {
			t.Errorf("%s:\n%s", name, got)
		}
	}
	for name, md := range map[string]string{
		"in order":  "## Document metadata\n\n- Created: 2024-03-01T10:00:00Z\n- Modified: 2024-03-10T09:00:00Z\n",
		"same day":  "## Sender and replies\n\n- Date: Fri, 01 Mar 2024 13:00:00 +0300\n\n## Route (oldest first)\n\n- Hop 1: a [192.0.2.1] → b, 2024-03-01 10:00:01 UTC\n",
		"bad dates": "## X\n\n- a: 2024-02-30\n- b: 2024-13-01\n- c: 2024-01-05\n- d: 2024-01-06\n",
	} {
		if got := WithTimeline(md, tlToday); strings.Contains(got, "does not fit") {
			t.Errorf("%s:\n%s", name, got)
		}
	}
	// a satellite's passes are no events of the photo: twelve of them
	// buried its own time
	sat := "## Photo\n\n- Taken: 2025-07-14 18:05:00\n- Modified: 2025-07-15\n\n## " + SatelliteTitle + "\n\n- 2025-07-05 10:57 UTC: clouds 77% (-9 days from the photo)\n- 2025-07-11 11:07 UTC: clouds 0%, clear (-3 days from the photo)\n"
	if got := WithTimeline(sat, tlToday); !strings.Contains(got, "Taken") || strings.Contains(got, "2025-07-05 10:57 —") {
		t.Errorf("satellite passes in the timeline:\n%s", got)
	}
	if got := WithTimeline("## X\n\n- a: 2024-01-05\n", tlToday); strings.Contains(got, "Timeline") {
		t.Errorf("a timeline of one date:\n%s", got)
	}
}

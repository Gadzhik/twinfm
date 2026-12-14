package osint

import (
	"fmt"
	"net/mail"
	"regexp"
	"sort"
	"strings"
	"time"
)

// TimelineTitle is the title of the section WithTimeline adds.
const TimelineTitle = "Timeline"

// Event is one date found in a report.
type Event struct {
	When    time.Time
	HasTime bool
	Label   string // the field it is in: "registration", "Created", "Certificate valid from"
	Source  string // the report's section: "Registration (RDAP)", "Internet Archive"
	Odd     string // why it does not fit with the others, "" when it does
}

var (
	isoDateRe = regexp.MustCompile(`\b((?:19|20)\d{2})-(\d{2})-(\d{2})(?:[T ](\d{2}):(\d{2})(?::(\d{2}))?)?`)
	labelRe   = regexp.MustCompile(`^([^:]{1,40}):`)
)

// Events are the dates in a report's Markdown, oldest first, with what
// does not fit marked: a date in the future that is no expiry, a document
// modified before it was created, a domain registered after the site was
// already archived or had a certificate, a message whose Date header is
// far from its route. Tool output in code blocks, the explanations of the
// fields and an earlier timeline are not read.
func Events(md string, today time.Time) []Event {
	var evs []Event
	source, skip, code := "", false, false
	for _, l := range strings.Split(md, "\n") {
		l = strings.TrimRight(l, "\r")
		if strings.HasPrefix(l, "```") {
			code = !code
			continue
		}
		if code {
			continue
		}
		if strings.HasPrefix(l, "## ") {
			source = strings.TrimPrefix(l, "## ")
			skip = source == TimelineTitle || source == ChangesTitle || source == SunTitle || source == SatelliteTitle || strings.HasPrefix(source, "Output: ")
			continue
		}
		if skip || !strings.HasPrefix(l, "- ") {
			continue
		}
		evs = append(evs, lineEvents(strings.TrimPrefix(l, "- "), source)...)
	}
	sort.SliceStable(evs, func(i, j int) bool { return evs[i].When.Before(evs[j].When) })
	markOdd(evs, today)
	return evs
}

// lineEvents reads the dates of one line of a report.
func lineEvents(l, source string) []Event {
	if rest, ok := strings.CutPrefix(l, "Date: "); ok { // an e-mail's own date, as the sender wrote it
		if t, err := mail.ParseDate(strings.TrimSpace(rest)); err == nil {
			return []Event{{When: t.UTC(), HasTime: true, Label: "Date", Source: source}}
		}
	}
	label := ""
	if m := labelRe.FindStringSubmatch(l); m != nil && !isoDateRe.MatchString(m[1]) {
		label = strings.TrimSpace(m[1])
	}
	var out []Event
	prevEnd := 0
	for _, m := range isoDateRe.FindAllStringSubmatchIndex(l, -1) {
		num := func(i int) int {
			if m[2*i] < 0 {
				return 0
			}
			n := 0
			fmt.Sscanf(l[m[2*i]:m[2*i+1]], "%d", &n)
			return n
		}
		y, mo, d := num(1), num(2), num(3)
		t := time.Date(y, time.Month(mo), d, num(4), num(5), num(6), 0, time.UTC)
		if mo < 1 || mo > 12 || d < 1 || t.Day() != d {
			continue
		}
		e := Event{When: t, HasTime: m[8] >= 0, Label: label, Source: source}
		if e.Label == "" {
			e.Label = lastWords(strings.TrimRight(l[prevEnd:m[0]], " :,(—-"))
		}
		// "valid 2025-01-01 to 2026-01-01": a span
		if len(out) > 0 && strings.TrimSpace(l[prevEnd:m[0]]) == "to" {
			first := &out[len(out)-1]
			base := first.Label
			first.Label = base + " (from)"
			e.Label = base + " (until)"
		}
		out = append(out, e)
		prevEnd = m[1]
	}
	return out
}

// lastWords keeps the end of a long text.
func lastWords(s string) string {
	s = strings.TrimSpace(s)
	if r := []rune(s); len(r) > 40 {
		s = "…" + strings.TrimLeft(string(r[len(r)-39:]), " ")
	}
	return s
}

// markOdd marks the events that do not fit with the others.
func markOdd(evs []Event, today time.Time) {
	lower := func(e Event) string { return strings.ToLower(e.Label) }
	ends := func(e Event) bool {
		l := lower(e)
		for _, w := range []string{"expir", "until", "renew", "valid", "next"} {
			if strings.Contains(l, w) {
				return true
			}
		}
		return false
	}
	day := 24 * time.Hour
	for i := range evs {
		e := &evs[i]
		if e.When.After(today.Add(day)) && !ends(*e) {
			e.Odd = "a date in the future"
		}
	}
	for i := range evs {
		e := &evs[i]
		if e.Odd != "" {
			continue
		}
		switch l := lower(*e); {
		case strings.HasPrefix(l, "modified"):
			for _, c := range evs {
				if strings.HasPrefix(lower(c), "created") && c.Source == e.Source && c.When.Sub(e.When) > day {
					e.Odd = fmt.Sprintf("before it was created (%s)", c.When.Format("2006-01-02"))
				}
			}
		case l == "registration":
			// the oldest sign that the site was there already
			for _, c := range evs {
				cl := lower(c)
				if (cl == "first saved" || strings.HasPrefix(cl, "certificate") && strings.HasSuffix(cl, "(from)")) && e.When.Sub(c.When) > day {
					e.Odd = fmt.Sprintf("after %s (%s): the domain was registered again, perhaps by someone else", c.Label, c.When.Format("2006-01-02"))
					break
				}
			}
		case l == "date" && e.HasTime:
			for _, c := range evs {
				if c.HasTime && strings.HasPrefix(strings.ToLower(c.Source), "route") {
					if d := e.When.Sub(c.When); d > day || d < -day {
						e.Odd = fmt.Sprintf("%.0f days from the route's first server (%s): the sender writes Date", absDays(d), c.When.Format("2006-01-02 15:04"))
					}
					break
				}
			}
		}
	}
}

func absDays(d time.Duration) float64 {
	if d < 0 {
		d = -d
	}
	return d.Hours() / 24
}

// SunTitle and SatelliteTitle head sections whose dates are not the
// target's: the day the sun was worked out for, a satellite's passes.
const (
	SunTitle       = "Sun and shadow"
	SatelliteTitle = "Satellite images"
)

// WithTimeline is the report with its timeline at the end (put again if
// it had one): the dates of all sections in one list. A report with
// fewer than two dates is given back without one.
func WithTimeline(md string, today time.Time) string {
	md = withoutTimeline(md)
	if strings.HasPrefix(md, "# "+WatchedTitle+"\n") {
		return md // the watched list: when each was looked up is no story
	}
	evs := Events(md, today)
	if len(evs) < 2 {
		return md
	}
	var b strings.Builder
	b.WriteString(strings.TrimRight(md, "\n"))
	fmt.Fprintf(&b, "\n\n## %s\n_the dates above, oldest first_\n\n", TimelineTitle)
	for _, e := range evs {
		when := e.When.Format("2006-01-02")
		if e.HasTime {
			when = e.When.Format("2006-01-02 15:04")
		}
		line := when + " — " + e.Label
		if e.Source != "" {
			line += " (" + e.Source + ")"
		}
		if e.Odd != "" {
			line = "**" + line + "** — does not fit: " + e.Odd
		}
		b.WriteString("- " + line + "\n")
	}
	return b.String()
}

// withoutTimeline takes a timeline section out of a report.
func withoutTimeline(md string) string {
	head := "\n## " + TimelineTitle + "\n"
	i := strings.Index(md, head)
	if i < 0 {
		return md
	}
	rest := md[i+len(head):]
	if j := strings.Index(rest, "\n## "); j >= 0 {
		return md[:i] + rest[j:]
	}
	return md[:i] + "\n"
}

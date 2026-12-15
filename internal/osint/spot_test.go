package osint

import (
	"strings"
	"testing"
	"time"
)

// A place and a time typed in the panel: coordinates or a place's name
// with a date; nothing else taken for one.
func TestDetectPlace(t *testing.T) {
	for _, c := range []struct {
		in   string
		kind Kind
		want string
	}{
		{"43.5855, 39.7231 2025-07-14 18:05", KindPlace, "43.58550, 39.72310 2025-07-14 18:05"},
		{"43.5855 39.7231", KindPlace, "43.58550, 39.72310"},
		{"-33.8688;151.2093 10.04.2024", KindPlace, "-33.86880, 151.20930 2024-04-10"},
		{"Sochi 2025-07-14 18:05", KindPlace, "Sochi 2025-07-14 18:05"},
		{"Paris, FR 14.07.2025 21:30 UTC+2", KindPlace, "Paris, FR 2025-07-14 21:30 UTC+2"},
		{"43.5855, 39.7231 2025-07-14 00:00 Europe/Moscow", KindPlace, "43.58550, 39.72310 2025-07-14 00:00 Europe/Moscow"},
		{"Sochi", KindUsername, "Sochi"},
		{"+7 916 123-45-67", KindPhone, "+79161234567"},
		{"1.2.3.4", KindIP, "1.2.3.4"},
		{"example.com", KindDomain, "example.com"},
	} {
		k, v := Detect(c.in)
		if k != c.kind || v != c.want {
			t.Errorf("%q: %s %q, want %s %q", c.in, k, v, c.kind, c.want)
		}
	}
	for _, s := range []string{"95.5 200.1", "Nowhereville-on-Sea 2025-07-14", "Sochi 31.02.2025", "43.5855, 39.7231 2025-07-14 Europe/Moscow", "43.5855, 39.7231 2025-13-01", "43.5855, 39.7231 2025-07-14 25:00", "43.5855, 39.7231 Sochi"} {
		if k, v := Detect(s); k == KindPlace {
			t.Errorf("%q taken for a place: %q", s, v)
		}
	}
	sp, _ := ParsePlace("43.5855, 39.7231 2025-07-14 00:00")
	if !sp.Timed {
		t.Error("midnight typed is a time")
	}
}

func TestPlaceSection(t *testing.T) {
	text := strings.Join(placeSection("Paris 2025-07-14 21:30").Lines, "\n")
	for _, w := range []string{"the place: Paris, Île-de-France, France", "other places of that name:", "the time: 2025-07-14 21:30, UTC+2 (the nearest town's zone, Europe/Paris); 19:30 UTC"} {
		if !strings.Contains(text, w) {
			t.Errorf("no %q in\n%s", w, text)
		}
	}
	text = strings.Join(placeSection("43.5970, 39.7248 2025-07-14").Lines, "\n")
	for _, w := range []string{"the position: 43.59700, 39.72480", "the nearest place: Sochi", "the day: 2025-07-14; no time typed"} {
		if !strings.Contains(text, w) {
			t.Errorf("no %q in\n%s", w, text)
		}
	}
	text = strings.Join(placeSection("43.5970, 39.7248 2025-07-14 18:05 UTC+4").Lines, "\n")
	if !strings.Contains(text, "18:05, UTC+4 (the zone typed); 14:05 UTC") {
		t.Errorf("%s", text)
	}
	for in, want := range map[string]string{"43.5970, 39.7248 2025-07-14 01:30": "22:30 UTC the day before", "40.7290, -73.9783 2025-07-14 22:00": "02:00 UTC the next day"} {
		if text := strings.Join(placeSection(in).Lines, "\n"); !strings.Contains(text, want) {
			t.Errorf("%s: %s", in, text)
		}
	}
	// one moment, one event in the timeline
	r := &Report{Kind: KindPlace, Target: "Sochi 2025-07-14 18:05", Sections: []Section{placeSection("Sochi 2025-07-14 18:05")}}
	if md := WithTimeline(r.Markdown(), time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)); strings.Count(md, "— the time") > 1 { // one date: no timeline at all
		t.Errorf("timeline:\n%s", md)
	}
}

// The full and new moons of 2025 (UTC, as published by the US Naval
// Observatory) fall in the days found.
func TestMoonDates(t *testing.T) {
	check := func(phase string, days []string) {
		got := MoonDates(2025, phase, nil)
		if len(got) != len(days) {
			t.Errorf("%s: %d runs %v", phase, len(got), got)
		}
		for _, d := range days {
			day, _ := time.Parse("2006-01-02", d)
			in := false
			for _, r := range got {
				from, _ := time.Parse("2006-01-02", r[:10])
				to := from
				if len(r) > 10 {
					to, _ = time.Parse("2006-01-02", r[:5]+r[len(r)-5:])
				}
				in = in || (!day.Before(from) && !day.After(to))
			}
			if !in {
				t.Errorf("%s %s not in %v", phase, d, got)
			}
		}
	}
	check("full moon", []string{"2025-01-13", "2025-02-12", "2025-03-14", "2025-04-13", "2025-05-12", "2025-06-11", "2025-07-10", "2025-08-09", "2025-09-07", "2025-10-07", "2025-11-05", "2025-12-04"})
	// 2025-01-29 ... 2025-12-20, and the one of 2024-12-30 reaching into January
	check("new moon", []string{"2025-01-01", "2025-01-29", "2025-02-28", "2025-03-29", "2025-04-27", "2025-05-27", "2025-06-25", "2025-07-24", "2025-08-23", "2025-09-21", "2025-10-21", "2025-11-20", "2025-12-20"})
	for _, p := range MoonPhases {
		if len(MoonDates(2025, p, nil)) < 12 {
			t.Errorf("%s: %v", p, MoonDates(2025, p, nil))
		}
	}
	sec := MoonSection(2025, "first quarter", nil)
	if !strings.HasPrefix(sec.Lines[0], "first quarter in 2025 (days in UTC): 2025-01-0") {
		t.Errorf("%v", sec.Lines)
	}
}

// "Software" in a photo is the program that wrote it; under the open
// ports it is what runs there.
func TestGlossarySoftware(t *testing.T) {
	photo := Glossary("# a.jpg (photo)\n\n- Software: HDR+ 1.0\n")
	ports := Glossary("# 192.0.2.1 (ip)\n\n## " + PortsTitle + "\n\n- software: cpe:/a:nginx:nginx\n")
	if len(photo) != 1 || !strings.Contains(photo[0].Meaning, "camera's or phone's firmware") {
		t.Errorf("photo: %+v", photo)
	}
	found := false
	for _, g := range ports {
		found = found || strings.Contains(g.Meaning, "CPE names")
	}
	if !found {
		t.Errorf("ports: %+v", ports)
	}
}

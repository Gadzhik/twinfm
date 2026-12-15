package osint

import (
	"fmt"
	"math"
	"regexp"
	"strconv"
	"strings"
	"time"

	"twinfm/internal/geo"
)

// KindPlace is a place and, if typed, a time: the sky, the sun and the
// satellite images there without a photo's EXIF (a photo from a
// messenger has none). "43.5855, 39.7231 2025-07-14 18:05",
// "Sochi 2025-07-14 18:05", "Paris, FR 14.07.2025 21:30 UTC+2".
const KindPlace Kind = "place"

// PlaceTitle heads the place section.
const PlaceTitle = "The place and the time"

// Spot is a typed place and time.
type Spot struct {
	Name     string // as typed, when the place was named
	Lat, Lon float64
	// At is the wall clock as typed (its zone means nothing): read in
	// Zone, or when Zone is nil in the place's own zone
	At    time.Time
	Timed bool // a time was typed, not only the day
	Zone  *time.Location
}

var (
	coordsRe = regexp.MustCompile(`^([-+]?\d{1,2}\.\d+)\s*[,; ]\s*([-+]?\d{1,3}\.\d+)\s*(.*)$`)
	whenRe   = regexp.MustCompile(`(?i)^(.*?)\s*,?\s*(\d{4})-(\d{1,2})-(\d{1,2})|^(.*?)\s*,?\s*(\d{1,2})\.(\d{1,2})\.(\d{4})`)
	clockRe  = regexp.MustCompile(`^(\d{1,2}):(\d{2})(?::(\d{2}))?\s*(.*)$`)
	utcRe    = regexp.MustCompile(`(?i)^(?:UTC|GMT)\s*([+-−])\s*(\d{1,2})(?::?(\d{2}))?$`)
)

// ParsePlace reads a typed place and time: coordinates (decimal degrees,
// a dot in each) or a place's name followed by a date; then, if any, a
// date (2025-07-14 or 14.07.2025), a time (18:05) and a zone (UTC+3 or
// Europe/Moscow).
func ParsePlace(s string) (Spot, bool) {
	s = strings.TrimSpace(s)
	var sp Spot
	text, named := s, true // where the date is; the place named before it
	if m := coordsRe.FindStringSubmatch(s); m != nil {
		lat, _ := strconv.ParseFloat(m[1], 64)
		lon, _ := strconv.ParseFloat(m[2], 64)
		if math.Abs(lat) > 90 || math.Abs(lon) > 180 {
			return Spot{}, false
		}
		sp.Lat, sp.Lon = lat, lon
		text, named = strings.TrimSpace(m[3]), false
		if text == "" {
			return sp, true
		}
	}
	m := whenRe.FindStringSubmatchIndex(text)
	if m == nil {
		return Spot{}, false // a name needs a date: "Sochi" alone may be a user name
	}
	g := func(i int) string {
		if m[2*i] < 0 {
			return ""
		}
		return text[m[2*i]:m[2*i+1]]
	}
	name, y, mo, d := g(1), g(2), g(3), g(4)
	if y == "" {
		name, d, mo, y = g(5), g(6), g(7), g(8)
	}
	name = strings.TrimSpace(name)
	if named {
		ps := geo.Find(name)
		if name == "" || len(ps) == 0 {
			return Spot{}, false
		}
		sp.Name, sp.Lat, sp.Lon = name, ps[0].Lat, ps[0].Lon
	} else if name != "" {
		return Spot{}, false
	}
	yi, _ := strconv.Atoi(y)
	moi, _ := strconv.Atoi(mo)
	di, _ := strconv.Atoi(d)
	if moi < 1 || moi > 12 || di < 1 || di > 31 || yi < 1800 || yi > 2200 {
		return Spot{}, false
	}
	var hh, mm, ss int
	after := strings.TrimSpace(text[m[1]:])
	if c := clockRe.FindStringSubmatch(after); c != nil {
		hh, _ = strconv.Atoi(c[1])
		mm, _ = strconv.Atoi(c[2])
		ss, _ = strconv.Atoi(c[3])
		if hh > 23 || mm > 59 || ss > 59 {
			return Spot{}, false
		}
		after, sp.Timed = strings.TrimSpace(c[4]), true
	}
	if after != "" {
		z, ok := parseZone(after)
		if !ok || !sp.Timed {
			return Spot{}, false
		}
		sp.Zone = z
	}
	sp.At = time.Date(yi, time.Month(moi), di, hh, mm, ss, 0, time.UTC)
	if sp.At.Day() != di {
		return Spot{}, false // 31.02
	}
	return sp, true
}

func parseZone(s string) (*time.Location, bool) {
	if m := utcRe.FindStringSubmatch(s); m != nil {
		h, _ := strconv.Atoi(m[2])
		mi, _ := strconv.Atoi(m[3])
		if h > 14 || mi > 59 {
			return nil, false
		}
		off := h*3600 + mi*60
		if m[1] != "+" {
			off = -off
		}
		return time.FixedZone(strings.ToUpper(strings.ReplaceAll(s, " ", "")), off), true
	}
	if strings.Contains(s, "/") && !strings.ContainsAny(s, " .") {
		if l, err := time.LoadLocation(s); err == nil {
			return l, true
		}
	}
	return nil, false
}

// String is the spot as a target: the name or the coordinates, then the
// date, the time and the zone typed.
func (s Spot) String() string {
	out := s.Name
	if out == "" {
		out = fmt.Sprintf("%.5f, %.5f", s.Lat, s.Lon)
	}
	if !s.At.IsZero() {
		out += " " + s.At.Format("2006-01-02")
		if s.Timed {
			out += " " + s.At.Format("15:04")
			if s.Zone != nil {
				out += " " + s.Zone.String()
			}
		}
	}
	return out
}

func detectPlace(s string) (Kind, string, bool) {
	sp, ok := ParsePlace(s)
	if !ok {
		return KindUnknown, "", false
	}
	return KindPlace, sp.String(), true
}

func placeSection(target string) Section {
	sec := Section{Title: PlaceTitle, Source: "typed; the place from the list of places built into TwinFM (GeoNames)"}
	add := func(f string, a ...any) { sec.Lines = append(sec.Lines, fmt.Sprintf(f, a...)) }
	sp, ok := ParsePlace(target)
	if !ok {
		add("not a place and a time")
		return sec
	}
	if sp.Name != "" {
		ps := geo.Find(sp.Name)
		if len(ps) > 0 {
			p := ps[0]
			add("the place: %s (%s), %.5f, %.5f", placeName(p), plural(p.People, "person", "people"), p.Lat, p.Lon)
			if len(ps) > 1 {
				var more []string
				for _, q := range ps[1:min(len(ps), 5)] {
					more = append(more, fmt.Sprintf("%s (%.4f, %.4f)", placeName(q), q.Lat, q.Lon))
				}
				add("other places of that name: %s; type its country (\"%s, FR\") or its coordinates for another", strings.Join(more, "; "), sp.Name)
			}
		}
	} else {
		add("the position: %.5f, %.5f", sp.Lat, sp.Lon)
		if n, ok := geo.Nearest(sp.Lat, sp.Lon); ok {
			add("the nearest place: %s", n)
		}
	}
	switch {
	case sp.At.IsZero():
		add("no date typed: add one (2025-07-14 18:05) for the sun and the sky")
	case !sp.Timed:
		add("the day: %s; no time typed: add one (18:05) for the sun and the sky", sp.At.Format("2006-01-02"))
	default:
		zone, how := placeZone(sp.Lat, sp.Lon)
		if sp.Zone != nil {
			zone, how = sp.Zone, "the zone typed"
		}
		t := time.Date(sp.At.Year(), sp.At.Month(), sp.At.Day(), sp.At.Hour(), sp.At.Minute(), sp.At.Second(), 0, zone)
		// the UTC time without its date unless it is another day: the
		// timeline reads every date and time, and one moment is one event
		utc := t.UTC().Format("15:04") + " UTC"
		if _, off := t.Zone(); t.UTC().Day() != t.Day() {
			utc += map[bool]string{true: " the day before", false: " the next day"}[off > 0]
		}
		add("the time: %s, %s (%s); %s", t.Format("2006-01-02 15:04"), utcOffset(t), how, utc)
	}
	return sec
}

func placeName(p geo.Place) string {
	s := p.Name
	if p.Region != "" && p.Region != p.Name {
		s += ", " + p.Region
	}
	return s + ", " + p.Country
}

func plural(n int, one, many string) string {
	if n == 1 {
		return "1 " + one
	}
	s := strconv.Itoa(n)
	for i := len(s) - 3; i > 0; i -= 3 {
		s = s[:i] + "," + s[i:]
	}
	return s + " " + many
}

// MoonPhases are the phases MoonDates knows, as the sky section names
// them.
var MoonPhases = []string{"new moon", "waxing crescent", "first quarter", "waxing gibbous", "full moon", "waning gibbous", "last quarter", "waning crescent"}

// MoonTitle heads the section of the moon's dates.
const MoonTitle = "When the moon was like that"

// MoonDates are the days of a year when the moon had a phase at some
// hour, in zone (UTC when nil), each run of days as "2025-01-12 – 01-14".
func MoonDates(year int, phase string, zone *time.Location) []string {
	if zone == nil {
		zone = time.UTC
	}
	var out []string
	var first, last time.Time
	flush := func() {
		if first.IsZero() {
			return
		}
		s := first.Format("2006-01-02")
		if !last.Equal(first) {
			s += " – " + last.Format("01-02")
		}
		out = append(out, s)
		first = time.Time{}
	}
	for d := time.Date(year, 1, 1, 0, 0, 0, 0, zone); d.Year() == year; d = d.AddDate(0, 0, 1) {
		hit := false
		for h := 0; h < 24 && !hit; h++ {
			m := MoonAt(d.Add(time.Duration(h)*time.Hour), 0, 0)
			hit = moonPhase(m.Lit, m.Waxing) == phase
		}
		switch {
		case hit && first.IsZero():
			first, last = d, d
		case hit:
			last = d
		default:
			flush()
		}
	}
	flush()
	return out
}

// MoonSection lists the days of a year with the moon in a phase.
func MoonSection(year int, phase string, zone *time.Location) Section {
	sec := Section{Title: MoonTitle, Source: "computed here (the moon after Meeus); the phase is the same all over the Earth at one moment, the date it falls on depends on the zone"}
	add := func(f string, a ...any) { sec.Lines = append(sec.Lines, fmt.Sprintf(f, a...)) }
	zn := "UTC"
	if zone != nil {
		zn = zone.String()
	}
	ds := MoonDates(year, phase, zone)
	add("%s in %d (days in %s): %s", phase, year, zn, strings.Join(ds, "; "))
	add("telling waxing from waning in a photo: in the northern hemisphere a waxing moon is lit from the right and seen in the evening, a waning one lit from the left and seen in the morning; in the southern hemisphere the other way round; near the equator the lit side is below or above")
	add("a crescent near the horizon after sunset is waxing, before sunrise waning; a full moon rises at sunset, a first quarter is high at sunset, a last quarter high at sunrise")
	return sec
}

// PlaceZone is the zone of a place: its nearest town's, else one guessed
// from the longitude.
func PlaceZone(lat, lon float64) *time.Location {
	z, _ := placeZone(lat, lon)
	return z
}

package osint

import (
	"math"
	"strings"
	"testing"
	"time"

	"twinfm/internal/geo"
)

// horizons are JPL Horizons' answers (ssd.jpl.nasa.gov, observer
// tables, airless apparent azimuth and elevation, the lit fraction),
// asked on 2026-12-15 for three city centres and times.
var horizons = []struct {
	body         string
	lon, lat     float64
	at           string
	az, alt, lit float64
}{
	{"Sun", 39.7231, 43.5855, "2025-07-14 15:05", 282.471782, 18.551543, 100},
	{"Sun", 151.2093, -33.8688, "2026-03-02 09:30", 252.179467, -12.815040, 100},
	{"Sun", -74.0060, 40.7128, "2030-11-20 23:00", 257.453808, -16.162328, 100},
	{"Moon", 39.7231, 43.5855, "2025-07-14 15:05", 55.446403, -43.045498, 84.54097},
	{"Moon", 151.2093, -33.8688, "2026-03-02 09:30", 59.361283, 17.543803, 98.67687},
	{"Moon", -74.0060, 40.7128, "2030-11-20 23:00", 318.715164, -47.022128, 24.16862},
	{"Mercury", 39.7231, 43.5855, "2025-07-14 15:05", 260.774084, 29.913691, 0},
	{"Mercury", 151.2093, -33.8688, "2026-03-02 09:30", 262.256200, -10.879494, 0},
	{"Mercury", -74.0060, 40.7128, "2030-11-20 23:00", 239.785567, -4.477806, 0},
	{"Venus", 39.7231, 43.5855, "2025-07-14 15:05", 311.680632, -11.122572, 0},
	{"Venus", 151.2093, -33.8688, "2026-03-02 09:30", 262.836153, -4.819284, 0},
	{"Venus", -74.0060, 40.7128, "2030-11-20 23:00", 251.196279, -11.082293, 0},
	{"Mars", 39.7231, 43.5855, "2025-07-14 15:05", 225.843786, 43.670066, 0},
	{"Mars", 151.2093, -33.8688, "2026-03-02 09:30", 240.778174, -17.649786, 0},
	{"Mars", -74.0060, 40.7128, "2030-11-20 23:00", 320.129791, -39.992716, 0},
	{"Jupiter", 39.7231, 43.5855, "2025-07-14 15:05", 293.594897, 8.823273, 0},
	{"Jupiter", 151.2093, -33.8688, "2026-03-02 09:30", 13.753227, 31.953699, 0},
	{"Jupiter", -74.0060, 40.7128, "2030-11-20 23:00", 251.845523, -10.820462, 0},
	{"Saturn", 39.7231, 43.5855, "2025-07-14 15:05", 23.144144, -45.409849, 0},
	{"Saturn", 151.2093, -33.8688, "2026-03-02 09:30", 268.266457, -0.425736, 0},
	{"Saturn", -74.0060, 40.7128, "2030-11-20 23:00", 73.045446, 9.861034, 0},
}

func TestSkyAgainstHorizons(t *testing.T) {
	for _, h := range horizons {
		at, _ := time.Parse("2006-01-02 15:04", h.at)
		var b Body
		lit := -1.0
		switch h.body {
		case "Sun":
			b = SunAt(at, h.lat, h.lon)
		case "Moon":
			m := MoonAt(at, h.lat, h.lon)
			b, lit = m.Body, m.Lit*100
		default:
			for _, p := range Planets(at, h.lat, h.lon) {
				if p.Name == h.body {
					b = p
				}
			}
		}
		dAz := math.Abs(norm360(b.Az-h.az+180) - 180)
		dAlt := math.Abs(b.Alt - h.alt)
		t.Logf("%-8s %s  alt %+7.2f (JPL %+7.2f)  az %6.2f (JPL %6.2f)  lit %.1f (JPL %.1f)", h.body, h.at, b.Alt, h.alt, b.Az, h.az, lit, h.lit)
		// a degree of azimuth near the zenith is little; count it on the sky
		if sky := math.Hypot(dAz*math.Cos(rad(h.alt)), dAlt); sky > 0.5 {
			t.Errorf("%s at %s: %.2f° off", h.body, h.at, sky)
		}
		if lit >= 0 && math.Abs(lit-h.lit) > 1.5 {
			t.Errorf("%s at %s: lit %.1f%%, JPL %.1f%%", h.body, h.at, lit, h.lit)
		}
	}
}

func TestSkySection(t *testing.T) {
	// Sochi, 2025-07-14 18:05 Moscow time: day, summer, a waning moon
	taken := time.Date(2025, 7, 14, 18, 5, 0, 0, time.UTC)
	s := strings.Join(SkySection(43.5855, 39.7231, taken, nil, nil).Lines, "\n")
	for _, w := range []string{"the light: day", "summer in the northern hemisphere", "waning gibbous", "below the horizon", "stars: none seen, it is daylight"} {
		if !strings.Contains(s, w) {
			t.Errorf("no %q in\n%s", w, s)
		}
	}
	// the camera faced west, the sun was in the west-north-west
	f := 280.0
	s = strings.Join(SkySection(43.5855, 39.7231, taken, nil, &f).Lines, "\n")
	if !strings.Contains(s, "the sun was ahead") {
		t.Errorf("facing:\n%s", s)
	}
	// Sydney at 23:00 on 10 April: autumn in the south (it began at the
	// equinox, 20 March), no Polaris
	night := time.Date(2026, 4, 10, 23, 0, 0, 0, time.UTC)
	s = strings.Join(SkySection(-33.8688, 151.2093, night, nil, nil).Lines, "\n")
	if !strings.Contains(s, "autumn in the southern hemisphere") || strings.Contains(s, "Polaris") || !strings.Contains(s, "night (the sky fully dark)") {
		t.Errorf("Sydney:\n%s", s)
	}
	if !strings.Contains(SkySection(1, 1, time.Time{}, nil, nil).Lines[0], "no time taken") {
		t.Error("no time")
	}
}

func TestPolarisAndSeasons(t *testing.T) {
	// Polaris stands within a degree of the latitude's height
	for _, lat := range []float64{20, 43.6, 60} {
		for _, s := range Stars(time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC), lat, 30) {
			if s.Name == "Polaris" && math.Abs(s.Alt-lat) > 1 {
				t.Errorf("Polaris at %.1f° for latitude %.1f", s.Alt, lat)
			}
		}
	}
	// the June solstice of 2026 is on 21 June (08:24 UTC)
	if n, since, _ := Season(time.Date(2026, 6, 22, 12, 0, 0, 0, time.UTC), 50); n != "summer" || since != 1 {
		t.Errorf("%s %d", n, since)
	}
	if n, _, until := Season(time.Date(2026, 6, 20, 12, 0, 0, 0, time.UTC), -30); n != "autumn" || until != 1 {
		t.Errorf("%s %d", n, until)
	}
}

// The lit side faces the sun along the great circle between them on the
// sky: worked out another way, as the bearing from the moon to the sun
// with height as latitude and azimuth as longitude (clockwise from the
// top, as Limb).
func TestMoonLimbFacesTheSun(t *testing.T) {
	n := 0
	for _, site := range [][2]float64{{50, 10}, {-34, 151}, {1, 104}} {
		for h := 0; h < 30*24; h += 7 {
			at := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC).Add(time.Duration(h) * time.Hour)
			m, s := MoonAt(at, site[0], site[1]), SunAt(at, site[0], site[1])
			if m.Alt < 5 || m.Lit > 0.95 || m.Lit < 0.05 {
				continue
			}
			n++
			want := geo.Bearing(m.Alt, m.Az, s.Alt, s.Az)
			if d := math.Abs(norm360(m.Limb-want+180) - 180); d > 3 {
				t.Errorf("%v at %s: limb %.1f, towards the sun %.1f", site, at.Format("2006-01-02 15:04"), m.Limb, want)
			}
		}
	}
	if n < 30 {
		t.Errorf("only %d cases", n)
	}
	if limbSide(0) != "from above" || limbSide(135) != "from the lower right" || limbSide(225) != "from the lower left" {
		t.Error("names")
	}
}

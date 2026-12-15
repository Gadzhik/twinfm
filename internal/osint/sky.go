package osint

import (
	"fmt"
	"math"
	"sort"
	"strings"
	"time"
)

// The sky at a place and a time, worked out here: the sun, the moon,
// the planets to Saturn and the brightest stars. Good to a fraction of
// a degree (the moon's main terms from Meeus, Astronomical Algorithms,
// chapter 47; the planets from JPL's approximate Keplerian elements,
// valid 1800-2050; checked against JPL Horizons in the tests), which is
// enough to say "low in the west" but not to tell faint stars apart.
// Heights are without the atmosphere's refraction, which lifts what is
// near the horizon by about half a degree.

type star struct {
	Name, Constellation string
	RA, Dec, Mag        float64
}

func julian(t time.Time) float64 { return float64(t.UTC().UnixNano())/86400e9 + 2440587.5 }

func norm360(x float64) float64 { return math.Mod(math.Mod(x, 360)+360, 360) }

// horizontal turns right ascension and declination (of date, degrees)
// into height and direction at the place.
func horizontal(ra, dec float64, t time.Time, lat, lon float64) (alt, az float64) {
	jd := julian(t)
	T := (jd - 2451545) / 36525
	gmst := 280.46061837 + 360.98564736629*(jd-2451545) + 0.000387933*T*T - T*T*T/38710000
	h := rad(norm360(gmst + lon - ra))
	phi, d := rad(lat), rad(dec)
	alt = deg(math.Asin(math.Sin(phi)*math.Sin(d) + math.Cos(phi)*math.Cos(d)*math.Cos(h)))
	az = norm360(deg(math.Atan2(math.Sin(h), math.Cos(h)*math.Sin(phi)-math.Tan(d)*math.Cos(phi))) + 180)
	return alt, az
}

// obliquity of the ecliptic of date, degrees
func obliquity(T float64) float64 {
	return 23.4392911 - 0.0130042*T
}

func eclipticToEquatorial(lambda, beta, eps float64) (ra, dec float64) {
	l, b, e := rad(lambda), rad(beta), rad(eps)
	ra = norm360(deg(math.Atan2(math.Sin(l)*math.Cos(e)-math.Tan(b)*math.Sin(e), math.Cos(l))))
	dec = deg(math.Asin(math.Sin(b)*math.Cos(e) + math.Cos(b)*math.Sin(e)*math.Sin(l)))
	return ra, dec
}

// precess moves J2000 coordinates to the equinox of date (Meeus 21.4).
func precess(ra, dec, T float64) (float64, float64) {
	as := func(s float64) float64 { return rad(s / 3600) }
	zeta := as(2306.2181*T + 0.30188*T*T + 0.017998*T*T*T)
	z := as(2306.2181*T + 1.09468*T*T + 0.018203*T*T*T)
	theta := as(2004.3109*T - 0.42665*T*T - 0.041833*T*T*T)
	a0, d0 := rad(ra), rad(dec)
	A := math.Cos(d0) * math.Sin(a0+zeta)
	B := math.Cos(theta)*math.Cos(d0)*math.Cos(a0+zeta) - math.Sin(theta)*math.Sin(d0)
	C := math.Sin(theta)*math.Cos(d0)*math.Cos(a0+zeta) + math.Cos(theta)*math.Sin(d0)
	return norm360(deg(math.Atan2(A, B) + z)), deg(math.Asin(C))
}

// sunEcliptic is the sun's apparent longitude (degrees) and its distance (au).
func sunEcliptic(T float64) (lambda, r float64) {
	L0 := 280.46646 + T*(36000.76983+T*0.0003032)
	M := rad(357.52911 + T*(35999.05029-0.0001537*T))
	e := 0.016708634 - T*(0.000042037+0.0000001267*T)
	C := math.Sin(M)*(1.914602-T*(0.004817+0.000014*T)) + math.Sin(2*M)*(0.019993-0.000101*T) + math.Sin(3*M)*0.000289
	nu := M + rad(C)
	r = 1.000001018 * (1 - e*e) / (1 + e*math.Cos(nu))
	omega := 125.04 - 1934.136*T
	return norm360(L0 + C - 0.00569 - 0.00478*math.Sin(rad(omega))), r
}

// moonEcliptic is the moon's geocentric longitude and latitude (of
// date, degrees) and distance (km), from the larger terms of Meeus 47.
func moonEcliptic(T float64) (lambda, beta, dist float64) {
	Lp := 218.3164477 + 481267.88123421*T
	D := rad(297.8501921 + 445267.1114034*T)
	M := rad(357.5291092 + 35999.0502909*T)
	Mp := rad(134.9633964 + 477198.8675055*T)
	F := rad(93.2720950 + 483202.0175233*T)
	E := 1 - 0.002516*T
	s, c := math.Sin, math.Cos
	lon := 6.288774*s(Mp) + 1.274027*s(2*D-Mp) + 0.658314*s(2*D) + 0.213618*s(2*Mp) -
		0.185116*E*s(M) - 0.114332*s(2*F) + 0.058793*s(2*D-2*Mp) + 0.057066*E*s(2*D-M-Mp) +
		0.053322*s(2*D+Mp) + 0.045758*E*s(2*D-M) - 0.040923*E*s(M-Mp) - 0.034720*s(D) -
		0.030383*E*s(M+Mp) + 0.015327*s(2*D-2*F) - 0.012528*s(Mp+2*F) + 0.010980*s(Mp-2*F) +
		0.010675*s(4*D-Mp) + 0.010034*s(3*Mp) + 0.008548*s(4*D-2*Mp) - 0.007888*E*s(2*D+M-Mp) -
		0.006766*E*s(2*D+M) - 0.005163*s(D-Mp) + 0.004987*E*s(D+M) + 0.004036*E*s(2*D-M+Mp)
	lat := 5.128122*s(F) + 0.280602*s(Mp+F) + 0.277693*s(Mp-F) + 0.173237*s(2*D-F) +
		0.055413*s(2*D-Mp+F) + 0.046271*s(2*D-Mp-F) + 0.032573*s(2*D+F) + 0.017198*s(2*Mp+F) +
		0.009266*s(2*D+Mp-F) + 0.008822*s(2*Mp-F) + 0.008216*E*s(2*D-M-F) + 0.004324*s(2*D-2*Mp-F) +
		0.004200*s(2*D+F+Mp)
	dist = 385000.56 - 20905.355*c(Mp) - 3699.111*c(2*D-Mp) - 2955.968*c(2*D) - 569.925*c(2*Mp) +
		48.888*E*c(M) - 3.149*c(2*F) + 246.158*c(2*D-2*Mp) - 152.138*E*c(2*D-M-Mp) - 170.733*c(2*D+Mp) -
		204.586*E*c(2*D-M) - 129.620*E*c(M-Mp) + 108.743*c(D) + 104.755*E*c(M+Mp)
	return norm360(Lp + lon), lat, dist
}

// planet elements from JPL's "Approximate Positions of the Planets",
// table 1 (1800-2050): a, e, I, L, long. of perihelion, long. of node,
// each with its rate per century.
type elements struct {
	name                         string
	a, e, i, l, peri, node       float64
	da, de, di, dl, dperi, dnode float64
}

var planetTable = []elements{
	{"Mercury", 0.38709927, 0.20563593, 7.00497902, 252.25032350, 77.45779628, 48.33076593, 0.00000037, 0.00001906, -0.00594749, 149472.67411175, 0.16047689, -0.12534081},
	{"Venus", 0.72333566, 0.00677672, 3.39467605, 181.97909950, 131.60246718, 76.67984255, 0.00000390, -0.00004107, -0.00078890, 58517.81538729, 0.00268329, -0.27769418},
	{"Earth", 1.00000261, 0.01671123, -0.00001531, 100.46457166, 102.93768193, 0.0, 0.00000562, -0.00004392, -0.01294668, 35999.37244981, 0.32327364, 0.0},
	{"Mars", 1.52371034, 0.09339410, 1.84969142, -4.55343205, -23.94362959, 49.55953891, 0.00001847, 0.00007882, -0.00813131, 19140.30268499, 0.44441088, -0.29257343},
	{"Jupiter", 5.20288700, 0.04838624, 1.30439695, 34.39644051, 14.72847983, 100.47390909, -0.00011607, -0.00013253, -0.00183714, 3034.74612775, 0.21252668, 0.20469106},
	{"Saturn", 9.53667594, 0.05386179, 2.48599187, 49.95424423, 92.59887831, 113.66242448, -0.00125060, -0.00050991, 0.00193609, 1222.49362201, -0.41897216, -0.28867794},
}

// heliocentric is the planet's position in the J2000 ecliptic (au).
func (p elements) heliocentric(T float64) (x, y, z float64) {
	a, e, I := p.a+p.da*T, p.e+p.de*T, rad(p.i+p.di*T)
	L, peri, node := p.l+p.dl*T, p.peri+p.dperi*T, p.node+p.dnode*T
	w, M := rad(peri-node), norm360(L-peri)
	if M > 180 {
		M -= 360
	}
	estar := deg(e)
	E := M + estar*math.Sin(rad(M))
	for i := 0; i < 20; i++ {
		dE := (M - (E - estar*math.Sin(rad(E)))) / (1 - e*math.Cos(rad(E)))
		E += dE
		if math.Abs(dE) <= 1e-6 {
			break
		}
	}
	xp, yp := a*(math.Cos(rad(E))-e), a*math.Sqrt(1-e*e)*math.Sin(rad(E))
	O := rad(node)
	x = (math.Cos(w)*math.Cos(O)-math.Sin(w)*math.Sin(O)*math.Cos(I))*xp + (-math.Sin(w)*math.Cos(O)-math.Cos(w)*math.Sin(O)*math.Cos(I))*yp
	y = (math.Cos(w)*math.Sin(O)+math.Sin(w)*math.Cos(O)*math.Cos(I))*xp + (-math.Sin(w)*math.Sin(O)+math.Cos(w)*math.Cos(O)*math.Cos(I))*yp
	z = math.Sin(w)*math.Sin(I)*xp + math.Cos(w)*math.Sin(I)*yp
	return x, y, z
}

// Body is something in the sky at a place and time: its height and
// direction (degrees; azimuth clockwise from north).
type Body struct {
	Name     string
	Alt, Az  float64
	Mag      float64 // stars only
	Extra    string  // the constellation, or how a planet is placed
	Elong    float64 // planets: degrees from the sun
	Distance float64 // planets: au from the Earth
}

// SunAt is the sun's height and direction (with the moon's and the
// planets' formulas, so they agree).
func SunAt(t time.Time, lat, lon float64) Body {
	T := (julian(t) - 2451545) / 36525
	l, _ := sunEcliptic(T)
	ra, dec := eclipticToEquatorial(l, 0, obliquity(T))
	alt, az := horizontal(ra, dec, t, lat, lon)
	return Body{Name: "Sun", Alt: alt, Az: az}
}

// Moon is the moon at a place and time: its height (from the place, the
// parallax taken off), direction, the lit part of its disc (0-1), and
// whether it is waxing.
type Moon struct {
	Body
	Lit    float64
	Waxing bool
	// Limb is the side of the disc that is lit, as one sees it, in
	// degrees clockwise from its top: 90 lit from the right, 180 from
	// below (Meeus 48.5 with the parallactic angle)
	Limb float64
}

func MoonAt(t time.Time, lat, lon float64) Moon {
	T := (julian(t) - 2451545) / 36525
	l, b, dist := moonEcliptic(T)
	ra, dec := eclipticToEquatorial(l, b, obliquity(T))
	alt, az := horizontal(ra, dec, t, lat, lon)
	alt -= deg(math.Asin(6378.14/dist)) * math.Cos(rad(alt)) // seen from the surface, not the centre
	ls, rs := sunEcliptic(T)
	psi := math.Acos(math.Cos(rad(b)) * math.Cos(rad(l-ls)))
	i := math.Atan2(rs*149597870.7*math.Sin(psi), dist-rs*149597870.7*math.Cos(psi))
	sra, sdec := eclipticToEquatorial(ls, 0, obliquity(T))
	a0, d0, a, d := rad(sra), rad(sdec), rad(ra), rad(dec)
	chi := math.Atan2(math.Cos(d0)*math.Sin(a0-a), math.Sin(d0)*math.Cos(d)-math.Cos(d0)*math.Sin(d)*math.Cos(a0-a))
	jd := julian(t)
	gmst := 280.46061837 + 360.98564736629*(jd-2451545) + 0.000387933*T*T - T*T*T/38710000
	h := rad(norm360(gmst + lon - ra))
	q := math.Atan2(math.Sin(h), math.Tan(rad(lat))*math.Cos(d)-math.Sin(d)*math.Cos(h))
	return Moon{Body: Body{Name: "Moon", Alt: alt, Az: az}, Lit: (1 + math.Cos(i)) / 2, Waxing: norm360(l-ls) < 180, Limb: norm360(-deg(chi - q))}
}

// limbSide names the lit side of the moon as one sees it.
func limbSide(limb float64) string {
	names := []string{"from above", "from the upper right", "from the right", "from the lower right", "from below", "from the lower left", "from the left", "from the upper left"}
	return names[int(norm360(limb+22.5)/45)%8]
}

// Planets are Mercury to Saturn at a place and time.
func Planets(t time.Time, lat, lon float64) []Body {
	T := (julian(t) - 2451545) / 36525
	ex, ey, ez := planetTable[2].heliocentric(T)
	eps := rad(23.43928)
	ls, _ := sunEcliptic(T)
	var out []Body
	for _, p := range planetTable {
		if p.name == "Earth" {
			continue
		}
		px, py, pz := p.heliocentric(T)
		x, y, z := px-ex, py-ey, pz-ez
		// to the J2000 equator, then to the equinox of date
		yq, zq := math.Cos(eps)*y-math.Sin(eps)*z, math.Sin(eps)*y+math.Cos(eps)*z
		ra := norm360(deg(math.Atan2(yq, x)))
		dec := deg(math.Atan2(zq, math.Hypot(x, yq)))
		ra, dec = precess(ra, dec, T)
		alt, az := horizontal(ra, dec, t, lat, lon)
		lam := norm360(deg(math.Atan2(y, x)) + 1.3972*T) // ecliptic longitude, roughly of date
		bet := deg(math.Atan2(z, math.Hypot(x, y)))
		elong := deg(math.Acos(math.Cos(rad(bet)) * math.Cos(rad(lam-ls))))
		out = append(out, Body{Name: p.name, Alt: alt, Az: az, Elong: elong, Distance: math.Sqrt(x*x + y*y + z*z)})
	}
	return out
}

// Stars are the bright named stars at a place and time.
func Stars(t time.Time, lat, lon float64) []Body {
	T := (julian(t) - 2451545) / 36525
	out := make([]Body, 0, len(brightStars))
	for _, s := range brightStars {
		ra, dec := precess(s.RA, s.Dec, T)
		alt, az := horizontal(ra, dec, t, lat, lon)
		out = append(out, Body{Name: s.Name, Alt: alt, Az: az, Mag: s.Mag, Extra: s.Constellation})
	}
	return out
}

// galactic centre (Sagittarius A*), J2000: the origin of the galactic
// coordinates
const gcRA, gcDec = 266.40499, -28.93617

// crossings are the moments of the day (UTC, from start, 24 hours) when
// f's height passes h0, with whether it was rising.
func crossings(start time.Time, h0 float64, f func(time.Time) float64) (rise, set []time.Time) {
	const step = 10 * time.Minute
	prev := f(start)
	for m := step; m <= 24*time.Hour; m += step {
		t := start.Add(m)
		cur := f(t)
		if (prev-h0)*(cur-h0) < 0 {
			// halve the step until a minute
			a, b, fa := t.Add(-step), t, prev
			for b.Sub(a) > 30*time.Second {
				mid := a.Add(b.Sub(a) / 2)
				if fm := f(mid); (fa-h0)*(fm-h0) < 0 {
					b = mid
				} else {
					a, fa = mid, fm
				}
			}
			at := a.Add(b.Sub(a) / 2).Round(time.Minute)
			if cur > prev {
				rise = append(rise, at)
			} else {
				set = append(set, at)
			}
		}
		prev = cur
	}
	return rise, set
}

// DayPart names the light by the sun's height (without refraction).
func DayPart(sunAlt float64) string {
	switch {
	case sunAlt >= 6:
		return "day"
	case sunAlt >= -0.833:
		return "golden hour (the sun low)"
	case sunAlt >= -6:
		return "civil twilight (light enough to see outdoors; the brightest planets and stars show)"
	case sunAlt >= -12:
		return "nautical twilight (the horizon still seen at sea; the bright stars show)"
	case sunAlt >= -18:
		return "astronomical twilight (dark to the eye; the faintest stars not yet)"
	}
	return "night (the sky fully dark)"
}

// Season is the astronomical season at the latitude and the days to
// and from its start, by the sun's longitude.
func Season(t time.Time, lat float64) (name string, since, until int) {
	T := (julian(t) - 2451545) / 36525
	l, _ := sunEcliptic(T)
	north := []string{"spring", "summer", "autumn", "winter"}
	south := []string{"autumn", "winter", "spring", "summer"}
	q := int(l / 90)
	name = north[q]
	if lat < 0 {
		name = south[q]
	}
	// the sun moves about 0.9856° a day
	since = int(math.Round((l - float64(q)*90) / 0.985647))
	until = int(math.Round((float64(q+1)*90 - l) / 0.985647))
	return name, since, until
}

// SkyTitle heads the sky section.
const SkyTitle = "The sky"

// SkySection says what the sky was like at the place when the photo was
// taken: the light (day, twilight, night), the season, the sun's and
// the moon's rising and setting, the moon's phase and place, the
// planets and the bright stars above the horizon, the Milky Way's
// centre; and, when the camera wrote which way it faced, what was in
// front of it.
func SkySection(lat, lon float64, taken time.Time, camera *time.Location, facing *float64) Section {
	sec := Section{Title: SkyTitle, Source: "computed here from the place and the time (the moon after Meeus, the planets from JPL's approximate elements, star names and positions from the IAU Catalog of Star Names); to a fraction of a degree, the atmosphere's refraction left out"}
	add := func(f string, a ...any) { sec.Lines = append(sec.Lines, fmt.Sprintf(f, a...)) }
	if taken.IsZero() {
		add("the file has no time taken: the sky cannot be worked out")
		return sec
	}
	zone, how := placeZone(lat, lon)
	if camera != nil {
		zone, how = camera, "the zone the camera wrote"
	}
	t := time.Date(taken.Year(), taken.Month(), taken.Day(), taken.Hour(), taken.Minute(), taken.Second(), 0, zone)
	hm := func(x time.Time) string { return x.In(zone).Format("15:04") }
	add("the time: %s, taken as %s (%s)", t.Format("2006-01-02 15:04"), utcOffset(t), how)

	sun := SunAt(t, lat, lon)
	add("the light: %s; the sun %.0f° %s the horizon, in the %s (%.0f°)", DayPart(sun.Alt), math.Abs(sun.Alt), map[bool]string{true: "above", false: "below"}[sun.Alt >= 0], compass(sun.Az), sun.Az)
	dayStart := time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, zone)
	sunAlt := func(x time.Time) float64 { return SunAt(x, lat, lon).Alt }
	rise, set := crossings(dayStart, -0.833, sunAlt)
	switch {
	case len(rise) > 0 && len(set) > 0:
		r, s := rise[0], set[len(set)-1]
		line := fmt.Sprintf("the sun that day: rises %s in the %s, sets %s in the %s", hm(r), compass(SunAt(r, lat, lon).Az), hm(s), compass(SunAt(s, lat, lon).Az))
		if s.After(r) {
			d := s.Sub(r)
			line += fmt.Sprintf("; day %d h %02d min", int(d.Hours()), int(d.Minutes())%60)
		}
		add("%s", line)
	case len(rise) > 0:
		add("the sun that day: rises %s and does not set", hm(rise[0]))
	case len(set) > 0:
		add("the sun that day: sets %s and does not rise again", hm(set[0]))
	case sunAlt(dayStart.Add(12*time.Hour)) > 0:
		add("the sun that day: it does not set (polar day)")
	default:
		add("the sun that day: it does not rise (polar night)")
	}
	_, dusk := crossings(dayStart, -6, sunAlt)
	if dawn, _ := crossings(dayStart, -6, sunAlt); len(dawn) > 0 && len(dusk) > 0 {
		add("civil twilight: from %s in the morning, until %s in the evening", hm(dawn[0]), hm(dusk[len(dusk)-1]))
	}
	season, since, until := Season(t, lat)
	hemi := "northern"
	if lat < 0 {
		hemi = "southern"
	}
	add("the season: %s in the %s hemisphere, %d days after it began, %d days before the next", season, hemi, since, until)

	moon := MoonAt(t, lat, lon)
	phase := moonPhase(moon.Lit, moon.Waxing)
	pos := fmt.Sprintf("%.0f° above the horizon in the %s (%.0f°)", moon.Alt, compass(moon.Az), moon.Az)
	if moon.Alt < 0 {
		pos = fmt.Sprintf("below the horizon (%.0f°)", moon.Alt)
	}
	add("the moon: %s, %.0f%% lit; %s", phase, moon.Lit*100, pos)
	if moon.Lit > 0.03 && moon.Lit < 0.97 && moon.Alt > -0.833 {
		add("the moon's lit side, as seen from the place: %s", limbSide(moon.Limb))
	}
	moonAlt := func(x time.Time) float64 { return MoonAt(x, lat, lon).Alt }
	mr, ms := crossings(dayStart, -0.833, moonAlt)
	var mt []string
	if len(mr) > 0 {
		mt = append(mt, "rises "+hm(mr[0]))
	}
	if len(ms) > 0 {
		mt = append(mt, "sets "+hm(ms[0]))
	}
	if len(mt) > 0 {
		add("the moon that day: %s", strings.Join(mt, ", "))
	}

	dark := sun.Alt < -6
	var seen []string
	for _, p := range Planets(t, lat, lon) {
		if p.Alt <= 0 {
			continue
		}
		s := fmt.Sprintf("%s %.0f° high in the %s", p.Name, p.Alt, compass(p.Az))
		switch {
		case p.Elong < 12:
			s += " (lost in the sun's light)"
		case !dark && (p.Name == "Venus" || p.Name == "Jupiter") && sun.Alt < 0:
			s += " (bright, seen in twilight)"
		case !dark && sun.Alt >= 0 && p.Name == "Venus":
			s += " (by day only when one knows where to look)"
		case !dark:
			s += " (not seen in daylight)"
		}
		seen = append(seen, s)
	}
	if len(seen) > 0 {
		add("planets above the horizon: %s", strings.Join(seen, "; "))
	} else {
		add("planets above the horizon: none")
	}
	stars := Stars(t, lat, lon)
	sort.Slice(stars, func(i, j int) bool { return stars[i].Alt > stars[j].Alt })
	var up []string
	for _, s := range stars {
		if s.Alt > 10 && len(up) < 12 {
			up = append(up, fmt.Sprintf("%s (%s) %.0f° %s", s.Name, s.Extra, s.Alt, compass(s.Az)))
		}
	}
	if !dark && sun.Alt > -0.833 {
		add("stars: none seen, it is daylight")
	} else if len(up) > 0 {
		note := ""
		if !dark {
			note = " (in twilight only the brightest)"
		}
		add("the brightest stars above 10°%s: %s", note, strings.Join(up, "; "))
	}
	for _, s := range stars {
		if s.Name == "Polaris" {
			if s.Alt > 0 {
				add("Polaris: %.0f° high in the north; its height is about the latitude (%.1f°)", s.Alt, lat)
			}
			break
		}
	}
	T := (julian(t) - 2451545) / 36525
	gra, gdec := precess(gcRA, gcDec, T)
	galt, gaz := horizontal(gra, gdec, t, lat, lon)
	if galt > 0 {
		v := ""
		if sun.Alt < -18 && (moon.Alt < 0 || moon.Lit < 0.3) {
			v = "; seen on a dark sky away from city lights"
		}
		add("the Milky Way's centre (Sagittarius): %.0f° high in the %s%s", galt, compass(gaz), v)
	} else {
		add("the Milky Way's centre (Sagittarius): below the horizon")
	}

	if facing != nil {
		f := *facing
		add("the camera faced the %s (%.0f°): %s", compass(f), f, aheadOf(f, "the sun", sun, -0.833))
		if moon.Alt > -0.833 {
			add("the camera and the moon: %s", aheadOf(f, "the moon", moon.Body, -0.833))
		}
	}
	return sec
}

// aheadOf says where a body was from the way the camera faced.
func aheadOf(facing float64, name string, b Body, h0 float64) string {
	if b.Alt < h0 {
		return name + " was below the horizon"
	}
	d := norm360(b.Az - facing)
	if d > 180 {
		d -= 360
	}
	switch {
	case math.Abs(d) <= 30:
		return fmt.Sprintf("%s was ahead, %.0f° off the middle and %.0f° high: shooting against it, so shadows point towards the camera", name, math.Abs(d), b.Alt)
	case math.Abs(d) >= 150:
		return fmt.Sprintf("%s was behind the camera (%.0f° high): what is in front is lit from the front, shadows point away", name, b.Alt)
	case d > 0:
		return fmt.Sprintf("%s was to the right (%.0f° from the middle, %.0f° high): light from the right", name, d, b.Alt)
	}
	return fmt.Sprintf("%s was to the left (%.0f° from the middle, %.0f° high): light from the left", name, -d, b.Alt)
}

func moonPhase(lit float64, waxing bool) string {
	switch {
	case lit < 0.03:
		return "new moon"
	case lit > 0.97:
		return "full moon"
	case lit < 0.47:
		return map[bool]string{true: "waxing crescent", false: "waning crescent"}[waxing]
	case lit <= 0.53:
		return map[bool]string{true: "first quarter", false: "last quarter"}[waxing]
	}
	return map[bool]string{true: "waxing gibbous", false: "waning gibbous"}[waxing]
}

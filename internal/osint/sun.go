package osint

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"net/http"
	"sort"
	"strings"
	"time"
	_ "time/tzdata" // the zones database for Windows, which has none Go can read

	"twinfm/internal/geo"
)

func rad(d float64) float64 { return d * math.Pi / 180 }
func deg(r float64) float64 { return r * 180 / math.Pi }

// SunPosition is the sun's height above the horizon and its direction
// (clockwise from north), in degrees, at a place at t: NOAA's formulas,
// good to a fraction of a degree, refraction left out.
func SunPosition(t time.Time, lat, lon float64) (elevation, azimuth float64) {
	t = t.UTC()
	jd := float64(t.UnixNano())/86400e9 + 2440587.5
	T := (jd - 2451545.0) / 36525
	L0 := math.Mod(280.46646+T*(36000.76983+T*0.0003032), 360)
	M := 357.52911 + T*(35999.05029-0.0001537*T)
	e := 0.016708634 - T*(0.000042037+0.0000001267*T)
	Mr := rad(M)
	C := math.Sin(Mr)*(1.914602-T*(0.004817+0.000014*T)) + math.Sin(2*Mr)*(0.019993-0.000101*T) + math.Sin(3*Mr)*0.000289
	omega := 125.04 - 1934.136*T
	lambda := L0 + C - 0.00569 - 0.00478*math.Sin(rad(omega))
	eps := 23 + (26+(21.448-T*(46.815+T*(0.00059-T*0.001813)))/60)/60 + 0.00256*math.Cos(rad(omega))
	decl := math.Asin(math.Sin(rad(eps)) * math.Sin(rad(lambda)))
	y := math.Pow(math.Tan(rad(eps)/2), 2)
	l0 := rad(L0)
	eqTime := 4 * deg(y*math.Sin(2*l0)-2*e*math.Sin(Mr)+4*e*y*math.Sin(Mr)*math.Cos(2*l0)-0.5*y*y*math.Sin(4*l0)-1.25*e*e*math.Sin(2*Mr))
	minutes := float64(t.Hour()*60+t.Minute()) + float64(t.Second())/60
	tst := math.Mod(minutes+eqTime+4*lon, 1440)
	if tst < 0 {
		tst += 1440
	}
	ha := rad(tst/4 - 180)
	phi := rad(lat)
	cosZen := math.Sin(phi)*math.Sin(decl) + math.Cos(phi)*math.Cos(decl)*math.Cos(ha)
	elevation = 90 - deg(math.Acos(math.Max(-1, math.Min(1, cosZen))))
	azimuth = math.Mod(deg(math.Atan2(math.Sin(ha), math.Cos(ha)*math.Sin(phi)-math.Tan(decl)*math.Cos(phi)))+180, 360)
	return elevation, azimuth
}

// compass names a direction: "north-north-west".
func compass(az float64) string {
	names := []string{"north", "north-north-east", "north-east", "east-north-east", "east", "east-south-east", "south-east", "south-south-east",
		"south", "south-south-west", "south-west", "west-south-west", "west", "west-north-west", "north-west", "north-north-west"}
	return names[int(math.Mod(az+11.25+360, 360)/22.5)%16]
}

// ShadowTimes are the moments (UTC) of the day when the sun is elevation
// degrees high at the place: one in the morning and one in the afternoon,
// or none when it never is. day is the date at the place.
func ShadowTimes(day time.Time, lat, lon, elevation float64) []time.Time {
	// the day by the sun at the place: midnight there in UTC
	start := time.Date(day.Year(), day.Month(), day.Day(), 0, 0, 0, 0, time.UTC).Add(-time.Duration(lon / 15 * float64(time.Hour)))
	var out []time.Time
	prev, _ := SunPosition(start, lat, lon)
	for m := 1; m <= 24*60; m++ {
		t := start.Add(time.Duration(m) * time.Minute)
		el, _ := SunPosition(t, lat, lon)
		if (prev-elevation)*(el-elevation) < 0 || el == elevation {
			f := (elevation - prev) / (el - prev)
			out = append(out, t.Add(-time.Minute).Add(time.Duration(f*float64(time.Minute))).Round(time.Minute))
		}
		prev = el
	}
	return out
}

// zoneByLongitude is the time zone a camera keeping the time by the
// place's longitude would have: a guess, zones follow borders.
func zoneByLongitude(lon float64) int { return int(math.Round(lon / 15)) }

// placeZone is the time zone at the place: the nearest town's, with its
// summer time, from the list built into TwinFM, or, at sea, a guess by
// longitude; how is a few words for the report.
func placeZone(lat, lon float64) (loc *time.Location, how string) {
	if name := geo.Zone(lat, lon); name != "" {
		if l, err := time.LoadLocation(name); err == nil {
			return l, "the nearest town's zone, " + name
		}
	}
	z := zoneByLongitude(lon)
	return time.FixedZone(fmt.Sprintf("UTC%+d", z), z*3600), "the zone guessed by longitude"
}

// utcOffset names the zone's offset at t: UTC+2, UTC+5:30, UTC-3.
func utcOffset(t time.Time) string {
	_, off := t.Zone()
	s := fmt.Sprintf("UTC%+d", off/3600)
	if m := off % 3600 / 60; m != 0 {
		s += fmt.Sprintf(":%02d", abs(m))
	}
	return s
}

func abs(n int) int {
	if n < 0 {
		return -n
	}
	return n
}

// SunSection says where the sun was when a photo was taken (its EXIF
// time in camera, the zone the camera wrote, else the nearest town's) and,
// when a shadow was measured (shadow length over the object's height),
// at what times of that day the sun gave such a shadow.
func SunSection(lat, lon float64, taken time.Time, camera *time.Location, ratio float64) Section {
	sec := Section{Title: SunTitle, Source: "computed here from the place and the date (NOAA's solar formulas)"}
	add := func(f string, a ...any) { sec.Lines = append(sec.Lines, fmt.Sprintf(f, a...)) }
	zone, how := placeZone(lat, lon)
	if camera != nil {
		zone, how = camera, "the zone the camera wrote"
	}
	if !taken.IsZero() {
		// the EXIF time is the camera's clock without a zone
		local := time.Date(taken.Year(), taken.Month(), taken.Day(), taken.Hour(), taken.Minute(), taken.Second(), 0, zone)
		el, az := SunPosition(local, lat, lon)
		if el <= 0 {
			add("the sun at the photo's time (%s, taken as %s, %s): below the horizon (%.0f°); a daylight photo means another zone or a wrong clock", local.Format("2006-01-02 15:04"), utcOffset(local), how, el)
		} else {
			add("the sun at the photo's time (%s, taken as %s, %s): %.0f° high, from the %s (%.0f°); a 1 m post casts a %.2f m shadow towards the %s",
				local.Format("2006-01-02 15:04"), utcOffset(local), how, el, compass(az), az, 1/math.Tan(rad(el)), compass(az+180))
		}
	}
	if ratio > 0 {
		el := deg(math.Atan(1 / ratio))
		day := taken
		if day.IsZero() {
			day = time.Now()
		}
		ts := ShadowTimes(day, lat, lon, el)
		if len(ts) == 0 {
			add("a shadow %.2f times the object's height means the sun %.1f° high: on %s it never was at this place; the measure, the date or the place is wrong", ratio, el, day.Format("2006-01-02"))
		} else {
			var at []string
			for _, t := range ts {
				_, az := SunPosition(t, lat, lon)
				at = append(at, fmt.Sprintf("%s UTC (%s %s), shadow towards the %s", t.Format("15:04"), t.In(zone).Format("15:04"), utcOffset(t.In(zone)), compass(az+180)))
			}
			add("a shadow %.2f times the object's height means the sun %.1f° high: on %s at this place at %s", ratio, el, day.Format("2006-01-02"), strings.Join(at, "; and at "))
		}
		add("measure the object and its shadow on flat ground, in the same units; the shadow's direction in the photo tells morning from afternoon")
	}
	return sec
}

// STACBase is Earth Search, a free STAC catalogue of Sentinel-2 images
// on AWS; tests point it at a local server.
var STACBase = "https://earth-search.aws.element84.com/v1"

// SatelliteSection lists the Sentinel-2 images of a place taken within
// days of a date, with their cloud cover: an image near the date shows
// what was there then (10 m a pixel: buildings, fields, water, snow).
func SatelliteSection(ctx context.Context, lat, lon float64, day time.Time, days int) Section {
	sec := Section{Title: SatelliteTitle, Source: "Sentinel-2 (ESA Copernicus), the catalogue of Earth Search (element84)"}
	from, to := day.AddDate(0, 0, -days), day.AddDate(0, 0, days+1)
	q := fmt.Sprintf(`{"collections":["sentinel-2-l2a"],"intersects":{"type":"Point","coordinates":[%.6f,%.6f]},"datetime":"%s/%s","limit":40,"fields":{"include":["properties.datetime","properties.eo:cloud_cover"],"exclude":["assets","links","geometry","bbox"]}}`,
		lon, lat, from.UTC().Format("2006-01-02T00:00:00Z"), to.UTC().Format("2006-01-02T00:00:00Z"))
	var r struct {
		Features []struct {
			Properties struct {
				Datetime string  `json:"datetime"`
				Cloud    float64 `json:"eo:cloud_cover"`
			} `json:"properties"`
		} `json:"features"`
	}
	if err := postJSON(ctx, STACBase+"/search", q, &r); err != nil {
		sec.Err = err.Error()
		return sec
	}
	type shot struct {
		t     time.Time
		cloud float64
	}
	seen := map[string]bool{}
	var shots []shot
	for _, f := range r.Features {
		t, err := time.Parse(time.RFC3339, f.Properties.Datetime)
		if err != nil || seen[t.Format("2006-01-02 15")] { // one per pass: tiles overlap
			continue
		}
		seen[t.Format("2006-01-02 15")] = true
		shots = append(shots, shot{t, f.Properties.Cloud})
	}
	sort.Slice(shots, func(i, j int) bool { return shots[i].t.Before(shots[j].t) })
	if len(shots) == 0 {
		sec.Lines = []string{fmt.Sprintf("no Sentinel-2 image within %d days of %s", days, day.Format("2006-01-02"))}
		return sec
	}
	for _, s := range shots {
		clear := ""
		if s.cloud < 20 {
			clear = ", clear"
		}
		d := int(math.Round(s.t.Sub(day).Hours() / 24))
		sec.Lines = append(sec.Lines, fmt.Sprintf("%s UTC: clouds %.0f%%%s (%+d days from the photo)", s.t.Format("2006-01-02 15:04"), s.cloud, clear, d))
	}
	sec.Lines = append(sec.Lines, "open them in the Copernicus Browser (a free account) at the place and the date")
	return sec
}

// postJSON posts a JSON body and reads the JSON answer.
func postJSON(ctx context.Context, u, body string, v any) error {
	req, err := http.NewRequestWithContext(ctx, "POST", u, strings.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("User-Agent", UserAgent)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/geo+json, application/json")
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return fmt.Errorf("%s: %s", u, resp.Status)
	}
	return json.NewDecoder(io.LimitReader(resp.Body, 8<<20)).Decode(v)
}

// MapillaryURL and KartaViewURL show the street-level photos people took
// near a position; CopernicusURL the satellite images of it.
func MapillaryURL(lat, lon float64) string {
	return fmt.Sprintf("https://www.mapillary.com/app/?lat=%.6f&lng=%.6f&z=17", lat, lon)
}
func KartaViewURL(lat, lon float64) string {
	return fmt.Sprintf("https://kartaview.org/map/@%.6f,%.6f,17z", lat, lon)
}
func CopernicusURL(lat, lon float64) string {
	return fmt.Sprintf("https://browser.dataspace.copernicus.eu/?zoom=14&lat=%.6f&lng=%.6f", lat, lon)
}

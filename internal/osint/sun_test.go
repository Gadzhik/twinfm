package osint

import (
	"context"
	"io"
	"math"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// TestSunPosition against what the sun must do: its noon height is
// 90° - latitude + declination, it stands due south then, and it rises
// in the east at the equinox.
func TestSunPosition(t *testing.T) {
	lat, lon := 48.8584, 2.2945 // a public landmark
	best, at := -90.0, time.Time{}
	day := time.Date(2026, 6, 21, 0, 0, 0, 0, time.UTC)
	for m := 0; m < 24*60; m++ {
		tm := day.Add(time.Duration(m) * time.Minute)
		if el, _ := SunPosition(tm, lat, lon); el > best {
			best, at = el, tm
		}
	}
	if want := 90 - lat + 23.44; math.Abs(best-want) > 0.2 {
		t.Errorf("solstice noon %.2f°, want %.2f°", best, want)
	}
	if h := at.Hour()*60 + at.Minute(); h < 11*60+45 || h > 11*60+56 {
		t.Errorf("noon at %s UTC", at.Format("15:04"))
	}
	if _, az := SunPosition(at, lat, lon); math.Abs(az-180) > 2 {
		t.Errorf("noon azimuth %.1f", az)
	}
	if el, _ := SunPosition(time.Date(2026, 3, 20, 12, 0, 0, 0, time.UTC), 51.4769, 0); math.Abs(el-38.5) > 0.3 {
		t.Errorf("equinox noon at Greenwich %.2f°", el)
	}
	// rising at the equinox: east
	for m := 4 * 60; m < 8*60; m++ {
		tm := time.Date(2026, 3, 20, 0, m, 0, 0, time.UTC)
		if el, az := SunPosition(tm, 51.4769, 0); el > 0 {
			if math.Abs(az-90) > 3 {
				t.Errorf("rises at %.1f°", az)
			}
			break
		}
	}
	if compass(350) != "north" || compass(100) != "east" || compass(200) != "south-south-west" {
		t.Error("compass")
	}
}

func TestShadowTimes(t *testing.T) {
	lat, lon := 48.8584, 2.2945
	day := time.Date(2026, 6, 21, 0, 0, 0, 0, time.UTC)
	ts := ShadowTimes(day, lat, lon, 45)
	if len(ts) != 2 {
		t.Fatalf("%v", ts)
	}
	for _, tm := range ts {
		if el, _ := SunPosition(tm, lat, lon); math.Abs(el-45) > 0.2 {
			t.Errorf("%s: %.2f°", tm, el)
		}
	}
	if !(ts[0].Hour() < 12 && ts[1].Hour() >= 12) {
		t.Errorf("%v", ts)
	}
	if ts := ShadowTimes(day, lat, lon, 80); len(ts) != 0 {
		t.Errorf("80° in Paris: %v", ts)
	}
	s := SunSection(lat, lon, time.Date(2026, 6, 21, 13, 52, 0, 0, time.UTC), nil, 1)
	got := strings.Join(s.Lines, "\n")
	// 13:52 on a Paris camera's clock is summer time, UTC+2: the sun's noon
	for _, want := range []string{"taken as UTC+2, the nearest town's zone, Europe/Paris", "from the south", "a 1 m post casts", "means the sun 45.0° high: on 2026-06-21 at this place at"} {
		if !strings.Contains(got, want) {
			t.Errorf("no %q in\n%s", want, got)
		}
	}
	night := SunSection(lat, lon, time.Date(2026, 12, 21, 2, 0, 0, 0, time.UTC), nil, 0)
	if !strings.Contains(night.Lines[0], "below the horizon") || len(night.Lines) != 1 {
		t.Errorf("night: %q", night.Lines)
	}
	if !strings.Contains(strings.Join(SunSection(lat, lon, day, nil, 0.1).Lines, "\n"), "it never was") {
		t.Error("an impossible shadow not said")
	}
	if l := SunSection(28.6139, 77.2090, day, nil, 0).Lines[0]; !strings.Contains(l, "taken as UTC+5:30, the nearest town's zone, Asia/Kolkata") { // New Delhi
		t.Errorf("India: %q", l)
	}
	if l := SunSection(28.6139, 77.2090, day, time.FixedZone("UTC+03:00", 3*3600), 0).Lines[0]; !strings.Contains(l, "taken as UTC+3, the zone the camera wrote") {
		t.Error(l)
	}
	if l := SunSection(-48.87, -123.39, day, nil, 0).Lines[0]; !strings.Contains(l, "taken as UTC-8, the zone guessed by longitude") { // Point Nemo
		t.Errorf("at sea: %q", l)
	}
}

func TestSatellite(t *testing.T) {
	var body string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		body = string(b)
		w.Write([]byte(`{"features":[
		 {"properties":{"datetime":"2026-05-09T10:57:28.759Z","eo:cloud_cover":3.2}},
		 {"properties":{"datetime":"2026-05-09T10:57:30.100Z","eo:cloud_cover":5}},
		 {"properties":{"datetime":"2026-05-04T11:07:38Z","eo:cloud_cover":99.7}}]}`))
	}))
	defer srv.Close()
	old := STACBase
	defer func() { STACBase = old }()
	STACBase = srv.URL
	s := SatelliteSection(context.Background(), 48.8584, 2.2945, time.Date(2026, 5, 6, 0, 0, 0, 0, time.UTC), 10)
	if len(s.Lines) != 3 || !strings.HasPrefix(s.Lines[0], "2026-05-04 11:07 UTC: clouds 100% (-2 days") || !strings.Contains(s.Lines[1], "clouds 3%, clear (+3 days") {
		t.Errorf("%q", s.Lines)
	}
	if !strings.Contains(body, `"coordinates":[2.294500,48.858400]`) || !strings.Contains(body, `"datetime":"2026-04-26T00:00:00Z/2026-05-17T00:00:00Z"`) {
		t.Errorf("asked %s", body)
	}
	if MapillaryURL(1, 2) != "https://www.mapillary.com/app/?lat=1.000000&lng=2.000000&z=17" || KartaViewURL(1, 2) != "https://kartaview.org/map/@1.000000,2.000000,17z" {
		t.Error("links")
	}
}

func TestAddressURL(t *testing.T) {
	if u := AddressURL(43.5855, 39.7231); u != "https://www.openstreetmap.org/query?lat=43.58550&lon=39.72310" {
		t.Error(u)
	}
}

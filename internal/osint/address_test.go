package osint

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// A made-up Nominatim: the shape of a real reverse answer (asked once for
// a public square on 2026-12-15), the address invented.
func TestAddressSection(t *testing.T) {
	var calls atomic.Int32
	var times []time.Time
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		times = append(times, time.Now())
		q := r.URL.Query()
		if r.URL.Path != "/reverse" || q.Get("format") != "jsonv2" || q.Get("zoom") != "18" || q.Get("accept-language") != "en" {
			t.Errorf("asked %s", r.URL)
		}
		if ua := r.Header.Get("User-Agent"); !strings.Contains(ua, "TwinFM") || !strings.Contains(ua, "github.com") {
			t.Errorf("user agent %q", ua)
		}
		if q.Get("lat") == "10.000000" {
			fmt.Fprint(w, `{"error":"Unable to geocode"}`)
			return
		}
		fmt.Fprint(w, `{"licence":"Data © OpenStreetMap contributors, ODbL 1.0.","lat":"50.0009","lon":"8.0000","category":"amenity","type":"cafe","name":"Example Cafe","display_name":"Example Cafe, 1 Example Street, Exampletown, Germany","address":{"road":"Example Street","country_code":"de"}}`)
	}))
	defer srv.Close()
	old := nominatimGap
	nominatimGap = 300 * time.Millisecond
	defer func() { nominatimGap = old }()
	cache := t.TempDir()
	s := AddressSection(context.Background(), srv.URL, 50, 8, "en", cache)
	text := strings.Join(s.Lines, "\n")
	for _, w := range []string{"address: Example Cafe, 1 Example Street", "the object there: Example Cafe (amenity, cafe)", "100 m from the photo's position, to the north"} {
		if !strings.Contains(text, w) {
			t.Errorf("no %q in\n%s", w, text)
		}
	}
	if !strings.Contains(s.Source, "OpenStreetMap contributors, ODbL") {
		t.Error(s.Source)
	}
	// the same position again: from the cache, not asked
	AddressSection(context.Background(), srv.URL, 50, 8, "en", cache)
	if calls.Load() != 1 {
		t.Errorf("%d calls", calls.Load())
	}
	// another one: asked no sooner than the gap after the first
	s = AddressSection(context.Background(), srv.URL, 10, 10, "en", cache)
	if !strings.Contains(s.Lines[0], "no address here (Unable to geocode)") {
		t.Error(s.Lines)
	}
	if len(times) != 2 || times[1].Sub(times[0]) < 290*time.Millisecond {
		t.Errorf("asked at %v", times)
	}
	// the server down
	srv.Close()
	if s = AddressSection(context.Background(), srv.URL, 1, 1, "en", ""); !strings.Contains(s.Lines[0], "did not answer") {
		t.Error(s.Lines)
	}
}

package geo

import (
	"strings"
	"testing"
)

func TestNearest(t *testing.T) {
	for _, c := range []struct {
		lat, lon float64
		want     string
	}{
		{55.7539, 37.6208, "Moscow"},    // Red Square
		{48.8584, 2.2945, "Paris"},      // the Eiffel Tower
		{40.6892, -74.0445, "New York"}, // the Statue of Liberty: Jersey City is nearer, New York the big city
		{43.5855, 39.7231, "Sochi"},     // Sochi
		{-33.8568, 151.2153, "Sydney"},  // the Opera House
	} {
		n, ok := Nearest(c.lat, c.lon)
		if !ok || !strings.Contains(n.String(), c.want) {
			t.Errorf("%v,%v: %q", c.lat, c.lon, n.String())
		}
	}
	if n, _ := Nearest(-48.87, -123.39); !n.TooFar { // Point Nemo
		t.Errorf("the middle of the ocean: %q", n.String())
	}
	for _, c := range []struct {
		lat, lon float64
		want     string
	}{
		{48.8584, 2.2945, "Europe/Paris"},
		{55.7539, 37.6208, "Europe/Moscow"},
		{40.6892, -74.0445, "America/New_York"},
		{-48.87, -123.39, ""}, // Point Nemo: no town near
	} {
		if z := Zone(c.lat, c.lon); z != c.want {
			t.Errorf("%v,%v: zone %q, want %q", c.lat, c.lon, z, c.want)
		}
	}
	if _, ok := Nearest(0, 0); ok {
		t.Error("0,0 is no position")
	}
	if d := Distance(55.7558, 37.6173, 59.9343, 30.3351); d < 625 || d > 640 {
		t.Errorf("Moscow to St Petersburg: %.0f km", d)
	}
}

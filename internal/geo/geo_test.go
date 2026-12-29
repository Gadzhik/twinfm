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

// A district is named after its city; a town next to a city, or one in
// another region, keeps its name.
func TestMain(t *testing.T) {
	for _, c := range []struct {
		lat, lon float64
		want     string
	}{
		{48.8584, 2.2945, "Paris"},                // the Eiffel Tower: Paris 16 Passy is nearest
		{48.8414, 2.2950, "Paris"},                // Paris 15 Vaugirard
		{52.5163, 13.3041, "Berlin"},              // Charlottenburg
		{48.8352, 2.2410, "Boulogne-Billancourt"}, // next to Paris, a town of its own
		{55.8970, 37.4297, "Khimki"},              // Moscow Oblast, not Moscow
		{40.7282, -74.0776, "Jersey City"},        // New Jersey, not New York
		{55.7539, 37.6208, "Moscow"},              // Red Square
	} {
		n, ok := Nearest(c.lat, c.lon)
		if !ok {
			t.Fatal("no list")
		}
		if got := Main(n.Town).Name; got != c.want {
			t.Errorf("%v,%v: %s (nearest %s)", c.lat, c.lon, got, n.Town.Name)
		}
	}
}

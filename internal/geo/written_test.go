package geo

import (
	"fmt"
	"strings"
	"testing"
)

func TestCheckWritten(t *testing.T) {
	sochi := [2]float64{43.5855, 39.7231}
	for _, c := range []struct{ city, country, code, want string }{
		{"Sochi", "Russia", "", "they agree"},
		{"Sochi", "", "RU", "they agree"},
		{"Saint Petersburg", "Russia", "", "one of them is wrong, or the place"},
		{"St. Petersburg", "", "", "one of them is wrong, or the place"}, // a region's name
		{"Paris", "France", "", "not the country of the GPS position (Russia)"},
		{"", "", "fr", "not the country"},
		{"", "Russia", "", "The country written agrees"},
		{"Сочи", "", "", "not in TwinFM's list"},
		{"", "", "", ""},
	} {
		f, args := CheckWritten(sochi[0], sochi[1], c.city, c.country, c.code)
		got := f
		if f != "" {
			got = fmt.Sprintf(f, args...)
		}
		if c.want == "" && got != "" || !strings.Contains(got, c.want) {
			t.Errorf("%+v: %q", c, got)
		}
	}
}

func TestDirection(t *testing.T) {
	for _, c := range []struct {
		lat, lon float64
		want     string
	}{{1, 0, "north"}, {0, 1, "east"}, {-1, 0, "south"}, {0, -1, "west"}, {1, 1, "north-east"}, {-1, -1, "south-west"}} {
		if got := Direction(Bearing(0, 0, c.lat, c.lon)); got != c.want {
			t.Errorf("%v: %s", c, got)
		}
	}
	// 10 km north of Sochi's centre (a degree of latitude is 111 km)
	n, _ := Nearest(43.5855+0.09, 39.7231)
	if !strings.Contains(n.String(), "km to the north") {
		t.Error(n.String())
	}
	// in the list Khimki is at 55.9001, 37.4285 and Moscow at 55.7520,
	// 37.6178: Khimki is north-west of Moscow
	if d := Direction(Bearing(55.7520, 37.6178, 55.9001, 37.4285)); d != "north-west" {
		t.Error(d)
	}
	// south of Khimki's point and east of it
	if n, _ = Nearest(55.8890, 37.4450); n.Town.Name != "Khimki" || n.Dir != "south-east" {
		t.Error(n.String())
	}
	// on the spot: no direction
	if n, _ = Nearest(43.5970, 39.7248); n.Dir != "" || strings.Contains(n.String(), " to the ") {
		t.Error(n.String())
	}
}

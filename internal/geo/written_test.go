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

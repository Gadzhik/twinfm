package geo

import (
	"math"
	"strings"
)

// countryCode is the ISO code of a country named in English as in the
// list (Russia, Germany), or the code itself; "" when not known.
func countryCode(name, code string) string {
	once.Do(load)
	if c := strings.ToUpper(strings.TrimSpace(code)); len(c) == 2 {
		if _, ok := countries[c]; ok {
			return c
		}
	}
	for k, v := range countries {
		if strings.EqualFold(v, strings.TrimSpace(name)) {
			return k
		}
	}
	return ""
}

// CheckWritten compares a place written by name (XMP, IPTC) with the
// GPS position, from the list built into TwinFM: the country by its
// code or English name, the city by its English name, or a region's.
// It gives a format, one of a few fixed ones, and its values, for the
// interface to translate; "" when there is nothing to compare.
func CheckWritten(lat, lon float64, city, country, code string) (string, []any) {
	n, ok := Nearest(lat, lon)
	if !ok {
		return "", nil
	}
	cc := countryCode(country, code)
	if cc != "" && !n.TooFar && cc != n.Town.Code {
		return "The country written (%s) is not the country of the GPS position (%s): one of them is wrong.", []any{countries[cc], n.Town.Country}
	}
	city = strings.TrimSpace(city)
	if city == "" {
		if cc != "" {
			return "The country written agrees with the GPS position.", nil
		}
		return "", nil
	}
	best, found := 0.0, false
	for i := range places {
		p := &places[i]
		if cc != "" && words[p.code] != cc {
			continue
		}
		if strings.EqualFold(p.name, city) || strings.EqualFold(words[p.region], city) {
			if d := Distance(lat, lon, float64(p.lat), float64(p.lon)); !found || d < best {
				best, found = d, true
			}
		}
	}
	switch {
	case !found:
		return "The city written (%s) is not in TwinFM's list (places of 1,000 people or more, by their English names): compare it with the GPS place yourself.", []any{city}
	case best <= 50:
		return "The city written (%s) is %g km from the GPS position: they agree.", []any{city, math.Round(best)}
	}
	return "The city written (%s) is %g km from the GPS position: one of them is wrong, or the place was written for another photo.", []any{city, math.Round(best)}
}

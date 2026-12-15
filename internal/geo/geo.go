// Package geo names the place nearest to a GPS position, from a list of
// the world's towns of 15,000 people or more that is built into TwinFM, so
// that a photo's position never leaves the computer.
//
// The list comes from GeoNames (https://www.geonames.org), licensed under
// Creative Commons Attribution 4.0.
package geo

import (
	"bufio"
	"bytes"
	"compress/gzip"
	_ "embed"
	"fmt"
	"math"
	"strconv"
	"strings"
	"sync"
)

//go:embed places.tsv.gz
var placesGz []byte

//go:embed countries.tsv
var countriesTSV string

// Place is a town; Zone is its IANA time zone, such as Europe/Paris.
type Place struct {
	Name, Region, Country, Zone string
	Code                        string // the country's ISO code, RU
	Lat, Lon                    float64
	People                      int
}

var (
	once      sync.Once
	places    []Place
	countries map[string]string
)

func load() {
	countries = map[string]string{}
	for _, l := range strings.Split(countriesTSV, "\n") {
		l = strings.TrimSuffix(l, "\r") // a Windows checkout may add CR
		if k, v, ok := strings.Cut(l, "\t"); ok {
			countries[k] = v
		}
	}
	zr, err := gzip.NewReader(bytes.NewReader(placesGz))
	if err != nil {
		return
	}
	sc := bufio.NewScanner(zr)
	for sc.Scan() {
		f := strings.Split(sc.Text(), "\t")
		if len(f) < 6 {
			continue
		}
		lat, _ := strconv.ParseFloat(f[3], 64)
		lon, _ := strconv.ParseFloat(f[4], 64)
		n, _ := strconv.Atoi(f[5])
		c := countries[f[1]]
		if c == "" {
			c = f[1]
		}
		p := Place{Name: f[0], Region: f[2], Country: c, Code: f[1], Lat: lat, Lon: lon, People: n}
		if len(f) > 6 {
			p.Zone = f[6]
		}
		places = append(places, p)
	}
}

// Distance is the distance between two positions in kilometres.
func Distance(lat1, lon1, lat2, lon2 float64) float64 {
	const r = 6371.0
	rad := math.Pi / 180
	dlat, dlon := (lat2-lat1)*rad, (lon2-lon1)*rad
	h := math.Sin(dlat/2)*math.Sin(dlat/2) + math.Cos(lat1*rad)*math.Cos(lat2*rad)*math.Sin(dlon/2)*math.Sin(dlon/2)
	return 2 * r * math.Asin(math.Min(1, math.Sqrt(h)))
}

// Near is the answer for one position: the nearest town and, when that one
// is small, the nearest big one (100,000 people or more) within 100 km.
type Near struct {
	Town    Place
	Km      float64
	Dir     string // where the position is from the town: "north-west"; "" under 1 km
	City    *Place
	CityKm  float64
	CityDir string
	TooFar  bool // the nearest town is more than 100 km away: at sea, in the mountains
}

// Nearest finds the places nearest to lat, lon; ok is false when there is
// no list or the position is not one.
func Nearest(lat, lon float64) (Near, bool) {
	once.Do(load)
	if len(places) == 0 || math.IsNaN(lat) || math.IsNaN(lon) || math.Abs(lat) > 90 || math.Abs(lon) > 180 || lat == 0 && lon == 0 {
		return Near{}, false
	}
	var n Near
	best, bestCity := math.Inf(1), math.Inf(1)
	for i := range places {
		p := &places[i]
		// cheap test first: a degree of latitude is 111 km
		if math.Abs(p.Lat-lat) > 2 && best < 200 {
			continue
		}
		d := Distance(lat, lon, p.Lat, p.Lon)
		if d < best {
			best, n.Town = d, *p
		}
		if p.People >= 100000 && d < bestCity {
			bestCity, n.City = d, p
		}
	}
	n.Km = best
	n.TooFar = best > 100
	if best >= 1 {
		n.Dir = Direction(Bearing(n.Town.Lat, n.Town.Lon, lat, lon))
	}
	if n.City != nil && (bestCity > 100 || n.City.Name == n.Town.Name && n.City.Country == n.Town.Country) {
		n.City = nil
	} else if n.City != nil {
		n.CityKm = bestCity
		if bestCity >= 1 {
			n.CityDir = Direction(Bearing(n.City.Lat, n.City.Lon, lat, lon))
		}
	}
	return n, true
}

// Zone is the IANA time zone of the town nearest to lat, lon, or "" when
// there is none within 300 km (at sea, in a desert): zones follow borders,
// so a far town's zone may be another country's.
func Zone(lat, lon float64) string {
	if n, ok := Nearest(lat, lon); ok && n.Km <= 300 {
		return n.Town.Zone
	}
	return ""
}

// String says it in English, for a model and for the EXIF view:
// "Khimki, Moscow Oblast, Russia (3 km); the nearest big city: Moscow (19 km)".
func (n Near) String() string {
	t := n.Town.Name
	if n.Town.Region != "" && n.Town.Region != n.Town.Name {
		t += ", " + n.Town.Region
	}
	t += ", " + n.Town.Country
	s := fmt.Sprintf("%s (%s)", t, kmDir(n.Km, n.Dir))
	if n.TooFar {
		s = "far from towns; the nearest: " + s
	}
	if n.City != nil {
		s += fmt.Sprintf("; the nearest big city: %s (%s)", n.City.Name, kmDir(n.CityKm, n.CityDir))
	}
	return s
}

func kmDir(d float64, dir string) string {
	if dir == "" {
		return km(d)
	}
	return km(d) + " to the " + dir
}

// Bearing is the direction from the first point to the second, in
// degrees from north clockwise.
func Bearing(lat1, lon1, lat2, lon2 float64) float64 {
	r := math.Pi / 180
	y := math.Sin((lon2-lon1)*r) * math.Cos(lat2*r)
	x := math.Cos(lat1*r)*math.Sin(lat2*r) - math.Sin(lat1*r)*math.Cos(lat2*r)*math.Cos((lon2-lon1)*r)
	return math.Mod(math.Atan2(y, x)/r+360, 360)
}

// Direction names a bearing by the eight points of the compass.
func Direction(az float64) string {
	names := []string{"north", "north-east", "east", "south-east", "south", "south-west", "west", "north-west"}
	return names[int(math.Mod(az+22.5+360, 360)/45)%8]
}

func km(d float64) string {
	if d < 1 {
		return "under 1 km"
	}
	return fmt.Sprintf("%.0f km", d)
}

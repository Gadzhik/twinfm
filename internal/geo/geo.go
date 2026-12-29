// Package geo names the place nearest to a GPS position, from a list of
// the world's towns, villages and city districts of 1,000 people or more
// (GeoNames' cities1000, made by gen/main.go) built into TwinFM, so that
// a photo's position never leaves the computer.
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
	"sort"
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

// rec is a place as kept in memory: 172,000 of them, so small (the
// position in float32 is good to a metre; the region, the country, its
// code and the zone are numbers into words)
type rec struct {
	name                        string
	lat, lon                    float32
	people                      int32
	region, country, code, zone uint16
}

var (
	once      sync.Once
	places    []rec // by latitude
	words     []string
	countries map[string]string
)

func (r *rec) place() Place {
	return Place{Name: r.name, Region: words[r.region], Country: words[r.country], Code: words[r.code], Zone: words[r.zone],
		Lat: float64(r.lat), Lon: float64(r.lon), People: int(r.people)}
}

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
	index := map[string]uint16{}
	word := func(s string) uint16 {
		if i, ok := index[s]; ok {
			return i
		}
		words = append(words, strings.Clone(s))
		index[s] = uint16(len(words) - 1)
		return index[s]
	}
	word("")
	places = make([]rec, 0, 240000)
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
		r := rec{name: strings.Clone(f[0]), lat: float32(lat), lon: float32(lon), people: int32(n), region: word(f[2]), country: word(c), code: word(f[1])}
		if len(f) > 6 {
			r.zone = word(f[6])
		}
		places = append(places, r)
	}
	if len(words) > math.MaxUint16 {
		places = nil // more words than the numbers hold: no list rather than wrong names
		return
	}
	sort.Slice(places, func(i, j int) bool { return places[i].lat < places[j].lat })
}

// band is the places within dlat degrees of latitude of lat.
func band(lat, dlat float64) []rec {
	lo := sort.Search(len(places), func(i int) bool { return float64(places[i].lat) >= lat-dlat })
	hi := sort.Search(len(places), func(i int) bool { return float64(places[i].lat) > lat+dlat })
	return places[lo:hi]
}

// Main is the city p is a part of: the biggest place of the same region
// and country whose reach takes p in, else p itself. The list has city
// districts too ("Paris 16 Passy", 159,000 people), and nothing marks
// them as such; a city's reach grows with the square root of its people
// (Paris's 2.1 million reach 7 km from its centre, Moscow's 13 million
// 18 km), so a district of Paris is Paris, while Boulogne-Billancourt
// (8 km), Khimki (another region) and Jersey City (another state) stay
// themselves.
func Main(p Place) Place {
	once.Do(load)
	best := p
	for _, q := range band(p.Lat, 0.5) {
		if int(q.people) <= best.People || q.people < 100000 {
			continue
		}
		if words[q.country] != p.Country || words[q.region] != p.Region {
			continue
		}
		reach := math.Sqrt(float64(q.people)) / 200
		if Distance(p.Lat, p.Lon, float64(q.lat), float64(q.lon)) <= reach {
			best = q.place()
		}
	}
	return best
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
	var town, city *rec
	look := func(rs []rec) {
		for i := range rs {
			p := &rs[i]
			d := Distance(lat, lon, float64(p.lat), float64(p.lon))
			if d < best {
				best, town = d, p
			}
			if p.people >= 100000 && d < bestCity {
				bestCity, city = d, p
			}
		}
	}
	// a degree of latitude is 111 km: the big city counts within 100 km,
	// and a town nearer than 111 km is in the band; else all of them
	look(band(lat, 1))
	if best > 111 {
		best, bestCity = math.Inf(1), math.Inf(1)
		look(places)
	}
	n.Town = town.place()
	if p, km, ok := nearestDetail(lat, lon); ok && km < best {
		n.Town, best = p, km // a nearer place from a downloaded list
	}
	if city != nil {
		c := city.place()
		n.City = &c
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

// Find gives the places of the built-in list with this name (English, as
// GeoNames has it; case ignored), the most people first. "Name, XX" or
// "Name, Country" keeps those of that country.
func Find(name string) []Place {
	once.Do(load)
	name = strings.TrimSpace(name)
	country := ""
	if i := strings.LastIndex(name, ","); i > 0 {
		name, country = strings.TrimSpace(name[:i]), strings.TrimSpace(name[i+1:])
	}
	if name == "" {
		return nil
	}
	var out []Place
	for i := range places {
		r := &places[i]
		if !strings.EqualFold(r.name, name) {
			continue
		}
		if country != "" && !strings.EqualFold(words[r.code], country) && !strings.EqualFold(words[r.country], country) {
			continue
		}
		out = append(out, r.place())
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].People > out[j].People })
	return out
}

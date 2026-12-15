package pics

import (
	"encoding/binary"
	"html"
	"regexp"
	"strings"
	"unicode/utf8"
)

// Written is a place a program or a person wrote into the picture by
// name, in XMP or IPTC (Lightroom, Photoshop, photo libraries, news
// agencies): not measured like the GPS, and it can be anything.
type Written struct {
	Sublocation, City, State, Country, CountryCode string
	Source                                         string // "XMP", "IPTC" or "XMP, IPTC"
}

// Empty is true when no part of the place is written.
func (w *Written) Empty() bool {
	return w == nil || w.Sublocation+w.City+w.State+w.Country+w.CountryCode == ""
}

// String is the place on one line, the smallest part first.
func (w *Written) String() string {
	var ps []string
	for _, s := range []string{w.Sublocation, w.City, w.State, w.Country} {
		if s != "" && !contains(ps, s) {
			ps = append(ps, s)
		}
	}
	if w.CountryCode != "" && w.Country == "" {
		ps = append(ps, w.CountryCode)
	}
	return strings.Join(ps, ", ")
}

func contains(ss []string, s string) bool {
	for _, x := range ss {
		if strings.EqualFold(x, s) {
			return true
		}
	}
	return false
}

// fill sets what w lacks from o.
func (w *Written) fill(o Written) {
	set := func(a *string, b string) {
		if *a == "" {
			*a = b
		}
	}
	set(&w.Sublocation, o.Sublocation)
	set(&w.City, o.City)
	set(&w.State, o.State)
	set(&w.Country, o.Country)
	set(&w.CountryCode, o.CountryCode)
}

var xmpLocCreated = regexp.MustCompile(`(?s)<Iptc4xmpExt:LocationCreated\b.*?</Iptc4xmpExt:LocationCreated>`)

// xmpValue is a property's value written as an element or an attribute.
func xmpValue(s, name string) string {
	q := regexp.QuoteMeta(name)
	if m := regexp.MustCompile(`(?s)<` + q + `>([^<]*)</` + q + `>`).FindStringSubmatch(s); m != nil {
		return clean(html.UnescapeString(m[1]))
	}
	if m := regexp.MustCompile(`\s` + q + `="([^"]*)"`).FindStringSubmatch(s); m != nil {
		return clean(html.UnescapeString(m[1]))
	}
	return ""
}

func clean(s string) string { return strings.Join(strings.Fields(s), " ") }

// xmpPlace reads the place from an XMP packet: Photoshop's and IPTC
// Core's properties, else IPTC Extension's LocationCreated (where the
// camera was; LocationShown, what the picture shows, is left out).
func xmpPlace(x string) Written {
	w := Written{
		Sublocation: xmpValue(x, "Iptc4xmpCore:Location"),
		City:        xmpValue(x, "photoshop:City"),
		State:       xmpValue(x, "photoshop:State"),
		Country:     xmpValue(x, "photoshop:Country"),
		CountryCode: xmpValue(x, "Iptc4xmpCore:CountryCode"),
	}
	if lc := xmpLocCreated.FindString(x); lc != "" {
		w.fill(Written{
			Sublocation: xmpValue(lc, "Iptc4xmpExt:Sublocation"),
			City:        xmpValue(lc, "Iptc4xmpExt:City"),
			State:       xmpValue(lc, "Iptc4xmpExt:ProvinceState"),
			Country:     xmpValue(lc, "Iptc4xmpExt:CountryName"),
			CountryCode: xmpValue(lc, "Iptc4xmpExt:CountryCode"),
		})
	}
	return w
}

// iptcPlace reads the place from Photoshop's APP13 resources: the IPTC
// data (resource 0x0404), record 2: 92 sub-location, 90 city, 95
// province or state, 101 country, 100 country code (numbers as in
// ExifTool's IPTC.pm).
func iptcPlace(seg []byte) Written {
	var w Written
	const head = "Photoshop 3.0\x00"
	if len(seg) < len(head) || string(seg[:len(head)]) != head {
		return w
	}
	b := seg[len(head):]
	for len(b) >= 12 && string(b[:4]) == "8BIM" {
		id := binary.BigEndian.Uint16(b[4:])
		nl := int(b[6]) + 1 // the Pascal name, its length byte too, made even
		if nl%2 == 1 {
			nl++
		}
		o := 6 + nl
		if o+4 > len(b) {
			return w
		}
		size := int(binary.BigEndian.Uint32(b[o:]))
		o += 4
		if size < 0 || o+size > len(b) {
			return w
		}
		if id == 0x0404 {
			return iim(b[o : o+size])
		}
		if size%2 == 1 {
			size++
		}
		if o+size > len(b) {
			return w
		}
		b = b[o+size:]
	}
	return w
}

func iim(b []byte) Written {
	var w Written
	for len(b) >= 5 && b[0] == 0x1C {
		rec, ds := b[1], b[2]
		n := int(binary.BigEndian.Uint16(b[3:]))
		if n&0x8000 != 0 || 5+n > len(b) { // the long form: not for these
			return w
		}
		v := b[5 : 5+n]
		b = b[5+n:]
		if rec != 2 {
			continue
		}
		s := iimText(v)
		switch ds {
		case 92:
			w.Sublocation = s
		case 90:
			w.City = s
		case 95:
			w.State = s
		case 101:
			w.Country = s
		case 100:
			w.CountryCode = s
		}
	}
	return w
}

// iimText is UTF-8 when it is valid UTF-8, else Latin-1, the most
// common of the older programs' sets.
func iimText(v []byte) string {
	if utf8.Valid(v) {
		return clean(string(v))
	}
	r := make([]rune, len(v))
	for i, c := range v {
		r[i] = rune(c)
	}
	return clean(string(r))
}

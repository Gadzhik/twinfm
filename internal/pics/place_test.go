package pics_test

import (
	"bytes"
	"encoding/binary"
	"strings"
	"testing"

	"twinfm/internal/pics"
	"twinfm/internal/pics/picstest"
)

func segment(marker byte, body []byte) []byte {
	s := []byte{0xFF, marker, 0, 0}
	binary.BigEndian.PutUint16(s[2:], uint16(len(body)+2))
	return append(s, body...)
}

// withSegments puts segments after the JPEG's start, as programs do.
func withSegments(j []byte, segs ...[]byte) []byte {
	out := append([]byte{}, j[:2]...)
	for _, s := range segs {
		out = append(out, s...)
	}
	return append(out, j[2:]...)
}

func iptc(sets map[byte]string) []byte {
	var iim []byte
	for _, ds := range []byte{90, 92, 95, 100, 101} {
		if v, ok := sets[ds]; ok {
			iim = append(iim, 0x1C, 2, ds, byte(len(v)>>8), byte(len(v)))
			iim = append(iim, v...)
		}
	}
	b := []byte("Photoshop 3.0\x00")
	// a resource before it, with a name, to step over
	b = append(b, "8BIM"...)
	b = append(b, 0x04, 0x25, 3, 'a', 'b', 'c', 0, 0, 0, 3, 1, 2, 3, 0)
	b = append(b, "8BIM"...)
	b = append(b, 0x04, 0x04, 0, 0)
	b = binary.BigEndian.AppendUint32(b, uint32(len(iim)))
	return append(b, iim...)
}

func TestWrittenPlace(t *testing.T) {
	plain := picstest.JPEG(nil, picstest.Photo{Make: "X", Model: "Y"})
	// XMP as Lightroom writes it: attributes; and LocationCreated
	xmp := []byte("http://ns.adobe.com/xap/1.0/\x00<x:xmpmeta><rdf:RDF><rdf:Description photoshop:City=\"Sochi\" photoshop:Country=\"Russia\" Iptc4xmpCore:Location=\"Riviera &amp; park\"></rdf:Description>" +
		"<Iptc4xmpExt:LocationCreated><rdf:Bag><rdf:li><Iptc4xmpExt:ProvinceState>Krasnodar Krai</Iptc4xmpExt:ProvinceState><Iptc4xmpExt:CountryCode>RU</Iptc4xmpExt:CountryCode></rdf:li></rdf:Bag></Iptc4xmpExt:LocationCreated></rdf:RDF></x:xmpmeta>")
	e, err := pics.ReadExif(bytes.NewReader(withSegments(plain, segment(0xE1, xmp))))
	if err != nil {
		t.Fatal(err)
	}
	if e.Place == nil || e.Place.String() != "Riviera & park, Sochi, Krasnodar Krai, Russia" || e.Place.CountryCode != "RU" || e.Place.Source != "XMP" {
		t.Fatalf("%+v", e.Place)
	}
	if ls := strings.Join(e.Lines(), "\n"); !strings.Contains(ls, "Place written (XMP): Riviera & park, Sochi") || !strings.Contains(ls, "Camera: X Y") {
		t.Error(ls)
	}
	// IPTC only, no EXIF at all, Latin-1 text: still read
	noExif := withSegments([]byte{0xFF, 0xD8, 0xFF, 0xD9}, segment(0xED, iptc(map[byte]string{90: "M\xfcnchen", 101: "Germany"})))
	e, err = pics.ReadExif(bytes.NewReader(noExif))
	if err != nil {
		t.Fatal(err)
	}
	if e.Place.String() != "München, Germany" || e.Place.Source != "IPTC" {
		t.Errorf("%+v", e.Place)
	}
	// both: XMP first, IPTC fills the gaps
	e, _ = pics.ReadExif(bytes.NewReader(withSegments(plain, segment(0xED, iptc(map[byte]string{90: "Adler", 92: "Airport"})), segment(0xE1, xmp))))
	if e.Place.City != "Sochi" || e.Place.Sublocation != "Riviera & park" || e.Place.Source != "XMP, IPTC" {
		t.Errorf("%+v", e.Place)
	}
	// nothing written: no place, and a JPEG with nothing is no EXIF
	if e, _ = pics.ReadExif(bytes.NewReader(plain)); e.Place != nil {
		t.Errorf("%+v", e.Place)
	}
	if _, err := pics.ReadExif(bytes.NewReader([]byte{0xFF, 0xD8, 0xFF, 0xD9})); err != pics.ErrNoExif {
		t.Error(err)
	}
}

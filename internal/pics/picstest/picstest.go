// Package picstest makes JPEG photos with EXIF data for tests.
package picstest

import (
	"bytes"
	"encoding/binary"
	"image"
	"image/jpeg"
	"math"
	"time"
)

type entry struct {
	id, typ int
	data    []byte
	count   int
}

func asc(id int, s string) entry { b := append([]byte(s), 0); return entry{id, 2, b, len(b)} }
func long(id, v int) entry {
	b := make([]byte, 4)
	binary.LittleEndian.PutUint32(b, uint32(v))
	return entry{id, 4, b, 1}
}
func byte1(id, v int) entry { return entry{id, 1, []byte{byte(v)}, 1} }
func rats(id int, v ...[2]int) entry {
	var b []byte
	for _, r := range v {
		b = binary.LittleEndian.AppendUint32(b, uint32(r[0]))
		b = binary.LittleEndian.AppendUint32(b, uint32(r[1]))
	}
	return entry{id, 5, b, len(v)}
}

func ifd(off int, es []entry) []byte {
	dataOff := off + 2 + 12*len(es) + 4
	var head, data []byte
	head = binary.LittleEndian.AppendUint16(head, uint16(len(es)))
	for _, e := range es {
		head = binary.LittleEndian.AppendUint16(head, uint16(e.id))
		head = binary.LittleEndian.AppendUint16(head, uint16(e.typ))
		head = binary.LittleEndian.AppendUint32(head, uint32(e.count))
		if len(e.data) <= 4 {
			head = append(head, append(append([]byte{}, e.data...), make([]byte, 4-len(e.data))...)...)
		} else {
			head = binary.LittleEndian.AppendUint32(head, uint32(dataOff+len(data)))
			data = append(data, e.data...)
			if len(data)%2 == 1 {
				data = append(data, 0)
			}
		}
	}
	head = binary.LittleEndian.AppendUint32(head, 0)
	return append(head, data...)
}

func dms(v float64) [][2]int {
	v = math.Abs(v)
	d := math.Floor(v)
	m := math.Floor((v - d) * 60)
	s := ((v-d)*60 - m) * 60
	return [][2]int{{int(d), 1}, {int(m), 1}, {int(math.Round(s * 100)), 100}}
}

// Photo is what Photo writes.
type Photo struct {
	Make, Model string
	Taken       time.Time
	Saved       time.Time // DateTime, when a program saved it; zero: none
	Lat, Lon    float64
	GPS         bool
	// more GPS, written when set: height (negative: below the sea),
	// which way the camera faced and from which north ("T", "M"), how
	// far off the fix may be (m), the fix's time (UTC)
	Altitude  *float64
	Facing    *float64
	FacingRef string
	GPSError  float64
	GPSTime   time.Time
	Offset    string // OffsetTimeOriginal, "+03:00"
	// NoRef writes the GPS position with empty references, as a phone
	// with its location off may (zeros, no N/S, E/W)
	NoRef bool
}

// JPEG adds p's EXIF to a JPEG of img (a grey picture when nil).
func JPEG(img image.Image, p Photo) []byte {
	if img == nil {
		g := image.NewRGBA(image.Rect(0, 0, 64, 48))
		for i := range g.Pix {
			g.Pix[i] = 128
		}
		img = g
	}
	const exifOff, gpsOff = 400, 600
	es := []entry{asc(0x010F, p.Make), asc(0x0110, p.Model), long(0x8769, exifOff)}
	if p.GPS {
		es = append(es, long(0x8825, gpsOff))
	}
	if !p.Saved.IsZero() {
		es = append(es, asc(0x0132, p.Saved.Format("2006:01:02 15:04:05")))
	}
	ifd0 := ifd(8, es)
	var sub []entry
	if !p.Taken.IsZero() {
		sub = append(sub, asc(0x9003, p.Taken.Format("2006:01:02 15:04:05")))
	}
	if p.Offset != "" {
		sub = append(sub, asc(0x9011, p.Offset))
	}
	exif := ifd(exifOff, sub)
	ns, ew := "N", "E"
	if p.Lat < 0 {
		ns = "S"
	}
	if p.Lon < 0 {
		ew = "W"
	}
	if p.NoRef {
		ns, ew = "", ""
	}
	ges := []entry{asc(1, ns), rats(2, dms(p.Lat)...), asc(3, ew), rats(4, dms(p.Lon)...)}
	if p.Altitude != nil {
		ref := 0
		if *p.Altitude < 0 {
			ref = 1
		}
		ges = append(ges, byte1(5, ref), rats(6, [2]int{int(math.Round(math.Abs(*p.Altitude) * 10)), 10}))
	}
	if !p.GPSTime.IsZero() {
		u := p.GPSTime.UTC()
		ges = append(ges, rats(7, [2]int{u.Hour(), 1}, [2]int{u.Minute(), 1}, [2]int{u.Second(), 1}))
	}
	if p.Facing != nil {
		if p.FacingRef != "" {
			ges = append(ges, asc(0x10, p.FacingRef))
		}
		ges = append(ges, rats(0x11, [2]int{int(math.Round(*p.Facing * 100)), 100}))
	}
	if !p.GPSTime.IsZero() {
		ges = append(ges, asc(0x1D, p.GPSTime.UTC().Format("2006:01:02")))
	}
	if p.GPSError > 0 {
		ges = append(ges, rats(0x1F, [2]int{int(math.Round(p.GPSError * 10)), 10}))
	}
	gps := ifd(gpsOff, ges)
	tf := make([]byte, 1200)
	copy(tf, []byte("II*\x00\x08\x00\x00\x00"))
	copy(tf[8:], ifd0)
	copy(tf[exifOff:], exif)
	if p.GPS {
		copy(tf[gpsOff:], gps)
	}
	app1 := append([]byte("Exif\x00\x00"), tf...)
	var jb bytes.Buffer
	jpeg.Encode(&jb, img, &jpeg.Options{Quality: 90})
	j := jb.Bytes()
	seg := []byte{0xFF, 0xE1, 0, 0}
	binary.BigEndian.PutUint16(seg[2:], uint16(len(app1)+2))
	return append(append(append([]byte{}, j[:2]...), append(seg, app1...)...), j[2:]...)
}

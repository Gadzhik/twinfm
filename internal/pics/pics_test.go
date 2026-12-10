package pics

import (
	"bytes"
	"encoding/binary"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"strings"
	"testing"
)

// tiffBuilder writes a little-endian TIFF with IFDs for tests.
type entry struct {
	id, typ int
	data    []byte // the value's bytes
	count   int
}

func asc(id int, s string) entry { b := append([]byte(s), 0); return entry{id, 2, b, len(b)} }
func short(id, v int) entry {
	b := make([]byte, 2)
	binary.LittleEndian.PutUint16(b, uint16(v))
	return entry{id, 3, b, 1}
}
func long(id, v int) entry {
	b := make([]byte, 4)
	binary.LittleEndian.PutUint32(b, uint32(v))
	return entry{id, 4, b, 1}
}
func rats(id int, v ...[2]int) entry {
	var b []byte
	for _, r := range v {
		b = binary.LittleEndian.AppendUint32(b, uint32(r[0]))
		b = binary.LittleEndian.AppendUint32(b, uint32(r[1]))
	}
	return entry{id, 5, b, len(v)}
}

// ifdBytes lays out an IFD at offset off; ptrs are filled with offsets of
// later IFDs by the caller.
func ifdBytes(off int, es []entry) []byte {
	n := len(es)
	dataOff := off + 2 + 12*n + 4
	var head, data []byte
	head = binary.LittleEndian.AppendUint16(head, uint16(n))
	for _, e := range es {
		head = binary.LittleEndian.AppendUint16(head, uint16(e.id))
		head = binary.LittleEndian.AppendUint16(head, uint16(e.typ))
		head = binary.LittleEndian.AppendUint32(head, uint32(e.count))
		if len(e.data) <= 4 {
			v := append(append([]byte{}, e.data...), make([]byte, 4-len(e.data))...)
			head = append(head, v...)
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

func testExifJPEG(t *testing.T, w, h int) []byte {
	// IFD0 at 8; the sub-IFDs after it at fixed offsets
	const exifOff, gpsOff = 400, 600
	ifd0 := ifdBytes(8, []entry{asc(0x010F, "Canon"), asc(0x0110, "Canon EOS R6"), short(0x0112, 6), long(0x8769, exifOff), long(0x8825, gpsOff)})
	exif := ifdBytes(exifOff, []entry{rats(0x829A, [2]int{1, 125}), rats(0x829D, [2]int{28, 10}), short(0x8827, 200),
		asc(0x9003, "2024:05:01 14:30:00"), rats(0x920A, [2]int{50, 1})})
	gps := ifdBytes(gpsOff, []entry{asc(1, "N"), rats(2, [2]int{55, 1}, [2]int{45, 1}, [2]int{0, 1}), asc(3, "W"), rats(4, [2]int{37, 1}, [2]int{30, 1}, [2]int{0, 1})})
	tf := make([]byte, 800)
	copy(tf, []byte("II*\x00\x08\x00\x00\x00"))
	copy(tf[8:], ifd0)
	copy(tf[exifOff:], exif)
	copy(tf[gpsOff:], gps)
	app1 := append([]byte("Exif\x00\x00"), tf...)
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	var jb bytes.Buffer
	if err := jpeg.Encode(&jb, img, nil); err != nil {
		t.Fatal(err)
	}
	j := jb.Bytes()
	seg := []byte{0xFF, 0xE1, 0, 0}
	binary.BigEndian.PutUint16(seg[2:], uint16(len(app1)+2))
	return append(append(append([]byte{}, j[:2]...), append(seg, app1...)...), j[2:]...)
}

func TestExif(t *testing.T) {
	e, err := ReadExif(bytes.NewReader(testExifJPEG(t, 8, 4)))
	if err != nil {
		t.Fatal(err)
	}
	if e.Make != "Canon" || e.Model != "Canon EOS R6" || e.Orientation != 6 || e.Exposure != "1/125 s" || e.FNumber != 2.8 || e.ISO != 200 || e.FocalLength != 50 {
		t.Fatalf("%+v", e)
	}
	if e.Taken.Format("2006-01-02 15:04") != "2024-05-01 14:30" || !e.HasGPS || e.Lat != 55.75 || e.Lon != -37.5 {
		t.Fatalf("date/gps %+v", e)
	}
	got := strings.Join(e.Lines(), "\n")
	for _, want := range []string{"Camera: Canon EOS R6", "Exposure: 1/125 s, f/2.8, ISO 200, 50 mm", "GPS: 55.750000, -37.500000", "Orientation: 6"} {
		if !strings.Contains(got, want) {
			t.Errorf("lines lack %q:\n%s", want, got)
		}
	}
	var pb bytes.Buffer
	png.Encode(&pb, image.NewRGBA(image.Rect(0, 0, 1, 1)))
	if _, err := ReadExif(&pb); err != ErrNoExif {
		t.Errorf("png: %v", err)
	}
}

func TestOrient(t *testing.T) {
	img := image.NewNRGBA(image.Rect(0, 0, 4, 2))
	red := color.NRGBA{255, 0, 0, 255}
	img.SetNRGBA(0, 0, red)
	cases := map[int][3]int{2: {4, 3, 0}, 3: {4, 3, 1}, 4: {4, 0, 1}, 5: {2, 0, 0}, 6: {2, 1, 0}, 7: {2, 1, 3}, 8: {2, 0, 3}} // width, x, y of red
	for o, c := range cases {
		r := Orient(img, o).(*image.NRGBA)
		if r.Bounds().Dx() != c[0] || r.NRGBAAt(c[1], c[2]) != red {
			t.Errorf("orientation %d: %v, red at %v? %v", o, r.Bounds(), c, r.NRGBAAt(c[1], c[2]))
		}
	}
}

func TestConvert(t *testing.T) {
	src := testExifJPEG(t, 800, 400) // orientation 6: shown 400 × 800
	r, err := Convert(bytes.NewReader(src), Options{MaxW: 200, MaxH: 200, AutoOrient: true})
	if err != nil {
		t.Fatal(err)
	}
	if r.Ext != "jpg" || r.Width != 100 || r.Height != 200 {
		t.Fatalf("%s %d×%d", r.Ext, r.Width, r.Height)
	}
	if _, err := ReadExif(bytes.NewReader(r.Data)); err != ErrNoExif {
		t.Error("EXIF (and GPS) kept")
	}
	// to PNG, turned, never enlarged
	r, err = Convert(bytes.NewReader(src), Options{MaxW: 5000, Format: "png", Rotate: 90})
	if err != nil {
		t.Fatal(err)
	}
	if im, err := png.Decode(bytes.NewReader(r.Data)); err != nil || im.Bounds().Dx() != 400 || im.Bounds().Dy() != 800 {
		t.Fatalf("png %v %v", im.Bounds(), err)
	}
	// transparent PNG to JPEG: white, not black
	tp := image.NewNRGBA(image.Rect(0, 0, 2, 2))
	var pb bytes.Buffer
	png.Encode(&pb, tp)
	r, err = Convert(&pb, Options{Format: "jpg"})
	if err != nil {
		t.Fatal(err)
	}
	im, _ := jpeg.Decode(bytes.NewReader(r.Data))
	if c := color.GrayModel.Convert(im.At(0, 0)).(color.Gray); c.Y < 240 {
		t.Errorf("transparent became %v", c)
	}
	if !IsPicture("a.JPEG") || IsPicture("a.txt") {
		t.Error("IsPicture")
	}
}

package pics

import (
	"bytes"
	"encoding/binary"
	"hash/crc32"
	"image"
	"image/jpeg"
	"image/png"
	"testing"
)

// A cleaned JPEG has no place and no camera, keeps its orientation and
// its picture bit for bit.
func TestStripJPEG(t *testing.T) {
	in := testExifJPEG(t, 8, 4)
	in = append(in[:2], append([]byte{0xFF, 0xFE, 0, 7, 'h', 'e', 'l', 'l', 'o'}, in[2:]...)...) // a comment
	var out bytes.Buffer
	if err := Strip(bytes.NewReader(in), &out); err != nil {
		t.Fatal(err)
	}
	e, err := ReadExif(bytes.NewReader(out.Bytes()))
	if err != nil {
		t.Fatal(err)
	}
	if e.HasGPS || e.Make != "" || e.Model != "" || !e.Taken.IsZero() || e.Orientation != 6 {
		t.Errorf("left: %+v", e)
	}
	if bytes.Contains(out.Bytes(), []byte("Canon")) || bytes.Contains(out.Bytes(), []byte("hello")) {
		t.Error("the camera or the comment is still there")
	}
	a, err1 := jpeg.Decode(bytes.NewReader(in))
	b, err2 := jpeg.Decode(bytes.NewReader(out.Bytes()))
	if err1 != nil || err2 != nil || !sameImage(a, b) {
		t.Errorf("the picture changed: %v %v", err1, err2)
	}
	if err := Strip(bytes.NewReader([]byte("GIF89a....")), &out); err != ErrCannotStrip {
		t.Error(err)
	}
}

func TestStripPNG(t *testing.T) {
	img := image.NewRGBA(image.Rect(0, 0, 3, 2))
	img.Pix[0] = 200
	var pb bytes.Buffer
	png.Encode(&pb, img)
	raw := pb.Bytes()
	chunk := func(typ string, data []byte) []byte {
		c := make([]byte, 8)
		binary.BigEndian.PutUint32(c, uint32(len(data)))
		copy(c[4:], typ)
		c = append(c, data...)
		crc := crc32.ChecksumIEEE(append([]byte(typ), data...))
		return binary.BigEndian.AppendUint32(c, crc)
	}
	ihdrEnd := 8 + 8 + 13 + 4
	in := append(append(append([]byte{}, raw[:ihdrEnd]...), chunk("tEXt", []byte("Author\x00Jane Example"))...), raw[ihdrEnd:]...)
	if _, err := png.Decode(bytes.NewReader(in)); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	if err := Strip(bytes.NewReader(in), &out); err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(out.Bytes(), []byte("Jane")) || !bytes.Equal(out.Bytes(), raw) {
		t.Error("the text is left, or more than it was removed")
	}
}

func TestPrivate(t *testing.T) {
	e := &Exif{HasGPS: true, Lat: 1.5, Lon: 2, Serial: "123", Owner: "Jane Example"}
	if got := e.Private(); len(got) != 3 || got[0] != "place (GPS): 1.50000, 2.00000" || got[1] != "camera serial number: 123" || got[2] != "camera owner: Jane Example" {
		t.Error(got)
	}
}

func sameImage(a, b image.Image) bool {
	if a.Bounds() != b.Bounds() {
		return false
	}
	for y := a.Bounds().Min.Y; y < a.Bounds().Max.Y; y++ {
		for x := a.Bounds().Min.X; x < a.Bounds().Max.X; x++ {
			if a.At(x, y) != b.At(x, y) {
				return false
			}
		}
	}
	return true
}

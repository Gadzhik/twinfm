package pics

import (
	"bytes"
	"encoding/binary"
	"image"
	"image/color"
	"image/jpeg"
	"strings"
	"testing"
)

// segment is a JPEG marker segment.
func segment(marker byte, body []byte) []byte {
	b := []byte{0xFF, marker, 0, 0}
	binary.BigEndian.PutUint16(b[2:], uint16(len(body)+2))
	return append(b, body...)
}

// withSegments puts segs after a JPEG's SOI.
func withSegments(jpg []byte, segs ...[]byte) []byte {
	out := append([]byte{}, jpg[:2]...)
	for _, s := range segs {
		out = append(out, s...)
	}
	return append(out, jpg[2:]...)
}

func encode(img image.Image) []byte {
	var b bytes.Buffer
	jpeg.Encode(&b, img, &jpeg.Options{Quality: 90})
	return b.Bytes()
}

// scene: a picture with something in it (left dark, a bright square)
func scene(w, h int, mirror bool) image.Image {
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			v := uint8(40 + 180*x/w)
			if x > w/2 && x < w*3/4 && y > h/4 && y < h/2 {
				v = 250
			}
			if mirror {
				img.Set(w-1-x, y, color.RGBA{v, v, v, 255})
			} else {
				img.Set(x, y, color.RGBA{v, v, v, 255})
			}
		}
	}
	return img
}

// exifWithThumb is an APP1 EXIF segment with no IFD0 entries and an IFD1
// that holds thumb.
func exifWithThumb(thumb []byte) []byte {
	le := binary.LittleEndian
	t := []byte("II*\x00")
	t = le.AppendUint32(t, 8)
	t = le.AppendUint16(t, 0)  // IFD0: no entries
	t = le.AppendUint32(t, 14) // next: IFD1
	t = le.AppendUint16(t, 2)
	off := 14 + 2 + 24 + 4
	t = le.AppendUint16(t, 0x0201)
	t = le.AppendUint16(t, 4)
	t = le.AppendUint32(t, 1)
	t = le.AppendUint32(t, uint32(off))
	t = le.AppendUint16(t, 0x0202)
	t = le.AppendUint16(t, 4)
	t = le.AppendUint32(t, 1)
	t = le.AppendUint32(t, uint32(len(thumb)))
	t = le.AppendUint32(t, 0)
	t = append(t, thumb...)
	return segment(0xE1, append([]byte("Exif\x00\x00"), t...))
}

func TestThumbCheck(t *testing.T) {
	thumb := encode(scene(160, 120, false))
	same := withSegments(encode(scene(800, 600, false)), exifWithThumb(thumb))
	if s := thumbCheck(same); s != "" {
		t.Errorf("the same picture: %q", s)
	}
	if s := thumbCheck(withSegments(encode(scene(800, 600, true)), exifWithThumb(thumb))); !strings.Contains(s, "something else") {
		t.Errorf("mirrored: %q", s)
	}
	if s := thumbCheck(withSegments(encode(scene(600, 600, false)), exifWithThumb(thumb))); !strings.Contains(s, "another shape") {
		t.Errorf("cropped square: %q", s)
	}
	// a camera's 4:3 thumbnail of a 3:2 photo, black bars above and below
	bars := image.NewRGBA(image.Rect(0, 0, 160, 120))
	draw := scene(160, 106, false)
	for y := 0; y < 106; y++ {
		for x := 0; x < 160; x++ {
			bars.Set(x, y+7, draw.At(x, y))
		}
	}
	if s := thumbCheck(withSegments(encode(scene(900, 600, false)), exifWithThumb(encode(bars)))); s != "" {
		t.Errorf("black bars: %q", s)
	}
	if s := thumbCheck(encode(scene(80, 60, false))); s != "" {
		t.Errorf("no thumbnail: %q", s)
	}
}

func TestXMPAndC2PASigns(t *testing.T) {
	xmp := `<x:xmpmeta xmlns:x="adobe:ns:meta/"><rdf:RDF><rdf:Description xmp:CreatorTool="NIKON Z 9 Ver.1.0" Iptc4xmpExt:DigitalSourceType="http://cv.iptc.org/newscodes/digitalsourcetype/trainedAlgorithmicMedia">` +
		`<xmpMM:History><rdf:Seq><rdf:li stEvt:action="saved" stEvt:softwareAgent="Adobe Photoshop 25.0 (Windows)"/><rdf:li stEvt:action="saved" stEvt:softwareAgent="Adobe Photoshop 25.0 (Windows)"/></rdf:Seq></xmpMM:History></rdf:Description></rdf:RDF></x:xmpmeta>`
	got := strings.Join(xmpSigns([]byte("junk"+xmp+"junk"), "Adobe Photoshop 25.0 (Windows)"), "\n")
	for _, want := range []string{"editing history: saved.", "made by generative AI (IPTC digital source type trainedAlgorithmicMedia)"} {
		if !strings.Contains(got, want) {
			t.Errorf("no %q in\n%s", want, got)
		}
	}
	if strings.Contains(got, "NIKON") || strings.Contains(got, "editors that saved it") {
		t.Errorf("a camera, or the EXIF's editor again:\n%s", got)
	}
	// a C2PA record split over two APP11 segments, cut inside an action
	cbor := []byte("jumb....c2pa\xa1gactions\x81\xa1factionkc2pa.openedjinstanceIdx\x01\xa1factionvc2pa.color_adjustments" + "\x6fclaim_generator\x6ccamera/1.0.0")
	head := func(seq uint32) []byte {
		b := []byte("JP\x00\x01")
		b = binary.BigEndian.AppendUint32(b, seq)
		return append(b, "LBoxjumb"...)
	}
	cut := 40
	jpg := withSegments(encode(scene(64, 48, false)), segment(0xEB, append(head(1), cbor[:cut]...)), segment(0xEB, append(head(2), cbor[cut:]...)))
	got = strings.Join(c2paSigns(jpg), "\n")
	for _, want := range []string{"Content Credentials (C2PA)", "does not check the signature", "Actions written there: opened, color_adjustments.", "Made by: camera/1.0.0."} {
		if !strings.Contains(got, want) {
			t.Errorf("no %q in\n%s", want, got)
		}
	}
	if s := c2paSigns(encode(scene(64, 48, false))); s != nil {
		t.Errorf("no C2PA: %q", s)
	}
}

func TestEditorName(t *testing.T) {
	for sw, ed := range map[string]bool{"Adobe Photoshop CS5 Windows": true, "GIMP 2.10.36": true, "Ver.1.02 ": false, "17.1.2": false, "HDR+ 1.0.540104767zd": false, "Snapseed 2.0": true} {
		if (editorName(sw) != "") != ed {
			t.Errorf("%q: %v", sw, !ed)
		}
	}
}

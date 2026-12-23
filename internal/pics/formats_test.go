package pics

import (
	"bytes"
	"image"
	"math"
	"os"
	"testing"
	"time"
)

// One real photo (testdata/README.md) in five formats: the same EXIF
// from each, as Wikimedia Commons reads the original.
func TestExifInEveryFormat(t *testing.T) {
	for _, ext := range []string{"jpg", "heic", "avif", "webp", "png"} {
		b, err := os.ReadFile("testdata/leipzig." + ext)
		if err != nil {
			t.Fatal(err)
		}
		e, err := ReadExif(bytes.NewReader(b))
		if err != nil {
			t.Errorf("%s: %v", ext, err)
			continue
		}
		near := func(a, b float64) bool { return math.Abs(a-b) < 1e-9 }
		if e.Make != "Google" || e.Model != "Pixel 6" || e.Taken.Format("2006-01-02 15:04:05") != "2026-10-31 10:45:15" || e.Offset != "+01:00" ||
			!e.HasGPS || !near(e.Lat, 51.30930277777777) || !near(e.Lon, 12.39298611111111) ||
			!e.HasAltitude || !near(e.Altitude, 178.19) || !e.HasFacing || e.Facing != 240 || e.FacingRef != "M" ||
			!e.GPSTime.Equal(time.Date(2026, 10, 31, 9, 45, 14, 0, time.UTC)) {
			t.Errorf("%s: %+v", ext, e)
		}
		if ext == "heic" || ext == "avif" {
			if !IsHEIF(b) {
				t.Errorf("%s not told", ext)
			}
		} else if IsHEIF(b) {
			t.Errorf("%s taken for HEIF", ext)
		}
		// cut anywhere, a file reads without a panic
		for n := 0; n < len(b); n += 97 {
			ReadExif(bytes.NewReader(b[:n]))
		}
	}
}

// HEIC and AVIF pictures through the program found here; none: said.
func TestHEIFPicture(t *testing.T) {
	b, _ := os.ReadFile("testdata/leipzig.heic")
	if HEIFDecoder() == "" {
		if _, err := Convert(bytes.NewReader(b), Options{Format: "jpg"}); err != ErrNoHEIFDecoder {
			t.Fatalf("no decoder: %v", err)
		}
		if _, _, err := DecodeShown(b); err != ErrNoHEIFDecoder {
			t.Fatalf("no decoder, shown: %v", err)
		}
		t.Skip("no HEIC decoder installed here")
	}
	// the viewer's way: the whole picture, 160×120
	if img, format, err := DecodeShown(b); err != nil || format != "heif" || img.Bounds().Dx() != 160 || img.Bounds().Dy() != 120 {
		t.Fatalf("shown: %v %s", err, format)
	}
	for _, ext := range []string{"heic", "avif"} {
		b, _ := os.ReadFile("testdata/leipzig." + ext)
		res, err := Convert(bytes.NewReader(b), Options{MaxW: 80, Format: "jpg", AutoOrient: true})
		if err != nil {
			t.Fatalf("%s with %s: %v", ext, HEIFDecoder(), err)
		}
		cfg, format, err := image.DecodeConfig(bytes.NewReader(res.Data))
		if err != nil || format != "jpeg" || cfg.Width != 80 || cfg.Height != 60 {
			t.Errorf("%s: %v %s %dx%d", ext, err, format, cfg.Width, cfg.Height)
		}
	}
	if !IsPicture("IMG_0001.HEIC") || !IsPicture("a.avif") {
		t.Error("HEIC and AVIF are pictures")
	}
}

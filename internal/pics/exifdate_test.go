package pics_test

import (
	"bytes"
	"strings"
	"testing"
	"time"

	"twinfm/internal/pics"
	"twinfm/internal/pics/picstest"
)

// DateTime is when a program last saved the picture, not when it was
// taken: a wallpaper re-saved in an editor (Omarchy's ship at sea has
// only DateTime, 2023-08-04) was given that date as "Taken".
func TestTakenNotSaved(t *testing.T) {
	saved := time.Date(2023, 8, 4, 16, 57, 23, 0, time.Local)
	e, err := pics.ReadExif(bytes.NewReader(picstest.JPEG(nil, picstest.Photo{Make: "X", Model: "Y", Saved: saved})))
	if err != nil {
		t.Fatal(err)
	}
	ls := strings.Join(e.Lines(), "\n")
	if !e.Taken.IsZero() || !e.Changed.Equal(saved) || strings.Contains(ls, "Taken") || !strings.Contains(ls, "Saved by a program: 2023-08-04 16:57:23") {
		t.Errorf("taken %v changed %v\n%s", e.Taken, e.Changed, ls)
	}
	taken := time.Date(2025, 7, 14, 18, 5, 0, 0, time.Local)
	e, _ = pics.ReadExif(bytes.NewReader(picstest.JPEG(nil, picstest.Photo{Make: "X", Model: "Y", Taken: taken, Saved: saved})))
	if !e.Taken.Equal(taken) || !e.Changed.Equal(saved) {
		t.Errorf("both: taken %v changed %v", e.Taken, e.Changed)
	}
	// the same time in both: said once
	e, _ = pics.ReadExif(bytes.NewReader(picstest.JPEG(nil, picstest.Photo{Make: "X", Model: "Y", Taken: taken, Saved: taken})))
	if strings.Contains(strings.Join(e.Lines(), "\n"), "Saved by a program") {
		t.Errorf("the same time twice: %v", e.Lines())
	}
}

// The GPS's other fields, as a phone writes them (tag numbers as in
// ExifTool's GPS.pm), and the camera's clock against the GPS time.
func TestMoreGPS(t *testing.T) {
	alt, face := 1245.5, 315.0
	taken := time.Date(2025, 7, 14, 18, 5, 0, 0, time.Local)
	p := picstest.Photo{Make: "X", Model: "Y", Taken: taken, Lat: 43.5855, Lon: 39.7231, GPS: true,
		Altitude: &alt, Facing: &face, FacingRef: "T", GPSError: 4.7,
		GPSTime: time.Date(2025, 7, 14, 15, 4, 12, 0, time.UTC), Offset: "+03:00"}
	e, err := pics.ReadExif(bytes.NewReader(picstest.JPEG(nil, p)))
	if err != nil {
		t.Fatal(err)
	}
	ls := strings.Join(e.Lines(), "\n")
	for _, w := range []string{"Time zone: +03:00", "GPS accuracy: ±4.7 m", "Altitude: 1246 m", "Camera facing (from true north): 315°", "GPS time (UTC): 2025-07-14 15:04:12"} {
		if !strings.Contains(ls, w) {
			t.Errorf("no %q in\n%s", w, ls)
		}
	}
	if c := e.ClockCheck(); !strings.Contains(c, "agrees") {
		t.Errorf("clock: %q", c)
	}
	// below the sea, magnetic north, the clock 2 hours wrong
	alt = -28
	p.FacingRef = "M"
	p.GPSTime = time.Date(2025, 7, 14, 13, 5, 0, 0, time.UTC)
	e, _ = pics.ReadExif(bytes.NewReader(picstest.JPEG(nil, p)))
	ls = strings.Join(e.Lines(), "\n")
	if !strings.Contains(ls, "Altitude: -28 m") || !strings.Contains(ls, "magnetic north") {
		t.Errorf("below the sea:\n%s", ls)
	}
	if c := e.ClockCheck(); !strings.Contains(c, "differs from the GPS time by 2 hours") {
		t.Errorf("clock 2 h off: %q", c)
	}
	// no zone written: the zone the two times imply
	p.Offset = ""
	e, _ = pics.ReadExif(bytes.NewReader(picstest.JPEG(nil, p)))
	if c := e.ClockCheck(); !strings.Contains(c, "UTC+05:00") {
		t.Errorf("implied zone: %q", c)
	}
	// a broken zone is not shown
	p.Offset = "+3"
	e, _ = pics.ReadExif(bytes.NewReader(picstest.JPEG(nil, p)))
	if e.Offset != "" {
		t.Errorf("offset %q", e.Offset)
	}
}

// A phone with its location off may write the GPS fields with zeros and
// empty references (the Samsung SM-G975F HEIC "Issue 487.heic" of
// drewnoakes/metadata-extractor-images did): no position at 0°, 0°.
func TestGPSWithoutReferences(t *testing.T) {
	e, err := pics.ReadExif(bytes.NewReader(picstest.JPEG(nil, picstest.Photo{Make: "samsung", Model: "SM-G975F", GPS: true, NoRef: true})))
	if err != nil || e.HasGPS {
		t.Errorf("%v %+v", err, e)
	}
}

package photosort

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"twinfm/internal/geo"
)

func TestReadAndPlan(t *testing.T) {
	dir := t.TempDir()
	named := filepath.Join(dir, "IMG_20250714_180500.jpg")
	plain := filepath.Join(dir, "scan.png")
	os.WriteFile(named, []byte("not a real jpeg"), 0o644)
	os.WriteFile(plain, []byte("x"), 0o644)
	old := time.Date(2023, 3, 9, 10, 0, 0, 0, time.Local)
	os.Chtimes(plain, old, old)
	a, err := Read(named)
	if err != nil || a.Source != FromName || a.Taken.Format("2006-01-02 15:04") != "2025-07-14 18:05" {
		t.Fatal(a, err)
	}
	b, _ := Read(plain)
	if b.Source != FromFile || !b.Taken.Equal(old) {
		t.Fatal(b)
	}
	m := Plan([]Info{a, b}, Layouts[0], false)
	if m[0].Dir != filepath.FromSlash("2025/2025-07") || m[1].Dir != filepath.FromSlash("2023/2023-03") {
		t.Fatal(m)
	}
	m = Plan([]Info{a}, Layouts[2], false)
	if m[0].Dir != "2025-07-14" {
		t.Fatal(m)
	}
	if !Media("a.JPG") || !Media("b.mov") || !Media("c.heic") || Media("d.txt") {
		t.Error("Media")
	}
}

func TestPlaces(t *testing.T) {
	at := time.Date(2025, 7, 14, 12, 0, 0, 0, time.UTC)
	// two near Paris, one near Berlin, in the same month; one without GPS
	infos := []Info{
		{Path: "a", Taken: at, HasGPS: true, Lat: 48.8566, Lon: 2.3522},
		{Path: "b", Taken: at, HasGPS: true, Lat: 48.857, Lon: 2.35},
		{Path: "c", Taken: at, HasGPS: true, Lat: 52.52, Lon: 13.405},
		{Path: "d", Taken: at},
		{Path: "e", Taken: at.AddDate(0, 1, 0)},
	}
	m := Plan(infos, Layouts[0], true)
	want := filepath.FromSlash("2025/2025-07 Paris")
	for _, i := range []int{0, 1, 2, 3} {
		if m[i].Dir != want {
			t.Errorf("%s: %q", infos[i].Path, m[i].Dir)
		}
	}
	if m[4].Dir != filepath.FromSlash("2025/2025-08") {
		t.Errorf("no GPS: %q", m[4].Dir)
	}
}

// A photo at the Eiffel Tower is in Paris, though the nearest place in
// the list is the district Paris 16 Passy.
func TestTownOfDistrict(t *testing.T) {
	n, ok := geo.Nearest(48.8584, 2.2945)
	if !ok {
		t.Fatal("no list")
	}
	if got := townOf(n); got != "Paris" {
		t.Errorf("townOf = %q, want Paris", got)
	}
}

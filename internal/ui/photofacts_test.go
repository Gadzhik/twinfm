package ui

import (
	"path/filepath"
	"strings"
	"testing"
	"time"

	"fyne.io/fyne/v2/widget"

	"twinfm/internal/ops"
	"twinfm/internal/pics/picstest"
	"twinfm/internal/vfs"
)

// A photo's date, camera and place go to the model as facts; the place
// is named from the built-in list, and the consent says it goes along.
func TestPhotoFacts(t *testing.T) {
	dir := t.TempDir()
	taken := time.Date(2025, 7, 14, 18, 5, 0, 0, time.Local)
	put(t, filepath.Join(dir, "sochi.jpg"), picstest.JPEG(nil, picstest.Photo{Make: "Apple", Model: "iPhone 15", Taken: taken, Lat: 43.5855, Lon: 39.7231, GPS: true}))
	put(t, filepath.Join(dir, "nogps.jpg"), picstest.JPEG(nil, picstest.Photo{Make: "Canon", Model: "Canon EOS R6", Taken: taken}))
	local := vfs.NewLocal()
	facts, gps := photoFacts(local, vfs.FromOS(filepath.Join(dir, "sochi.jpg")))
	for _, want := range []string{"Camera: Apple iPhone 15", "Taken: 2025-07-14 18:05:00", "GPS: 43.58", "Place (nearest town): Sochi"} {
		if !strings.Contains(facts, want) {
			t.Errorf("lacks %q:\n%s", want, facts)
		}
	}
	if !gps {
		t.Error("no gps")
	}
	facts, gps = photoFacts(local, vfs.FromOS(filepath.Join(dir, "nogps.jpg")))
	if gps || strings.Contains(facts, "Place") || !strings.Contains(facts, "Canon EOS R6") {
		t.Errorf("without GPS: %v\n%s", gps, facts)
	}
	var items []ops.Item
	for _, n := range []string{"sochi.jpg", "nogps.jpg"} {
		p := vfs.FromOS(filepath.Join(dir, n))
		e, _ := local.Stat(p)
		items = append(items, ops.Item{Path: p, Entry: e})
	}
	text, what, images, err := askMaterial(t.Context(), local, items)
	if err != nil || len(images) != 2 {
		t.Fatal(err, len(images))
	}
	if strings.Count(text, "This same picture's file says (EXIF)") != 2 || !strings.Contains(text, "Sochi") {
		t.Errorf("material:\n%s", text)
	}
	if !strings.Contains(text, "Today's date: "+time.Now().Format("2006-01-02")) {
		t.Error("no date of today")
	}
	if !strings.Contains(what, tr(", with the place where the photo was taken")) {
		t.Errorf("consent: %q", what)
	}
}

// The ready questions have Ctrl+1… on the input; pictures get their own.
func TestQuickQuestions(t *testing.T) {
	a := duApp(t, t.TempDir())
	var v *askView
	uiDoWait(func() {
		v = a.showAsk("x", "material", "1 file")
		v.setQuick(tr("Where and when was it taken?"), tr("What is in the picture?"))
	})
	uiDoWait(func() {
		if len(v.quick.Objects) != 2 || len(v.input.ctrlKeys) < 2 || v.input.ctrlKeys["1"] == nil {
			t.Errorf("%d buttons, %d keys", len(v.quick.Objects), len(v.input.ctrlKeys))
		}
		if b := v.quick.Objects[0].(*widget.Button); !strings.HasSuffix(b.Text, "Ctrl+1") {
			t.Errorf("label %q", b.Text)
		}
		v.frame.Close()
	})
}

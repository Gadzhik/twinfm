package ui

import (
	"bytes"
	"context"
	"image"
	_ "image/jpeg"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"twinfm/internal/ai"
	"twinfm/internal/ops"
	"twinfm/internal/pics/picstest"
	"twinfm/internal/vfs"
)

// TestLivePhoto asks a local model where and when photos were taken:
// TWINFM_LIVE_LOCAL, TWINFM_LIVE_MODEL (one that sees pictures) and
// TWINFM_LIVE_PHOTO=<a JPEG without personal data> (it gets the position
// of Sochi written into it; a copy without one is asked about too).
func TestLivePhoto(t *testing.T) {
	base, model, photo := os.Getenv("TWINFM_LIVE_LOCAL"), os.Getenv("TWINFM_LIVE_MODEL"), os.Getenv("TWINFM_LIVE_PHOTO")
	if base == "" || model == "" || photo == "" {
		t.Skip("TWINFM_LIVE_LOCAL / TWINFM_LIVE_MODEL / TWINFM_LIVE_PHOTO not set")
	}
	b, err := os.ReadFile(photo)
	if err != nil {
		t.Fatal(err)
	}
	img, _, err := image.Decode(bytes.NewReader(b))
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	taken := time.Date(2025, 7, 14, 18, 5, 0, 0, time.Local)
	put(t, filepath.Join(dir, "with-gps.jpg"), picstest.JPEG(img, picstest.Photo{Make: "Apple", Model: "iPhone 15", Taken: taken, Lat: 43.5855, Lon: 39.7231, GPS: true}))
	put(t, filepath.Join(dir, "no-gps.jpg"), b)
	c := ai.NewLocal(ai.LocalConfig{URL: base, Model: model, Context: 16384})
	local := vfs.NewLocal()
	for _, n := range []string{"with-gps.jpg", "no-gps.jpg"} {
		p := vfs.FromOS(filepath.Join(dir, n))
		e, _ := local.Stat(p)
		text, _, images, err := askMaterial(context.Background(), local, []ops.Item{{Path: p, Entry: e}})
		if err != nil {
			t.Fatal(err)
		}
		ctx, cancel := context.WithTimeout(context.Background(), 6*time.Minute)
		t0 := time.Now()
		got, err := c.Ask(ctx, askSystemPrompt, []ai.Turn{{User: true, Text: text + "\nГде и когда сделано это фото? Что на нём? Приблизительный город, если можно понять.", Images: images}}, "medium", nil)
		cancel()
		t.Logf("%s in %v:\n%s\n%v", n, time.Since(t0).Round(time.Second), strings.TrimSpace(got), err)
		if err != nil {
			t.Fatal(err)
		}
		if n == "with-gps.jpg" && (!strings.Contains(got, "Сочи") && !strings.Contains(got, "Sochi") || !strings.Contains(got, "2025")) {
			t.Error("the place or the date from the file is missing")
		}
	}
}

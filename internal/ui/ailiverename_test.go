package ui

import (
	"bytes"
	"context"
	"image"
	_ "image/jpeg"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"twinfm/internal/ai"
	"twinfm/internal/ops"
	"twinfm/internal/pics/picstest"
	"twinfm/internal/vfs"
)

// TestLivePhotoRename renames photos by what they show, and by date and
// place: TWINFM_LIVE_LOCAL, TWINFM_LIVE_MODEL (one that sees pictures),
// TWINFM_LIVE_PHOTOS=<JPEGs without personal data, a list like PATH: ":"
// between them, ";" on Windows>.
// The first two get a date and a position written in.
// TWINFM_LIVE_PHOTO_WORDS: what each name must hold, a regexp per photo
// separated by "," ("" for any); the default fits the photos it was
// first run with.
func TestLivePhotoRename(t *testing.T) {
	base, model, list := os.Getenv("TWINFM_LIVE_LOCAL"), os.Getenv("TWINFM_LIVE_MODEL"), os.Getenv("TWINFM_LIVE_PHOTOS")
	if base == "" || model == "" || list == "" {
		t.Skip("TWINFM_LIVE_LOCAL / TWINFM_LIVE_MODEL / TWINFM_LIVE_PHOTOS not set")
	}
	dir := t.TempDir()
	places := []picstest.Photo{
		{Make: "Apple", Model: "iPhone 15", Taken: time.Date(2025, 7, 14, 18, 5, 0, 0, time.Local), Lat: 43.5855, Lon: 39.7231, GPS: true},
		{Make: "Apple", Model: "iPhone 15", Taken: time.Date(2024, 2, 3, 9, 30, 0, 0, time.Local), Lat: 59.9343, Lon: 30.3351, GPS: true},
	}
	local := vfs.NewLocal()
	var items []ops.Item
	var entries []vfs.Entry
	for i, src := range filepath.SplitList(list) {
		b, err := os.ReadFile(src)
		if err != nil {
			t.Fatal(err)
		}
		if i < len(places) {
			img, _, err := image.Decode(bytes.NewReader(b))
			if err != nil {
				t.Fatal(err)
			}
			b = picstest.JPEG(img, places[i])
		}
		name := "IMG_000" + string(rune('1'+i)) + ".jpg"
		put(t, filepath.Join(dir, name), b)
		p := vfs.FromOS(filepath.Join(dir, name))
		e, _ := local.Stat(p)
		items = append(items, ops.Item{Path: p, Entry: e})
		entries = append(entries, e)
	}
	c := ai.NewLocal(ai.LocalConfig{URL: base, Model: model, Context: 16384})
	for _, tc := range []struct{ desc, re string }{
		{"по тому, что на фото: 2–4 английских слова строчными через дефис", `^[a-z0-9]+(-[a-z0-9]+){0,4}\.jpg$`},
		{"дата съёмки и город, если они известны, затем что на фото, по-английски строчными через дефис: 2025-07-14-sochi-mountains.jpg; без даты — только что на фото", ``},
	} {
		var facts []string
		for _, it := range items {
			facts = append(facts, photoBrief(local, it.Path))
		}
		turn := ai.Turn{User: true, Text: aiRenameMaterialWith(entries, numberPictures(facts), tc.desc)}
		for _, it := range items {
			img, err := askPicture(local, it.Path)
			if err != nil {
				t.Fatal(err)
			}
			turn.Images = append(turn.Images, img)
		}
		ctx, cancel := context.WithTimeout(context.Background(), 8*time.Minute)
		t0 := time.Now()
		out, err := askRename(ctx, c, aiRenamePrompt, entries, numberPictures(facts), turn, tc.desc)
		cancel()
		if err != nil {
			t.Fatal(err)
		}
		got := applyAIRename(entries, out)
		var seen []string
		for _, r := range out.Renames {
			seen = append(seen, r.Old+" — "+r.Seen)
		}
		t.Logf("%s in %v:\n  %s\n  note: %s\n  seen:\n  %s", tc.desc, time.Since(t0).Round(time.Second), strings.Join(got, "\n  "), out.Note, strings.Join(seen, "\n  "))
		taken := map[string]bool{}
		for i, n := range got {
			if taken[n] || !strings.HasSuffix(n, ".jpg") || n == entries[i].Name {
				t.Errorf("%d: %q", i, n)
			}
			taken[n] = true
			if tc.re != "" && !regexp.MustCompile(tc.re).MatchString(n) {
				t.Errorf("%q does not fit %s", n, tc.re)
			}
		}
		words := []string{"mountain", "", "resort|beach|login|palm|villa|island", "coffee|bean", "ship|boat|sea", "fern|lea"}
		if w := os.Getenv("TWINFM_LIVE_PHOTO_WORDS"); w != "" {
			words = strings.Split(w, ",")
		}
		copied := map[string]bool{} // the description's example word for word: the user is told
		for _, n := range copiedExamples(tc.desc, entries, got) {
			copied[n] = true
			t.Logf("the example taken as a name, flagged: %s", n)
		}
		for i, w := range words {
			if w != "" && i < len(got) && !copied[got[i]] && !regexp.MustCompile(w).MatchString(got[i]) {
				t.Errorf("picture %d named %q", i+1, got[i])
			}
		}
		if tc.re == "" {
			if !strings.HasPrefix(got[0], "2025-07-14") || !strings.Contains(got[0], "sochi") ||
				!strings.HasPrefix(got[1], "2024-02-03") || !strings.Contains(got[1], "petersburg") {
				t.Errorf("date and place: %q %q", got[0], got[1])
			}
			// a date only from the file's own EXIF (a photo from
			// Wikimedia may keep its camera's)
			for i, n := range got[2:] {
				d := regexp.MustCompile(`^\d{4}-\d\d-\d\d`).FindString(n)
				if brief := photoBrief(local, items[i+2].Path); d != "" && !strings.Contains(brief, "taken "+d) {
					t.Errorf("a date made up: %q (the file says %q)", n, brief)
				}
			}
		}
	}
}

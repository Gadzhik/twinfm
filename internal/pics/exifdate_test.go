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

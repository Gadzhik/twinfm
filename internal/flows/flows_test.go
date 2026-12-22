package flows

import (
	"archive/zip"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"twinfm/internal/pics"
	"twinfm/internal/pics/picstest"
)

func put(t *testing.T, p string, b []byte, mt time.Time) {
	t.Helper()
	os.MkdirAll(filepath.Dir(p), 0o755)
	if err := os.WriteFile(p, b, 0o644); err != nil {
		t.Fatal(err)
	}
	os.Chtimes(p, mt, mt)
}

type bin struct{ in []string }

func (b *bin) trash(p string) error {
	dst := filepath.Join(filepath.Dir(p), "..", "trash-"+filepath.Base(p))
	b.in = append(b.in, p)
	return os.Rename(p, dst)
}

func TestPhotos(t *testing.T) {
	dir := t.TempDir()
	in := filepath.Join(dir, "in")
	taken := time.Date(2026, 7, 14, 9, 30, 5, 0, time.Local)
	put(t, filepath.Join(in, "IMG_0001.jpg"), picstest.JPEG(nil, picstest.Photo{Make: "Cam", Taken: taken, GPS: true, Lat: 10, Lon: 20}), time.Now().Add(-time.Hour))
	put(t, filepath.Join(in, "IMG_0002.jpg"), picstest.JPEG(nil, picstest.Photo{Taken: taken}), time.Now().Add(-time.Hour)) // the same second
	put(t, filepath.Join(in, "notes.txt"), []byte("not a photo"), time.Now())
	f := Flow{Name: "photos", Steps: []Step{
		{Kind: Filter, Match: "*.jpg"},
		{Kind: Pictures, MaxW: 32, MaxH: 32},
		{Kind: Strip},
		{Kind: Rename, Pattern: "{date} {time}"},
		{Kind: Move, Pattern: "../Pictures/{year}"},
	}}
	files := []string{filepath.Join(in, "IMG_0001.jpg"), filepath.Join(in, "IMG_0002.jpg"), filepath.Join(in, "notes.txt")}
	b := &bin{}
	// the plan changes nothing
	plan, err := Run(context.Background(), f, files, Options{DryRun: true, Trash: b.trash})
	if err != nil {
		t.Fatal(err)
	}
	want := filepath.Join(dir, "Pictures", "2026", "2026-07-14 09.30.05.jpg")
	want2 := filepath.Join(dir, "Pictures", "2026", "2026-07-14 09.30.05 (2).jpg")
	if len(plan.Files) != 3 || plan.Files[0].Outs[0] != want || plan.Files[1].Outs[0] != want2 || plan.Files[2].Skipped != 1 {
		t.Fatalf("%+v", plan.Files)
	}
	if _, err := os.Stat(filepath.Join(dir, "Pictures")); err == nil || len(b.in) != 0 {
		t.Fatal("the plan did something")
	}
	rep, err := Run(context.Background(), f, files, Options{Trash: b.trash})
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range rep.Files {
		if r.Err != nil {
			t.Fatal(r.File, r.Err)
		}
	}
	data, err := os.ReadFile(want)
	if err != nil {
		t.Fatal(err)
	}
	if x, _ := pics.ReadExif(strings.NewReader(string(data))); x != nil && x.HasGPS {
		t.Fatal("the place is still in it")
	}
	img, _, err := pics.DecodeOriented(data)
	if err != nil || img.Bounds().Dx() > 32 {
		t.Fatal("not made smaller", err)
	}
	// the originals were changed, so they went to the trash, not lost
	if len(b.in) != 2 {
		t.Fatal(b.in)
	}
	if _, err := os.Stat(filepath.Join(dir, "trash-IMG_0001.jpg")); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(in, "notes.txt")); err != nil {
		t.Fatal("the text file was touched")
	}
}

func TestCopyPackTrash(t *testing.T) {
	dir := t.TempDir()
	old := time.Now().Add(-10 * 24 * time.Hour)
	put(t, filepath.Join(dir, "a.pdf"), []byte("A"), old)
	put(t, filepath.Join(dir, "b.pdf"), []byte("B"), old)
	put(t, filepath.Join(dir, "new.pdf"), []byte("N"), time.Now())
	put(t, filepath.Join(dir, "backup", "a.pdf"), []byte("taken"), old)
	f := Flow{Steps: []Step{
		{Kind: Filter, Match: "*.pdf", OlderDays: 7},
		{Kind: Copy, Pattern: "backup"},
		{Kind: Pack, Pattern: "old pdfs {date}"},
		{Kind: Trash},
	}}
	b := &bin{}
	files := []string{filepath.Join(dir, "a.pdf"), filepath.Join(dir, "b.pdf"), filepath.Join(dir, "new.pdf")}
	rep, err := Run(context.Background(), f, files, Options{Trash: b.trash})
	if err != nil {
		t.Fatal(err)
	}
	// never overwritten: the copy took a free name
	if got, _ := os.ReadFile(filepath.Join(dir, "backup", "a.pdf")); string(got) != "taken" {
		t.Fatal("overwritten")
	}
	if got, _ := os.ReadFile(filepath.Join(dir, "backup", "a (2).pdf")); string(got) != "A" {
		t.Fatal(string(got))
	}
	if fi, _ := os.Stat(filepath.Join(dir, "backup", "b.pdf")); fi == nil || !fi.ModTime().Equal(old.Truncate(time.Microsecond)) && fi.ModTime().Unix() != old.Unix() {
		t.Fatal("time not kept")
	}
	if len(rep.Packs) != 1 {
		t.Fatal(rep.Packs)
	}
	z, err := zip.OpenReader(rep.Packs[0])
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, f := range z.File {
		names = append(names, f.Name)
	}
	z.Close()
	if strings.Join(names, ",") != "a.pdf,b.pdf" || !strings.HasPrefix(filepath.Base(rep.Packs[0]), "old pdfs "+time.Now().Format("2006-01-02")) {
		t.Fatal(names, rep.Packs)
	}
	if strings.Join(b.in, ",") != filepath.Join(dir, "a.pdf")+","+filepath.Join(dir, "b.pdf") {
		t.Fatal(b.in)
	}
	if _, err := os.Stat(filepath.Join(dir, "new.pdf")); err != nil {
		t.Fatal("a new file was taken")
	}
}

func TestInPlace(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "photo.jpg")
	put(t, p, picstest.JPEG(nil, picstest.Photo{GPS: true, Lat: 1, Lon: 2}), time.Now().Add(-time.Hour))
	b := &bin{}
	// unchanged, same name: nothing
	rep, err := Run(context.Background(), Flow{Steps: []Step{{Kind: Move, Pattern: "."}}}, []string{p}, Options{Trash: b.trash})
	if err != nil || rep.Files[0].Err != nil || len(b.in) != 0 {
		t.Fatal(err, rep.Files[0].Err, b.in)
	}
	// cleaned in place: the original to the trash, the result there
	rep, err = Run(context.Background(), Flow{Steps: []Step{{Kind: Strip}, {Kind: Move, Pattern: "."}}}, []string{p}, Options{Trash: b.trash})
	if err != nil || rep.Files[0].Err != nil {
		t.Fatal(err, rep.Files[0].Err)
	}
	data, _ := os.ReadFile(p)
	if x, _ := pics.ReadExif(strings.NewReader(string(data))); x != nil && x.HasGPS || len(b.in) != 1 {
		t.Fatal("not replaced", b.in)
	}
	es, _ := os.ReadDir(dir)
	if len(es) != 1 {
		t.Fatal("left behind:", es)
	}
}

func TestCheck(t *testing.T) {
	bad := []Flow{
		{},
		{Steps: []Step{{Kind: Filter, Match: "*"}}},                                           // no result
		{Steps: []Step{{Kind: Trash}, {Kind: Copy, Pattern: "x"}}},                            // after the originals go
		{Steps: []Step{{Kind: Rename, Pattern: "{year}/{name}"}, {Kind: Copy, Pattern: "x"}}}, // a folder in a name
		{Steps: []Step{{Kind: "wipe"}}},
		{Steps: []Step{{Kind: Copy, Pattern: "x"}}, Auto: true},
	}
	for i, f := range bad {
		if f.Check() == nil {
			t.Error("passed", i)
		}
	}
	if err := (Flow{Steps: []Step{{Kind: Rename, Pattern: "{n} {name}"}, {Kind: Move, Pattern: "."}}}).Check(); err != nil {
		t.Fatal(err)
	}
}

func TestNew(t *testing.T) {
	dir := t.TempDir()
	old := time.Now().Add(-time.Hour)
	put(t, filepath.Join(dir, "done.jpg"), []byte("d"), old)
	put(t, filepath.Join(dir, "fresh.jpg"), []byte("f"), old)
	put(t, filepath.Join(dir, "film.mp4.part"), []byte("p"), old)
	put(t, filepath.Join(dir, "now.jpg"), []byte("n"), time.Now())
	put(t, filepath.Join(dir, ".hidden"), []byte("h"), old)
	fi, _ := os.Stat(filepath.Join(dir, "done.jpg"))
	got, _ := New(dir, map[string]string{filepath.Join(dir, "done.jpg"): Sig(fi)}, time.Now())
	if len(got) != 1 || filepath.Base(got[0]) != "fresh.jpg" {
		t.Fatal(got)
	}
}

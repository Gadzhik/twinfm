package timeline

import (
	"bytes"
	"context"
	"encoding/csv"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"time"
)

func TestWalk(t *testing.T) {
	dir := t.TempDir()
	put := func(name, data string) string {
		p := filepath.Join(dir, name)
		os.MkdirAll(filepath.Dir(p), 0o755)
		if err := os.WriteFile(p, []byte(data), 0o644); err != nil {
			t.Fatal(err)
		}
		return p
	}
	fresh := put("fresh.txt", "new")
	old := put("sub/old.txt", "set back")
	future := put("sub/future.txt", "ahead")
	// Windows lets only administrators and Developer Mode make links
	linked := os.Symlink("fresh.txt", filepath.Join(dir, "link")) == nil
	back := time.Date(2019, 5, 1, 12, 0, 0, 0, time.UTC)
	os.Chtimes(old, back, back)
	ahead := time.Now().Add(72 * time.Hour)
	os.Chtimes(future, ahead, ahead)
	r, err := Walk(context.Background(), dir, Options{})
	if err != nil {
		t.Fatal(err)
	}
	want := 6 // the folder, sub, three files, the link (not followed)
	if !linked {
		want = 5
	}
	if len(r.Files) != want {
		t.Fatalf("%d files", len(r.Files))
	}
	byName := map[string]*File{}
	for _, f := range r.Files {
		byName[filepath.Base(f.Path)] = f
	}
	if linked && byName["link"].Mode&os.ModeSymlink == 0 {
		t.Error("the link was followed")
	}
	// the stamps, against stat(1)
	if runtime.GOOS == "linux" {
		for _, p := range []string{fresh, old, future} {
			out, err := exec.Command("stat", "-c", "%W %X %Y %Z %i %s", p).Output()
			if err != nil {
				t.Skip(err)
			}
			f := strings.Fields(string(out))
			fl := byName[filepath.Base(p)]
			got := []string{strconv.FormatInt(fl.Times.B.Unix(), 10), strconv.FormatInt(fl.Times.A.Unix(), 10), strconv.FormatInt(fl.Times.M.Unix(), 10),
				strconv.FormatInt(fl.Times.C.Unix(), 10), strconv.FormatUint(fl.Times.Inode, 10), strconv.FormatInt(fl.Size, 10)}
			if f[0] == "0" { // the file system keeps no birth time
				got[0] = "0"
			}
			if strings.Join(got, " ") != strings.Join(f, " ") {
				t.Errorf("%s: ours %v, stat %v", p, got, f)
			}
		}
	}
	if byName["fresh.txt"].Odd != "" {
		t.Errorf("fresh: %q", byName["fresh.txt"].Odd)
	}
	if r.Birth && !strings.HasPrefix(byName["old.txt"].Odd, "modified before it was created") {
		t.Errorf("old: %q", byName["old.txt"].Odd)
	}
	if byName["future.txt"].Odd == "" {
		t.Error("future not noticed")
	}
	// events: old.txt's modification is first; a window keeps only it
	evs := r.Events(time.Time{}, time.Time{}, "")
	if evs[0].File.Path != old || evs[0].Time.Unix() != back.Unix() || evs[0].Flags[0] != 'm' || evs[0].Flags[1] != 'a' {
		t.Errorf("first %+v %s", evs[0], evs[0].Flags)
	}
	win := r.Events(back.Add(-time.Hour), back.Add(time.Hour), "")
	if len(win) != 1 || win[0].File.Path != old || win[0].Flags != "ma.." {
		t.Errorf("%+v", win)
	}
	if m := r.Events(time.Time{}, time.Time{}, "m"); len(m) != len(r.Files) {
		t.Errorf("%d m events for %d files", len(m), len(r.Files))
	}
	// the counts by day: the files of today, one in 2019, three days ahead
	h := Histogram(evs, 24*time.Hour)
	if len(h) != 3 || h[0].Count != 1 || h[0].Start.Year() != 2019 {
		t.Errorf("%+v", h)
	}
	// CSV and the body file read back
	var b bytes.Buffer
	if err := WriteCSV(&b, evs); err != nil {
		t.Fatal(err)
	}
	rows, err := csv.NewReader(&b).ReadAll()
	if err != nil || len(rows) != len(evs)+1 || rows[1][7] != old || rows[1][1] != evs[0].Flags {
		t.Errorf("%v %v", err, rows[:2])
	}
	b.Reset()
	WriteBody(&b, r.Files)
	lines := strings.Split(strings.TrimSpace(b.String()), "\n")
	if len(lines) != len(r.Files) {
		t.Fatalf("%d lines", len(lines))
	}
	for _, l := range lines {
		f := strings.Split(l, "|")
		if len(f) != 11 || f[0] != "0" {
			t.Errorf("%q", l)
		}
		if f[1] == old && f[8] != strconv.FormatInt(back.Unix(), 10) {
			t.Errorf("mtime %q", l)
		}
	}
}

func TestLimitAndSkip(t *testing.T) {
	dir := t.TempDir()
	for i := 0; i < 10; i++ {
		os.WriteFile(filepath.Join(dir, strconv.Itoa(i)), nil, 0o644)
	}
	os.Mkdir(filepath.Join(dir, "skipme"), 0o755)
	os.WriteFile(filepath.Join(dir, "skipme", "x"), nil, 0o644)
	r, _ := Walk(context.Background(), dir, Options{Limit: 5})
	if len(r.Files) != 5 || !r.Truncated {
		t.Errorf("%d %v", len(r.Files), r.Truncated)
	}
	r, _ = Walk(context.Background(), dir, Options{Skip: []string{filepath.Join(dir, "skipme")}})
	for _, f := range r.Files {
		if filepath.Base(f.Path) == "x" {
			t.Error("skipped folder entered")
		}
	}
}

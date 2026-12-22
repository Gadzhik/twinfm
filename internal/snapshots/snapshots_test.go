//go:build linux

package snapshots

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func put(t *testing.T, p, s string, mt time.Time) {
	t.Helper()
	os.MkdirAll(filepath.Dir(p), 0o755)
	os.WriteFile(p, []byte(s), 0o644)
	os.Chtimes(p, mt, mt)
}

func info(t *testing.T, dir, num, date, desc string) {
	t.Helper()
	os.MkdirAll(dir, 0o755)
	os.WriteFile(filepath.Join(dir, "info.xml"), []byte(`<?xml version="1.0"?>
<snapshot><type>single</type><num>`+num+`</num><date>`+date+`</date><description>`+desc+`</description></snapshot>`), 0o644)
}

func TestSnapper(t *testing.T) {
	vol := t.TempDir()
	other := t.TempDir()
	mi := filepath.Join(t.TempDir(), "mountinfo")
	os.WriteFile(mi, []byte("29 1 0:26 /@ / rw - btrfs /dev/x rw\n"+
		"30 29 0:27 /@home "+vol+" rw shared:2 - btrfs /dev/x rw\n"+
		"31 29 0:28 / "+other+" rw - ext4 /dev/y rw\n"), 0o644)
	old := mountinfo
	mountinfo = mi
	defer func() { mountinfo = old }()

	t1 := time.Date(2026, 12, 20, 10, 0, 0, 0, time.Local)
	t2 := t1.Add(24 * time.Hour)
	doc := filepath.Join(vol, "docs", "plan.txt")
	put(t, doc, "now", time.Now())
	for _, s := range []struct {
		n, date, text string
		mt            time.Time
	}{{"1", "2026-12-20 08:00:00", "first", t1}, {"2", "2026-12-21 08:00:00", "first", t1}, {"3", "2026-12-22 08:00:00", "second", t2}} {
		d := filepath.Join(vol, ".snapshots", s.n)
		info(t, d, s.n, s.date, "timeline")
		put(t, filepath.Join(d, "snapshot", "docs", "plan.txt"), s.text, s.mt)
	}
	os.MkdirAll(filepath.Join(vol, ".snapshots", "4", "snapshot"), 0o755) // no info.xml: the folder's time
	snaps, err := For(doc)
	if err != nil {
		t.Fatal(err)
	}
	if len(snaps) != 4 || snaps[1].ID != "3" || snaps[1].Note != "timeline" || !snaps[1].Time.Equal(time.Date(2026, 12, 22, 8, 0, 0, 0, time.UTC)) {
		t.Fatalf("%+v", snaps)
	}
	if got := snaps[1].Path(doc); got != filepath.Join(vol, ".snapshots", "3", "snapshot", "docs", "plan.txt") {
		t.Fatal(got)
	}
	st := States(snaps, doc)
	// 3 alone, 1 and 2 the same state; 4 has no such file
	if len(st) != 2 || st[0].Last.ID != "3" || st[1].Count != 2 || st[1].Last.ID != "2" || st[1].First.ID != "1" {
		t.Fatalf("%+v", st)
	}
	// a folder: its state in each
	if st := States(snaps, filepath.Join(vol, "docs")); len(st) == 0 || !st[0].Dir {
		t.Fatal(st)
	}
	// not btrfs
	var pr *Problem
	if _, err := For(filepath.Join(other, "x")); !errors.As(err, &pr) || !errors.Is(err, ErrNoSupport) || pr.Hint == "" {
		t.Fatal(err)
	}
	// btrfs without snapper
	os.RemoveAll(filepath.Join(vol, ".snapshots"))
	if _, err := For(doc); !errors.Is(err, ErrNone) {
		t.Fatal(err)
	}
	// snapshots only root may read
	if os.Getuid() != 0 {
		os.MkdirAll(filepath.Join(vol, ".snapshots"), 0o700)
		os.Chmod(filepath.Join(vol, ".snapshots"), 0)
		defer os.Chmod(filepath.Join(vol, ".snapshots"), 0o700)
		if _, err := For(doc); !errors.Is(err, ErrNoAccess) {
			t.Fatal(err)
		}
	}
}

func TestUnescape(t *testing.T) {
	if unescape(`/mnt/my\040disk`) != "/mnt/my disk" {
		t.Fatal(unescape(`/mnt/my\040disk`))
	}
}

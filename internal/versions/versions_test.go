package versions

import (
	"context"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

func put(t *testing.T, p, s string, mt time.Time) {
	t.Helper()
	os.MkdirAll(filepath.Dir(p), 0o755)
	if err := os.WriteFile(p, []byte(s), 0o644); err != nil {
		t.Fatal(err)
	}
	os.Chtimes(p, mt, mt)
}

func text(t *testing.T, s *Store, v Version) string {
	t.Helper()
	r, err := s.Open(v)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	b, _ := io.ReadAll(r)
	return string(b)
}

func TestVersions(t *testing.T) {
	root := t.TempDir()
	t0 := time.Now().Add(-time.Hour).Truncate(time.Second)
	doc := filepath.Join(root, "docs", "plan.txt")
	put(t, doc, "first draft", t0)
	put(t, filepath.Join(root, "photo.jpg"), "jpeg bytes", t0)
	put(t, filepath.Join(root, "big.bin"), strings.Repeat("x", 2000), t0)
	put(t, filepath.Join(root, "node_modules", "x.js"), "noise", t0)
	// the store inside the folder kept is left out
	s, err := Open(filepath.Join(root, ".local", "store"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	s.Set([]string{root}, DefaultExclude, Policy{MaxFile: 1000})
	ctx := context.Background()
	if n, err := s.Look(ctx); err != nil || n != 2 {
		t.Fatal(n, err)
	}
	if st := s.Status(); st.Files != 2 || st.Skipped != 1 {
		t.Fatalf("%+v", st)
	}
	if n, _ := s.Look(ctx); n != 0 {
		t.Fatal("kept again", n)
	}
	put(t, doc, "second draft, longer", t0.Add(time.Minute))
	os.Remove(filepath.Join(root, "photo.jpg"))
	if n, _ := s.Look(ctx); n != 2 {
		t.Fatal(n)
	}
	vs, _ := s.Versions(doc)
	if len(vs) != 2 || text(t, s, vs[0]) != "second draft, longer" || text(t, s, vs[1]) != "first draft" || !vs[1].MTime.Equal(t0) {
		t.Fatal(vs)
	}
	// the same content twice is stored once
	put(t, doc, "first draft", t0.Add(2*time.Minute))
	s.Look(ctx)
	var blobs int
	s.db.QueryRow(`SELECT count(*) FROM blobs`).Scan(&blobs)
	if blobs != 3 {
		t.Fatal("blobs", blobs)
	}
	// deleted files
	del, _ := s.Deleted(root)
	if len(del) != 1 || filepath.Base(del[0].Path) != "photo.jpg" || del[0].Time.IsZero() {
		t.Fatal(del)
	}
	if err := s.Restore(del[0], del[0].Path); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(filepath.Join(root, "photo.jpg")); string(b) != "jpeg bytes" {
		t.Fatal(string(b))
	}
	if fi, _ := os.Stat(filepath.Join(root, "photo.jpg")); !fi.ModTime().Equal(t0) {
		t.Fatal("time", fi.ModTime())
	}
	if del, _ := s.Deleted(root); len(del) != 0 {
		// it is back: the next look tells it so
		s.Look(ctx)
		if del, _ := s.Deleted(root); len(del) != 0 {
			t.Fatal(del)
		}
	}
	// restoring an earlier version keeps the present one first: undoable
	put(t, doc, "unsaved work", time.Now())
	vs, _ = s.Versions(doc)
	if err := s.Restore(vs[len(vs)-1], doc); err != nil {
		t.Fatal(err)
	}
	vs, _ = s.Versions(doc)
	if text(t, s, vs[0]) != "unsaved work" {
		t.Fatal("the present state was not kept before the restore")
	}
	if b, _ := os.ReadFile(doc); string(b) != "first draft" {
		t.Fatal(string(b))
	}
	if n, _ := s.Look(ctx); n != 0 {
		t.Fatal("the restored file was kept again", n)
	}
	// a damaged copy replaces nothing
	os.WriteFile(s.blobPath(vs[0].Hash), []byte("junk"), 0o600)
	if err := s.Restore(vs[0], doc); err == nil {
		t.Fatal("damaged copy restored")
	}
	if b, _ := os.ReadFile(doc); string(b) != "first draft" {
		t.Fatal(string(b))
	}
	// nothing of the store itself, nor of node_modules
	s.db.QueryRow(`SELECT count(*) FROM versions WHERE path LIKE '%store%' OR path LIKE '%node_modules%'`).Scan(&blobs)
	if blobs != 0 {
		t.Fatal("kept its own files")
	}
	if runtime.GOOS != "windows" {
		fi, _ := os.Stat(s.Dir())
		if fi.Mode().Perm()&0o077 != 0 {
			t.Fatal("store not private", fi.Mode())
		}
	}
	// a folder not there (a disk unplugged) is not all deleted
	other := t.TempDir()
	put(t, filepath.Join(other, "a.txt"), "a", t0)
	s.Set([]string{root, other}, nil, Policy{})
	s.Look(ctx)
	os.Rename(other, other+".away")
	defer os.Rename(other+".away", other)
	if _, err := s.Look(ctx); err == nil {
		t.Fatal("no error for the missing folder")
	}
	if del, _ := s.Deleted(other); len(del) != 0 {
		t.Fatal("told deleted", del)
	}
	// forget
	s.Forget(filepath.Join(root, "docs"))
	if vs, _ := s.Versions(doc); len(vs) != 0 {
		t.Fatal(vs)
	}
}

func TestThin(t *testing.T) {
	now := time.Date(2026, 12, 22, 12, 0, 0, 0, time.Local)
	var vs []vrow
	id := int64(0)
	add := func(ago time.Duration, del bool) {
		id++
		vs = append(vs, vrow{id: id, path: "f", t: now.Add(-ago).UnixNano(), hash: "h", deleted: del})
	}
	for m := 0; m < 60*24*60; m += 30 { // a version every 30 minutes for 60 days
		add(time.Duration(m)*time.Minute, false)
	}
	drop := thin(vs, now, 40*24*time.Hour)
	kept := len(vs) - len(drop)
	// 49 of the last day, about one a day for 29 days, about one a week to 40 days
	if kept < 49+28 || kept > 49+30+3 {
		t.Fatal("kept", kept)
	}
	for _, v := range drop {
		if now.Sub(time.Unix(0, v.t)) <= 24*time.Hour {
			t.Fatal("dropped one of the last day")
		}
	}
	// the newest copy of a file still there stays, however old
	vs = nil
	add(400*24*time.Hour, false)
	if d := thin(vs, now, 365*24*time.Hour); len(d) != 0 {
		t.Fatal(d)
	}
	// a file deleted long ago goes completely
	vs = nil
	add(400*24*time.Hour, false)
	add(380*24*time.Hour, true)
	if d := thin(vs, now, 365*24*time.Hour); len(d) != 2 {
		t.Fatal(d)
	}
}

func TestSpace(t *testing.T) {
	root := t.TempDir()
	s, _ := Open(t.TempDir())
	defer s.Close()
	s.Set([]string{root}, nil, Policy{Space: 1})
	p := filepath.Join(root, "f.txt")
	for i := 0; i < 5; i++ {
		put(t, p, strings.Repeat(string(rune('a'+i)), 100), time.Now().Add(time.Duration(i)*time.Second))
		s.Look(context.Background())
	}
	vs, _ := s.Versions(p)
	if len(vs) != 1 || text(t, s, vs[0]) != strings.Repeat("e", 100) {
		t.Fatal("over the space only the newest stays", len(vs))
	}
	entries, _ := os.ReadDir(filepath.Join(s.Dir(), "blobs"))
	n := 0
	for _, e := range entries {
		if e.IsDir() {
			sub, _ := os.ReadDir(filepath.Join(s.Dir(), "blobs", e.Name()))
			n += len(sub)
		}
	}
	if n != 1 {
		t.Fatal("contents left behind:", n)
	}
}

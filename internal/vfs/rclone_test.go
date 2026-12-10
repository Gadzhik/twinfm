package vfs

import (
	"errors"
	"io"
	"io/fs"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	"twinfm/internal/vfs/rclonetest"
)

func fakeRclone(t *testing.T, dir string) *rcClient {
	srv := httptest.NewServer(rclonetest.Handler(dir, "twinfm", "secret"))
	t.Cleanup(srv.Close)
	return &rcClient{base: srv.URL, user: "twinfm", pass: "secret", http: srv.Client()}
}

func TestRclone(t *testing.T) {
	dir := t.TempDir()
	os.MkdirAll(filepath.Join(dir, "cloud", "Photos", "2025"), 0o755)
	os.WriteFile(filepath.Join(dir, "cloud", "notes.txt"), []byte("hello"), 0o644)
	os.WriteFile(filepath.Join(dir, "cloud", "Photos", "a b#1.jpg"), []byte("jpeg"), 0o644)
	c := fakeRclone(t, dir)

	if rs, err := c.remotes(t.Context()); err != nil || len(rs) != 1 || rs[0] != "cloud" {
		t.Fatalf("remotes %v %v", rs, err)
	}
	if _, err := dialRclone(c, ConnParams{Host: "nope"}); err == nil {
		t.Fatal("unknown remote opened")
	}
	r, err := dialRclone(c, ConnParams{Host: "cloud:"})
	if err != nil {
		t.Fatal(err)
	}
	if r.ID() != "rclone:cloud:" || r.Label() != "cloud:" {
		t.Errorf("id %q label %q", r.ID(), r.Label())
	}
	es, err := r.List("/")
	if err != nil {
		t.Fatal(err)
	}
	sort.Slice(es, func(i, j int) bool { return es[i].Name < es[j].Name })
	if len(es) != 2 || es[0].Name != "Photos" || !es[0].IsDir || es[0].Size != 0 || es[1].Size != 5 || es[1].ModTime.IsZero() {
		t.Fatalf("list %+v", es)
	}
	// names that need escaping in the URL
	rd, err := r.Open("/Photos/a b#1.jpg")
	if err != nil {
		t.Fatal(err)
	}
	b, _ := io.ReadAll(rd)
	rd.Close()
	if string(b) != "jpeg" {
		t.Fatalf("read %q", b)
	}
	if _, err := r.Open("/missing.txt"); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("open missing: %v", err)
	}
	if _, err := r.Stat("/missing.txt"); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("stat missing: %v", err)
	}
	// upload, mkdir, rename (file and folder), remove
	wr, _ := r.Create("/Photos/2025/new photo.jpg")
	io.Copy(wr, strings.NewReader(strings.Repeat("x", 100000)))
	if err := wr.Close(); err != nil {
		t.Fatal(err)
	}
	if e, err := r.Stat("/Photos/2025/new photo.jpg"); err != nil || e.Size != 100000 {
		t.Fatalf("uploaded %+v %v", e, err)
	}
	if err := r.Mkdir("/Docs"); err != nil {
		t.Fatal(err)
	}
	if err := r.Rename("/notes.txt", "/Docs/notes.txt"); err != nil {
		t.Fatal(err)
	}
	if err := r.Rename("/Photos", "/Pictures"); err != nil {
		t.Fatal(err)
	}
	if _, err := r.Stat("/Photos"); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("old folder left: %v", err)
	}
	if e, err := r.Stat("/Pictures/2025/new photo.jpg"); err != nil || e.IsDir {
		t.Fatalf("moved folder: %v", err)
	}
	if err := r.Remove("/Docs/notes.txt"); err != nil {
		t.Fatal(err)
	}
	if err := r.Remove("/Docs"); err != nil {
		t.Fatal(err)
	}
	if free, total, ok := r.FreeSpace(); !ok || free != 400 || total != 1000 {
		t.Errorf("about %d %d %v", free, total, ok)
	}
	// a folder inside the remote as the root
	sub, err := dialRclone(c, ConnParams{Host: "cloud", Share: "Pictures"})
	if err != nil {
		t.Fatal(err)
	}
	if es, err := sub.List("/2025"); err != nil || len(es) != 1 {
		t.Fatalf("sub list %v %v", es, err)
	}
	if err := sub.Rename("/2025", "/2026"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dir, "cloud", "Pictures", "2026", "new photo.jpg")); err != nil {
		t.Fatal(err)
	}
}

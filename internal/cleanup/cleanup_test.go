package cleanup

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"twinfm/internal/vfs"
)

func put(t *testing.T, p string, size int) {
	t.Helper()
	os.MkdirAll(filepath.Dir(p), 0o755)
	if err := os.WriteFile(p, make([]byte, size), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestScan(t *testing.T) {
	root := t.TempDir()
	put(t, filepath.Join(root, "keep.txt"), 3)
	os.MkdirAll(filepath.Join(root, "empty", "deeper", "deepest"), 0o755)
	os.MkdirAll(filepath.Join(root, "full", "e2"), 0o755)
	put(t, filepath.Join(root, "full", "x.txt"), 1)
	put(t, filepath.Join(root, "photos", ".DS_Store"), 10)
	put(t, filepath.Join(root, "photos", "Thumbs.db"), 10)
	put(t, filepath.Join(root, "photos", "._a.jpg"), 10)
	put(t, filepath.Join(root, "photos", "a.jpg"), 10)
	put(t, filepath.Join(root, "notes.md~"), 2)
	put(t, filepath.Join(root, "notes.md"), 2)
	put(t, filepath.Join(root, "lonely~"), 2) // no "lonely" next to it: kept
	put(t, filepath.Join(root, "app", "__pycache__", "m.pyc"), 100)
	put(t, filepath.Join(root, "web", "package.json"), 2)
	put(t, filepath.Join(root, "web", "node_modules", "x", "i.js"), 50)
	put(t, filepath.Join(root, "other", "node_modules", "i.js"), 5) // no package.json: not npm's
	put(t, filepath.Join(root, "rust", "target", "debug", "b"), 70) // no Cargo.toml: kept
	put(t, filepath.Join(root, ".git", "objects", "o"), 1)
	os.MkdirAll(filepath.Join(root, ".git", "refs", "tags"), 0o755)
	put(t, filepath.Join(root, "old.iso"), 200)
	put(t, filepath.Join(root, "new.iso"), 200)
	now := time.Now()
	os.Chtimes(filepath.Join(root, "old.iso"), now.AddDate(-2, 0, 0), now.AddDate(-2, 0, 0))
	if runtime.GOOS != "windows" {
		os.Symlink(filepath.Join(root, "gone"), filepath.Join(root, "dead link"))
		os.Symlink(filepath.Join(root, "keep.txt"), filepath.Join(root, "good link"))
	}
	l := vfs.NewLocal()
	var pr Progress
	items, err := Scan(context.Background(), l, vfs.FromOS(root), Options{BigSize: 100}, &pr)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, it := range items {
		s := fmt.Sprintf("%d %s", it.Kind, Rel(vfs.FromOS(root), it.Path))
		if it.Kind == Cache {
			s += fmt.Sprintf(" %d", it.Size)
		}
		got = append(got, s)
	}
	want := []string{"0 empty", "0 full/e2", "2 notes.md~", "2 photos/.DS_Store", "2 photos/._a.jpg", "2 photos/Thumbs.db", "3 web/node_modules 50", "3 app/__pycache__ 100", "4 old.iso"}
	if runtime.GOOS != "windows" {
		want = append(want[:2], append([]string{"1 dead link"}, want[2:]...)...)
	}
	// caches by size, the biggest first
	want[len(want)-3], want[len(want)-2] = want[len(want)-2], want[len(want)-3]
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Errorf("got\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
	if pr.Files.Load() == 0 {
		t.Error("no progress")
	}
}

func TestEmptyRoot(t *testing.T) {
	root := t.TempDir()
	os.MkdirAll(filepath.Join(root, "a", "b"), 0o755)
	items, err := Scan(context.Background(), vfs.NewLocal(), vfs.FromOS(root), Options{}, &Progress{})
	if err != nil || len(items) != 1 || items[0].Kind != Empty {
		t.Fatalf("the root itself is never listed, its empty child is: %v %v", items, err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := Scan(ctx, vfs.NewLocal(), vfs.FromOS(root), Options{}, &Progress{}); err == nil {
		t.Error("cancelled")
	}
}

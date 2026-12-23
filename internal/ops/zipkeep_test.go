package ops

import (
	"archive/zip"
	"context"
	"os"
	"path/filepath"
	"testing"

	"twinfm/internal/vfs"
)

// zipWith makes a zip holding the given files and opens it for writing.
func zipWith(t *testing.T, files ...string) (*vfs.Archive, string) {
	t.Helper()
	p := filepath.Join(t.TempDir(), "a.zip")
	f, err := os.Create(p)
	if err != nil {
		t.Fatal(err)
	}
	w := zip.NewWriter(f)
	for _, n := range files {
		fw, _ := w.Create(n)
		fw.Write([]byte(n))
	}
	w.Close()
	f.Close()
	a, err := vfs.OpenArchive(vfs.NewLocal(), vfs.FromOS(p))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { a.Close() })
	return a, p
}

// A folder moved out of an archive keeps the files the user chose to skip:
// an archive's Remove takes a whole folder at once.
func TestMoveKeepsSkipped(t *testing.T) {
	a, _ := zipWith(t, "D/keep.txt", "D/new.txt")
	dst := t.TempDir()
	os.MkdirAll(filepath.Join(dst, "D"), 0o755)
	os.WriteFile(filepath.Join(dst, "D", "keep.txt"), []byte("mine"), 0o644)
	l := vfs.NewLocal()
	e, _ := a.Stat("/D")
	c := &Copier{Src: a, Dst: l, Move: true, OnConflict: func(string, vfs.Entry, vfs.Entry) Resolution { return Skip }}
	if err := c.Run(context.Background(), []Item{{Path: "/D", Entry: e}}, vfs.FromOS(dst), ""); err != nil {
		t.Fatal(err)
	}
	if _, err := a.Stat("/D/keep.txt"); err != nil {
		t.Errorf("the skipped file is gone from the archive: %v", err)
	}
	if _, err := a.Stat("/D/new.txt"); err == nil {
		t.Error("the moved file is still in the archive")
	}
	if b, _ := os.ReadFile(filepath.Join(dst, "D", "keep.txt")); string(b) != "mine" {
		t.Errorf("the target's file changed: %q", b)
	}
}

// A file never takes the place of a folder of the same name.
func TestFileOverFolder(t *testing.T) {
	a, _ := zipWith(t, "x/inner.txt")
	src := filepath.Join(t.TempDir(), "x")
	os.WriteFile(src, []byte("file"), 0o644)
	l := vfs.NewLocal()
	e, _ := l.Stat(vfs.FromOS(src))
	c := &Copier{Src: l, Dst: a, OnConflict: func(string, vfs.Entry, vfs.Entry) Resolution { return Overwrite }}
	if err := c.Run(context.Background(), []Item{{Path: vfs.FromOS(src), Entry: e}}, "/", ""); err == nil {
		t.Error("no error")
	}
	if _, err := a.Stat("/x/inner.txt"); err != nil {
		t.Errorf("the folder's file is gone: %v", err)
	}
}

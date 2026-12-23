package vfs

import (
	"archive/zip"
	"os"
	"path/filepath"
	"testing"
)

// A zip from an old Windows tool names its folders "a\": a folder, not an
// empty file "a" holding the files below it.
func TestZipBackslashFolder(t *testing.T) {
	p := filepath.Join(t.TempDir(), "w.zip")
	f, _ := os.Create(p)
	zw := zip.NewWriter(f)
	zw.CreateHeader(&zip.FileHeader{Name: `a\`})
	w, _ := zw.Create(`a\b.txt`)
	w.Write([]byte("b"))
	zw.Close()
	f.Close()
	a, err := OpenArchive(NewLocal(), FromOS(p))
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	e, err := a.Stat("/a")
	if err != nil || !e.IsDir {
		t.Fatalf("a: %+v %v", e, err)
	}
	es, err := a.List("/")
	if err != nil || len(es) != 1 {
		t.Errorf("root lists %v %v", es, err)
	}
	if got := tarRead(t, a, "/a/b.txt"); got != "b" {
		t.Errorf("b.txt reads %q", got)
	}
	// a rewrite keeps it a folder
	w2, err := a.Create("/new.txt")
	if err != nil {
		t.Fatal(err)
	}
	w2.Write([]byte("n"))
	w2.Close()
	if err := a.Flush(); err != nil {
		t.Fatal(err)
	}
	if e, err := a.Stat("/a"); err != nil || !e.IsDir {
		t.Errorf("after a rewrite a: %+v %v", e, err)
	}
	if got := tarRead(t, a, "/a/b.txt"); got != "b" {
		t.Errorf("after a rewrite b.txt reads %q", got)
	}
}

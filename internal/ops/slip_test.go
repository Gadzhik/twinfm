package ops

import (
	"archive/zip"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"twinfm/internal/vfs"
)

// A zip whose names climb out with backslashes ("..\..\x", as a Windows
// tool may write them) is extracted inside the target folder.
func TestExtractStaysInside(t *testing.T) {
	dir := t.TempDir()
	zp := filepath.Join(dir, "a.zip")
	f, err := os.Create(zp)
	if err != nil {
		t.Fatal(err)
	}
	w := zip.NewWriter(f)
	for _, n := range []string{`..\..\evil.txt`, `ok\..\..\evil2.txt`, `sub\good.txt`, "good.txt"} {
		x, _ := w.Create(n)
		x.Write([]byte("x"))
	}
	w.Close()
	f.Close()
	dst := filepath.Join(dir, "out", "deep")
	os.MkdirAll(dst, 0o755)
	l := vfs.NewLocal()
	arch, err := vfs.OpenArchive(l, vfs.FromOS(zp))
	if err != nil {
		t.Fatal(err)
	}
	defer arch.Close()
	top, _ := arch.List("/")
	var items []Item
	for _, c := range top {
		items = append(items, Item{Path: arch.Join("/", c.Name), Entry: c})
	}
	if err := (&Copier{Src: arch, Dst: l}).Run(context.Background(), items, vfs.FromOS(dst), ""); err != nil {
		t.Fatal(err)
	}
	var got []string
	filepath.Walk(dir, func(p string, i os.FileInfo, _ error) error {
		if !i.IsDir() && p != zp {
			r, _ := filepath.Rel(dst, p)
			got = append(got, filepath.ToSlash(r))
		}
		return nil
	})
	if strings.Join(got, ",") != "evil.txt,evil2.txt,good.txt,sub/good.txt" {
		t.Errorf("%q", got)
	}
}

// a name that is a path is never written: from a server where a
// backslash is a plain character, say
func TestSafeName(t *testing.T) {
	for _, n := range []string{"..", ".", "", `..\x`, "a/b"} {
		if safeName(n) == nil {
			t.Errorf("%q passed", n)
		}
	}
	if err := safeName("report (2).txt"); err != nil {
		t.Error(err)
	}
}

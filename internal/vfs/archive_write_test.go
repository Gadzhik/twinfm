package vfs

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/ulikunitz/xz"
)

// makeArchive writes files (name -> content; "x/" = directory) in kind.
func makeArchive(t *testing.T, path, kind string, files [][2]string) {
	t.Helper()
	var buf bytes.Buffer
	switch kind {
	case "zip":
		zw := zip.NewWriter(&buf)
		for _, f := range files {
			h := &zip.FileHeader{Name: f[0], Method: zip.Deflate}
			if f[0] == "mimetype" {
				h.Method = zip.Store
			}
			w, _ := zw.CreateHeader(h)
			w.Write([]byte(f[1]))
		}
		zw.Close()
	default:
		var w io.Writer = &buf
		var c io.Closer
		switch kind {
		case "tgz":
			g := gzip.NewWriter(&buf)
			w, c = g, g
		case "txz":
			x, _ := xz.NewWriter(&buf)
			w, c = x, x
		}
		tw := tar.NewWriter(w)
		for _, f := range files {
			if f[0][len(f[0])-1] == '/' {
				tw.WriteHeader(&tar.Header{Typeflag: tar.TypeDir, Name: f[0], Mode: 0o755})
				continue
			}
			tw.WriteHeader(&tar.Header{Typeflag: tar.TypeReg, Name: f[0], Mode: 0o644, Size: int64(len(f[1]))})
			tw.Write([]byte(f[1]))
		}
		tw.Close()
		if c != nil {
			c.Close()
		}
	}
	if err := os.WriteFile(path, buf.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}
}

func readAll(t *testing.T, f FS, p string) string {
	t.Helper()
	r, err := f.Open(p)
	if err != nil {
		t.Fatalf("open %s: %v", p, err)
	}
	defer r.Close()
	b, _ := io.ReadAll(r)
	return string(b)
}

func writeFile(t *testing.T, f FS, p, s string) {
	t.Helper()
	w, err := f.Create(p)
	if err != nil {
		t.Fatalf("create %s: %v", p, err)
	}
	io.WriteString(w, s)
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
}

func TestArchiveWrite(t *testing.T) {
	l := NewLocal()
	for _, kind := range []string{"zip", "tar", "tgz", "txz"} {
		ext := map[string]string{"zip": ".zip", "tar": ".tar", "tgz": ".tar.gz", "txz": ".tar.xz"}[kind]
		p := filepath.Join(t.TempDir(), "a"+ext)
		makeArchive(t, p, kind, [][2]string{{"d/", ""}, {"d/e/f.txt", "deep"}, {"top.txt", "top"}, {"keep.txt", "keep"}})
		a, err := OpenArchive(l, FromOS(p))
		if err != nil {
			t.Fatal(kind, err)
		}
		if a.ReadOnly() {
			t.Fatal(kind, "read-only")
		}
		writeFile(t, a, "/d/new.txt", "new file")
		writeFile(t, a, "/keep.txt", "replaced")
		if err := MkdirAll(a, "/empty/inner"); err != nil {
			t.Fatal(kind, err)
		}
		if err := a.Rename("/top.txt", "/d/moved.txt"); err != nil {
			t.Fatal(kind, err)
		}
		if err := a.Remove("/d/e"); err != nil {
			t.Fatal(kind, err)
		}
		// changes are visible before saving
		if readAll(t, a, "/d/new.txt") != "new file" || readAll(t, a, "/d/moved.txt") != "top" {
			t.Fatal(kind, "pending contents")
		}
		if err := a.Flush(); err != nil {
			t.Fatal(kind, "flush:", err)
		}
		if readAll(t, a, "/d/moved.txt") != "top" { // reindexed archive still reads
			t.Fatal(kind, "after flush")
		}
		a.Close()

		b, err := OpenArchive(l, FromOS(p))
		if err != nil {
			t.Fatal(kind, "reopen:", err)
		}
		for name, want := range map[string]string{"/d/new.txt": "new file", "/keep.txt": "replaced", "/d/moved.txt": "top"} {
			if got := readAll(t, b, name); got != want {
				t.Fatalf("%s %s: %q", kind, name, got)
			}
		}
		if _, err := b.Stat("/top.txt"); err == nil {
			t.Fatal(kind, "old name still there")
		}
		if _, err := b.Stat("/d/e"); err == nil {
			t.Fatal(kind, "removed folder still there")
		}
		if e, err := b.Stat("/empty/inner"); err != nil || !e.IsDir {
			t.Fatal(kind, "empty folder lost", err)
		}
		b.Close()
		if bt, err := exec.LookPath("bsdtar"); err == nil { // other tools can read it
			if out, err := exec.Command(bt, "-tf", p).CombinedOutput(); err != nil {
				t.Fatalf("%s: bsdtar: %v %s", kind, err, out)
			}
		}
	}
}

func TestArchiveWriteKeepsZipOrder(t *testing.T) {
	p := filepath.Join(t.TempDir(), "book.epub")
	makeArchive(t, p, "zip", [][2]string{{"mimetype", "application/epub+zip"}, {"META-INF/container.xml", "<x/>"}, {"a.html", "a"}})
	a, err := OpenArchive(NewLocal(), FromOS(p))
	if err != nil {
		t.Fatal(err)
	}
	writeFile(t, a, "/b.html", "b")
	a.Rename("/a.html", "/c.html")
	if err := a.Close(); err != nil { // Close saves
		t.Fatal(err)
	}
	zr, err := zip.OpenReader(p)
	if err != nil {
		t.Fatal(err)
	}
	defer zr.Close()
	if zr.File[0].Name != "mimetype" || zr.File[0].Method != zip.Store {
		t.Fatalf("first entry %s method %d", zr.File[0].Name, zr.File[0].Method)
	}
	if len(zr.File) != 4 {
		t.Fatalf("%d entries", len(zr.File))
	}
}

func TestArchiveAutoFlushAndNested(t *testing.T) {
	dir := t.TempDir()
	// inner.zip inside outer.zip
	var inner bytes.Buffer
	zw := zip.NewWriter(&inner)
	w, _ := zw.Create("x.txt")
	w.Write([]byte("x"))
	zw.Close()
	outerPath := filepath.Join(dir, "outer.zip")
	makeArchive(t, outerPath, "zip", [][2]string{{"inner.zip", inner.String()}})
	outer, err := OpenArchive(NewLocal(), FromOS(outerPath))
	if err != nil {
		t.Fatal(err)
	}
	in, err := OpenArchive(outer, "/inner.zip")
	if err != nil {
		t.Fatal(err)
	}
	flushed := make(chan error, 1)
	in.OnFlush = func(err error) { flushed <- err }
	writeFile(t, in, "/y.txt", "why")
	select { // saved by itself shortly after the change
	case err := <-flushed:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("no automatic flush")
	}
	in.Close()
	outer.Close()
	o2, _ := OpenArchive(NewLocal(), FromOS(outerPath))
	defer o2.Close()
	i2, err := OpenArchive(o2, "/inner.zip")
	if err != nil {
		t.Fatal(err)
	}
	defer i2.Close()
	if readAll(t, i2, "/y.txt") != "why" || readAll(t, i2, "/x.txt") != "x" {
		t.Fatal("nested archive not updated")
	}
}

func TestArchiveReadOnlyFormats(t *testing.T) {
	a := &Archive{kind: "7z", parent: NewLocal()}
	if !a.ReadOnly() {
		t.Fatal("7z writable")
	}
	if _, err := a.Create("/x"); !errors.Is(err, ErrReadOnly) {
		t.Fatal(err)
	}
}

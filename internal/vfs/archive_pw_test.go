package vfs

import (
	"archive/zip"
	"errors"
	"io"
	"os"
	"path/filepath"
	"testing"
	"time"

	"twinfm/internal/sevenz"
	"twinfm/internal/zipcrypt"
)

func writeAESZip(t *testing.T, path, password string, files map[string]string) {
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	zw := zip.NewWriter(f)
	for name, data := range files {
		w, err := zipcrypt.Create(zw, &zip.FileHeader{Name: name, Method: zip.Deflate, Modified: time.Now()}, password)
		if err != nil {
			t.Fatal(err)
		}
		io.WriteString(w, data)
		w.Close()
	}
	zw.Close()
	f.Close()
}

func readArch(t *testing.T, a *Archive, p string) (string, error) {
	r, err := a.Open(p)
	if err != nil {
		return "", err
	}
	defer r.Close()
	b, err := io.ReadAll(r)
	return string(b), err
}

func TestArchivePassword(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "secret.zip")
	writeAESZip(t, p, "pw", map[string]string{"a.txt": "alpha", "sub/b.txt": "beta"})
	l := NewLocal()
	vp := FromOS(p)

	// no password: the list shows, the files do not open
	a, err := OpenArchive(l, vp)
	if err != nil {
		t.Fatal(err)
	}
	if !a.NeedsPassword() {
		t.Error("NeedsPassword false")
	}
	if _, err := readArch(t, a, "/a.txt"); !errors.Is(err, ErrNeedPassword) {
		t.Errorf("no password: %v", err)
	}
	a.Close()

	if _, err := OpenArchivePassword(l, vp, "wrong"); !errors.Is(err, ErrBadPassword) {
		t.Fatalf("wrong password: %v", err)
	}

	a, err = OpenArchivePassword(l, vp, "pw")
	if err != nil {
		t.Fatal(err)
	}
	if a.NeedsPassword() || !a.Encrypted() {
		t.Error("flags")
	}
	if s, err := readArch(t, a, "/sub/b.txt"); err != nil || s != "beta" {
		t.Fatalf("%q %v", s, err)
	}
	// a new file in an encrypted archive is encrypted too; a renamed one stays readable
	w, err := a.Create("/c.txt")
	if err != nil {
		t.Fatal(err)
	}
	io.WriteString(w, "gamma")
	w.Close()
	if err := a.Rename("/a.txt", "/a2.txt"); err != nil {
		t.Fatal(err)
	}
	if err := a.Close(); err != nil {
		t.Fatal(err)
	}
	zr, err := zip.OpenReader(p)
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range zr.File {
		if !zipcrypt.Encrypted(f) {
			t.Errorf("%s is not encrypted", f.Name)
		}
	}
	zr.Close()
	a, err = OpenArchivePassword(l, vp, "pw")
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	for name, want := range map[string]string{"/c.txt": "gamma", "/a2.txt": "alpha", "/sub/b.txt": "beta"} {
		if s, err := readArch(t, a, name); err != nil || s != want {
			t.Errorf("%s: %q %v", name, s, err)
		}
	}
}

func TestArchivePassword7z(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "s.7z")
	f, _ := os.Create(p)
	w, _ := sevenz.NewWriter(f, "pw")
	for _, n := range []string{"a.txt", "b.txt"} {
		fw, _ := w.Create(n, 0o644, time.Now())
		io.WriteString(fw, "content of "+n)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	f.Close()
	l, vp := NewLocal(), FromOS(p)
	a, err := OpenArchive(l, vp)
	if err != nil {
		t.Fatal(err)
	}
	if !a.NeedsPassword() {
		t.Error("NeedsPassword false")
	}
	if _, err := readArch(t, a, "/a.txt"); !errors.Is(err, ErrNeedPassword) {
		t.Errorf("no password: %v", err)
	}
	a.Close()
	if _, err := OpenArchivePassword(l, vp, "wrong"); !errors.Is(err, ErrBadPassword) {
		t.Errorf("wrong password: %v", err)
	}
	a, err = OpenArchivePassword(l, vp, "pw")
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	for _, n := range []string{"b.txt", "a.txt", "b.txt"} {
		if s, err := readArch(t, a, "/"+n); err != nil || s != "content of "+n {
			t.Errorf("%s: %q %v", n, s, err)
		}
	}
}

// A 7z whose list of files is encrypted too (7-Zip's "Encrypt file
// names", -mhe=on) asks for the password instead of failing to open.
func TestArchivePassword7zHeaders(t *testing.T) {
	l, vp := NewLocal(), FromOS(filepath.Join("testdata", "headers-encrypted.7z")) // 7z a -mhe=on -ppw
	if abs, err := filepath.Abs(filepath.Join("testdata", "headers-encrypted.7z")); err == nil {
		vp = FromOS(abs)
	}
	if _, err := OpenArchive(l, vp); !errors.Is(err, ErrNeedPassword) {
		t.Fatalf("no password: %v", err)
	}
	if _, err := OpenArchivePassword(l, vp, "wrong"); !errors.Is(err, ErrBadPassword) {
		t.Errorf("wrong password: %v", err)
	}
	a, err := OpenArchivePassword(l, vp, "pw")
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	for _, n := range []string{"a.txt", "b.txt"} {
		if s, err := readArch(t, a, "/"+n); err != nil || s != "content of "+n {
			t.Errorf("%s: %q %v", n, s, err)
		}
	}
}

// 7z keeps times in UTC: the panel shows them in local time, as for every
// other file.
func TestArchive7zLocalTime(t *testing.T) {
	abs, _ := filepath.Abs(filepath.Join("testdata", "headers-encrypted.7z"))
	a, err := OpenArchivePassword(NewLocal(), FromOS(abs), "pw")
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	e, err := a.Stat("/a.txt")
	if err != nil {
		t.Fatal(err)
	}
	if e.ModTime.Location() != time.Local {
		t.Errorf("time in %v, not local", e.ModTime.Location())
	}
}

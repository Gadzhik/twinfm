package pdftools

import (
	"context"
	"errors"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"testing"
)

// pdf makes a PDF of n pages (from n pictures) in dir.
func pdf(t *testing.T, dir, name string, n int) string {
	t.Helper()
	var pics []string
	for i := 0; i < n; i++ {
		img := image.NewRGBA(image.Rect(0, 0, 60, 40+i))
		for x := 0; x < 60; x++ {
			img.Set(x, 5, color.RGBA{uint8(40 * i), 100, 200, 255})
		}
		p := filepath.Join(t.TempDir(), "p.png")
		f, _ := os.Create(p)
		png.Encode(f, img)
		f.Close()
		pics = append(pics, p)
	}
	out, err := FromPictures(context.Background(), pics, filepath.Join(dir, name))
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func pages(t *testing.T, f string) int {
	t.Helper()
	n, err := Pages(context.Background(), f)
	if err != nil {
		t.Fatal(f, err)
	}
	return n
}

func TestTools(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	a := pdf(t, dir, "a.pdf", 3)
	b := pdf(t, dir, "b.pdf", 2)
	if pages(t, a) != 3 {
		t.Fatal("pictures to PDF")
	}
	j, err := Join(ctx, []string{a, b}, filepath.Join(dir, "a.pdf"))
	if err != nil || filepath.Base(j) != "a (2).pdf" || pages(t, j) != 5 {
		t.Fatal("join:", j, err)
	}
	if pages(t, a) != 3 {
		t.Fatal("the original was changed")
	}
	k, err := Keep(ctx, j, "5,1", filepath.Join(dir, "k.pdf"))
	if err != nil || pages(t, k) != 2 {
		t.Fatal("keep:", err)
	}
	r, err := Remove(ctx, j, "2-3", filepath.Join(dir, "r.pdf"))
	if err != nil || pages(t, r) != 3 {
		t.Fatal("remove:", err)
	}
	if _, err := Keep(ctx, j, "", filepath.Join(dir, "x.pdf")); err == nil {
		t.Error("keep without pages")
	}
	if _, err := Rotate(ctx, a, 90, "1", filepath.Join(dir, "rot.pdf")); err != nil {
		t.Fatal("rotate:", err)
	}
	if _, err := Rotate(ctx, a, 45, "", filepath.Join(dir, "rot.pdf")); err == nil {
		t.Error("45 degrees")
	}
	s, before, after, err := Smaller(ctx, j, filepath.Join(dir, "small.pdf"))
	if err != nil || before == 0 || after == 0 || pages(t, s) != 5 {
		t.Fatal("smaller:", err, before, after)
	}
	d, err := Split(ctx, b)
	if err != nil {
		t.Fatal("split:", err)
	}
	if es, _ := os.ReadDir(d); len(es) != 2 || filepath.Base(d) != "b pages" {
		t.Fatal("split into", d, len(es))
	}
	l, err := Lock(ctx, a, "секрет 1", filepath.Join(dir, "locked.pdf"))
	if err != nil {
		t.Fatal("lock:", err)
	}
	if _, err := Pages(ctx, l); err == nil {
		t.Log("pdfcpu counts the pages of a locked PDF") // counting may need no password
	}
	if _, err := Unlock(ctx, l, "wrong", filepath.Join(dir, "u.pdf")); !errors.Is(err, ErrPassword) {
		t.Errorf("a wrong password: %v", err)
	}
	u, err := Unlock(ctx, l, "секрет 1", filepath.Join(dir, "u.pdf"))
	if err != nil || pages(t, u) != 3 {
		t.Fatal("unlock:", err)
	}
	// nothing half-written is left behind
	if m, _ := filepath.Glob(filepath.Join(dir, ".twinfm-pdf-*")); len(m) != 0 {
		t.Error("temporary files left:", m)
	}
	if _, err := Join(ctx, []string{a, filepath.Join(dir, "missing.pdf")}, filepath.Join(dir, "m.pdf")); err == nil {
		t.Error("join with a missing file")
	}
	if m, _ := filepath.Glob(filepath.Join(dir, ".twinfm-pdf-*")); len(m) != 0 {
		t.Error("temporary files left after a failure:", m)
	}
}

func TestNoConfigWritten(t *testing.T) {
	home := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", home)
	t.Setenv("HOME", home)
	t.Setenv("AppData", home)
	pdf(t, t.TempDir(), "a.pdf", 1)
	if es, _ := os.ReadDir(home); len(es) != 0 {
		t.Errorf("pdfcpu wrote to the config folder: %v", es)
	}
}

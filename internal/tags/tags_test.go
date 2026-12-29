package tags

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestParse(t *testing.T) {
	if g := strings.Join(Parse(" red,,Work , red, work,x "), "|"); g != "red|Work|x" {
		t.Error(g)
	}
	if g := strings.Join(Sorted([]string{"zeta", "blue", "Alpha", "red"}), "|"); g != "red|blue|Alpha|zeta" {
		t.Error(g)
	}
	if g := strings.Join(Without(With([]string{"a"}, "b,c"), "A"), "|"); g != "b c" {
		t.Error(g)
	}
	if _, ok := Colour("Red"); !ok {
		t.Error("Red is a colour")
	}
}

func TestOnDisk(t *testing.T) {
	dir := t.TempDir()
	f := filepath.Join(dir, "a b.txt")
	os.WriteFile(f, []byte("x"), 0o644)
	old := time.Date(2020, 1, 2, 3, 4, 5, 0, time.UTC)
	os.Chtimes(f, old, old)
	if err := Set(f, []string{"red", "Работа"}); errors.Is(err, ErrUnsupported) {
		t.Skip("the temporary folder's drive keeps no tags")
	} else if err != nil {
		t.Fatal(err)
	}
	if l, err := Get(f); err != nil || strings.Join(l, "|") != "red|Работа" {
		t.Fatal(l, err)
	}
	if fi, _ := os.Stat(f); !fi.ModTime().Equal(old) {
		t.Error("the time changed:", fi.ModTime())
	}
	d := filepath.Join(dir, "folder")
	os.Mkdir(d, 0o755)
	if err := Set(d, []string{"blue"}); err != nil {
		t.Fatal("a folder:", err)
	}
	g := filepath.Join(dir, "copy.txt")
	os.WriteFile(g, []byte("x"), 0o644)
	Copy(f, g)
	if l, _ := Get(g); len(l) != 2 {
		t.Error("copied:", l)
	}
	if err := Set(f, nil); err != nil {
		t.Fatal(err)
	}
	if l, err := Get(f); err != nil || len(l) != 0 {
		t.Error("removed:", l, err)
	}
	if err := Set(f, nil); err != nil {
		t.Error("removing none:", err)
	}
	if _, err := Get(filepath.Join(dir, "missing")); err == nil {
		t.Error("a missing file")
	}
}

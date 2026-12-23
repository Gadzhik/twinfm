package vfs

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

// A junction (mklink /J, no administrator needed) is a link to a folder:
// entered like one, never walked into when deleted.
func TestJunction(t *testing.T) {
	dir := t.TempDir()
	real := filepath.Join(dir, "real")
	os.Mkdir(real, 0o755)
	os.WriteFile(filepath.Join(real, "keep.txt"), []byte("keep"), 0o644)
	link := filepath.Join(dir, "link")
	if out, err := exec.Command("cmd", "/c", "mklink", "/J", link, real).CombinedOutput(); err != nil {
		t.Skip(string(out))
	}
	l := NewLocal()
	es, err := l.List(FromOS(dir))
	if err != nil {
		t.Fatal(err)
	}
	var got Entry
	for _, e := range es {
		if e.Name == "link" {
			got = e
		}
	}
	if !got.IsDir || !got.IsLink {
		t.Fatalf("%+v", got)
	}
	if e, err := l.Stat(FromOS(link)); err != nil || !e.IsDir || !e.IsLink {
		t.Fatalf("%+v %v", e, err)
	}
	if es, err := l.List(FromOS(link)); err != nil || len(es) != 1 || es[0].Name != "keep.txt" {
		t.Fatalf("%v %v", es, err)
	}
	// deleting the junction leaves the folder it leads to
	if err := RemoveAll(l, FromOS(link)); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Lstat(link); !os.IsNotExist(err) {
		t.Error("the junction is still there")
	}
	if b, err := os.ReadFile(filepath.Join(real, "keep.txt")); err != nil || string(b) != "keep" {
		t.Errorf("the folder behind it: %q %v", b, err)
	}
}

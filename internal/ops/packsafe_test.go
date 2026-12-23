package ops

import (
	"archive/zip"
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"testing"
	"time"

	"twinfm/internal/vfs"
)

// Packing never writes over a file that is there: an older archive of the
// same name, or one of the files packed.
func TestPackKeepsExisting(t *testing.T) {
	dir := t.TempDir()
	l := vfs.NewLocal()
	old := filepath.Join(dir, "D.zip")
	os.WriteFile(old, []byte("an older backup"), 0o644)
	os.WriteFile(filepath.Join(dir, "a.txt"), []byte("a"), 0o644)
	e, _ := l.Stat(vfs.FromOS(filepath.Join(dir, "a.txt")))
	items := []Item{{Path: vfs.FromOS(filepath.Join(dir, "a.txt")), Entry: e}}
	err := Pack(context.Background(), l, items, l, vfs.FromOS(old), nil)
	if !errors.Is(err, fs.ErrExist) {
		t.Errorf("err %v, want ErrExist", err)
	}
	if b, _ := os.ReadFile(old); string(b) != "an older backup" {
		t.Errorf("the old archive is now %q", b)
	}
}

// A folder packed into an archive inside it does not pack the archive
// being written.
func TestPackIntoItself(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "D")
	os.MkdirAll(filepath.Join(dir, "sub"), 0o755)
	os.WriteFile(filepath.Join(dir, "big.bin"), make([]byte, 3<<20), 0o644)
	l := vfs.NewLocal()
	e, _ := l.Stat(vfs.FromOS(dir))
	arch := filepath.Join(dir, "sub", "D.zip")
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	if err := Pack(ctx, l, []Item{{Path: vfs.FromOS(dir), Entry: e}}, l, vfs.FromOS(arch), nil); err != nil {
		t.Fatal(err)
	}
	zr, err := zip.OpenReader(arch)
	if err != nil {
		t.Fatal(err)
	}
	defer zr.Close()
	for _, f := range zr.File {
		if filepath.Base(f.Name) == "D.zip" {
			t.Errorf("the archive holds itself (%d bytes)", f.UncompressedSize64)
		}
	}
}

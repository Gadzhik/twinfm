package vfs

import (
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

// archives created with the system bsdtar (libarchive); skipped if missing.
func TestArchiveFormats(t *testing.T) {
	if _, err := exec.LookPath("bsdtar"); err != nil {
		t.Skip("bsdtar not installed")
	}
	src := t.TempDir()
	os.MkdirAll(filepath.Join(src, "d", "e"), 0o755)
	os.WriteFile(filepath.Join(src, "d", "e", "f.txt"), []byte("deep file"), 0o644)
	os.WriteFile(filepath.Join(src, "top.txt"), []byte("top"), 0o644)
	out := t.TempDir()
	cases := map[string][]string{
		"a.tar.xz": {"-cJf"},
		"a.7z":     {"--format", "7zip", "-cf"},
		"a.zip":    {"--format", "zip", "-cf"},
		"a.tar.gz": {"-czf"},
	}
	l := NewLocal()
	for name, args := range cases {
		arch := filepath.Join(out, name)
		cmd := exec.Command("bsdtar", append(append(args, arch), "-C", src, "d", "top.txt")...)
		if b, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("%s: bsdtar: %v %s", name, err, b)
		}
		a, err := OpenArchive(l, FromOS(arch))
		if err != nil {
			t.Fatalf("%s: open: %v", name, err)
		}
		es, err := a.List("/d/e")
		if err != nil || len(es) != 1 || es[0].Name != "f.txt" || es[0].Size != 9 {
			t.Fatalf("%s: list: %v %+v", name, err, es)
		}
		r, err := a.Open("/d/e/f.txt")
		if err != nil {
			t.Fatalf("%s: open file: %v", name, err)
		}
		b, _ := io.ReadAll(r)
		r.Close()
		if string(b) != "deep file" {
			t.Fatalf("%s: content %q", name, b)
		}
		a.Close()
	}
}

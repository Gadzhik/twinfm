package vfs

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

// A target that is open for a moment (a virus scanner, a preview) must not
// make the archive rewrite fail.
func TestReplaceFileWhileOpen(t *testing.T) {
	dir := t.TempDir()
	src, dst := filepath.Join(dir, "new.tmp"), filepath.Join(dir, "a.zip")
	os.WriteFile(src, []byte("new"), 0o644)
	os.WriteFile(dst, []byte("old"), 0o644)
	f, err := os.Open(dst) // Go opens without FILE_SHARE_DELETE on Windows
	if err != nil {
		t.Fatal(err)
	}
	go func() { time.Sleep(150 * time.Millisecond); f.Close() }()
	if err := replaceFile(src, dst); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(dst); string(b) != "new" {
		t.Fatalf("dst = %q", b)
	}
}

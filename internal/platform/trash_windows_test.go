//go:build windows

package platform

import (
	"os"
	"path/filepath"
	"testing"
	"unsafe"
)

func TestSHFileOpStructLayout(t *testing.T) {
	// SHFILEOPSTRUCTW: 56 bytes on 64-bit Windows, 30 packed on 32-bit
	// (where this naturally aligned struct would not fit).
	if unsafe.Sizeof(uintptr(0)) == 8 && unsafe.Sizeof(shFileOpStruct{}) != 56 {
		t.Fatalf("size %d", unsafe.Sizeof(shFileOpStruct{}))
	}
}

// Sends real files to the Recycle Bin: run with TWINFM_TEST_TRASH=1.
func TestTrashWindows(t *testing.T) {
	if os.Getenv("TWINFM_TEST_TRASH") == "" {
		t.Skip("set TWINFM_TEST_TRASH=1 to put test files into the Recycle Bin")
	}
	dir := t.TempDir()
	file := filepath.Join(dir, "twinfm trash test ' ü.txt")
	sub := filepath.Join(dir, "twinfm trash test dir")
	os.WriteFile(file, []byte("x"), 0o644)
	os.MkdirAll(filepath.Join(sub, "inner"), 0o755)
	os.WriteFile(filepath.Join(sub, "inner", "f.txt"), []byte("y"), 0o644)
	for _, p := range []string{file, filepath.ToSlash(sub)} { // either slash style
		if err := Trash(p); err != nil {
			t.Fatal(err)
		}
		if _, err := os.Stat(p); !os.IsNotExist(err) {
			t.Fatalf("%s still there: %v", p, err)
		}
	}
	if err := Trash(filepath.Join(dir, "missing")); err == nil {
		t.Fatal("no error for a missing file")
	}
}

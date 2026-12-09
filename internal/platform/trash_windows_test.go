//go:build windows

package platform

import (
	"os"
	"path/filepath"
	"testing"
	"unsafe"

	"golang.org/x/sys/windows"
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

func TestDecodeCodePage(t *testing.T) {
	// "Привет" in CP866, as cmd.exe writes it on Russian Windows
	got, ok := decodeCodePage([]byte{0x8F, 0xE0, 0xA8, 0xA2, 0xA5, 0xE2}, 866)
	if !ok || got != "Привет" {
		t.Fatalf("%q %v", got, ok)
	}
	if s := decodeOutput([]byte("уже UTF-8")); s != "уже UTF-8" {
		t.Fatalf("utf-8 changed: %q", s)
	}
}

// Console programs get no window, but their output still arrives.
func TestHideWindowKeepsOutput(t *testing.T) {
	out, err := RunShell(t.TempDir(), "echo hidden")
	if err != nil || out == "" {
		t.Fatalf("%q %v", out, err)
	}
}

func TestSetHidden(t *testing.T) {
	p := filepath.Join(t.TempDir(), "h.txt")
	os.WriteFile(p, []byte("x"), 0o644)
	attrs := func() uint32 {
		u, _ := windows.UTF16PtrFromString(p)
		a, err := windows.GetFileAttributes(u)
		if err != nil {
			t.Fatal(err)
		}
		return a
	}
	if err := SetHidden(p, true); err != nil || attrs()&windows.FILE_ATTRIBUTE_HIDDEN == 0 {
		t.Fatalf("not hidden: %v", err)
	}
	if err := SetHidden(p, false); err != nil || attrs()&windows.FILE_ATTRIBUTE_HIDDEN != 0 {
		t.Fatalf("still hidden: %v", err)
	}
}

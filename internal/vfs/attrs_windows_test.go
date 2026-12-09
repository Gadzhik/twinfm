package vfs

import (
	"os"
	"path/filepath"
	"syscall"
	"testing"
)

func TestWindowsAttrsAndHidden(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "secret.txt")
	os.WriteFile(p, []byte("x"), 0o644)
	os.WriteFile(filepath.Join(dir, "plain.txt"), []byte("x"), 0o644)
	u, _ := syscall.UTF16PtrFromString(p)
	if err := syscall.SetFileAttributes(u, syscall.FILE_ATTRIBUTE_HIDDEN|syscall.FILE_ATTRIBUTE_READONLY); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { syscall.SetFileAttributes(u, syscall.FILE_ATTRIBUTE_NORMAL) })
	es, err := NewLocal().List(FromOS(dir))
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]Entry{}
	for _, e := range es {
		got[e.Name] = e
	}
	if s := got["secret.txt"].Attrs; s != "RH--" {
		t.Errorf("secret.txt attrs %q, want RH--", s)
	}
	if !got["secret.txt"].Hidden() || got["plain.txt"].Hidden() {
		t.Errorf("hidden: secret %v plain %v", got["secret.txt"].Hidden(), got["plain.txt"].Hidden())
	}
	if s := got["plain.txt"].Attrs; len(s) != 4 || s[0] != '-' || s[1] != '-' {
		t.Errorf("plain.txt attrs %q", s)
	}
}

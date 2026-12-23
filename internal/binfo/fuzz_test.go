package binfo

import (
	"os"
	"path/filepath"
	"testing"
)

// A program file comes from anywhere: no input may crash inspecting it.
func FuzzInspect(f *testing.F) {
	if exe, err := os.Executable(); err == nil {
		if b, err := os.ReadFile(exe); err == nil && len(b) > 4096 {
			f.Add(b[:4096])
		}
	}
	f.Add([]byte("MZ\x90\x00"))
	f.Add([]byte("\x7fELF\x02\x01\x01\x00"))
	dir := f.TempDir()
	f.Fuzz(func(t *testing.T, b []byte) {
		p := filepath.Join(dir, "x.bin")
		if err := os.WriteFile(p, b, 0o644); err != nil {
			t.Skip()
		}
		Inspect(p)
	})
}

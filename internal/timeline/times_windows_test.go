package timeline

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// NTFS keeps a change time: a modification time set by hand ahead of it
// is told, as on Linux
func TestWindowsChangeTime(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "set.txt")
	os.WriteFile(p, []byte("x"), 0o644)
	f, err := stat(p)
	if err != nil {
		t.Fatal(err)
	}
	if f.Times.C.IsZero() || time.Since(f.Times.C) > time.Minute {
		t.Skip("no change time here (not NTFS?):", f.Times.C)
	}
	ahead := time.Now().Add(3 * time.Hour)
	os.Chtimes(p, ahead, ahead)
	if f, _ = stat(p); !strings.Contains(odd(f.Times), "metadata change") {
		t.Errorf("not told: m %v c %v: %q", f.Times.M, f.Times.C, odd(f.Times))
	}
}

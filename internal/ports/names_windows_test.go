package ports

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// another user's processes are named too (System is not ours)
func TestSnapshotNames(t *testing.T) {
	n := snapshotNames()
	exe, _ := os.Executable()
	if !strings.EqualFold(n[int32(os.Getpid())], filepath.Base(exe)) {
		t.Errorf("own name %q, want %q", n[int32(os.Getpid())], filepath.Base(exe))
	}
	if n[4] != "System" {
		t.Errorf("pid 4 is %q", n[4])
	}
}

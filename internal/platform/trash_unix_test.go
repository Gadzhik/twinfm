//go:build !windows

package platform

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

// A file on another drive goes to that drive's .Trash-<uid>, with its path
// relative to the drive's top folder; one on the home drive to the home
// trash.
func TestTrashOtherDrive(t *testing.T) {
	data, drive := t.TempDir(), t.TempDir()
	t.Setenv("XDG_DATA_HOME", data)
	old := otherDeviceOf
	defer func() { otherDeviceOf = old }()
	otherDeviceOf = func(abs, _ string) (string, bool) {
		if strings.HasPrefix(abs, drive) {
			return drive, true
		}
		return "", false
	}
	os.MkdirAll(filepath.Join(drive, "docs"), 0o755)
	far, near := filepath.Join(drive, "docs", "setup.msi"), filepath.Join(data, "note.txt")
	os.WriteFile(far, []byte("x"), 0o644)
	os.WriteFile(near, []byte("x"), 0o644)
	if err := trashFreedesktop(far); err != nil {
		t.Fatal(err)
	}
	if err := trashFreedesktop(near); err != nil {
		t.Fatal(err)
	}
	tr := filepath.Join(drive, ".Trash-"+strconv.Itoa(os.Getuid()))
	if _, err := os.Stat(filepath.Join(tr, "files", "setup.msi")); err != nil {
		t.Error(err)
	}
	if fi, err := os.Stat(tr); err != nil || fi.Mode().Perm() != 0o700 {
		t.Errorf("drive trash: %v %v", fi, err)
	}
	info, _ := os.ReadFile(filepath.Join(tr, "info", "setup.msi.trashinfo"))
	if !strings.Contains(string(info), "Path=docs/setup.msi\n") {
		t.Errorf("info:\n%s", info)
	}
	if _, err := os.Stat(filepath.Join(data, "Trash", "files", "note.txt")); err != nil {
		t.Error(err)
	}
	// a .Trash-<uid> that is a link is not used
	other := t.TempDir()
	drive2 := t.TempDir()
	os.Symlink(other, filepath.Join(drive2, ".Trash-"+strconv.Itoa(os.Getuid())))
	if _, err := topTrash(drive2); err == nil {
		t.Error("a link was taken as the trash")
	}
}

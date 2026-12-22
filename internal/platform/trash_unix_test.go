//go:build !windows

package platform

import (
	"errors"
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
	old, oldSys := otherDeviceOf, systemMountOf
	defer func() { otherDeviceOf, systemMountOf = old, oldSys }()
	systemMountOf = func(string) bool { return false } // t.TempDir may be on /tmp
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

// On a system drive such as /tmp the desktop keeps no trash: the file stays
// and ErrNoTrash says why, with no .Trash-<uid> made there.
func TestNoTrashOnSystemDrive(t *testing.T) {
	data, drive := t.TempDir(), t.TempDir()
	t.Setenv("XDG_DATA_HOME", data)
	old, oldSys := otherDeviceOf, systemMountOf
	defer func() { otherDeviceOf, systemMountOf = old, oldSys }()
	otherDeviceOf = func(abs, _ string) (string, bool) { return drive, strings.HasPrefix(abs, drive) }
	systemMountOf = func(top string) bool { return top == drive }
	f := filepath.Join(drive, "a.txt")
	os.WriteFile(f, []byte("x"), 0o644)
	if top, no := NoTrash(f); !no || top != drive {
		t.Errorf("NoTrash = %q %v", top, no)
	}
	if err := trashFreedesktop(f); !errors.Is(err, ErrNoTrash) {
		t.Errorf("err = %v", err)
	}
	if _, err := os.Stat(f); err != nil {
		t.Error("the file is gone")
	}
	if _, err := os.Stat(filepath.Join(drive, ".Trash-"+strconv.Itoa(os.Getuid()))); err == nil {
		t.Error("a trash was made on the system drive")
	}
	if _, no := NoTrash(filepath.Join(data, "b.txt")); no {
		t.Error("the home drive has a trash")
	}
}

func TestSystemMount(t *testing.T) {
	mi := filepath.Join(t.TempDir(), "mountinfo")
	os.WriteFile(mi, []byte(`22 1 0:21 / / rw,relatime - btrfs /dev/nvme0n1p2 rw
30 22 0:30 / /tmp rw,nosuid - tmpfs tmpfs rw
31 22 8:1 / /mnt/usb rw - vfat /dev/sda1 rw
32 22 0:40 / /mnt/ram rw - tmpfs tmpfs rw
33 22 8:17 / /mnt/my\040disk rw - ext4 /dev/sdb1 rw
34 22 0:50 / /run/user/1000 rw - tmpfs tmpfs rw
35 22 8:33 / /run/media/me/STICK rw - exfat /dev/sdc1 rw
`), 0o644)
	old := mountInfo
	defer func() { mountInfo = old }()
	mountInfo = mi
	for top, want := range map[string]bool{
		"/tmp": true, "/mnt/usb": false, "/mnt/ram": true, "/mnt/my disk": false,
		"/run/user/1000": true, "/run/media/me/STICK": false, "/var": true, "/home/me/sub": false,
	} {
		if got := systemMount(top); got != want {
			t.Errorf("systemMount(%q) = %v", top, got)
		}
	}
	if got := fsTypeAt("/mnt/my disk/docs"); got != "ext4" {
		t.Errorf("fsTypeAt = %q", got)
	}
}

// TrashItem tells where the file went, and Untrash brings it back.
func TestTrashItemBack(t *testing.T) {
	data, dir := t.TempDir(), t.TempDir()
	t.Setenv("XDG_DATA_HOME", data)
	old := otherDeviceOf
	defer func() { otherDeviceOf = old }()
	otherDeviceOf = func(string, string) (string, bool) { return "", false }
	f := filepath.Join(dir, "a.txt")
	os.WriteFile(f, []byte("x"), 0o644)
	tr, err := trashFreedesktopItem(f)
	if err != nil {
		t.Fatal(err)
	}
	if tr.Original != f || tr.File != filepath.Join(data, "Trash", "files", "a.txt") || tr.Info != filepath.Join(data, "Trash", "info", "a.txt.trashinfo") {
		t.Errorf("%+v", tr)
	}
	if err := Untrash(tr); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(f); err != nil {
		t.Error(err)
	}
	if _, err := os.Stat(tr.Info); !errors.Is(err, os.ErrNotExist) {
		t.Error("the .trashinfo is left")
	}
}

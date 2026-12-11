package devices

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"twinfm/internal/devices/devicestest"
)

func TestMain(m *testing.M) {
	if devicestest.Main(os.Args[1:]) {
		return
	}
	os.Exit(m.Run())
}

func fake(t *testing.T) string {
	dir := t.TempDir()
	t.Setenv("FAKE_DEVICES_DIR", dir)
	l, u, err := devicestest.Install(dir)
	if err != nil {
		t.Fatal(err)
	}
	TestLsblk, TestUdisksctl = l, u
	t.Cleanup(func() { TestLsblk, TestUdisksctl = "", "" })
	S := devicestest.S
	devicestest.Setup(dir, []devicestest.Dev{
		{Name: "zram0", Path: "/dev/zram0", Type: "disk", Size: 8 << 30, Fstype: S("swap"), Mountpoints: []string{"[SWAP]"}},
		{Name: "loop0", Path: "/dev/loop0", Type: "loop"},
		{Name: "nvme0n1", Path: "/dev/nvme0n1", Type: "disk", Size: 1 << 40, Model: S("Fast SSD"), Tran: S("nvme"), Children: []devicestest.Dev{
			{Name: "nvme0n1p1", Path: "/dev/nvme0n1p1", Type: "part", Size: 1 << 30, Fstype: S("vfat"), Mountpoints: []string{"/boot"}},
			{Name: "nvme0n1p2", Path: "/dev/nvme0n1p2", Type: "part", Size: 900 << 30, Fstype: S("ext4"), Mountpoints: []string{"/", "/home"}},
		}},
		{Name: "sdb", Path: "/dev/sdb", Type: "disk", Size: 32 << 30, Model: S("USB Stick"), Tran: S("usb"), Rm: true, Children: []devicestest.Dev{
			{Name: "sdb1", Path: "/dev/sdb1", Type: "part", Size: 32 << 30, Fstype: S("exfat"), Label: S("STICK")},
		}},
	})
	return dir
}

func TestDevices(t *testing.T) {
	dir := fake(t)
	ctx := context.Background()
	ds, err := List(ctx)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, d := range ds {
		names = append(names, strings.Repeat(" ", d.Depth)+d.Name)
	}
	if strings.Join(names, ",") != "nvme0n1, nvme0n1p1, nvme0n1p2,sdb, sdb1" {
		t.Fatal(names)
	}
	stick := ds[4]
	if !stick.Removable || stick.Tran != "usb" || stick.Disk != "/dev/sdb" || stick.Label != "STICK" || stick.Mounted() || !stick.Mountable() {
		t.Fatalf("%+v", stick)
	}
	if !ds[2].Mounted() || ds[2].MountPoint() != "/" || ds[2].Removable {
		t.Fatalf("%+v", ds[2])
	}
	at, err := Mount(ctx, "/dev/sdb1")
	if err != nil || at != filepath.Join(dir, "media", "STICK") {
		t.Fatalf("mount %q %v", at, err)
	}
	if _, err := Mount(ctx, "/dev/sdb1"); err == nil || err.Error() != "Device /dev/sdb1 is already mounted" {
		t.Fatalf("second mount: %v", err)
	}
	if err := Eject(ctx, ds, "/dev/nvme0n1"); err == nil || !strings.Contains(err.Error(), "not ejected") {
		t.Fatalf("system disk: %v", err)
	}
	ds, _ = List(ctx)
	if err := Eject(ctx, ds, "/dev/sdb"); err != nil {
		t.Fatal(err)
	}
	ds, _ = List(ctx)
	if len(ds) != 3 {
		t.Fatalf("after eject %d devices", len(ds))
	}
	calls := strings.Join(devicestest.Calls(dir), "\n")
	if !strings.Contains(calls, "udisksctl_unmount_--no-user-interaction_-b_/dev/sdb1\nudisksctl_power-off_--no-user-interaction_-b_/dev/sdb") {
		t.Errorf("calls:\n%s", calls)
	}
}

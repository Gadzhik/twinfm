package ui

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"twinfm/internal/devices"
	"twinfm/internal/devices/devicestest"
	"twinfm/internal/vfs"
)

func TestDevicesView(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("FAKE_DEVICES_DIR", dir)
	l, u, err := devicestest.Install(dir)
	if err != nil {
		t.Fatal(err)
	}
	devices.TestLsblk, devices.TestUdisksctl = l, u
	defer func() { devices.TestLsblk, devices.TestUdisksctl = "", "" }()
	S := devicestest.S
	devicestest.Setup(dir, []devicestest.Dev{
		{Name: "nvme0n1", Path: "/dev/nvme0n1", Type: "disk", Size: 1 << 40, Model: S("Fast SSD"), Tran: S("nvme"), Children: []devicestest.Dev{
			{Name: "nvme0n1p1", Path: "/dev/nvme0n1p1", Type: "part", Size: 900 << 30, Fstype: S("ext4"), Mountpoints: []string{"/"}},
		}},
		{Name: "sdb", Path: "/dev/sdb", Type: "disk", Size: 32 << 30, Model: S("USB Stick"), Tran: S("usb"), Rm: true, Children: []devicestest.Dev{
			{Name: "sdb1", Path: "/dev/sdb1", Type: "part", Size: 32 << 30, Fstype: S("exfat"), Label: S("STICK")},
		}},
	})
	a := duApp(t, t.TempDir())
	var v *devView
	uiDoWait(func() { v = a.showDevices() })
	waitFor(t, func() bool { n := 0; uiDoWait(func() { n = len(v.items) }); return n == 4 })
	var name string
	uiDoWait(func() { name = devName(v.items[2]) })
	if name != "sdb — USB Stick (USB)" {
		t.Errorf("disk name %q", name)
	}

	// a system disk is not ejected
	uiDoWait(func() { v.list.Select(1); v.eject() })
	if !dismissTop(a.win) {
		t.Error("no refusal for the system disk")
	}

	// Enter on the stick's partition mounts it and opens it in the panel
	// that is not the view's
	uiDoWait(func() { v.list.Select(3); v.open() })
	mp := filepath.Join(dir, "media", "STICK")
	other := a.panels[0]
	waitFor(t, func() bool { p := ""; uiDoWait(func() { p = other.tab().path }); return p == vfs.FromOS(mp) })
	waitFor(t, func() bool {
		ok := false
		uiDoWait(func() {
			for _, e := range other.tab().items {
				ok = ok || e.Name == "on-the-stick.txt"
			}
		})
		return ok
	})
	waitFor(t, func() bool { m := false; uiDoWait(func() { m = v.items[3].Mounted() }); return m })

	// eject: the panel leaves the stick, then it is unmounted and powered off
	uiDoWait(func() { v.eject() })
	waitFor(t, func() bool { n := 0; uiDoWait(func() { n = len(v.items) }); return n == 2 })
	var p string
	uiDoWait(func() { p = other.tab().path })
	if strings.HasPrefix(p, vfs.FromOS(mp)) {
		t.Errorf("the panel still shows %s", p)
	}
	calls := strings.Join(devicestest.Calls(dir), "\n")
	for _, want := range []string{"udisksctl_mount_--no-user-interaction_-b_/dev/sdb1", "udisksctl_unmount_--no-user-interaction_-b_/dev/sdb1", "udisksctl_power-off_--no-user-interaction_-b_/dev/sdb"} {
		if !strings.Contains(calls, want) {
			t.Errorf("no %s in\n%s", want, calls)
		}
	}
	if _, err := os.Stat(mp); err != nil {
		t.Log(err)
	}
	uiDoWait(v.frame.Close)
}

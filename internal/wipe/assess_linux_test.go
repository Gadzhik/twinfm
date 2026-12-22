package wipe

import (
	"os"
	"path/filepath"
	"testing"
)

func TestMountOf(t *testing.T) {
	mi := filepath.Join(t.TempDir(), "mountinfo")
	os.WriteFile(mi, []byte(`26 1 0:26 /@ / rw - btrfs /dev/mapper/root rw
40 26 0:40 / /tmp rw - tmpfs tmpfs rw
41 26 259:3 / /mnt/my\040disk rw - ext4 /dev/nvme1n1p1 rw
42 26 0:50 / /mnt/share rw - cifs //server/share rw
`), 0o644)
	for _, c := range []struct{ path, typ, src string }{
		{"/home/u/a.txt", "btrfs", "/dev/mapper/root"},
		{"/tmp/x", "tmpfs", "tmpfs"},
		{"/tmpfoo/x", "btrfs", "/dev/mapper/root"},
		{"/mnt/my disk/f", "ext4", "/dev/nvme1n1p1"},
		{"/mnt/share/f", "cifs", "//server/share"},
	} {
		if typ, src := mountOf(mi, c.path); typ != c.typ || src != c.src {
			t.Errorf("%s: %s %s", c.path, typ, src)
		}
	}
}

// a made-up /sys/class/block: dm-0 (LUKS) on nvme0n1p2, and a spinning sda1
func TestDisks(t *testing.T) {
	sys := t.TempDir()
	mk := func(p, data string) {
		os.MkdirAll(filepath.Dir(filepath.Join(sys, p)), 0o755)
		os.WriteFile(filepath.Join(sys, p), []byte(data), 0o644)
	}
	mk("devices/nvme0n1/queue/rotational", "0\n")
	mk("devices/nvme0n1/nvme0n1p2/size", "1")
	mk("devices/sda/queue/rotational", "1\n")
	mk("devices/sda/sda1/size", "1")
	mk("devices/dm-0/dm/uuid", "CRYPT-LUKS2-abc-root\n")
	os.MkdirAll(filepath.Join(sys, "devices/dm-0/slaves"), 0o755)
	os.Symlink(filepath.Join(sys, "devices/nvme0n1/nvme0n1p2"), filepath.Join(sys, "devices/dm-0/slaves/nvme0n1p2"))
	class := filepath.Join(sys, "class")
	os.MkdirAll(class, 0o755)
	for name, to := range map[string]string{"dm-0": "devices/dm-0", "nvme0n1p2": "devices/nvme0n1/nvme0n1p2", "sda1": "devices/sda/sda1"} {
		os.Symlink(filepath.Join(sys, to), filepath.Join(class, name))
	}
	if f, e := disks(class, "dm-0"); f != Yes || e != Yes {
		t.Error("dm-0", f, e)
	}
	if f, e := disks(class, "sda1"); f != No || e != No {
		t.Error("sda1", f, e)
	}
	if f, _ := disks(class, "nothing"); f != Unknown {
		t.Error("nothing", f)
	}
}

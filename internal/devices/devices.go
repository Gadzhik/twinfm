// Package devices lists disks and partitions (lsblk) and mounts,
// unmounts and powers off removable ones through udisks (udisksctl), as
// the logged-in user without root. On Windows it lists the disks and
// their drive letters and ejects removable ones ("Safely remove").
package devices

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os/exec"
	"regexp"
	"strings"
)

// TestLsblk and TestUdisksctl, when set, replace the commands (tests).
var TestLsblk, TestUdisksctl string

// Device is a disk, a partition or what is on one (an unlocked LUKS
// volume, an LVM volume).
type Device struct {
	Path      string // /dev/sdb1
	Name      string // sdb1
	Type      string // disk, part, crypt, lvm, rom, loop
	Size      int64
	Free      int64  // free space of a mounted file system (0: not known)
	FSType    string // vfat, ext4, crypto_LUKS, swap…
	Label     string
	UUID      string
	Mounts    []string // mount points; "[SWAP]" for swap in use
	Removable bool     // a USB stick, a card, an optical disc
	ReadOnly  bool
	Model     string // the disk's model
	Tran      string // usb, nvme, sata…
	Depth     int    // 0 for a disk, 1 for its partitions…
	Disk      string // the path of the disk it is on
}

// Mounted tells whether the device has a file system mounted.
func (d Device) Mounted() bool {
	for _, m := range d.Mounts {
		if isMountPoint(m) {
			return true
		}
	}
	return false
}

// isMountPoint tells a folder from lsblk's notes such as "[SWAP]".
func isMountPoint(m string) bool { return m != "" && !strings.HasPrefix(m, "[") }

// MountPoint is the first mount point ("" when not mounted).
func (d Device) MountPoint() string {
	for _, m := range d.Mounts {
		if isMountPoint(m) {
			return m
		}
	}
	return ""
}

// Mountable tells whether there is a file system udisks could mount.
func (d Device) Mountable() bool {
	switch d.FSType {
	case "", "swap", "crypto_LUKS", "LVM2_member", "linux_raid_member", "zfs_member", "bcache":
		return false
	}
	return true
}

type lsblkDev struct {
	Name, Path, Type, Fstype, Label, UUID, Model, Tran *string
	Size                                               int64
	Mountpoints                                        []*string
	Rm, Hotplug, Ro                                    bool
	Children                                           []lsblkDev
}

func str(p *string) string {
	if p == nil {
		return ""
	}
	return strings.TrimSpace(*p)
}

func lsblk() string {
	if TestLsblk != "" {
		return TestLsblk
	}
	return "lsblk"
}

func udisksctl() string {
	if TestUdisksctl != "" {
		return TestUdisksctl
	}
	return "udisksctl"
}

// useNative tells whether the system's own calls list the devices
// (Windows) rather than lsblk.
func useNative() bool { return native && TestLsblk == "" }

// CanMount tells whether volumes are mounted and unmounted by hand here:
// not on Windows, which mounts them itself.
func CanMount() bool { return !useNative() }

// Have tells whether devices can be listed: lsblk is here (Linux), or
// Windows.
func Have() bool {
	if useNative() {
		return true
	}
	_, err := exec.LookPath(lsblk())
	return err == nil
}

// List returns the devices, each disk followed by what is on it. Empty
// loop devices, zram and RAM disks are left out.
func List(ctx context.Context) ([]Device, error) {
	if useNative() {
		return listNative(ctx)
	}
	out, err := run(ctx, lsblk(), "-J", "-b", "-o", "NAME,PATH,TYPE,SIZE,FSTYPE,LABEL,UUID,MOUNTPOINTS,RM,HOTPLUG,RO,MODEL,TRAN")
	if err != nil {
		return nil, err
	}
	return parseLsblk(out)
}

func parseLsblk(b []byte) ([]Device, error) {
	var top struct {
		Blockdevices []lsblkDev
	}
	if err := json.Unmarshal(b, &top); err != nil {
		return nil, fmt.Errorf("lsblk: %v", err)
	}
	var out []Device
	var walk func(d lsblkDev, depth int, disk string, removable bool, tran string)
	walk = func(d lsblkDev, depth int, disk string, removable bool, tran string) {
		dev := Device{Path: str(d.Path), Name: str(d.Name), Type: str(d.Type), Size: d.Size, FSType: str(d.Fstype),
			Label: str(d.Label), UUID: str(d.UUID), ReadOnly: d.Ro, Model: str(d.Model), Tran: str(d.Tran), Depth: depth,
			Removable: removable || d.Rm || d.Hotplug}
		if dev.Tran == "" {
			dev.Tran = tran
		}
		if depth == 0 {
			disk = dev.Path
		}
		dev.Disk = disk
		for _, m := range d.Mountpoints {
			if s := str(m); s != "" {
				dev.Mounts = append(dev.Mounts, s)
			}
		}
		out = append(out, dev)
		for _, c := range d.Children {
			walk(c, depth+1, disk, dev.Removable, dev.Tran)
		}
	}
	for _, d := range top.Blockdevices {
		name, typ := str(d.Name), str(d.Type)
		if strings.HasPrefix(name, "zram") || strings.HasPrefix(name, "ram") || (typ == "loop" && d.Size == 0) {
			continue
		}
		walk(d, 0, "", false, "")
	}
	return out, nil
}

var mountedAt = regexp.MustCompile(`(?m)Mounted \S+ at (.+?)\.?\s*$`)

// Mount mounts the device under /run/media and returns where.
func Mount(ctx context.Context, dev string) (string, error) {
	if useNative() {
		return mountNative(ctx, dev)
	}
	out, err := run(ctx, udisksctl(), "mount", "--no-user-interaction", "-b", dev)
	if err != nil {
		return "", err
	}
	if m := mountedAt.FindSubmatch(out); m != nil {
		return strings.TrimSpace(string(m[1])), nil
	}
	return "", nil
}

// Unmount unmounts the device.
func Unmount(ctx context.Context, dev string) error {
	if useNative() {
		return unmountNative(ctx, dev)
	}
	_, err := run(ctx, udisksctl(), "unmount", "--no-user-interaction", "-b", dev)
	return err
}

// Eject unmounts everything on the disk, then powers it off so that it
// can be pulled out.
func Eject(ctx context.Context, all []Device, disk string) error {
	if useNative() {
		return ejectNative(ctx, all, disk)
	}
	for _, d := range all {
		if d.Disk == disk && d.Mounted() {
			for _, m := range d.Mounts {
				if m == "/" || m == "/boot" || m == "/home" {
					return fmt.Errorf("%s holds %s: it is not ejected", d.Path, m)
				}
			}
			if err := Unmount(ctx, d.Path); err != nil {
				return err
			}
		}
	}
	_, err := run(ctx, udisksctl(), "power-off", "--no-user-interaction", "-b", disk)
	return err
}

func run(ctx context.Context, name string, args ...string) ([]byte, error) {
	cmd := exec.CommandContext(ctx, name, args...)
	var errb bytes.Buffer
	cmd.Stderr = &errb
	out, err := cmd.Output()
	if err != nil {
		if errors.Is(err, exec.ErrNotFound) {
			return nil, fmt.Errorf("%s was not found", name)
		}
		msg := strings.TrimSpace(errb.String())
		// udisksctl: "Error mounting /dev/sdb1: GDBus.Error:org.freedesktop.UDisks2.Error.Failed: …"
		if i := strings.LastIndex(msg, "Error."); i >= 0 {
			if j := strings.Index(msg[i:], ": "); j >= 0 {
				msg = strings.TrimSpace(msg[i+j+2:])
			}
		}
		if msg == "" {
			msg = err.Error()
		}
		return out, errors.New(msg)
	}
	return out, nil
}

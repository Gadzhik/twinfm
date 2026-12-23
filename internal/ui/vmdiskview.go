package ui

import (
	"errors"
	"fmt"
	"runtime"
	"strings"
	"sync"

	"twinfm/internal/vfs"
	"twinfm/internal/vmdisk"
)

// diskSet keeps one open instance per disk image (and its qemu-nbd).
type diskSet struct {
	mu sync.Mutex
	m  map[string]*vmdisk.Disk
}

func qemuHint() string {
	if runtime.GOOS == "windows" {
		return tr("Raw images and fixed VHDs open without it. For qcow2, VMDK, VDI, dynamic VHD and VHDX it needs qemu-nbd.exe from QEMU for Windows (qemu.org), if its build has it; otherwise turn a copy into a raw image: qemu-img convert -O raw disk.qcow2 disk.img")
	}
	return tr("Raw images and fixed VHDs open without it; for qcow2, VMDK, VDI, dynamic VHD and VHDX install QEMU's tools: pacman -S qemu-img (Arch), apt install qemu-utils (Debian, Ubuntu), dnf install qemu-img (Fedora).")
}

// openDisk opens a disk image of a local folder; off the UI thread.
func (a *App) openDisk(f vfs.FS, full string) (*vmdisk.Disk, error) {
	lp, ok := f.(vfs.LocalPather)
	if !ok {
		return nil, errors.New(tr("Disk images open from this computer's own folders only: copy it here first."))
	}
	id := f.ID() + "!" + full
	a.disks.mu.Lock()
	if d, ok := a.disks.m[id]; ok {
		a.disks.mu.Unlock()
		return d, nil
	}
	a.disks.mu.Unlock()
	d, err := vmdisk.Open(f.ID(), lp.LocalPath(full))
	if errors.Is(err, vmdisk.ErrNoQemu) {
		return nil, fmt.Errorf("%s. %s", tr("This image needs qemu-nbd, which is not installed"), qemuHint())
	}
	if errors.Is(err, vmdisk.ErrInUse) {
		return nil, errors.New(tr("The image is in use, most likely by its virtual machine, which is running: shut it down first, then open the image again."))
	}
	if err != nil {
		return nil, err
	}
	a.disks.mu.Lock()
	defer a.disks.mu.Unlock()
	if a.disks.m == nil {
		a.disks.m = map[string]*vmdisk.Disk{}
	}
	if old, ok := a.disks.m[id]; ok {
		d.Close()
		return old, nil
	}
	a.disks.m[id] = d
	return d, nil
}

// diskErr says in the user's language why a partition shows no files.
func diskErr(err error) error {
	// go-ntfs and the others speak of MFT fixups and superblocks
	var dmg *vmdisk.DamagedError
	if errors.As(err, &dmg) {
		return fmt.Errorf(tr("The %s file system on this partition cannot be read: it is damaged, the image is cut short, or it uses something not read here. (%v)"), strings.ToUpper(dmg.FS), dmg.Err)
	}
	var u *vmdisk.UnsupportedError
	if !errors.As(err, &u) {
		return err
	}
	switch u.FS {
	case "":
		return errors.New(tr("Its files cannot be shown: nothing known was found on this partition."))
	case "swap":
		return errors.New(tr("This partition is swap space: it holds no files."))
	case "lvm":
		return errors.New(tr("This partition is an LVM volume group: the volumes in it are not read here."))
	case "luks", "bitlocker":
		return fmt.Errorf(tr("This partition is encrypted (%s): it is not opened here."), u.FS)
	}
	return fmt.Errorf(tr("%s is not read here: ext2/3/4, NTFS and FAT32 are."), u.FS)
}

// releaseDisk closes a disk image no tab shows any more (a closed tab);
// one left by going up stays open, for Back, until then or the end.
func (a *App) releaseDisk(f vfs.FS) {
	d, ok := f.(*vmdisk.Disk)
	if !ok {
		return
	}
	for _, p := range a.panels {
		if p == nil {
			continue
		}
		for _, t := range p.tabs {
			if t.fs == f {
				return
			}
			for _, fr := range t.stack {
				if fr.fs == f {
					return
				}
			}
		}
	}
	a.disks.mu.Lock()
	for id, o := range a.disks.m {
		if o == d {
			delete(a.disks.m, id)
		}
	}
	a.disks.mu.Unlock()
	d.Close()
}

func (a *App) closeDisks() {
	a.disks.mu.Lock()
	defer a.disks.mu.Unlock()
	for _, d := range a.disks.m {
		d.Close()
	}
	a.disks.m = nil
}

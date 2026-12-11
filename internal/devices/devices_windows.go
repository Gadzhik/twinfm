package devices

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"os/exec"
	"sort"
	"strings"
	"syscall"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

// On Windows the list comes from the drive letters: each physical disk,
// then its volumes that have a letter. Windows mounts volumes itself, so
// there is no mount or unmount; Eject is the "Safely remove" of the
// notification area.

const native = true

const (
	ioctlVolumeGetVolumeDiskExtents = 0x00560000
	ioctlStorageQueryProperty       = 0x002D1400
	ioctlStorageGetDeviceNumber     = 0x002D1080
	ioctlDiskGetDriveGeometryEx     = 0x000700A0
	ioctlStorageEjectMedia          = 0x002D4808
	ioctlStorageMediaRemoval        = 0x002D4804
)

var guidDiskInterface = windows.GUID{Data1: 0x53F56307, Data2: 0xB6BF, Data3: 0x11D0,
	Data4: [8]byte{0x94, 0xF2, 0x00, 0xA0, 0xC9, 0x1E, 0xFB, 0x8B}}

// busNames are STORAGE_BUS_TYPE values, as lsblk's TRAN would say them.
var busNames = map[uint32]string{1: "scsi", 2: "atapi", 3: "ata", 4: "1394", 5: "ssa", 6: "fibre", 7: "usb", 8: "raid",
	9: "iscsi", 10: "sas", 11: "sata", 12: "sd", 13: "mmc", 14: "virtual", 15: "vhd", 17: "nvme", 18: "scm", 19: "ufs"}

type winDisk struct {
	num       uint32
	model     string
	bus       string
	size      int64
	removable bool
}

func openDevice(path string) (windows.Handle, error) {
	p, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return 0, err
	}
	// no access rights: enough for the queries, and for any user
	return windows.CreateFile(p, 0, windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE, nil, windows.OPEN_EXISTING, 0, 0)
}

func ioctl(h windows.Handle, code uint32, in []byte, outSize int) ([]byte, error) {
	out := make([]byte, outSize)
	var n uint32
	var inp *byte
	if len(in) > 0 {
		inp = &in[0]
	}
	if err := windows.DeviceIoControl(h, code, inp, uint32(len(in)), &out[0], uint32(len(out)), &n, nil); err != nil {
		return nil, err
	}
	return out[:n], nil
}

// volumeDisk is the number of the physical disk the volume X: is on.
func volumeDisk(letter string) (uint32, bool) {
	h, err := openDevice(`\\.\` + letter)
	if err != nil {
		return 0, false
	}
	defer windows.CloseHandle(h)
	b, err := ioctl(h, ioctlVolumeGetVolumeDiskExtents, nil, 256)
	if err != nil || len(b) < 16 || binary.LittleEndian.Uint32(b) == 0 {
		return 0, false // spanned volumes report several: the first is enough
	}
	return binary.LittleEndian.Uint32(b[8:]), true
}

func cstr(b []byte, off uint32) string {
	if off == 0 || int(off) >= len(b) {
		return ""
	}
	s := b[off:]
	if i := strings.IndexByte(string(s), 0); i >= 0 {
		s = s[:i]
	}
	return strings.TrimSpace(string(s))
}

func diskInfo(num uint32) winDisk {
	d := deviceInfo(fmt.Sprintf(`\\.\PhysicalDrive%d`, num))
	d.num = num
	return d
}

// deviceInfo asks the storage device at path (a disk, or a CD drive by
// its letter) for its model, bus and size.
func deviceInfo(path string) winDisk {
	var d winDisk
	h, err := openDevice(path)
	if err != nil {
		return d
	}
	defer windows.CloseHandle(h)
	// STORAGE_PROPERTY_QUERY{StorageDeviceProperty, PropertyStandardQuery}
	if b, err := ioctl(h, ioctlStorageQueryProperty, make([]byte, 12), 1024); err == nil && len(b) >= 32 {
		d.removable = b[10] != 0
		vendor, product := cstr(b, binary.LittleEndian.Uint32(b[12:])), cstr(b, binary.LittleEndian.Uint32(b[16:]))
		d.model = strings.TrimSpace(vendor + " " + product)
		if strings.HasPrefix(product, vendor) { // NVMe disks give the model as both
			d.model = product
		}
		d.bus = busNames[binary.LittleEndian.Uint32(b[28:])]
	}
	if b, err := ioctl(h, ioctlDiskGetDriveGeometryEx, nil, 256); err == nil && len(b) >= 32 {
		d.size = int64(binary.LittleEndian.Uint64(b[24:]))
	}
	return d
}

// volume reads what Windows knows of X:\, giving up after a while on a
// network drive that does not answer.
func volume(ctx context.Context, root string, typ uint32) (label, fs, guid string, size, free int64, ready bool) {
	done := make(chan struct{})
	go func() {
		defer close(done)
		p, _ := windows.UTF16PtrFromString(root)
		var lb, fb [windows.MAX_PATH + 1]uint16
		if windows.GetVolumeInformation(p, &lb[0], uint32(len(lb)), nil, nil, nil, &fb[0], uint32(len(fb))) != nil {
			return
		}
		ready = true
		label, fs = windows.UTF16ToString(lb[:]), windows.UTF16ToString(fb[:])
		var avail, total, totalFree uint64
		if windows.GetDiskFreeSpaceEx(p, &avail, &total, &totalFree) == nil {
			size, free = int64(total), int64(avail)
		}
		if typ != windows.DRIVE_REMOTE {
			var gb [64]uint16
			if windows.GetVolumeNameForVolumeMountPoint(p, &gb[0], uint32(len(gb))) == nil {
				g := windows.UTF16ToString(gb[:])
				if i, j := strings.Index(g, "{"), strings.Index(g, "}"); i >= 0 && j > i {
					guid = g[i+1 : j]
				}
			}
		}
	}()
	wait := 3 * time.Second
	if typ != windows.DRIVE_REMOTE {
		wait = 10 * time.Second
	}
	select {
	case <-done:
		return
	case <-time.After(wait):
	case <-ctx.Done():
	}
	return "", "", "", 0, 0, false
}

func listNative(ctx context.Context) ([]Device, error) {
	mask, err := windows.GetLogicalDrives()
	if err != nil {
		return nil, err
	}
	disks := map[uint32]winDisk{}
	byDisk := map[uint32][]Device{}
	var loose []Device // network drives, subst, RAM disks: on no disk
	for i := 0; i < 26; i++ {
		if mask&(1<<i) == 0 {
			continue
		}
		letter := string(rune('A'+i)) + ":"
		root := letter + `\`
		rp, _ := windows.UTF16PtrFromString(root)
		typ := windows.GetDriveType(rp)
		label, fs, guid, size, free, ready := volume(ctx, root, typ)
		v := Device{Path: root, Name: letter, Type: "part", Size: size, Free: free, FSType: fs, Label: label, UUID: guid, Depth: 1}
		if ready {
			v.Mounts = []string{root}
		}
		switch typ {
		case windows.DRIVE_REMOVABLE:
			v.Removable = true
		case windows.DRIVE_CDROM:
			v.Type, v.Removable, v.ReadOnly = "rom", true, true
		case windows.DRIVE_REMOTE:
			v.Type = "network"
			v.Removable = false
		case windows.DRIVE_RAMDISK:
			v.Type = "ram"
		}
		num, onDisk := uint32(0), false
		if typ != windows.DRIVE_REMOTE && typ != windows.DRIVE_CDROM {
			num, onDisk = volumeDisk(letter)
		}
		if !onDisk {
			v.Depth = 0
			if typ == windows.DRIVE_CDROM { // a drive of its own: ejected by its letter
				d := deviceInfo(`\\.\` + letter)
				v.Disk, v.Model, v.Tran = `\\.\`+letter, d.model, d.bus
			}
			loose = append(loose, v)
			continue
		}
		d, ok := disks[num]
		if !ok {
			d = diskInfo(num)
			disks[num] = d
		}
		v.Disk = fmt.Sprintf(`\\.\PhysicalDrive%d`, num)
		v.Removable = v.Removable || d.removable || d.bus == "usb" || d.bus == "sd" || d.bus == "mmc"
		v.Tran = d.bus
		byDisk[num] = append(byDisk[num], v)
	}
	nums := make([]uint32, 0, len(byDisk))
	for n := range byDisk {
		nums = append(nums, n)
	}
	sort.Slice(nums, func(i, j int) bool { return nums[i] < nums[j] })
	var out []Device
	for _, n := range nums {
		d := disks[n]
		vols := byDisk[n]
		path := fmt.Sprintf(`\\.\PhysicalDrive%d`, n)
		out = append(out, Device{Path: path, Name: fmt.Sprintf("Disk %d", n), Type: "disk", Size: d.size, Model: d.model,
			Tran: d.bus, Removable: vols[0].Removable, Disk: path})
		out = append(out, vols...)
	}
	return append(out, loose...), nil
}

var (
	cfgmgr                = windows.NewLazySystemDLL("cfgmgr32.dll")
	procLocateDevNode     = cfgmgr.NewProc("CM_Locate_DevNodeW")
	procGetParent         = cfgmgr.NewProc("CM_Get_Parent")
	procRequestDeviceEjct = cfgmgr.NewProc("CM_Request_Device_EjectW")
	procGetDeviceID       = cfgmgr.NewProc("CM_Get_Device_IDW")
)

// vetoNames are PNP_VETO_TYPE values: why Windows refused to eject.
var vetoNames = map[uint32]string{1: "a legacy device", 2: "a pending close", 3: "a window", 4: "a driver",
	5: "an outstanding open", 6: "a device", 7: "a driver", 8: "an illegal device request", 9: "insufficient power",
	10: "a non-disableable device", 11: "a legacy driver", 12: "insufficient rights"}

// deviceNumber is the number of the disk or CD drive open at path.
func deviceNumber(path string) (uint32, bool) {
	h, err := openDevice(path)
	if err != nil {
		return 0, false
	}
	defer windows.CloseHandle(h)
	b, err := ioctl(h, ioctlStorageGetDeviceNumber, nil, 12)
	if err != nil || len(b) < 8 {
		return 0, false
	}
	return binary.LittleEndian.Uint32(b[4:]), true
}

// diskInstance finds the Plug and Play device of physical disk num.
func diskInstance(num uint32) (uint32, error) {
	ifs, err := windows.CM_Get_Device_Interface_List("", &guidDiskInterface, windows.CM_GET_DEVICE_INTERFACE_LIST_PRESENT)
	if err != nil {
		return 0, err
	}
	for _, path := range ifs {
		if n, ok := deviceNumber(path); !ok || n != num {
			continue
		}
		// \\?\usbstor#disk&ven_x#123&0#{guid} → USBSTOR\DISK&VEN_X\123&0
		id := strings.TrimPrefix(path, `\\?\`)
		if i := strings.LastIndex(id, "#{"); i >= 0 {
			id = id[:i]
		}
		id = strings.ReplaceAll(id, "#", `\`)
		p, _ := windows.UTF16PtrFromString(id)
		var inst uint32
		if r, _, _ := procLocateDevNode.Call(uintptr(unsafe.Pointer(&inst)), uintptr(unsafe.Pointer(p)), 0); r != 0 {
			return 0, fmt.Errorf("device %s not found (CONFIGRET %d)", id, r)
		}
		return inst, nil
	}
	return 0, fmt.Errorf("device %d not found", num)
}

func deviceID(inst uint32) string {
	var b [512]uint16
	procGetDeviceID.Call(uintptr(inst), uintptr(unsafe.Pointer(&b[0])), uintptr(len(b)), 0)
	return windows.UTF16ToString(b[:])
}

func requestEject(inst uint32) error {
	var veto uint32
	var name [windows.MAX_PATH]uint16
	// a veto pointer: Windows tells why instead of showing its own message
	r, _, _ := procRequestDeviceEjct.Call(uintptr(inst), uintptr(unsafe.Pointer(&veto)),
		uintptr(unsafe.Pointer(&name[0])), uintptr(len(name)), 0)
	if r == 0 && veto == 0 {
		return nil
	}
	if veto != 0 {
		who := windows.UTF16ToString(name[:])
		why := vetoNames[veto]
		if why == "" {
			why = fmt.Sprintf("veto %d", veto)
		}
		if who != "" {
			return fmt.Errorf("Windows did not eject it: it is in use (%s: %s). Close the programs and windows that use it", why, who)
		}
		return fmt.Errorf("Windows did not eject it: it is in use (%s)", why)
	}
	return fmt.Errorf("Windows did not eject it (CONFIGRET %d)", r)
}

func ejectNative(ctx context.Context, all []Device, disk string) error {
	if len(disk) == 6 && disk[5] == ':' { // \\.\E: a CD or DVD drive, or a mounted ISO
		for _, d := range all {
			if d.Disk == disk && d.Tran == "vhd" { // a disc image: taken out with its drive, as Explorer does
				if num, ok := deviceNumber(disk); ok {
					return dismountImage(ctx, num)
				}
			}
		}
		return ejectMedia(disk)
	}
	var num uint32
	if _, err := fmt.Sscanf(disk, `\\.\PhysicalDrive%d`, &num); err != nil {
		return fmt.Errorf("%s is not a disk", disk)
	}
	for _, d := range all {
		if d.Disk == disk && d.Mounted() && strings.EqualFold(d.MountPoint(), windowsDrive()) {
			return fmt.Errorf("%s holds Windows: it is not ejected", d.Name)
		}
	}
	inst, err := diskInstance(num)
	if err != nil {
		return err
	}
	// the USB storage device the disk is on, as "Safely remove" does; the
	// disk itself when it has no such parent
	var parent uint32
	if r, _, _ := procGetParent.Call(uintptr(unsafe.Pointer(&parent)), uintptr(inst), 0); r == 0 &&
		strings.HasPrefix(strings.ToUpper(deviceID(parent)), "USB") {
		if err := requestEject(parent); err == nil {
			return nil
		}
	}
	return requestEject(inst)
}

// dismountImage detaches the disc image in CD drive num (the drive goes
// away with it). Plug and Play refuses to eject a virtual drive.
func dismountImage(ctx context.Context, num uint32) error {
	cmd := exec.CommandContext(ctx, "powershell.exe", "-NoProfile", "-NonInteractive", "-Command",
		fmt.Sprintf(`Dismount-DiskImage -DevicePath '\\.\CDROM%d' -ErrorAction Stop | Out-Null`, num))
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: windows.CREATE_NO_WINDOW}
	out, err := cmd.CombinedOutput()
	if err != nil {
		msg := strings.TrimSpace(string(out))
		if i := strings.IndexAny(msg, "\r\n"); i > 0 {
			msg = msg[:i]
		}
		if msg == "" {
			msg = err.Error()
		}
		return fmt.Errorf("the disc image was not taken out: %s", msg)
	}
	return nil
}

// ejectMedia opens a CD drive's tray, or takes a mounted disc image out.
func ejectMedia(drive string) error {
	p, _ := windows.UTF16PtrFromString(drive)
	h, err := windows.CreateFile(p, windows.GENERIC_READ, windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE, nil, windows.OPEN_EXISTING, 0, 0)
	if err != nil {
		return fmt.Errorf("%s: %v", drive[4:], err)
	}
	defer windows.CloseHandle(h)
	_, _ = ioctl(h, ioctlStorageMediaRemoval, []byte{0}, 1) // a program may have locked the tray
	if _, err := ioctl(h, ioctlStorageEjectMedia, nil, 1); err != nil {
		return fmt.Errorf("%s was not ejected: %v", drive[4:], err)
	}
	return nil
}

func windowsDrive() string {
	d, err := windows.GetWindowsDirectory()
	if err != nil || len(d) < 2 {
		return `C:\`
	}
	return d[:2] + `\`
}

func mountNative(context.Context, string) (string, error) {
	return "", errors.New("Windows mounts drives itself: a drive with a letter is open already")
}

func unmountNative(context.Context, string) error {
	return errors.New("on Windows a drive is taken out with Eject (E)")
}

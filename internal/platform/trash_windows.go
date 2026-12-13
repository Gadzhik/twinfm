package platform

import (
	"strings"
	"unsafe"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

func otherDevice(abs, data string) (string, bool) { return "", false }

func topTrash(top string) (string, error) { return "", nil }

func systemMount(top string) bool { return false }

var procGetDriveTypeW = windows.NewLazySystemDLL("kernel32.dll").NewProc("GetDriveTypeW")

// recycleBinOff tells whether the Recycle Bin is turned off for a drive:
// its properties' "Don't move files to the Recycle Bin" (NukeOnDelete of
// the volume under Explorer\BitBucket), or the NoRecycleFiles policy.
// Windows then deletes for good what is "moved to the Recycle Bin".
func recycleBinOff(root string) bool {
	for _, k := range []registry.Key{registry.CURRENT_USER, registry.LOCAL_MACHINE} {
		if dwordIs(k, `Software\Microsoft\Windows\CurrentVersion\Policies\Explorer`, "NoRecycleFiles") {
			return true
		}
	}
	p, err := windows.UTF16PtrFromString(root)
	if err != nil {
		return false
	}
	buf := make([]uint16, 64)
	if windows.GetVolumeNameForVolumeMountPoint(p, &buf[0], uint32(len(buf))) != nil {
		return false
	}
	// \\?\Volume{GUID}\ → {GUID}
	name := windows.UTF16ToString(buf)
	i, j := strings.Index(name, "{"), strings.LastIndex(name, "}")
	if i < 0 || j < i {
		return false
	}
	return dwordIs(registry.CURRENT_USER, `Software\Microsoft\Windows\CurrentVersion\Explorer\BitBucket\Volume\`+name[i:j+1], "NukeOnDelete")
}

// dwordIs: whether a registry value is the DWORD 1 (absent: false).
func dwordIs(root registry.Key, path, name string) bool {
	k, err := registry.OpenKey(root, path, registry.QUERY_VALUE)
	if err != nil {
		return false
	}
	defer k.Close()
	v, _, err := k.GetIntegerValue(name)
	return err == nil && v == 1
}

func driveType(root string) uint32 {
	p, err := windows.UTF16PtrFromString(root)
	if err != nil {
		return 0
	}
	r, _, _ := procGetDriveTypeW.Call(uintptr(unsafe.Pointer(p)))
	return uint32(r)
}

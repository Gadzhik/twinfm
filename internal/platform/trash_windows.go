package platform

import (
	"unsafe"

	"golang.org/x/sys/windows"
)

func otherDevice(abs, data string) (string, bool) { return "", false }

func topTrash(top string) (string, error) { return "", nil }

func systemMount(top string) bool { return false }

var procGetDriveTypeW = windows.NewLazySystemDLL("kernel32.dll").NewProc("GetDriveTypeW")

func driveType(root string) uint32 {
	p, err := windows.UTF16PtrFromString(root)
	if err != nil {
		return 0
	}
	r, _, _ := procGetDriveTypeW.Call(uintptr(unsafe.Pointer(p)))
	return uint32(r)
}

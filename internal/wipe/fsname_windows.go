package wipe

import (
	"path/filepath"

	"golang.org/x/sys/windows"
)

func fsName(path string) string {
	root := filepath.VolumeName(path) + `\`
	r, err := windows.UTF16PtrFromString(root)
	if err != nil {
		return ""
	}
	buf := make([]uint16, 64)
	if windows.GetVolumeInformation(r, nil, 0, nil, nil, nil, &buf[0], uint32(len(buf))) != nil {
		return ""
	}
	if windows.GetDriveType(r) == windows.DRIVE_REMOTE {
		return "smbfs"
	}
	return windows.UTF16ToString(buf)
}

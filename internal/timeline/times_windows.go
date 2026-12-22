//go:build windows

package timeline

import (
	"syscall"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

func stat(p string) (*File, error) {
	fi, err := lstat(p)
	if err != nil {
		return nil, err
	}
	f := &File{Path: p, Size: fi.Size(), Mode: fi.Mode(), Times: Stamps{M: fi.ModTime(), UID: -1, GID: -1}}
	if d, ok := fi.Sys().(*syscall.Win32FileAttributeData); ok {
		f.Times.A = time.Unix(0, d.LastAccessTime.Nanoseconds())
		f.Times.B = time.Unix(0, d.CreationTime.Nanoseconds())
	}
	f.Times.C = changeTime(p)
	return f, nil
}

// fileBasicInfo is FILE_BASIC_INFO.
type fileBasicInfo struct {
	CreationTime, LastAccessTime, LastWriteTime, ChangedTime int64
	FileAttributes                                           uint32
	_                                                        uint32
}

// changeTime is NTFS's ChangeTime, when the file's record last changed:
// setting its times by hand (SetFileTime) moves it to that moment, as
// ctime on Linux. Zero where the file system has none (FAT, exFAT).
func changeTime(p string) time.Time {
	name, err := windows.UTF16PtrFromString(p)
	if err != nil {
		return time.Time{}
	}
	h, err := windows.CreateFile(name, windows.FILE_READ_ATTRIBUTES,
		windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE, nil, windows.OPEN_EXISTING,
		windows.FILE_FLAG_BACKUP_SEMANTICS|windows.FILE_FLAG_OPEN_REPARSE_POINT, 0)
	if err != nil {
		return time.Time{}
	}
	defer windows.CloseHandle(h)
	var bi fileBasicInfo
	if err := windows.GetFileInformationByHandleEx(h, windows.FileBasicInfo, (*byte)(unsafe.Pointer(&bi)), uint32(unsafe.Sizeof(bi))); err != nil || bi.ChangedTime <= 0 {
		return time.Time{}
	}
	ft := windows.Filetime{LowDateTime: uint32(bi.ChangedTime), HighDateTime: uint32(bi.ChangedTime >> 32)}
	return time.Unix(0, ft.Nanoseconds())
}

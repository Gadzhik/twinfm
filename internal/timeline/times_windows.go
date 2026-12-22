//go:build windows

package timeline

import (
	"syscall"
	"time"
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
	return f, nil
}

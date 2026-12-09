package vfs

import (
	"io/fs"
	"syscall"
)

// fileAttrs formats the Windows attributes of a local file as "RHSA".
func fileAttrs(fi fs.FileInfo) string {
	d, ok := fi.Sys().(*syscall.Win32FileAttributeData)
	if !ok {
		return ""
	}
	a := d.FileAttributes
	b := []byte("----")
	for i, f := range []struct {
		bit uint32
		c   byte
	}{
		{syscall.FILE_ATTRIBUTE_READONLY, 'R'},
		{syscall.FILE_ATTRIBUTE_HIDDEN, 'H'},
		{syscall.FILE_ATTRIBUTE_SYSTEM, 'S'},
		{syscall.FILE_ATTRIBUTE_ARCHIVE, 'A'},
	} {
		if a&f.bit != 0 {
			b[i] = f.c
		}
	}
	return string(b)
}

// Package vmdisk opens the disk image of a virtual machine that is not
// running (qcow2, VMDK, VDI, VHD, VHDX or a raw image) as a read-only
// folder: its partitions, and in them the files of ext2/3/4, NTFS and
// FAT32. Nothing is mounted and nothing is written: raw images and fixed
// VHDs are read directly; the other formats through qemu-nbd, started
// read-only and spoken to over a socket of our own. An image a running
// machine has open is refused by qemu-nbd's lock.
package vmdisk

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
)

// Exts are the names of disk images.
var Exts = []string{".qcow2", ".qcow", ".vmdk", ".vdi", ".vhd", ".vhdx", ".img", ".raw"}

// IsImage tells a disk image by its name.
func IsImage(name string) bool {
	n := strings.ToLower(name)
	for _, e := range Exts {
		if strings.HasSuffix(n, e) {
			return true
		}
	}
	return false
}

// Format names the format of an image from its first and last bytes:
// "qcow2", "vmdk", "vdi", "vhdx", "vpc" (VHD, as qemu calls it), or "raw".
// fixed is set for a VHD whose data is a raw image before its footer.
func Format(f io.ReaderAt, size int64) (format string, fixed bool) {
	head := make([]byte, 512)
	n, _ := f.ReadAt(head, 0)
	head = head[:n]
	switch {
	case bytes.HasPrefix(head, []byte("QFI\xfb")):
		return "qcow2", false
	case bytes.HasPrefix(head, []byte("KDMV")), bytes.HasPrefix(head, []byte("# Disk DescriptorFile")):
		return "vmdk", false
	case bytes.HasPrefix(head, []byte("vhdxfile")):
		return "vhdx", false
	case bytes.HasPrefix(head, []byte("conectix")):
		return "vpc", false // a dynamic VHD has a copy of its footer first
	case len(head) >= 0x44 && bytes.Equal(head[0x40:0x44], []byte{0x7f, 0x10, 0xda, 0xbe}):
		return "vdi", false
	}
	if size >= 1024 {
		foot := make([]byte, 512)
		if _, err := f.ReadAt(foot, size-512); err == nil && bytes.HasPrefix(foot, []byte("conectix")) {
			// disk type at 60: 2 fixed, 3 dynamic, 4 differencing
			if foot[63] == 2 {
				return "vpc", true
			}
			return "vpc", false
		}
	}
	return "raw", false
}

// Image is the content of a disk image: its virtual disk.
type Image struct {
	io.ReaderAt
	Size   int64
	Format string
	close  func() error
}

func (im *Image) Close() error {
	if im.close == nil {
		return nil
	}
	return im.close()
}

// ErrNoQemu: the image needs qemu-nbd, which is not installed.
var ErrNoQemu = errors.New("qemu-nbd is not installed")

// OpenImage opens the virtual disk of an image file.
func OpenImage(path string) (*Image, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	st, err := f.Stat()
	if err != nil {
		f.Close()
		return nil, err
	}
	if st.IsDir() {
		f.Close()
		return nil, fmt.Errorf("%s is a folder", filepath.Base(path))
	}
	format, fixed := Format(f, st.Size())
	switch {
	case format == "raw":
		return &Image{ReaderAt: f, Size: st.Size(), Format: format, close: f.Close}, nil
	case fixed:
		return &Image{ReaderAt: f, Size: st.Size() - 512, Format: "vhd (fixed)", close: f.Close}, nil
	}
	f.Close()
	return openNBD(path, format)
}

package vmdisk

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"io"
	"unicode/utf16"
)

const sector = 512

// Volume is a partition, or the whole disk when it has no table.
type Volume struct {
	N      int    // 1-based, as the table numbers it
	Start  int64  // bytes from the start of the disk
	Size   int64  // bytes
	Name   string // the GPT name, if any
	FS     string // what it holds: "ext4", "ntfs", "fat32", "xfs", "lvm"…
	Reason string // why its files cannot be shown, when they cannot
}

// Volumes reads the partition table (GPT or MBR with its logical
// partitions); a disk without one is a single volume.
func Volumes(r io.ReaderAt, size int64) ([]Volume, error) {
	mbr := make([]byte, sector)
	if _, err := r.ReadAt(mbr, 0); err != nil {
		return nil, err
	}
	var vols []Volume
	if mbr[510] == 0x55 && mbr[511] == 0xAA && !isBootSector(mbr) {
		gpt := false
		for i := range 4 {
			if mbr[446+16*i+4] == 0xEE {
				gpt = true
			}
		}
		var err error
		if gpt {
			vols, err = readGPT(r, size)
		} else {
			vols, err = readMBR(r, mbr, size)
		}
		if err != nil {
			return nil, err
		}
	}
	if len(vols) == 0 {
		vols = []Volume{{N: 1, Start: 0, Size: size}}
	}
	for i := range vols {
		vols[i].FS = Detect(r, vols[i].Start, vols[i].Size)
	}
	return vols, nil
}

// a volume boot sector (FAT, NTFS) also ends in 55 AA: no table then
func isBootSector(b []byte) bool {
	return bytes.Equal(b[3:11], []byte("NTFS    ")) || bytes.Equal(b[3:11], []byte("EXFAT   ")) ||
		bytes.Equal(b[82:87], []byte("FAT32")) || bytes.Equal(b[54:57], []byte("FAT"))
}

func readMBR(r io.ReaderAt, mbr []byte, size int64) ([]Volume, error) {
	var vols []Volume
	for i := range 4 {
		e := mbr[446+16*i:]
		typ := e[4]
		start := int64(binary.LittleEndian.Uint32(e[8:])) * sector
		n := int64(binary.LittleEndian.Uint32(e[12:])) * sector
		if typ == 0 || n == 0 || start >= size {
			continue
		}
		if typ == 0x05 || typ == 0x0F || typ == 0x85 {
			vols = append(vols, logical(r, start, size)...)
			continue
		}
		vols = append(vols, Volume{N: i + 1, Start: start, Size: min(n, size-start)})
	}
	return vols, nil
}

// logical follows the chain of extended boot records; they are numbered from 5
func logical(r io.ReaderAt, ext, size int64) []Volume {
	var vols []Volume
	b := make([]byte, sector)
	at := ext
	for n := 5; n < 5+128; n++ {
		if _, err := r.ReadAt(b, at); err != nil || b[510] != 0x55 || b[511] != 0xAA {
			break
		}
		start := at + int64(binary.LittleEndian.Uint32(b[446+8:]))*sector
		length := int64(binary.LittleEndian.Uint32(b[446+12:])) * sector
		if b[446+4] != 0 && length > 0 && start < size {
			vols = append(vols, Volume{N: n, Start: start, Size: min(length, size-start)})
		}
		next := int64(binary.LittleEndian.Uint32(b[462+8:])) * sector
		if b[462+4] == 0 || next == 0 {
			break
		}
		at = ext + next
	}
	return vols
}

func readGPT(r io.ReaderAt, size int64) ([]Volume, error) {
	h := make([]byte, 92)
	if _, err := r.ReadAt(h, sector); err != nil {
		return nil, err
	}
	if !bytes.Equal(h[:8], []byte("EFI PART")) {
		return nil, fmt.Errorf("the GPT header is missing")
	}
	at := int64(binary.LittleEndian.Uint64(h[72:])) * sector
	count := binary.LittleEndian.Uint32(h[80:])
	esize := binary.LittleEndian.Uint32(h[84:])
	if esize < 128 || esize > 4096 || count > 1024 {
		return nil, fmt.Errorf("a GPT header that makes no sense")
	}
	tbl := make([]byte, int(count)*int(esize))
	if _, err := r.ReadAt(tbl, at); err != nil {
		return nil, err
	}
	var vols []Volume
	for i := range int(count) {
		e := tbl[i*int(esize):]
		if bytes.Equal(e[:16], make([]byte, 16)) {
			continue
		}
		first := int64(binary.LittleEndian.Uint64(e[32:]))
		last := int64(binary.LittleEndian.Uint64(e[40:]))
		start := first * sector
		if last < first || start >= size {
			continue
		}
		u := make([]uint16, 36)
		for j := range u {
			u[j] = binary.LittleEndian.Uint16(e[56+2*j:])
		}
		name := string(utf16.Decode(u))
		if k := bytes.IndexByte([]byte(name), 0); k >= 0 {
			name = name[:k]
		}
		vols = append(vols, Volume{N: i + 1, Start: start, Size: min((last-first+1)*sector, size-start), Name: name})
	}
	return vols, nil
}

// Detect names what a volume holds by the signatures file systems leave.
func Detect(r io.ReaderAt, start, size int64) string {
	at := func(off int64, n int) []byte {
		if off+int64(n) > size {
			return nil
		}
		b := make([]byte, n)
		if _, err := r.ReadAt(b, start+off); err != nil {
			return nil
		}
		return b
	}
	is := func(off int64, sig string) bool { return bytes.Equal(at(off, len(sig)), []byte(sig)) }
	switch {
	case is(3, "NTFS    "):
		return "ntfs"
	case is(3, "EXFAT   "):
		return "exfat"
	case is(3, "-FVE-FS-"):
		return "bitlocker"
	case is(82, "FAT32   "):
		return "fat32"
	case is(54, "FAT12   "), is(54, "FAT16   "), is(54, "FAT     "):
		return "fat16"
	case is(0, "LUKS\xba\xbe"):
		return "luks"
	case is(0, "XFSB"):
		return "xfs"
	case is(0x10040, "_BHRfS_M"):
		return "btrfs"
	case is(512+0, "LABELONE"), is(0, "LABELONE"):
		return "lvm"
	case is(4086, "SWAPSPACE2"), is(4086, "SWAP-SPACE"):
		return "swap"
	case is(0x8001, "CD001"):
		return "iso9660"
	case is(0, "hsqs"):
		return "squashfs"
	}
	if b := at(1024+56, 2); b != nil && b[0] == 0x53 && b[1] == 0xEF {
		sb := at(1024, 256)
		compat := binary.LittleEndian.Uint32(sb[92:])
		incompat := binary.LittleEndian.Uint32(sb[96:])
		switch {
		case incompat&0x2c0 != 0: // extents, 64bit, flex_bg
			return "ext4"
		case compat&0x4 != 0: // a journal
			return "ext3"
		}
		return "ext2"
	}
	return ""
}

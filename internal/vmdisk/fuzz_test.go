package vmdisk

import (
	"bytes"
	"testing"
)

// A disk image comes from anywhere: no partition table may crash reading.
func FuzzVolumes(f *testing.F) {
	mbr := make([]byte, 4096)
	mbr[510], mbr[511] = 0x55, 0xaa
	mbr[446+4] = 0x07
	mbr[446+8] = 1
	mbr[446+12] = 4
	f.Add(mbr)
	gpt := make([]byte, 8192)
	copy(gpt[512:], "EFI PART")
	gpt[510], gpt[511] = 0x55, 0xaa
	gpt[446+4] = 0xee
	f.Add(gpt)
	f.Fuzz(func(t *testing.T, b []byte) {
		r := bytes.NewReader(b)
		Volumes(r, int64(len(b)))
		Format(r, int64(len(b)))
	})
}

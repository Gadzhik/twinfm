package carve

import "testing"

// Carving reads anything: no input may crash it.
func FuzzScanBytes(f *testing.F) {
	f.Add([]byte("\xff\xd8\xff\xe0\x00\x10JFIF\x00\xff\xd9"))
	f.Add([]byte("PK\x03\x04\x14\x00\x00\x00PK\x05\x06\x00\x00\x00\x00"))
	f.Add([]byte("%PDF-1.4\n%%EOF"))
	f.Fuzz(func(t *testing.T, b []byte) {
		ScanBytes(b)
		EntropyBytes(b, 8)
	})
}

package maldoc

import (
	"os"
	"path/filepath"
	"testing"
)

// Documents come from anywhere: no input may crash the scan.
func FuzzScanData(f *testing.F) {
	for _, n := range []string{"t.doc", "hidden.xls", "macro.ods", "plain.pdf", "js-objstm.pdf", "hexed.pdf", "made-up.msg"} {
		if b, err := os.ReadFile(filepath.Join("testdata", n)); err == nil {
			f.Add(n, b)
		}
	}
	f.Fuzz(func(t *testing.T, name string, b []byte) {
		ScanData(name, b, "")
		ReadMsg(b)
		ParseLnk(b)
	})
}

package pics

import (
	"bytes"
	"io"
	"os"
	"path/filepath"
	"testing"
)

// Pictures come from anywhere: no input may crash reading their EXIF,
// finding signs of editing or stripping their metadata.
func FuzzExif(f *testing.F) {
	ms, _ := filepath.Glob(filepath.Join("testdata", "*"))
	for _, m := range ms {
		if b, err := os.ReadFile(m); err == nil && len(b) < 1<<20 {
			f.Add(b)
		}
	}
	f.Add([]byte("\xff\xd8\xff\xe1\x00\x16Exif\x00\x00II*\x00\x08\x00\x00\x00\x01\x00"))
	f.Fuzz(func(t *testing.T, b []byte) {
		ReadExif(bytes.NewReader(b))
		EditSigns(b)
		Orientation(b)
		IsHEIF(b)
		Strip(bytes.NewReader(b), io.Discard)
	})
}

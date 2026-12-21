package pics

import (
	"os"
	"path/filepath"
	"testing"
)

// TestEditSignsFiles prints the signs of the pictures in TWINFM_EDIT_PHOTOS.
func TestEditSignsFiles(t *testing.T) {
	dir := os.Getenv("TWINFM_EDIT_PHOTOS")
	if dir == "" {
		t.Skip("TWINFM_EDIT_PHOTOS not set")
	}
	fs, _ := filepath.Glob(filepath.Join(dir, "*.jpg"))
	for _, f := range fs {
		b, _ := os.ReadFile(f)
		t.Logf("%s: %q", filepath.Base(f), EditSigns(b))
	}
}

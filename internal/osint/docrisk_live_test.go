package osint

import (
	"os"
	"path/filepath"
	"testing"
)

// TestDocRisksFiles prints what DocRisks finds in the files of
// TWINFM_RISK_DOCS (the oletools project's test documents, for one).
func TestDocRisksFiles(t *testing.T) {
	dir := os.Getenv("TWINFM_RISK_DOCS")
	if dir == "" {
		t.Skip("TWINFM_RISK_DOCS not set")
	}
	fs, _ := filepath.Glob(filepath.Join(dir, "*"))
	for _, f := range fs {
		b, err := os.ReadFile(f)
		if err != nil {
			continue
		}
		t.Logf("%s: %q", filepath.Base(f), DocRisks(filepath.Base(f), b))
	}
}

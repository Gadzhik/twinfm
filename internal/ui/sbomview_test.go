package ui

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"twinfm/internal/vfs"
)

func TestSBOMView(t *testing.T) {
	dir, out := t.TempDir(), t.TempDir()
	put(t, filepath.Join(dir, "proj", "go.mod"), []byte("module x\n\nrequire github.com/docker/docker v20.10.7+incompatible\n"))
	app := duApp(t, filepath.Join(dir, "proj"))
	uiDoWait(func() { app.panels[1].navigate(app.local, vfs.FromOS(out), nil, "") })
	uiDoWait(func() { app.runAction("sbom") })
	uiDoWait(func() { app.runAction("sbom") }) // a second time: new names
	for _, n := range []string{"proj.cdx.json", "proj.spdx.json", "proj-1.cdx.json", "proj-1.spdx.json"} {
		b, err := os.ReadFile(filepath.Join(out, n))
		if err != nil || !strings.Contains(string(b), "pkg:golang/github.com/docker/docker@v20.10.7%2Bincompatible") {
			t.Errorf("%s: %v", n, err)
		}
	}
}

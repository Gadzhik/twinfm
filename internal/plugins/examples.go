package plugins

import (
	"embed"
	"os"
	"path/filepath"
	"strings"
)

//go:embed examples/*.js
var examples embed.FS

// InstallExamples copies the example plugins into dir (existing files are kept).
func InstallExamples(dir string) ([]string, error) {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, err
	}
	es, err := examples.ReadDir("examples")
	if err != nil {
		return nil, err
	}
	var added []string
	for _, e := range es {
		dst := filepath.Join(dir, e.Name())
		if _, err := os.Stat(dst); err == nil {
			continue
		}
		b, err := examples.ReadFile("examples/" + e.Name())
		if err != nil {
			return added, err
		}
		if err := os.WriteFile(dst, b, 0o644); err != nil {
			return added, err
		}
		added = append(added, e.Name())
	}
	return added, nil
}

//go:embed API.md
var apiDoc string

// APIDoc is the plugin API reference (Markdown) for the given plugin folder.
func APIDoc(dir string) string { return strings.ReplaceAll(apiDoc, "{{DIR}}", dir) }

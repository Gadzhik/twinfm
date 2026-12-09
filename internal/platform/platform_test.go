package platform

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// User commands quote paths; the shell must receive the quotes unchanged.
func TestRunShellQuotedPaths(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "it's a file.txt"), []byte("hello"), 0o644); err != nil {
		t.Fatal(err)
	}
	show := "cat"
	if runtime.GOOS == "windows" {
		show = "type"
	}
	out, err := RunShell(dir, show+` "it's a file.txt" && echo "done ok"`)
	if err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	if !strings.Contains(out, "hello") || !strings.Contains(out, "done ok") {
		t.Fatalf("output %q", out)
	}
}

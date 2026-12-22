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

func TestWinVolume(t *testing.T) {
	for in, want := range map[string]string{
		`C:\Users\a\x.txt`:       `C:\`,
		`e:/photos`:              `E:\`,
		`\\nas\share\docs\a.txt`: `\\nas\share\`,
		`\\?\C:\very\long`:       `C:\`,
		`\\?\UNC\nas\share\a`:    `\\nas\share\`,
		`\\nas`:                  ``,
		`/home/a`:                ``,
	} {
		if got := winVolume(in); got != want {
			t.Errorf("%s: %q, want %q", in, got, want)
		}
	}
}

// Windows keeps no Recycle Bin on USB sticks and network folders: there
// F8 must ask before deleting for good, never delete silently.
func TestNoRecycleBin(t *testing.T) {
	oldType, oldOff := driveTypeOf, recycleBinOffOf
	defer func() { driveTypeOf, recycleBinOffOf = oldType, oldOff }()
	types := map[string]uint32{`C:\`: 3, `D:\`: 3, `E:\`: driveRemovable, `Z:\`: driveRemote, `\\nas\share\`: driveRemote}
	driveTypeOf = func(root string) uint32 { return types[root] }
	// D: is a fixed disk with its Recycle Bin turned off
	recycleBinOffOf = func(root string) bool { return root == `D:\` }
	for p, want := range map[string]string{`C:\a.txt`: "", `D:\a.txt`: `D:\`, `E:\a.txt`: `E:\`, `Z:\x\a`: `Z:\`, `\\nas\share\a`: `\\nas\share\`} {
		root, no := noRecycleBin(p)
		if no != (want != "") || root != want {
			t.Errorf("%s: %q %v", p, root, no)
		}
	}
}

func TestWithin(t *testing.T) {
	sep := string(filepath.Separator)
	dir := filepath.Join(sep+"Users", "Me")
	for _, c := range []struct {
		p    string
		want bool
	}{
		{dir, true},
		{filepath.Join(dir, "docs", "a.txt"), true},
		{dir + "2", false},
		{filepath.Join(sep+"Users", "Other"), false},
		{filepath.Join(sep+"users", "me", "x"), runtime.GOOS == "windows" || runtime.GOOS == "darwin"},
	} {
		if got := Within(c.p, dir); got != c.want {
			t.Errorf("Within(%q, %q) = %v", c.p, dir, got)
		}
	}
	if !Within(filepath.Join(dir, "x"), dir+sep) {
		t.Error("a folder given with its separator")
	}
}

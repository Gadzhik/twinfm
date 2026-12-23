package ops

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"twinfm/internal/vfs"
)

// On Windows and macOS a folder written in another case is the same one:
// a copy into it is a copy into itself, a file there is the file itself.
func TestCaseIsSamePlace(t *testing.T) {
	if runtime.GOOS != "windows" && runtime.GOOS != "darwin" {
		t.Skip("names differ by case here")
	}
	root, l := mkTree(t)
	other := strings.ToUpper(root)
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	// the folder into itself: refused, not copied over and over (it was,
	// until the path grew too long)
	c := &Copier{Src: l, Dst: l}
	if err := c.Run(ctx, []Item{item(t, l, root+"/src")}, other+"/SRC/SUB", ""); err == nil || !strings.Contains(err.Error(), "into itself") {
		t.Errorf("into itself: %v", err)
	}
	if _, err := os.Stat(filepath.FromSlash(root + "/src/sub/src")); err == nil {
		t.Error("a copy was made inside")
	}
	// a file onto itself
	c = &Copier{Src: l, Dst: l}
	if err := c.Run(ctx, []Item{item(t, l, root+"/src/a.txt")}, other+"/SRC", ""); err == nil || !strings.Contains(err.Error(), "already in") {
		t.Errorf("onto itself: %v", err)
	}
	// a move that only changes the case of the name renames it
	m := &Copier{Src: l, Dst: l, Move: true}
	if err := m.Run(ctx, []Item{item(t, l, root+"/src/a.txt")}, root+"/src", "A.TXT"); err != nil {
		t.Fatal(err)
	}
	es, _ := os.ReadDir(filepath.FromSlash(root + "/src"))
	var names []string
	for _, e := range es {
		names = append(names, e.Name())
	}
	if strings.Join(names, ",") != "A.TXT,sub" {
		t.Errorf("%q", names)
	}
	if b, _ := os.ReadFile(filepath.FromSlash(root + "/src/A.TXT")); string(b) != "hello world\nsecond line" {
		t.Errorf("%q", b)
	}
	// the folder into itself by a move
	m = &Copier{Src: l, Dst: l, Move: true}
	if err := m.Run(ctx, []Item{item(t, l, root+"/src")}, other+"/SRC/SUB", ""); err == nil || !strings.Contains(err.Error(), "into itself") {
		t.Errorf("move into itself: %v", err)
	}
}

// A mirror onto a folder written in another case (Photos and photos) is
// that folder: copied onto it, never removed afterwards as one the right
// side has in excess.
func TestSyncCase(t *testing.T) {
	if runtime.GOOS != "windows" && runtime.GOOS != "darwin" {
		t.Skip("names differ by case here")
	}
	l := vfs.NewLocal()
	left, right := t.TempDir(), t.TempDir()
	os.MkdirAll(filepath.Join(left, "Photos"), 0o755)
	os.WriteFile(filepath.Join(left, "Photos", "a.jpg"), []byte("new"), 0o644)
	os.WriteFile(filepath.Join(left, "Report.txt"), []byte("left"), 0o644)
	os.MkdirAll(filepath.Join(right, "photos"), 0o755)
	os.WriteFile(filepath.Join(right, "photos", "a.jpg"), []byte("old"), 0o644)
	os.WriteFile(filepath.Join(right, "report.txt"), []byte("right"), 0o644)
	old := time.Now().Add(-time.Hour)
	os.Chtimes(filepath.Join(right, "photos", "a.jpg"), old, old)
	os.Chtimes(filepath.Join(right, "report.txt"), old, old)
	ctx := context.Background()
	items, err := SyncCompare(ctx, l, vfs.FromOS(left), l, vfs.FromOS(right), SyncOptions{Mode: SyncMirror, Subdirs: true}, nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, it := range items {
		if it.Action == ActDeleteRight {
			t.Errorf("%s would be deleted on the right", it.Rel)
		}
	}
	if err := SyncRun(ctx, l, vfs.FromOS(left), l, vfs.FromOS(right), items, nil); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(filepath.Join(right, "photos", "a.jpg")); string(b) != "new" {
		t.Errorf("right photos/a.jpg holds %q", b)
	}
	if b, _ := os.ReadFile(filepath.Join(right, "report.txt")); string(b) != "left" {
		t.Errorf("right report.txt holds %q", b)
	}
}

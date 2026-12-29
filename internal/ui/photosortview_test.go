package ui

import (
	"os"
	"path/filepath"
	"testing"

	"twinfm/internal/photosort"
)

// The folder's photos go into 2025/2025-07 and 2024/2024-12, a taken
// name gets " (2)", the other files stay; Ctrl+Z puts it all back and
// takes the new folders away.
func TestPhotoSort(t *testing.T) {
	dir := t.TempDir()
	put(t, filepath.Join(dir, "IMG_20250714_180500.jpg"), []byte("a"))
	put(t, filepath.Join(dir, "VID_20250701_090000.mp4"), []byte("b"))
	put(t, filepath.Join(dir, "IMG_20241231_235900.jpg"), []byte("c"))
	put(t, filepath.Join(dir, "notes.txt"), []byte("d"))
	put(t, filepath.Join(dir, "2025", "2025-07", "IMG_20250714_180500.jpg"), []byte("already"))
	a := duApp(t, dir)
	p := a.panels[0]
	var files []string
	var err error
	uiDoWait(func() { _, _, files, err = a.photoFiles() })
	if err != nil || len(files) != 3 {
		t.Fatal(files, err)
	}
	var infos []photosort.Info
	for _, f := range files {
		in, _ := photosort.Read(f)
		infos = append(infos, in)
	}
	moves := photosort.Plan(infos, photosort.Layouts[0], false)
	uiDoWait(func() { a.runPhotoSort(p, dir, moves, false) })
	in := func(rel ...string) string { return filepath.Join(append([]string{dir}, rel...)...) }
	waitFor(t, func() bool {
		_, e1 := os.Stat(in("2025", "2025-07", "IMG_20250714_180500 (2).jpg"))
		_, e2 := os.Stat(in("2025", "2025-07", "VID_20250701_090000.mp4"))
		_, e3 := os.Stat(in("2024", "2024-12", "IMG_20241231_235900.jpg"))
		return e1 == nil && e2 == nil && e3 == nil && a.undo.Len() == 1
	})
	if b, _ := os.ReadFile(in("2025", "2025-07", "IMG_20250714_180500.jpg")); string(b) != "already" {
		t.Fatal("written over")
	}
	if _, err := os.Stat(in("notes.txt")); err != nil {
		t.Fatal("notes.txt moved")
	}
	uiDoWait(func() { a.runAction("undo") })
	tapButton(t, a, "Undo")
	waitFor(t, func() bool {
		_, err := os.Stat(in("IMG_20241231_235900.jpg"))
		_, e2 := os.Stat(in("IMG_20250714_180500.jpg"))
		return err == nil && e2 == nil
	})
	waitFor(t, func() bool { _, err := os.Stat(in("2024")); return os.IsNotExist(err) })
	if _, err := os.Stat(in("2025", "2025-07", "IMG_20250714_180500.jpg")); err != nil {
		t.Fatal("the file that was there before is gone", err)
	}
}

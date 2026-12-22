package ui

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"twinfm/internal/vfs"
)

func flatTree(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	for p, s := range map[string]string{
		"top.txt":              "1",
		"photos/2024/a.jpg":    "22",
		"photos/2024/b.jpg":    "333",
		"photos/c.jpg":         "4444",
		".hidden/secret.txt":   "x",
		"photos/.thumbs/t.jpg": "x",
		"empty/.keep":          "",
	} {
		f := filepath.Join(dir, filepath.FromSlash(p))
		os.MkdirAll(filepath.Dir(f), 0o755)
		os.WriteFile(f, []byte(s), 0o644)
	}
	if runtime.GOOS != "windows" {
		os.Symlink(filepath.Join(dir, "photos"), filepath.Join(dir, "loop")) // not followed
	}
	return dir
}

func TestFlatList(t *testing.T) {
	dir := flatTree(t)
	fs := vfs.NewLocal()
	r, err := flatList(context.Background(), fs, vfs.FromOS(dir), false)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, e := range r.entries {
		names = append(names, e.Name)
	}
	got := strings.Join(sortedCopy(names), " ")
	if got != "photos/2024/a.jpg photos/2024/b.jpg photos/c.jpg top.txt" || r.dirs != 4 {
		t.Errorf("%q, %d folders", got, r.dirs)
	}
	r, _ = flatList(context.Background(), fs, vfs.FromOS(dir), true)
	if len(r.entries) != 7 {
		t.Errorf("with hidden: %d", len(r.entries))
	}
	if _, err := flatList(context.Background(), fs, vfs.FromOS(filepath.Join(dir, "none")), false); err == nil {
		t.Error("no error for a folder that is not there")
	}
}

func sortedCopy(s []string) []string {
	out := append([]string(nil), s...)
	for i := range out {
		for j := i + 1; j < len(out); j++ {
			if out[j] < out[i] {
				out[i], out[j] = out[j], out[i]
			}
		}
	}
	return out
}

func TestFlatView(t *testing.T) {
	dir := flatTree(t)
	app := duApp(t, dir)
	p := app.panels[0]
	uiDoWait(func() { app.runAction("flat_view") })
	waitFor(t, func() bool { return !p.tab().loading && len(p.tab().items) == 5 })
	uiDoWait(func() {
		if s := p.status.Text; !strings.Contains(s, "Flat view: the files of 4 folders") {
			t.Error(s)
		}
	})
	// sorted by size across the folders, the largest first
	uiDoWait(func() { p.setSort(vfs.SortSize); p.setSort(vfs.SortSize) })
	uiDoWait(func() {
		var n []string
		for _, e := range p.tab().items {
			n = append(n, e.Name)
		}
		if strings.Join(n, " ") != ".. photos/c.jpg photos/2024/b.jpg photos/2024/a.jpg top.txt" {
			t.Errorf("%v", n)
		}
	})

	// F5 copies the files by their own names
	other := app.local.LocalPath(app.panels[1].tab().path)
	uiDoWait(func() {
		for _, e := range p.tab().items {
			if strings.HasSuffix(e.Name, ".jpg") {
				p.tab().sel[e.Name] = true
			}
		}
	})
	uiDoWait(func() { app.runAction("copy") })
	tapButton(t, app, "Copy")
	waitFor(t, func() bool {
		es, _ := os.ReadDir(other)
		return len(es) == 3
	})
	for _, n := range []string{"a.jpg", "b.jpg", "c.jpg"} {
		if _, err := os.Stat(filepath.Join(other, n)); err != nil {
			t.Error(err)
		}
	}

	// F2 keeps the file in its folder
	uiDoWait(func() { p.tab().sel = map[string]bool{} })
	cursorOn(t, p, "photos/2024/a.jpg")
	uiDoWait(func() { app.runAction("rename") })
	var e *dlgEntry
	waitFor(t, func() bool { e, _ = app.win.Canvas().Focused().(*dlgEntry); return e != nil })
	uiDoWait(func() {
		if e.Text != "a.jpg" {
			t.Errorf("%q to rename", e.Text)
		}
		e.SetText("first.jpg")
	})
	tapButton(t, app, "Rename")
	waitFor(t, func() bool { _, err := os.Stat(filepath.Join(dir, "photos", "2024", "first.jpg")); return err == nil })

	// Alt+B again: into the folder of the file under the cursor
	waitFor(t, func() bool {
		for _, x := range p.tab().items {
			if x.Name == "photos/2024/first.jpg" {
				return true
			}
		}
		return false
	})
	cursorOn(t, p, "photos/2024/first.jpg")
	uiDoWait(func() { app.runAction("flat_view") })
	waitFor(t, func() bool {
		x, ok := p.tab().current()
		return !p.tab().flat && p.tab().path == vfs.FromOS(filepath.Join(dir, "photos", "2024")) && ok && x.Name == "first.jpg"
	})
}

package ui

import (
	"errors"
	"path/filepath"
	"strings"
	"testing"

	"twinfm/internal/tags"
)

// Ctrl+Alt+1 puts red on the file under the cursor and takes it off
// again; "#" in the quick filter keeps the tagged files; the row shows
// a dot for the colour and the words.
func TestTags(t *testing.T) {
	dir := t.TempDir()
	for _, n := range []string{"a.txt", "b.txt", "c.txt"} {
		put(t, filepath.Join(dir, n), []byte(n))
	}
	if err := tags.Set(filepath.Join(dir, "c.txt"), []string{"Work", "blue"}); errors.Is(err, tags.ErrUnsupported) {
		t.Skip("no tags on this drive")
	}
	a := duApp(t, dir)
	p := a.panels[0]
	tagsOf := func(n string) string {
		var s []string
		uiDoWait(func() { s = p.tab().tags[n] })
		return strings.Join(s, ",")
	}
	if g := tagsOf("c.txt"); g != "Work,blue" {
		t.Fatal("read with the folder:", g)
	}
	cursorOn := func(n string) {
		uiDoWait(func() {
			for i, e := range p.tab().items {
				if e.Name == n {
					p.setCursor(i)
				}
			}
		})
	}
	cursorOn("a.txt")
	uiDoWait(func() { a.toggleColour("red") })
	if g := tagsOf("a.txt"); g != "red" {
		t.Fatal("red on:", g)
	}
	if l, _ := tags.Get(filepath.Join(dir, "a.txt")); strings.Join(l, ",") != "red" {
		t.Fatal("on the file:", l)
	}
	// the row of a.txt shows one dot
	found := false
	uiDoWait(func() {
		for _, r := range p.list.rows {
			if r.index >= 0 && r.index < len(p.tab().items) && p.tab().items[r.index].Name == "a.txt" {
				found = true
				if !r.hasMarks || !r.marks.dots[0].Visible() || r.marks.dots[1].Visible() {
					t.Error("a.txt: one dot")
				}
			}
		}
	})
	if !found {
		t.Error("no row shows a.txt")
	}
	names := func() string {
		var s []string
		uiDoWait(func() {
			for _, e := range p.tab().items {
				if e.Name != ".." {
					s = append(s, e.Name)
				}
			}
		})
		return strings.Join(s, ",")
	}
	uiDoWait(func() { p.tab().filter = "#"; p.rebuild(p.tab(), "") })
	if g := names(); g != "a.txt,c.txt" {
		t.Error("#:", g)
	}
	uiDoWait(func() { p.tab().filter = "#wo"; p.rebuild(p.tab(), "") })
	if g := names(); g != "c.txt" {
		t.Error("#wo:", g)
	}
	uiDoWait(func() { p.tab().filter = "#красн"; p.rebuild(p.tab(), "") })
	if g := names(); g != "" { // the tests run in English: "red" is "red"
		t.Error("#красн in English:", g)
	}
	uiDoWait(func() { p.tab().filter = ""; p.rebuild(p.tab(), "") })
	cursorOn("a.txt")
	uiDoWait(func() { a.toggleColour("red") })
	if g := tagsOf("a.txt"); g != "" {
		t.Error("red off:", g)
	}
}

// The tags take room from the name, not from the columns after it: the
// extension column stays where it is in every row.
func TestTagsKeepColumns(t *testing.T) {
	dir := t.TempDir()
	put(t, filepath.Join(dir, "a.txt"), []byte("a"))
	put(t, filepath.Join(dir, "b.txt"), []byte("b"))
	if err := tags.Set(filepath.Join(dir, "a.txt"), []string{"red", "blue", "work"}); errors.Is(err, tags.ErrUnsupported) {
		t.Skip("no tags on this drive")
	}
	a := duApp(t, dir)
	p := a.panels[0]
	ext := map[string]float32{}
	uiDoWait(func() {
		for _, r := range p.list.rows {
			if r.index > 0 && r.index < len(p.tab().items) {
				ext[p.tab().items[r.index].Name] = r.texts[1].Position().X
			}
		}
	})
	if len(ext) != 2 || ext["a.txt"] != ext["b.txt"] {
		t.Errorf("extension column: %v", ext)
	}
}

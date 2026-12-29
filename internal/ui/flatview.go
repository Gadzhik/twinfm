package ui

import (
	"context"
	"fmt"
	"path"
	"strings"

	"twinfm/internal/vfs"
)

// The flat view lists every file of a folder and its subfolders in one
// list, each by its path below the folder ("photos/2024/a.jpg"): sorted by
// size or date across all of them, selected and copied together. Folders
// themselves are not listed; links to folders are not followed (they may
// lead in a circle). Without hidden files shown, hidden folders are not
// gone into.

// flatMax is the most files the flat view lists.
const flatMax = 100000

type flatResult struct {
	entries    []vfs.Entry
	dirs       int  // folders gone through, the top one too
	unreadable int  // folders that could not be read
	cut        bool // flatMax reached
}

// flatList walks root; an error only when root itself cannot be read.
func flatList(ctx context.Context, f vfs.FS, root string, hidden bool) (flatResult, error) {
	var r flatResult
	var walk func(dir, rel string) error
	walk = func(dir, rel string) error {
		if ctx.Err() != nil || r.cut {
			return ctx.Err()
		}
		es, err := f.List(dir)
		if err != nil {
			if rel == "" {
				return err
			}
			r.unreadable++
			return nil
		}
		r.dirs++
		for _, e := range es {
			if e.Name == "." || e.Name == ".." || (!hidden && e.Hidden()) {
				continue
			}
			name := e.Name
			if rel != "" {
				name = rel + "/" + e.Name
			}
			if e.IsDir && !e.IsLink {
				if err := walk(f.Join(dir, e.Name), name); err != nil {
					return err
				}
				continue
			}
			if e.IsDir {
				continue // a link to a folder
			}
			if len(r.entries) == flatMax {
				r.cut = true
				return nil
			}
			e.Name = name
			r.entries = append(r.entries, e)
		}
		return nil
	}
	err := walk(root, "")
	return r, err
}

// flatBase is the name of an entry of the flat view without its folders.
func flatBase(name string) string { return path.Base(name) }

// toggleFlat shows the flat view of the panel's folder, or leaves it:
// with the cursor on a file, into that file's folder.
func (a *App) toggleFlat() {
	p := a.activePanel()
	t := p.tab()
	if t == nil {
		return
	}
	if t.smart != nil {
		t.smart = nil // Alt+B leaves a smart folder too
	} else if !t.flat {
		t.flat = true
		t.filter = ""
		t.sel = map[string]bool{}
		t.cmp = nil
		p.load(t, "")
		return
	}
	t.flat = false
	t.sel = map[string]bool{}
	if e, ok := t.current(); ok && strings.Contains(e.Name, "/") {
		dir := path.Dir(e.Name)
		p.navigate(t.fs, t.fs.Join(t.path, dir), t.stack, flatBase(e.Name))
		return
	}
	p.load(t, "")
}

// flatStatus heads the status line of the flat view.
func flatStatus(r flatResult) string {
	s := fmt.Sprintf(tr("Flat view: the files of %d folders (Alt+B leaves it)"), r.dirs)
	if r.cut {
		s += "; " + fmt.Sprintf(tr("only the first %d files"), flatMax)
	}
	if r.unreadable > 0 {
		s += "; " + fmt.Sprintf(tr("%d folder(s) could not be read"), r.unreadable)
	}
	return s
}

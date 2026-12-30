package ui

import (
	"path/filepath"
	"strings"
	"testing"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/widget"
)

// The search window (Ctrl+F) has the other kinds of search; one opens
// with the text typed there and searches it.
func TestSearchKinds(t *testing.T) {
	cache := t.TempDir()
	old := ftCacheDir
	ftCacheDir = func() string { return cache }
	defer func() { ftCacheDir = old }()
	dir := t.TempDir()
	put(t, filepath.Join(dir, "a.txt"), []byte("the quarterly invoice is late"))
	put(t, filepath.Join(dir, "b.txt"), []byte("nothing here"))
	a := duApp(t, dir)
	uiDoWait(func() { a.runAction("search") })
	var sv *searchView
	uiDoWait(func() {
		for _, p := range a.panels {
			if f := p.doc; f != nil && sv == nil {
				sv, _ = f.owner.(*searchView)
			}
		}
	})
	if sv == nil {
		t.Fatal("no search in the other panel")
	}
	if a.win.Canvas().Focused() != sv.pattern {
		t.Fatal("the name field has not the keyboard")
	}
	uiDoWait(func() { sv.pattern.TypedKey(&fyne.KeyEvent{Name: fyne.KeyTab}) })
	if a.win.Canvas().Focused() != sv.contains {
		t.Fatal("Tab does not go to the text field")
	}
	// a search by text; a click on the result puts the cursor on it
	uiDoWait(func() { sv.contains.SetText("quarterly"); sv.contains.OnSubmitted("") })
	waitFor(t, func() bool { var n int; uiDoWait(func() { n = sv.list.Length() }); return n == 1 })
	uiDoWait(func() { sv.list.Select(0) })
	waitFor(t, func() bool {
		var name string
		uiDoWait(func() {
			for _, p := range a.panels {
				if p.doc == nil {
					if e, ok := p.tab().current(); ok {
						name = e.Name
					}
				}
			}
		})
		return name == "a.txt"
	})
	uiDoWait(func() { sv.contains.SetText("") })
	var contains *dlgEntry
	var words *widget.Button
	var walk func(o fyne.CanvasObject)
	walk = func(o fyne.CanvasObject) {
		switch x := o.(type) {
		case *dlgEntry:
			if x.PlaceHolder == "text inside files (optional)" {
				contains = x
			}
		case *widget.Button:
			if strings.HasPrefix(x.Text, "Words in documents") {
				words = x
			}
		case *widget.Form:
			for _, it := range x.Items {
				walk(it.Widget)
			}
		case *container.Scroll:
			walk(x.Content)
		case *fyne.Container:
			for _, c := range x.Objects {
				walk(c)
			}
		}
	}
	uiDoWait(func() { walk(sv.frame.body) })
	if contains == nil || words == nil {
		t.Fatal("no field or button", contains, words)
	}
	uiDoWait(func() { contains.SetText("invoice"); words.OnTapped() })
	var v *ftView
	waitFor(t, func() bool {
		uiDoWait(func() {
			for _, p := range a.panels {
				if f := p.doc; f != nil {
					v, _ = f.owner.(*ftView)
				}
			}
		})
		n := 0
		if v != nil {
			uiDoWait(func() { n = len(v.hits) })
		}
		return n == 1
	})
	if v.query.Text != "invoice" || v.hits[0].Rel != "a.txt" {
		t.Fatal(v.query.Text, v.hits)
	}
	if a.takeSearchSeed() != "" {
		t.Fatal("the text was passed twice")
	}
}

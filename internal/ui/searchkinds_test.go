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
	var w fyne.Window
	uiDoWait(func() {
		for _, x := range fyne.CurrentApp().Driver().AllWindows() {
			if strings.HasPrefix(x.Title(), "Search in ") {
				w = x
			}
		}
	})
	if w == nil {
		t.Fatal("no search window")
	}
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
	uiDoWait(func() { walk(w.Content()) })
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

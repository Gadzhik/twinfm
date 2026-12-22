package ui

import (
	"testing"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/test"

	"twinfm/internal/gitstat"
)

// The tree view lists the commits and draws each row's lines and dot.
func TestTreeView(t *testing.T) {
	app := duApp(t, t.TempDir())
	ge := func(h, subj string, parents ...string) gitstat.GraphEntry {
		return gitstat.GraphEntry{LogEntry: gitstat.LogEntry{Hash: h, Short: h, Subject: subj}, Parents: parents}
	}
	es := []gitstat.GraphEntry{ge("m", "merge", "b", "c"), ge("c", "side", "a"), ge("b", "main", "a"), ge("a", "start")}
	es[0].Refs = []string{"HEAD -> main"}
	gitstat.Layout(es)
	var v *historyView
	uiDoWait(func() { v = app.showTree(t.TempDir(), es) })
	if len(v.log) != 4 || !v.isDir {
		t.Fatalf("%+v", v.log)
	}
	cell := newTreeCell(2)
	cell.set(&es[0])
	cell.Resize(fyne.NewSize(40, 20))
	r := test.WidgetRenderer(cell)
	r.Layout(fyne.NewSize(40, 20))
	if n := len(r.Objects()); n != len(es[0].Lines)+1 {
		t.Errorf("%d objects for %d lines and a dot", n, len(es[0].Lines))
	}
	uiDoWait(func() { v.key(&fyne.KeyEvent{Name: fyne.KeyEscape}) })
}

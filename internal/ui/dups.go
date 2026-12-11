package ui

import (
	"context"
	"fmt"
	"strings"
	"sync/atomic"
	"time"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"

	"twinfm/internal/du"
	"twinfm/internal/ops"
	"twinfm/internal/vfs"
)

// Find duplicates: files with the same contents below the current folder,
// grouped, biggest waste first. Extra copies can be marked and deleted.

type dupView struct {
	a      *App
	frame  *docFrame
	fs     vfs.FS
	root   string
	stack  []archFrame
	minSz  int64
	groups []du.DupGroup
	rows   []dupRowRef
	marked map[string]bool
	sel    int
	cancel context.CancelFunc

	body    *fyne.Container
	list    *docList
	summary *widget.Label
	minSel  *widget.Select
}

type dupRowRef struct{ g, f int } // f = -1: the group's header

var dupSizes = []struct {
	label string
	size  int64
}{{"any size", 1}, {"≥ 1 KB", 1 << 10}, {"≥ 1 MB", 1 << 20}, {"≥ 100 MB", 100 << 20}}

func (a *App) showDuplicates() {
	p := a.activePanel()
	t := p.tab()
	if t == nil || t.loading {
		return
	}
	v := &dupView{a: a, fs: t.fs, root: t.path, stack: append([]archFrame(nil), t.stack...), minSz: 1 << 10, marked: map[string]bool{}}
	f := newDocFrame(a)
	f.owner = v
	v.frame = f
	low := func(b *widget.Button) *widget.Button { b.Importance = widget.LowImportance; return b }
	var labels []string
	for _, s := range dupSizes {
		labels = append(labels, s.label)
	}
	v.minSel = widget.NewSelect(labels, func(s string) {
		for _, d := range dupSizes {
			if d.label == s && d.size != v.minSz {
				v.minSz = d.size
				v.scan()
			}
		}
		f.Unfocus()
	})
	v.minSel.SetSelected("≥ 1 KB")
	header, _ := docHeader(tr("Duplicates — ")+locDisplay(t.fs, t.path),
		v.minSel,
		low(widget.NewButtonWithIcon(tr("Mark extra copies"), theme.CheckButtonCheckedIcon(), v.markExtra)),
		low(widget.NewButtonWithIcon(tr("Delete marked"), theme.DeleteIcon(), v.deleteMarked)),
		low(widget.NewButtonWithIcon("", theme.ViewFullScreenIcon(), func() { f.toggleMaximize() })),
		low(widget.NewButtonWithIcon("", theme.CancelIcon(), f.Close)))
	v.summary = widget.NewLabel("")
	v.summary.Truncation = fyne.TextTruncateEllipsis
	v.body = container.NewStack()
	f.SetContent(container.NewBorder(header, v.summary, nil, nil, v.body))
	f.onKey = v.key
	f.onRune = func(r rune) {
		switch r {
		case ' ':
			v.toggle(v.sel)
		case 'g', 'G', 'п', 'П':
			v.reveal()
		case 'm', 'M', 'ь', 'Ь':
			v.markExtra()
		}
	}
	f.onClosed = func() {
		if v.cancel != nil {
			v.cancel()
		}
	}
	p.other().openDoc(f)
	f.focus()
	v.scan()
}

func (v *dupView) scan() {
	if v.cancel != nil {
		v.cancel()
	}
	ctx, cancel := context.WithCancel(context.Background())
	v.cancel = cancel
	var pr du.Progress
	var hashed, toHash atomic.Int64
	label := widget.NewLabel(tr("Looking for files…"))
	label.Alignment = fyne.TextAlignCenter
	v.body.Objects = []fyne.CanvasObject{container.NewCenter(container.NewVBox(widget.NewProgressBarInfinite(), label))}
	v.body.Refresh()
	v.summary.SetText(tr("Esc: stop"))
	tick := time.NewTicker(200 * time.Millisecond)
	go func() {
		for {
			select {
			case <-ctx.Done():
				tick.Stop()
				return
			case <-tick.C:
				h, n := hashed.Load(), toHash.Load()
				txt := fmt.Sprintf(tr("Looking for files…  %d files, %s"), pr.Files.Load(), humanSize(pr.Bytes.Load()))
				if n > 0 {
					txt = fmt.Sprintf(tr("Comparing contents…  %d / %d files of equal size"), h, n)
				}
				uiDo(func() { label.SetText(txt) })
			}
		}
	}()
	minSize := v.minSz
	go func() {
		groups, err := du.FindDuplicates(ctx, v.fs, v.root, minSize, &pr, func(n, total int64) {
			hashed.Store(n)
			toHash.Store(total)
		})
		stopped := ctx.Err() != nil
		cancel()
		uiDo(func() {
			if v.frame.closed || stopped {
				return
			}
			if err != nil {
				v.body.Objects = []fyne.CanvasObject{centered(err.Error())}
				v.body.Refresh()
				return
			}
			v.groups = groups
			v.marked = map[string]bool{}
			v.showResults()
		})
	}()
}

func (v *dupView) showResults() {
	v.rows = v.rows[:0]
	for gi, g := range v.groups {
		v.rows = append(v.rows, dupRowRef{gi, -1})
		for fi := range g.Files {
			v.rows = append(v.rows, dupRowRef{gi, fi})
		}
	}
	if len(v.groups) == 0 {
		v.body.Objects = []fyne.CanvasObject{centered(tr("No duplicate files found."))}
		v.body.Refresh()
		v.updateSummary()
		return
	}
	if v.list == nil {
		v.list = newDocList(v.frame,
			func() int { return len(v.rows) },
			func() fyne.CanvasObject { return newDupRow(v) },
			func(i widget.ListItemID, o fyne.CanvasObject) { o.(*dupRow).set(i) },
		)
		v.list.OnSelected = func(i widget.ListItemID) { v.sel = i; v.updateSummary(); v.frame.Unfocus() }
	}
	v.body.Objects = []fyne.CanvasObject{v.list}
	v.body.Refresh()
	v.list.Refresh()
	v.sel = min(v.sel, len(v.rows)-1)
	v.list.Select(v.sel)
	v.updateSummary()
}

func (v *dupView) file(i int) (du.File, bool) {
	if i < 0 || i >= len(v.rows) || v.rows[i].f < 0 {
		return du.File{}, false
	}
	r := v.rows[i]
	return v.groups[r.g].Files[r.f], true
}

func (v *dupView) updateSummary() {
	var wasted, markedSize int64
	files := 0
	for _, g := range v.groups {
		wasted += g.Wasted()
		files += len(g.Files)
		for _, f := range g.Files {
			if v.marked[f.Path] {
				markedSize += g.Size
			}
		}
	}
	s := fmt.Sprintf(tr("%d groups, %d files, %s in extra copies"), len(v.groups), files, humanSize(wasted))
	if n := len(v.marked); n > 0 {
		s += fmt.Sprintf(tr("   ·   %d marked (%s)"), n, humanSize(markedSize))
	}
	v.summary.SetText(s + tr("   ·   Space: mark   M: mark extra copies   Del: delete marked   G: show in the panel   Esc: close"))
}

func (v *dupView) toggle(i int) {
	f, ok := v.file(i)
	if !ok {
		return
	}
	if v.marked[f.Path] {
		delete(v.marked, f.Path)
	} else {
		// never mark every copy of a file
		g := v.groups[v.rows[i].g]
		n := 0
		for _, o := range g.Files {
			if v.marked[o.Path] {
				n++
			}
		}
		if n == len(g.Files)-1 {
			v.a.setStatusNote(tr("One copy is always kept: unmark another one first"))
			return
		}
		v.marked[f.Path] = true
	}
	v.list.RefreshItem(i)
	v.updateSummary()
}

// markExtra marks every copy but the oldest one of each group.
func (v *dupView) markExtra() {
	v.marked = map[string]bool{}
	for _, g := range v.groups {
		keep := 0
		for i, f := range g.Files {
			if f.Entry.ModTime.Before(g.Files[keep].Entry.ModTime) {
				keep = i
			}
		}
		for i, f := range g.Files {
			if i != keep {
				v.marked[f.Path] = true
			}
		}
	}
	if v.list != nil {
		v.list.Refresh()
	}
	v.updateSummary()
}

func (v *dupView) deleteMarked() {
	if len(v.marked) == 0 {
		v.a.setStatusNote(tr("Mark copies to delete first: Space, or M for all extra copies"))
		return
	}
	var items []ops.Item
	for _, g := range v.groups {
		for _, f := range g.Files {
			if v.marked[f.Path] {
				items = append(items, ops.Item{Path: f.Path, Entry: f.Entry})
			}
		}
	}
	v.a.deleteItems(v.fs, items, false, true, func() {
		// drop what is gone; groups with one file left are no longer duplicates
		var keep []du.DupGroup
		for _, g := range v.groups {
			var fs []du.File
			for _, f := range g.Files {
				if _, err := v.fs.Stat(f.Path); err == nil {
					fs = append(fs, f)
				}
			}
			if len(fs) > 1 {
				g.Files = fs
				keep = append(keep, g)
			}
		}
		v.groups = keep
		v.marked = map[string]bool{}
		v.sel = 0
		v.showResults()
		v.a.refreshBoth()
	})
}

func (v *dupView) reveal() {
	f, ok := v.file(v.sel)
	if !ok {
		return
	}
	p := v.frame.panel.other()
	p.showFiles()
	p.navigate(v.fs, v.fs.Parent(f.Path), v.stack, f.Entry.Name)
	p.focus()
}

func (v *dupView) move(d int) {
	if len(v.rows) == 0 {
		return
	}
	v.sel = max(0, min(len(v.rows)-1, v.sel+d))
	v.list.Select(v.sel)
	v.list.ScrollTo(v.sel)
}

func (v *dupView) key(ev *fyne.KeyEvent) {
	switch ev.Name {
	case fyne.KeyEscape:
		v.frame.Close()
	case fyne.KeyUp:
		v.move(-1)
	case fyne.KeyDown:
		v.move(1)
	case fyne.KeyPageUp:
		v.move(-10)
	case fyne.KeyPageDown:
		v.move(10)
	case fyne.KeyReturn, fyne.KeyEnter:
		v.reveal()
	case fyne.KeyDelete:
		v.deleteMarked()
	}
}

// ---- rows

type dupRow struct {
	widget.BaseWidget
	v     *dupView
	index int
	check *widget.Check
	text  *widget.Label
	date  *widget.Label
}

func newDupRow(v *dupView) *dupRow {
	r := &dupRow{v: v, text: widget.NewLabel(""), date: widget.NewLabel("")}
	r.check = widget.NewCheck("", func(on bool) {
		if f, ok := v.file(r.index); ok && on != v.marked[f.Path] {
			v.toggle(r.index)
		}
		v.frame.Unfocus()
	})
	r.text.Truncation = fyne.TextTruncateEllipsis
	r.date.Importance = widget.LowImportance
	r.ExtendBaseWidget(r)
	return r
}

func (r *dupRow) CreateRenderer() fyne.WidgetRenderer {
	date := container.NewGridWrap(fyne.NewSize(150, r.date.MinSize().Height), r.date)
	return widget.NewSimpleRenderer(container.NewBorder(nil, nil, r.check, date, r.text))
}

func (r *dupRow) set(i int) {
	r.index = i
	ref := r.v.rows[i]
	g := r.v.groups[ref.g]
	if ref.f < 0 {
		r.check.Hide()
		r.text.TextStyle.Bold = true
		r.text.SetText(fmt.Sprintf(tr("%d copies × %s"), len(g.Files), humanSize(g.Size)))
		r.date.SetText(humanSize(g.Wasted()) + tr(" extra"))
		return
	}
	f := g.Files[ref.f]
	r.check.Show()
	r.check.SetChecked(r.v.marked[f.Path])
	r.text.TextStyle.Bold = false
	rel := strings.TrimPrefix(strings.TrimPrefix(f.Path, r.v.root), "/")
	r.text.SetText(rel)
	r.date.SetText(f.Entry.ModTime.Format("2006-01-02 15:04"))
}

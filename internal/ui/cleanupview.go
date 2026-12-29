package ui

import (
	"context"
	"fmt"
	"time"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"

	"twinfm/internal/cleanup"
	"twinfm/internal/ops"
	"twinfm/internal/vfs"
)

// Clean up (internal/cleanup): what can go below the panel's folder, by
// kind. Empty folders, broken links and junk are marked at once; caches
// and big old files only when the user marks them. Deleting goes to the
// trash, after the usual question.

var cleanupKindNames = map[cleanup.Kind]string{
	cleanup.Empty:  "Empty folders",
	cleanup.Broken: "Links to nothing",
	cleanup.Junk:   "Junk other systems leave (.DS_Store, Thumbs.db, ._ copies, backups~)",
	cleanup.Cache:  "Caches tools build again (look before deleting)",
	cleanup.Big:    "Big files not changed for a year",
}

type cleanRow struct {
	kind  cleanup.Kind
	item  int // -1: the kind's header
	count int
	size  int64
}

type cleanView struct {
	a      *App
	frame  *docFrame
	fs     vfs.FS
	root   string
	items  []cleanup.Item
	rows   []cleanRow
	marked map[string]bool
	sel    int
	cancel context.CancelFunc

	body    *fyne.Container
	list    *docList
	summary *widget.Label
}

func (a *App) showCleanup() {
	p := a.activePanel()
	t := p.tab()
	if t == nil || t.loading {
		return
	}
	if len(t.stack) > 0 || t.fs.ReadOnly() {
		a.showError(fmt.Errorf(tr("%s cannot be cleaned up: it is read-only"), locDisplay(t.fs, t.path)))
		return
	}
	v := &cleanView{a: a, fs: t.fs, root: t.path, marked: map[string]bool{}}
	f := newDocFrame(a)
	f.owner = v
	v.frame = f
	low := func(b *widget.Button) *widget.Button { b.Importance = widget.LowImportance; return b }
	header, _ := docHeader(tr("Clean up — ")+locDisplay(t.fs, t.path),
		low(widget.NewButtonWithIcon(tr("Delete marked"), theme.DeleteIcon(), v.deleteMarked)),
		low(widget.NewButtonWithIcon("", theme.ViewRefreshIcon(), v.scan)),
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

func (v *cleanView) scan() {
	if v.cancel != nil {
		v.cancel()
	}
	ctx, cancel := context.WithCancel(context.Background())
	v.cancel = cancel
	var pr cleanup.Progress
	label := widget.NewLabel(tr("Looking…"))
	label.Alignment = fyne.TextAlignCenter
	v.body.Objects = []fyne.CanvasObject{container.NewCenter(container.NewVBox(widget.NewProgressBarInfinite(), label))}
	v.body.Refresh()
	v.summary.SetText(tr("Esc: stop"))
	go func() {
		tick := time.NewTicker(200 * time.Millisecond)
		defer tick.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-tick.C:
				txt := fmt.Sprintf(tr("Looking…  %d folders, %d files"), pr.Dirs.Load(), pr.Files.Load())
				uiDo(func() { label.SetText(txt) })
			}
		}
	}()
	go func() {
		items, err := cleanup.Scan(ctx, v.fs, v.root, cleanup.Options{}, &pr)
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
			v.items = items
			v.marked = map[string]bool{}
			for _, it := range items {
				if it.Kind.Safe() {
					v.marked[it.Path] = true
				}
			}
			v.showResults()
		})
	}()
}

func (v *cleanView) showResults() {
	v.rows = v.rows[:0]
	for _, k := range cleanup.Kinds {
		head := cleanRow{kind: k, item: -1}
		var kids []cleanRow
		for i, it := range v.items {
			if it.Kind == k {
				head.count++
				head.size += it.Size
				kids = append(kids, cleanRow{kind: k, item: i})
			}
		}
		if head.count > 0 {
			v.rows = append(v.rows, head)
			v.rows = append(v.rows, kids...)
		}
	}
	if len(v.rows) == 0 {
		v.body.Objects = []fyne.CanvasObject{centered(tr("Nothing to clean up here."))}
		v.body.Refresh()
		v.updateSummary()
		return
	}
	if v.list == nil {
		v.list = newDocList(v.frame,
			func() int { return len(v.rows) },
			func() fyne.CanvasObject { return newCleanRowW(v) },
			func(i widget.ListItemID, o fyne.CanvasObject) { o.(*cleanRowW).set(i) },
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

func (v *cleanView) updateSummary() {
	var n int
	var size int64
	for _, it := range v.items {
		if v.marked[it.Path] {
			n++
			size += it.Size
		}
	}
	s := fmt.Sprintf(tr("%d found, %d marked (%s)"), len(v.items), n, humanSize(size))
	v.summary.SetText(s + tr("   ·   Space: mark (on a heading: all of it)   Del: delete marked (to the trash)   G: show in the panel   Esc: close"))
}

// toggle marks or unmarks a finding, or all of a kind on its heading.
func (v *cleanView) toggle(i int) {
	if i < 0 || i >= len(v.rows) {
		return
	}
	r := v.rows[i]
	if r.item >= 0 {
		p := v.items[r.item].Path
		if v.marked[p] {
			delete(v.marked, p)
		} else {
			v.marked[p] = true
		}
	} else {
		all := true
		for _, it := range v.items {
			if it.Kind == r.kind && !v.marked[it.Path] {
				all = false
			}
		}
		for _, it := range v.items {
			if it.Kind == r.kind {
				if all {
					delete(v.marked, it.Path)
				} else {
					v.marked[it.Path] = true
				}
			}
		}
	}
	v.list.Refresh()
	v.updateSummary()
}

func (v *cleanView) deleteMarked() {
	var items []ops.Item
	for _, it := range v.items {
		if v.marked[it.Path] {
			items = append(items, ops.Item{Path: it.Path, Entry: it.Entry})
		}
	}
	if len(items) == 0 {
		v.a.setStatusNote(tr("Mark what to delete first: Space"))
		return
	}
	v.a.deleteItems(v.fs, items, false, true, func() {
		var keep []cleanup.Item
		for _, it := range v.items {
			if _, err := v.fs.Stat(it.Path); err == nil {
				keep = append(keep, it)
			}
		}
		v.items = keep
		v.marked = map[string]bool{}
		v.sel = 0
		v.showResults()
		v.a.refreshBoth()
	})
}

func (v *cleanView) reveal() {
	if v.sel < 0 || v.sel >= len(v.rows) || v.rows[v.sel].item < 0 {
		return
	}
	it := v.items[v.rows[v.sel].item]
	p := v.frame.panel.other()
	p.showFiles()
	p.navigate(v.fs, v.fs.Parent(it.Path), nil, it.Entry.Name)
	p.focus()
}

func (v *cleanView) move(d int) {
	if len(v.rows) == 0 {
		return
	}
	v.sel = max(0, min(len(v.rows)-1, v.sel+d))
	v.list.Select(v.sel)
	v.list.ScrollTo(v.sel)
}

func (v *cleanView) key(ev *fyne.KeyEvent) {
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

type cleanRowW struct {
	widget.BaseWidget
	v     *cleanView
	index int
	check *widget.Check
	text  *widget.Label
	info  *widget.Label
}

func newCleanRowW(v *cleanView) *cleanRowW {
	r := &cleanRowW{v: v, text: widget.NewLabel(""), info: widget.NewLabel("")}
	r.check = widget.NewCheck("", func(on bool) {
		if r.index >= 0 && r.index < len(v.rows) {
			row := v.rows[r.index]
			if row.item >= 0 && on != v.marked[v.items[row.item].Path] {
				v.toggle(r.index)
			}
		}
		v.frame.Unfocus()
	})
	r.text.Truncation = fyne.TextTruncateEllipsis
	r.info.Importance = widget.LowImportance
	r.ExtendBaseWidget(r)
	return r
}

func (r *cleanRowW) CreateRenderer() fyne.WidgetRenderer {
	info := container.NewGridWrap(fyne.NewSize(260, r.info.MinSize().Height), r.info)
	return widget.NewSimpleRenderer(container.NewBorder(nil, nil, r.check, info, r.text))
}

func (r *cleanRowW) set(i int) {
	r.index = i
	row := r.v.rows[i]
	if row.item < 0 {
		r.check.Hide()
		r.text.TextStyle.Bold = true
		r.text.SetText(fmt.Sprintf("%s — %d", tr(cleanupKindNames[row.kind]), row.count))
		if row.size > 0 {
			r.info.SetText(humanSize(row.size))
		} else {
			r.info.SetText("")
		}
		return
	}
	it := r.v.items[row.item]
	r.check.Show()
	r.check.SetChecked(r.v.marked[it.Path])
	r.text.TextStyle.Bold = false
	r.text.SetText(cleanup.Rel(r.v.root, it.Path))
	info := ""
	switch it.Kind {
	case cleanup.Cache:
		info = humanSize(it.Size) + " · " + it.Why
	case cleanup.Big:
		info = humanSize(it.Size) + " · " + it.Why
	case cleanup.Junk:
		info = humanSize(it.Size)
	}
	r.info.SetText(info)
}

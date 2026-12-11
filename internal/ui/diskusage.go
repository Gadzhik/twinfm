package ui

import (
	"context"
	"fmt"
	"image/color"
	"strings"
	"time"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/canvas"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"

	"twinfm/internal/du"
	"twinfm/internal/vfs"
)

// Disk usage (Ctrl+Shift+U): the current folder as a treemap — every
// file and folder is a tile sized by how much space it takes — with a list
// of its biggest items, in the other panel.

type duView struct {
	a      *App
	frame  *docFrame
	fs     vfs.FS
	root   string
	stack  []archFrame // archives the folder is inside, to show items in the panel
	tree   *du.Node
	cur    *du.Node
	sel    int
	cancel context.CancelFunc

	title  *widget.Label
	status *widget.Label
	body   *fyne.Container
	tm     *treemap
	list   *docList
}

func (a *App) showDiskUsage() {
	p := a.activePanel()
	t := p.tab()
	if t == nil || t.loading {
		return
	}
	v := &duView{a: a, fs: t.fs, root: t.path, stack: append([]archFrame(nil), t.stack...)}
	f := newDocFrame(a)
	f.owner = v
	v.frame = f
	btn := func(icon fyne.Resource, tip string, fn func()) *widget.Button {
		b := widget.NewButtonWithIcon(tip, icon, fn)
		b.Importance = widget.LowImportance
		return b
	}
	header, title := docHeader(tr("Disk usage — ")+locDisplay(t.fs, t.path),
		btn(theme.MoveUpIcon(), "", v.up),
		btn(theme.ViewRefreshIcon(), "", v.scan),
		btn(theme.FolderOpenIcon(), tr("Show"), v.reveal),
		btn(theme.ViewFullScreenIcon(), "", func() { f.toggleMaximize() }),
		btn(theme.CancelIcon(), "", f.Close))
	v.title = title
	v.status = widget.NewLabel("")
	v.status.Truncation = fyne.TextTruncateEllipsis
	v.body = container.NewStack()
	f.SetContent(container.NewBorder(header, v.status, nil, nil, v.body))
	f.onKey = v.key
	f.onRune = func(r rune) {
		switch r {
		case 'g', 'G', 'п', 'П':
			v.reveal()
		case 'r', 'R', 'к', 'К':
			v.scan()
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

// scan (re)measures the folder in the background, showing progress.
func (v *duView) scan() {
	if v.cancel != nil {
		v.cancel()
	}
	ctx, cancel := context.WithCancel(context.Background())
	v.cancel = cancel
	var pr du.Progress
	label := widget.NewLabel(tr("Scanning…"))
	label.Alignment = fyne.TextAlignCenter
	v.body.Objects = []fyne.CanvasObject{container.NewCenter(container.NewVBox(widget.NewProgressBarInfinite(), label))}
	v.body.Refresh()
	v.status.SetText(tr("Esc: stop"))
	tick := time.NewTicker(200 * time.Millisecond)
	go func() {
		for {
			select {
			case <-ctx.Done():
				tick.Stop()
				return
			case <-tick.C:
				uiDo(func() {
					label.SetText(fmt.Sprintf(tr("Scanning…  %d files in %d folders, %s"),
						pr.Files.Load(), pr.Dirs.Load(), humanSize(pr.Bytes.Load())))
				})
			}
		}
	}()
	go func() {
		tree, err := du.Scan(ctx, v.fs, v.root, &pr)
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
			v.tree = tree
			v.show(tree, nil)
		})
	}()
}

// show makes n the folder on display; focus (if any) is selected.
func (v *duView) show(n, focus *du.Node) {
	v.cur = n
	v.sel = 0
	for i, c := range n.Children {
		if c == focus {
			v.sel = i
		}
	}
	if v.tm == nil {
		v.tm = newTreemap(v)
		v.list = newDocList(v.frame,
			func() int { return len(v.cur.Children) },
			func() fyne.CanvasObject { return newDuRow() },
			func(i widget.ListItemID, o fyne.CanvasObject) { o.(*duRow).set(v.cur.Children[i], v.cur.Size) },
		)
		v.list.OnSelected = func(i widget.ListItemID) {
			if i != v.sel {
				v.sel = i
				v.tm.Refresh()
				v.updateStatus()
			}
			v.frame.Unfocus()
		}
		split := container.NewVSplit(v.tm, v.list)
		split.Offset = 0.6
		v.body.Objects = []fyne.CanvasObject{split}
	} else if len(v.body.Objects) == 0 || v.body.Objects[0] != v.tm {
		// after a rescan the progress view replaced the split
		split := container.NewVSplit(v.tm, v.list)
		split.Offset = 0.6
		v.body.Objects = []fyne.CanvasObject{split}
	}
	v.body.Refresh()
	rel := strings.TrimPrefix(n.Path(v.root, v.fs.Join), v.root)
	v.title.SetText(tr("Disk usage — ") + locDisplay(v.fs, v.root) + rel)
	v.list.Refresh()
	if len(n.Children) > 0 {
		v.list.Select(v.sel)
		v.list.ScrollTo(v.sel)
	}
	v.tm.Refresh()
	v.updateStatus()
}

func (v *duView) selected() *du.Node {
	if v.cur == nil || v.sel < 0 || v.sel >= len(v.cur.Children) {
		return nil
	}
	return v.cur.Children[v.sel]
}

func (v *duView) updateStatus() {
	n := v.cur
	s := fmt.Sprintf(tr("%s in %s"), humanSize(n.Size), plural(n.Files, "file"))
	if c := v.selected(); c != nil {
		pct := 0.0
		if n.Size > 0 {
			pct = float64(c.Size) * 100 / float64(n.Size)
		}
		s = fmt.Sprintf(tr("%s: %s (%.1f%%)   ·   %s"), c.Name, humanSize(c.Size), pct, s)
	}
	v.status.SetText(s + tr("   ·   Enter: open   Backspace: up   G: show in the panel   R: rescan   Esc: close"))
}

func (v *duView) enter(n *du.Node) {
	if n != nil && n.IsDir && len(n.Children) > 0 {
		v.show(n, nil)
	}
}

func (v *duView) up() {
	if v.cur != nil && v.cur.Parent != nil {
		v.show(v.cur.Parent, v.cur)
	}
}

// reveal opens the selected item in the file panel next to the view.
func (v *duView) reveal() {
	c := v.selected()
	if c == nil {
		return
	}
	full := c.Path(v.root, v.fs.Join)
	p := v.frame.panel.other()
	p.showFiles()
	p.navigate(v.fs, v.fs.Parent(full), v.stack, c.Name)
	p.focus()
}

func (v *duView) select_(i int) {
	if v.cur == nil || len(v.cur.Children) == 0 {
		return
	}
	v.sel = max(0, min(len(v.cur.Children)-1, i))
	v.list.Select(v.sel)
	v.list.ScrollTo(v.sel)
	v.tm.Refresh()
	v.updateStatus()
}

func (v *duView) key(ev *fyne.KeyEvent) {
	switch ev.Name {
	case fyne.KeyEscape:
		v.frame.Close()
	case fyne.KeyUp:
		v.select_(v.sel - 1)
	case fyne.KeyDown:
		v.select_(v.sel + 1)
	case fyne.KeyPageUp:
		v.select_(v.sel - 10)
	case fyne.KeyPageDown:
		v.select_(v.sel + 10)
	case fyne.KeyHome:
		v.select_(0)
	case fyne.KeyEnd:
		if v.cur != nil {
			v.select_(len(v.cur.Children) - 1)
		}
	case fyne.KeyReturn, fyne.KeyEnter, fyne.KeyRight:
		v.enter(v.selected())
	case fyne.KeyBackspace, fyne.KeyLeft:
		v.up()
	}
}

// ---------------------------------------------------------------- list rows

type duRow struct {
	widget.BaseWidget
	icon *widget.Icon
	name *widget.Label
	size *widget.Label
	bar  *widget.ProgressBar
}

func newDuRow() *duRow {
	r := &duRow{icon: widget.NewIcon(theme.FileIcon()), name: widget.NewLabel(""), size: widget.NewLabel(""), bar: widget.NewProgressBar()}
	r.name.Truncation = fyne.TextTruncateEllipsis
	r.size.Alignment = fyne.TextAlignTrailing
	r.ExtendBaseWidget(r)
	return r
}

func (r *duRow) CreateRenderer() fyne.WidgetRenderer {
	sz := container.NewGridWrap(fyne.NewSize(90, r.size.MinSize().Height), r.size)
	bar := container.NewGridWrap(fyne.NewSize(110, r.bar.MinSize().Height), r.bar)
	return widget.NewSimpleRenderer(container.NewBorder(nil, nil, r.icon, container.NewHBox(sz, bar), r.name))
}

func (r *duRow) set(n *du.Node, total int64) {
	if n.IsDir {
		r.icon.SetResource(theme.FolderIcon())
		r.name.SetText(fmt.Sprintf(tr("%s   (%s)"), n.Name, plural(n.Files, "file")))
	} else {
		r.icon.SetResource(theme.FileIcon())
		r.name.SetText(n.Name)
	}
	r.size.SetText(humanSize(n.Size))
	if total > 0 {
		r.bar.SetValue(float64(n.Size) / float64(total))
	} else {
		r.bar.SetValue(0)
	}
}

// ---------------------------------------------------------------- treemap

var tilePalette = []color.NRGBA{
	{0x4f, 0x8d, 0xff, 0xff}, {0x2f, 0xd0, 0xa8, 0xff}, {0xff, 0xb3, 0x2e, 0xff}, {0xe0, 0x5a, 0x8a, 0xff},
	{0x9b, 0x6b, 0xff, 0xff}, {0x5c, 0xc8, 0xe8, 0xff}, {0xf0, 0x7b, 0x4f, 0xff}, {0x8b, 0xc3, 0x4a, 0xff},
}

var fileTile = color.NRGBA{0x8a, 0x93, 0xa6, 0xff}

func shade(c color.NRGBA, depth int) color.NRGBA {
	k := 1 - 0.18*float64(depth)
	return color.NRGBA{uint8(float64(c.R) * k), uint8(float64(c.G) * k), uint8(float64(c.B) * k), 0xff}
}

type tileHit struct {
	x, y, w, h float32
	node, top  *du.Node
}

type treemap struct {
	widget.BaseWidget
	v    *duView
	box  *fyne.Container
	hits []tileHit
	sel  *canvas.Rectangle
}

func newTreemap(v *duView) *treemap {
	t := &treemap{v: v, box: container.NewWithoutLayout()}
	t.ExtendBaseWidget(t)
	return t
}

type treemapRenderer struct {
	t    *treemap
	size fyne.Size
}

func (r *treemapRenderer) Layout(s fyne.Size) {
	r.size = s
	r.t.box.Resize(s)
	r.t.rebuild(s)
}
func (r *treemapRenderer) MinSize() fyne.Size           { return fyne.NewSize(100, 80) }
func (r *treemapRenderer) Refresh()                     { r.t.rebuild(r.size) }
func (r *treemapRenderer) Objects() []fyne.CanvasObject { return []fyne.CanvasObject{r.t.box} }
func (r *treemapRenderer) Destroy()                     {}

func (t *treemap) CreateRenderer() fyne.WidgetRenderer { return &treemapRenderer{t: t} }

func (t *treemap) rebuild(s fyne.Size) {
	t.hits = t.hits[:0]
	var objs []fyne.CanvasObject
	n := t.v.cur
	if n == nil || s.Width < 4 || s.Height < 4 {
		t.box.Objects = nil
		t.box.Refresh()
		return
	}
	sizes := make([]int64, len(n.Children))
	for i, c := range n.Children {
		sizes[i] = c.Size
	}
	bg := theme.Color(theme.ColorNameBackground)
	ci := 0
	colors := map[*du.Node]color.NRGBA{}
	for _, c := range n.Children {
		if c.IsDir {
			colors[c] = tilePalette[ci%len(tilePalette)]
			ci++
		} else {
			colors[c] = fileTile
		}
	}
	var draw func(c, top *du.Node, x, y, w, h float32, depth int, col color.NRGBA)
	draw = func(c, top *du.Node, x, y, w, h float32, depth int, col color.NRGBA) {
		if w < 2 || h < 2 {
			return
		}
		r := canvas.NewRectangle(shade(col, depth))
		r.StrokeColor = bg
		r.StrokeWidth = 1
		r.Move(fyne.NewPos(x, y))
		r.Resize(fyne.NewSize(w, h))
		objs = append(objs, r)
		t.hits = append(t.hits, tileHit{x, y, w, h, c, top})
		text := func(s string, tx, ty, tw float32, bold bool) {
			style := fyne.TextStyle{Bold: bold}
			s = ellipsize(s, tw, 11, style)
			if s == "" || s == "…" {
				return
			}
			l := canvas.NewText(s, color.NRGBA{0x10, 0x13, 0x18, 0xff})
			l.TextSize = 11
			l.TextStyle = style
			l.Move(fyne.NewPos(tx, ty))
			objs = append(objs, l)
		}
		if c.IsDir && depth < 2 && len(c.Children) > 0 && w > 70 && h > 44 {
			text(c.Name+"  "+humanSize(c.Size), x+4, y+2, w-8, true)
			sub := make([]int64, len(c.Children))
			for i, cc := range c.Children {
				sub[i] = cc.Size
			}
			for _, rr := range du.Squarify(sub, float64(x+2), float64(y+18), float64(w-4), float64(h-20)) {
				draw(c.Children[rr.Index], top, float32(rr.X), float32(rr.Y), float32(rr.W), float32(rr.H), depth+1, col)
			}
			return
		}
		if w > 46 && h > 16 {
			text(c.Name, x+4, y+2, w-8, depth == 0)
			if h > 32 {
				text(humanSize(c.Size), x+4, y+16, w-8, false)
			}
		}
	}
	for _, rr := range du.Squarify(sizes, 0, 0, float64(s.Width), float64(s.Height)) {
		c := n.Children[rr.Index]
		draw(c, c, float32(rr.X), float32(rr.Y), float32(rr.W), float32(rr.H), 0, colors[c])
	}
	if c := t.v.selected(); c != nil {
		for _, h := range t.hits {
			if h.node == c {
				t.sel = canvas.NewRectangle(color.Transparent)
				t.sel.StrokeColor = theme.Color(theme.ColorNameForeground)
				t.sel.StrokeWidth = 3
				t.sel.Move(fyne.NewPos(h.x+1, h.y+1))
				t.sel.Resize(fyne.NewSize(h.w-2, h.h-2))
				objs = append(objs, t.sel)
				break
			}
		}
	}
	if len(objs) == 0 {
		objs = append(objs, container.NewCenter(widget.NewLabel(tr("(empty)"))))
	}
	t.box.Objects = objs
	t.box.Refresh()
}

// hit returns the deepest tile under a point.
func (t *treemap) hit(p fyne.Position) *tileHit {
	for i := len(t.hits) - 1; i >= 0; i-- {
		h := &t.hits[i]
		if p.X >= h.x && p.Y >= h.y && p.X < h.x+h.w && p.Y < h.y+h.h {
			return h
		}
	}
	return nil
}

func (t *treemap) Tapped(ev *fyne.PointEvent) {
	if h := t.hit(ev.Position); h != nil {
		for i, c := range t.v.cur.Children {
			if c == h.top {
				t.v.select_(i)
			}
		}
	}
	t.v.frame.Unfocus()
}

func (t *treemap) DoubleTapped(ev *fyne.PointEvent) {
	h := t.hit(ev.Position)
	if h == nil {
		return
	}
	n := h.node
	if !n.IsDir {
		n = n.Parent
	}
	if n != nil && n != t.v.cur {
		t.v.enter(n)
	}
}

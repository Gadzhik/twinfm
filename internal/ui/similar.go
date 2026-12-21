package ui

import (
	"context"
	"fmt"
	"image"
	"io"
	"path"
	"runtime"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/canvas"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"
	"golang.org/x/image/draw"

	"twinfm/internal/ops"
	"twinfm/internal/pics"
	"twinfm/internal/vfs"
)

// Similar pictures: not byte-equal copies (Find duplicates does those)
// but the same picture made smaller, recompressed, lighter or recoloured,
// found by a perceptual hash. Calibrated on photos and wallpapers: such
// copies are 0–10 apart of 64 bits, different pictures 14 and more.
// Cropped copies are not found.

type simPic struct {
	path  string
	entry vfs.Entry
	w, h  int
	hash  uint64
	thumb image.Image
}

type simView struct {
	a      *App
	frame  *docFrame
	fs     vfs.FS
	root   string
	stack  []archFrame
	maxD   int
	pics   []simPic
	groups [][]int // indexes into pics, best first
	rows   []dupRowRef
	marked map[string]bool
	sel    int
	cancel context.CancelFunc
	read   int // pictures read
	failed int // pictures that did not decode

	body    *fyne.Container
	list    *docList
	summary *widget.Label
	level   *widget.Select
}

var simLevels = []struct {
	label string
	dist  int
}{{"The same picture (resized, recompressed)", 4}, {"Very similar (also recoloured)", 8}, {"Similar (check each)", 12}}

func (a *App) showSimilar() {
	p := a.activePanel()
	t := p.tab()
	if t == nil || t.loading {
		return
	}
	v := &simView{a: a, fs: t.fs, root: t.path, stack: append([]archFrame(nil), t.stack...), maxD: 8, marked: map[string]bool{}}
	f := newDocFrame(a)
	f.owner = v
	v.frame = f
	low := func(b *widget.Button) *widget.Button { b.Importance = widget.LowImportance; return b }
	var labels []string
	for _, l := range simLevels {
		labels = append(labels, tr(l.label))
	}
	v.level = widget.NewSelect(labels, nil)
	v.level.SetSelected(tr(simLevels[1].label))
	v.level.OnChanged = func(s string) {
		for _, l := range simLevels {
			if tr(l.label) == s && l.dist != v.maxD {
				v.maxD = l.dist
				v.regroup() // the hashes are kept: no reading again
			}
		}
		f.Unfocus()
	}
	header, _ := docHeader(tr("Similar pictures — ")+locDisplay(t.fs, t.path),
		v.level,
		low(widget.NewButtonWithIcon(tr("Mark all but the best"), theme.CheckButtonCheckedIcon(), v.markExtra)),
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

// simThumb is the size of the pictures in the list.
const simThumb = 96

func (v *simView) scan() {
	ctx, cancel := context.WithCancel(context.Background())
	v.cancel = cancel
	label := widget.NewLabel(tr("Looking for pictures…"))
	label.Alignment = fyne.TextAlignCenter
	v.body.Objects = []fyne.CanvasObject{container.NewCenter(container.NewVBox(widget.NewProgressBarInfinite(), label))}
	v.body.Refresh()
	v.summary.SetText(tr("Esc: stop"))
	go func() {
		var files []ops.Item
		var walk func(dir string)
		walk = func(dir string) {
			if ctx.Err() != nil {
				return
			}
			es, err := v.fs.List(dir)
			if err != nil {
				return
			}
			for _, e := range es {
				if e.Name == "." || e.Name == ".." || e.IsLink {
					continue
				}
				p := v.fs.Join(dir, e.Name)
				if e.IsDir {
					walk(p)
				} else if pics.IsPicture(e.Name) && e.Size > 0 && e.Size < 200<<20 {
					files = append(files, ops.Item{Path: p, Entry: e})
				}
			}
		}
		walk(v.root)
		var done, failed atomic.Int64
		total := len(files)
		out := make([]*simPic, total)
		jobs := make(chan int)
		var wg sync.WaitGroup
		// a few at a time: a big photo takes a few hundred MB decoded
		for w := 0; w < min(4, max(1, runtime.NumCPU())); w++ {
			wg.Add(1)
			go func() {
				defer wg.Done()
				for i := range jobs {
					if ctx.Err() == nil {
						out[i] = v.read1(files[i])
						if out[i] == nil {
							failed.Add(1)
						}
					}
					done.Add(1)
				}
			}()
		}
		tick := time.NewTicker(200 * time.Millisecond)
		stop := make(chan struct{})
		go func() {
			for {
				select {
				case <-stop:
					return
				case <-tick.C:
					n := done.Load()
					uiDo(func() { label.SetText(fmt.Sprintf(tr("Reading pictures… %d of %d"), n, total)) })
				}
			}
		}()
		for i := range files {
			if ctx.Err() != nil {
				break
			}
			jobs <- i
		}
		close(jobs)
		wg.Wait()
		tick.Stop()
		close(stop)
		var got []simPic
		for _, p := range out {
			if p != nil {
				got = append(got, *p)
			}
		}
		uiDo(func() {
			if ctx.Err() != nil {
				v.summary.SetText(tr("Stopped."))
				return
			}
			v.pics, v.read, v.failed = got, len(got), int(failed.Load())
			v.regroup()
		})
	}()
}

// read1 decodes a picture, hashes it and keeps a small copy to show.
func (v *simView) read1(it ops.Item) *simPic {
	r, err := v.fs.Open(it.Path)
	if err != nil {
		return nil
	}
	data, err := io.ReadAll(r)
	r.Close()
	if err != nil {
		return nil
	}
	img, _, err := pics.DecodeOriented(data)
	if err != nil {
		return nil
	}
	b := img.Bounds()
	s := &simPic{path: it.Path, entry: it.Entry, w: b.Dx(), h: b.Dy(), hash: pics.PHash(img)}
	tw, th := simThumb, simThumb
	if b.Dx() > b.Dy() {
		th = max(1, simThumb*b.Dy()/b.Dx())
	} else {
		tw = max(1, simThumb*b.Dx()/b.Dy())
	}
	small := image.NewRGBA(image.Rect(0, 0, tw, th))
	draw.ApproxBiLinear.Scale(small, small.Bounds(), img, b, draw.Src, nil)
	s.thumb = small
	return s
}

// lossless formats keep every pixel; a JPEG of the same size lost some.
var lossless = map[string]bool{".png": true, ".tif": true, ".tiff": true, ".bmp": true}

// better: more pixels, then a lossless format, then a bigger file, then
// the older one.
func (v *simView) better(a, b int) bool {
	pa, pb := v.pics[a], v.pics[b]
	if pa.w*pa.h != pb.w*pb.h {
		return pa.w*pa.h > pb.w*pb.h
	}
	la, lb := lossless[strings.ToLower(path.Ext(pa.entry.Name))], lossless[strings.ToLower(path.Ext(pb.entry.Name))]
	if la != lb {
		return la
	}
	if pa.entry.Size != pb.entry.Size {
		return pa.entry.Size > pb.entry.Size
	}
	return pa.entry.ModTime.Before(pb.entry.ModTime)
}

func (v *simView) regroup() {
	hs := make([]uint64, len(v.pics))
	for i, p := range v.pics {
		hs[i] = p.hash
	}
	v.groups = pics.SimilarGroups(hs, v.maxD)
	for _, g := range v.groups {
		sort.SliceStable(g, func(i, j int) bool { return v.better(g[i], g[j]) })
	}
	sort.SliceStable(v.groups, func(i, j int) bool { return len(v.groups[i]) > len(v.groups[j]) })
	v.marked = map[string]bool{}
	v.rows = v.rows[:0]
	for gi, g := range v.groups {
		v.rows = append(v.rows, dupRowRef{gi, -1})
		for fi := range g {
			v.rows = append(v.rows, dupRowRef{gi, fi})
		}
	}
	if len(v.groups) == 0 {
		v.body.Objects = []fyne.CanvasObject{centered(tr("No similar pictures found."))}
		v.body.Refresh()
		v.updateSummary()
		return
	}
	if v.list == nil {
		v.list = newDocList(v.frame,
			func() int { return len(v.rows) },
			func() fyne.CanvasObject { return newSimRow(v) },
			func(i widget.ListItemID, o fyne.CanvasObject) { o.(*simRow).set(i) },
		)
		v.list.OnSelected = func(i widget.ListItemID) { v.sel = i; v.updateSummary(); v.frame.Unfocus() }
	}
	v.body.Objects = []fyne.CanvasObject{v.list}
	v.body.Refresh()
	v.list.Refresh()
	v.sel = max(0, min(v.sel, len(v.rows)-1))
	v.list.Select(v.sel)
	v.updateSummary()
}

func (v *simView) pic(i int) (simPic, bool) {
	if i < 0 || i >= len(v.rows) || v.rows[i].f < 0 {
		return simPic{}, false
	}
	r := v.rows[i]
	return v.pics[v.groups[r.g][r.f]], true
}

func (v *simView) updateSummary() {
	n := 0
	for _, g := range v.groups {
		n += len(g)
	}
	s := fmt.Sprintf(tr("%d groups, %d pictures, of %d read"), len(v.groups), n, v.read)
	if v.failed > 0 {
		s += fmt.Sprintf(tr(" (%d could not be read)"), v.failed)
	}
	if len(v.marked) > 0 {
		s += fmt.Sprintf(tr("   ·   %d marked"), len(v.marked))
	}
	v.summary.SetText(s + tr("   ·   Space: mark   M: all but the best   Del: delete marked   G: show in the panel   F3: view   Esc: close"))
}

func (v *simView) toggle(i int) {
	p, ok := v.pic(i)
	if !ok {
		return
	}
	if v.marked[p.path] {
		delete(v.marked, p.path)
	} else {
		// one picture of a group always stays
		g := v.groups[v.rows[i].g]
		left := 0
		for _, k := range g {
			if !v.marked[v.pics[k].path] {
				left++
			}
		}
		if left <= 1 {
			v.a.setStatusNote(tr("One picture of each group stays unmarked"))
			return
		}
		v.marked[p.path] = true
	}
	v.list.Refresh()
	v.updateSummary()
}

// markExtra marks every picture but the best of each group.
func (v *simView) markExtra() {
	v.marked = map[string]bool{}
	for _, g := range v.groups {
		for _, k := range g[1:] {
			v.marked[v.pics[k].path] = true
		}
	}
	if v.list != nil {
		v.list.Refresh()
	}
	v.updateSummary()
}

func (v *simView) deleteMarked() {
	if len(v.marked) == 0 {
		v.a.setStatusNote(tr("Mark pictures to delete first: Space, or M for all but the best"))
		return
	}
	var items []ops.Item
	for _, p := range v.pics {
		if v.marked[p.path] {
			items = append(items, ops.Item{Path: p.path, Entry: p.entry})
		}
	}
	v.a.deleteItems(v.fs, items, false, true, func() {
		var keep []simPic
		for _, p := range v.pics {
			if _, err := v.fs.Stat(p.path); err == nil {
				keep = append(keep, p)
			}
		}
		v.pics = keep
		v.sel = 0
		v.regroup()
		v.a.refreshBoth()
	})
}

func (v *simView) reveal() {
	p, ok := v.pic(v.sel)
	if !ok {
		return
	}
	pn := v.frame.panel.other()
	pn.showFiles()
	pn.navigate(v.fs, v.fs.Parent(p.path), v.stack, p.entry.Name)
	pn.focus()
}

func (v *simView) view() {
	if p, ok := v.pic(v.sel); ok {
		v.a.openViewer(v.fs, p.path, p.entry)
	}
}

func (v *simView) move(d int) {
	if len(v.rows) == 0 || v.list == nil {
		return
	}
	v.sel = max(0, min(len(v.rows)-1, v.sel+d))
	v.list.Select(v.sel)
	v.list.ScrollTo(v.sel)
}

func (v *simView) key(ev *fyne.KeyEvent) {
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
	case fyne.KeyF3:
		v.view()
	case fyne.KeyDelete:
		v.deleteMarked()
	}
}

// ---- rows

type simRow struct {
	widget.BaseWidget
	v     *simView
	index int
	check *widget.Check
	img   *canvas.Image
	text  *widget.Label
	info  *widget.Label
}

func newSimRow(v *simView) *simRow {
	r := &simRow{v: v, text: widget.NewLabel(""), info: widget.NewLabel(""), img: canvas.NewImageFromImage(nil)}
	r.check = widget.NewCheck("", func(on bool) {
		if p, ok := v.pic(r.index); ok && on != v.marked[p.path] {
			v.toggle(r.index)
		}
		v.frame.Unfocus()
	})
	r.img.FillMode = canvas.ImageFillContain
	r.img.SetMinSize(fyne.NewSize(simThumb, simThumb*3/4))
	r.text.Truncation = fyne.TextTruncateEllipsis
	r.info.Importance = widget.LowImportance
	r.ExtendBaseWidget(r)
	return r
}

func (r *simRow) CreateRenderer() fyne.WidgetRenderer {
	info := container.NewGridWrap(fyne.NewSize(330, r.info.MinSize().Height), r.info)
	return widget.NewSimpleRenderer(container.NewBorder(nil, nil, container.NewHBox(r.check, r.img), info, r.text))
}

func (r *simRow) set(i int) {
	r.index = i
	ref := r.v.rows[i]
	g := r.v.groups[ref.g]
	if ref.f < 0 {
		r.check.Hide()
		r.img.Hide()
		r.text.TextStyle.Bold = true
		r.text.SetText(fmt.Sprintf(tr("%d similar pictures"), len(g)))
		r.info.SetText("")
		return
	}
	p := r.v.pics[g[ref.f]]
	r.check.Show()
	r.check.SetChecked(r.v.marked[p.path])
	r.img.Show()
	r.img.Image = p.thumb
	r.img.Refresh()
	r.text.TextStyle.Bold = false
	rel := strings.TrimPrefix(strings.TrimPrefix(p.path, r.v.root), "/")
	if ref.f == 0 {
		rel += tr("  (the best: kept by M)")
	}
	r.text.SetText(rel)
	r.info.SetText(fmt.Sprintf("%d×%d · %s · %s", p.w, p.h, humanSize(p.entry.Size), p.entry.ModTime.Format("2006-01-02 15:04")))
}

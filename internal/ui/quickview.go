package ui

import (
	"context"
	"fmt"
	"image"
	"image/color"
	"io"
	"sort"
	"strings"
	"time"
	"twinfm/internal/media"
	"twinfm/internal/pics"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/canvas"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"

	"twinfm/internal/ops"
	"twinfm/internal/vfs"
)

const (
	qvTextLimit  = 256 << 10 // text shown in quick view
	qvImageLimit = 32 << 20  // largest image we decode
)

// quickView replaces a panel's list with a live preview of the file under the
// cursor in the other panel (Ctrl+Q, like Total Commander's Quick View).
type quickView struct {
	app    *App
	box    *fyne.Container
	title  *widget.Label
	info   *widget.Label
	body   *fyne.Container
	gen    int
	cancel context.CancelFunc
	shown  string // key of what is displayed, to skip redundant reloads

	// reused between reloads of the same file so the scroll position survives
	lastPath string
	md       *mdView
	cv       *codeView
	media    *mediaPane // shown PDF/audio/video (closed when replaced)
	next     *mediaPane // the one about to be shown
	sum      *summaryPane
}

// lazyObj carries data prepared off the UI thread; make builds the widget
// on the UI thread.
type lazyObj struct {
	*canvas.Rectangle
	make func() fyne.CanvasObject
	drop func() // releases resources when the result is discarded
}

func lazy(f func() fyne.CanvasObject) *lazyObj {
	return &lazyObj{Rectangle: canvas.NewRectangle(color.Transparent), make: f}
}

func newQuickView(a *App) *quickView {
	q := &quickView{app: a, title: widget.NewLabel(tr("Quick view")), info: widget.NewLabel("")}
	q.title.TextStyle.Bold = true
	q.title.Truncation = fyne.TextTruncateEllipsis
	q.info.Truncation = fyne.TextTruncateEllipsis
	closeBtn := widget.NewButtonWithIcon("", theme.CancelIcon(), func() { a.toggleQuickView() })
	closeBtn.Importance = widget.LowImportance
	bar := canvas.NewRectangle(theme.Color(theme.ColorNameDisabled))
	bar.SetMinSize(fyne.NewSize(0, 3))
	q.sum = newSummaryPane(q)
	header := container.NewVBox(bar, container.NewBorder(nil, nil, widget.NewIcon(theme.VisibilityIcon()), container.NewHBox(q.sum.button(), closeBtn), q.title))
	q.body = container.NewStack()
	q.box = container.NewBorder(header, container.NewVBox(q.sum.box, q.info), nil, nil, q.body)
	return q
}

func (q *quickView) setBody(o fyne.CanvasObject) {
	if q.media != nil && q.media != q.next {
		q.media.close()
	}
	q.media, q.next = q.next, nil
	q.body.Objects = []fyne.CanvasObject{o}
	q.body.Refresh()
}

func centered(msg string) fyne.CanvasObject {
	l := widget.NewLabel(msg)
	l.Alignment = fyne.TextAlignCenter
	l.Wrapping = fyne.TextWrapWord
	return container.NewCenter(l)
}

// show loads a preview for entry e at path p in file system f.
func (q *quickView) show(f vfs.FS, dir string, e vfs.Entry) {
	key := f.ID() + "|" + dir + "|" + e.Name + "|" + e.ModTime.String() + fmt.Sprint(e.Size)
	if key == q.shown {
		return
	}
	q.shown = key
	if q.cancel != nil {
		q.cancel()
	}
	q.gen++
	gen := q.gen
	ctx, cancel := context.WithCancel(context.Background())
	q.cancel = cancel

	full := f.Join(dir, e.Name)
	if e.Name == ".." {
		full = dir
		e.Name = vfs.Base(dir)
		e.IsDir = true
	}
	q.title.SetText(e.Name)
	q.info.SetText(locDisplay(f, full))
	q.sum.shown(f, full, e)
	// show a placeholder only if loading takes noticeable time
	go func() {
		time.Sleep(150 * time.Millisecond)
		uiDo(func() {
			if gen == q.gen && ctx.Err() == nil && len(q.body.Objects) == 0 {
				q.setBody(centered(tr("Loading…")))
			}
		})
	}()
	go func() {
		obj, info := q.build(ctx, f, full, e)
		uiDo(func() {
			if gen != q.gen {
				if l, ok := obj.(*lazyObj); ok && l.drop != nil {
					l.drop()
				}
				return
			}
			if l, ok := obj.(*lazyObj); ok {
				obj = l.make()
			}
			q.setBody(obj)
			q.lastPath = full
			if info != "" {
				q.info.SetText(info)
			}
		})
	}()
	if !e.IsDir {
		go q.watch(ctx, gen, f, dir, full, e)
	}
}

// watch reloads the preview when the file changes on disk (e.g. it is being
// edited in another window), keeping the scroll position.
func (q *quickView) watch(ctx context.Context, gen int, f vfs.FS, dir, full string, e vfs.Entry) {
	if f.Scheme() != "local" {
		return // polling remote servers would be too costly
	}
	t := time.NewTicker(time.Second)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
		ne, err := f.Stat(full)
		if err != nil || (ne.ModTime.Equal(e.ModTime) && ne.Size == e.Size) {
			continue
		}
		ne.Name = e.Name
		uiDo(func() {
			if gen == q.gen {
				q.show(f, dir, ne)
			}
		})
		return
	}
}

// build runs off the UI thread and returns the preview widget and a status line.
func (q *quickView) build(ctx context.Context, f vfs.FS, full string, e vfs.Entry) (fyne.CanvasObject, string) {
	if e.IsDir {
		return q.buildDir(ctx, f, full, e)
	}
	if vfs.IsArchive(e.Name) {
		return q.buildArchive(f, full, e)
	}
	if res, ok, err := q.app.pluginPreview(ctx, f, full, e); ok {
		if err != nil {
			if ctx.Err() != nil {
				return centered(""), ""
			}
			return centered(err.Error()), "plugin error"
		}
		meta := fmt.Sprintf(tr("%s   %s   %s"), res.Plugin, humanSize(e.Size), e.ModTime.Format("2006-01-02 15:04"))
		return lazy(func() fyne.CanvasObject { return pluginObject(res, f, f.Parent(full)) }), meta
	}
	if media.Kind(e.Name) != "" {
		m, err := prepareMedia(ctx, q.app, f, full, e)
		if err != nil {
			if ctx.Err() != nil {
				return centered(""), ""
			}
			return centered(err.Error()), ""
		}
		l := lazy(func() fyne.CanvasObject {
			q.next = m
			return m.make()
		})
		l.drop = m.close
		return l, m.info
	}
	r, err := f.Open(full)
	if err != nil {
		return centered(err.Error()), ""
	}
	defer r.Close()
	limit := int64(qvTextLimit)
	if isImageName(e.Name) {
		if e.Size > qvImageLimit {
			return centered(fmt.Sprintf(tr("Image too large to preview (%s)"), humanSize(e.Size))), ""
		}
		limit = qvImageLimit
	}
	data, err := io.ReadAll(io.LimitReader(r, limit))
	if err != nil && ctx.Err() == nil {
		return centered(err.Error()), ""
	}
	if ctx.Err() != nil {
		return centered(""), ""
	}
	meta := fmt.Sprintf(tr("%s   %s   %s"), humanSize(e.Size), e.ModTime.Format("2006-01-02 15:04"), e.Mode)
	if img, format, err := pics.DecodeOriented(data); err == nil {
		ci := canvas.NewImageFromImage(img)
		ci.FillMode = canvas.ImageFillContain
		ci.ScaleMode = canvas.ImageScaleSmooth
		b := img.Bounds()
		return ci, fmt.Sprintf(tr("%s image %d×%d   %s"), strings.ToUpper(format), b.Dx(), b.Dy(), meta)
	}
	if len(data) == 0 {
		return centered("(empty file)"), meta
	}
	if isBinary(data) {
		if len(data) > 64<<10 {
			data = data[:64<<10]
		}
		lines := plainLines(hexDump(data))
		return lazy(func() fyne.CanvasObject { return q.codeView(full, lines, false) }), "binary   " + meta
	}
	txt := string(data)
	if e.Size > int64(len(data)) {
		meta += fmt.Sprintf(tr("   (first %s shown)"), humanSize(int64(len(data))))
	}
	if isMarkdownName(e.Name) {
		return lazy(func() fyne.CanvasObject {
			keep := q.md != nil && q.lastPath == full
			if q.md == nil {
				q.md = newMDView(f, f.Parent(full))
				q.md.onLink = func(target string) {
					lp := q.md.resolveLink(target)
					if le, err := q.md.fs.Stat(lp); err == nil && !le.IsDir {
						q.app.openViewer(q.md.fs, lp, le)
					}
				}
			}
			q.md.fs, q.md.dir = f, f.Parent(full)
			q.md.SetText(txt, keep)
			return q.md.scroll
		}), tr("Markdown   ") + meta + tr("   (updates when the file is saved)")
	}
	lines, lang := highlight(e.Name, txt)
	if lang != "" {
		meta = lang + "   " + meta
	}
	return lazy(func() fyne.CanvasObject { return q.codeView(full, lines, true) }), meta
}

// codeView returns the shared text view filled with lines, keeping the
// scroll position when the same file is reloaded.
func (q *quickView) codeView(full string, lines []codeLine, wrap bool) fyne.CanvasObject {
	if q.cv == nil {
		q.cv = newCodeView()
	}
	keep := q.lastPath == full
	off := q.cv.list.GetScrollOffset()
	q.cv.wrap = wrap
	q.cv.SetLines(lines)
	if keep {
		q.cv.list.ScrollToOffset(off)
	}
	return q.cv
}

func isImageName(n string) bool {
	switch (vfs.Entry{Name: n}).Ext() {
	case "png", "jpg", "jpeg", "gif", "bmp", "webp":
		return true
	}
	return false
}

// buildDir shows a visual preview of a folder: thumbnails of the pictures
// inside (searching a few levels deep), or its contents with icons; size
// statistics are computed in the background and filled in when ready.
func (q *quickView) buildDir(ctx context.Context, f vfs.FS, full string, e vfs.Entry) (fyne.CanvasObject, string) {
	entries, err := f.List(full)
	if err != nil {
		return centered(err.Error()), ""
	}
	vfs.SortEntries(entries, vfs.SortName, false)

	stats := widget.NewLabel(fmt.Sprintf(tr("%d items — calculating size…"), len(entries)))
	stats.TextStyle.Monospace = true
	stats.Wrapping = fyne.TextWrapWord

	// pictures: breadth-first, max depth 3, max 30
	const maxPics = 30
	type pic struct {
		rel string
		img image.Image
	}
	var pics []pic
	queue := []string{""}
	for depth := 0; depth < 3 && len(queue) > 0 && len(pics) < maxPics; depth++ {
		var next []string
		for _, rel := range queue {
			dir := full
			es := entries
			if rel != "" {
				dir = f.Join(full, rel)
				if es, err = f.List(dir); err != nil {
					continue
				}
				vfs.SortEntries(es, vfs.SortName, false)
			}
			for _, c := range es {
				if ctx.Err() != nil {
					return centered(""), ""
				}
				childRel := c.Name
				if rel != "" {
					childRel = rel + "/" + c.Name
				}
				if c.IsDir && !c.IsLink {
					if !strings.HasPrefix(c.Name, ".") {
						next = append(next, childRel)
					}
					continue
				}
				if len(pics) < maxPics && isImageName(c.Name) {
					p := f.Join(dir, c.Name)
					img, ok := thumbs.get(f, p, c, func() {})
					if !ok {
						img = makeThumb(f, p, c)
					}
					if img != nil {
						pics = append(pics, pic{childRel, img})
					}
				}
			}
		}
		queue = next
	}

	var body fyne.CanvasObject
	if len(pics) > 0 {
		tiles := make([]fyne.CanvasObject, 0, len(pics))
		for _, p := range pics {
			ci := canvas.NewImageFromImage(p.img)
			ci.FillMode = canvas.ImageFillContain
			ci.ScaleMode = canvas.ImageScaleSmooth
			lbl := widget.NewLabel(p.rel)
			lbl.Truncation = fyne.TextTruncateEllipsis
			lbl.Alignment = fyne.TextAlignCenter
			tiles = append(tiles, container.NewBorder(nil, lbl, nil, nil, ci))
		}
		body = container.NewVScroll(container.NewGridWrap(fyne.NewSize(150, 150), tiles...))
	} else if len(entries) == 0 {
		body = centered("(empty folder)")
	} else {
		rows := make([]fyne.CanvasObject, 0, len(entries))
		for i, c := range entries {
			if i == 300 {
				rows = append(rows, widget.NewLabel(fmt.Sprintf(tr("… and %d more"), len(entries)-300)))
				break
			}
			ic := widget.NewIcon(iconFor(c))
			name := widget.NewLabel(c.Name)
			name.Truncation = fyne.TextTruncateEllipsis
			sz := ""
			if !c.IsDir {
				sz = humanSize(c.Size)
			}
			rows = append(rows, container.NewBorder(nil, nil, ic, widget.NewLabel(sz), name))
		}
		body = container.NewVScroll(container.NewVBox(rows...))
	}

	// sizes in the background: total + largest items
	go func() {
		var size, files, dirs int64
		type kv struct {
			name string
			size int64
		}
		var items []kv
		for _, c := range entries {
			s := c.Size
			if c.IsDir && !c.IsLink {
				var nf, nd int64
				s, nf, nd, _ = ops.DirSize(ctx, f, f.Join(full, c.Name))
				files += nf
				dirs += nd + 1
			} else {
				files++
			}
			if ctx.Err() != nil {
				return
			}
			size += s
			name := c.Name
			if c.IsDir {
				name += "/"
			}
			items = append(items, kv{name, s})
		}
		sort.Slice(items, func(i, j int) bool { return items[i].size > items[j].size })
		var sb strings.Builder
		mt := e.ModTime
		if mt.IsZero() { // "..": the entry carries no date, ask the folder itself
			if st, err := f.Stat(full); err == nil {
				mt = st.ModTime
			}
		}
		if mt.IsZero() {
			fmt.Fprintf(&sb, tr("%s in %s, %s"), humanSize(size), plural(files, "file"), plural(dirs, "folder"))
		} else {
			fmt.Fprintf(&sb, tr("%s in %s, %s   modified %s"), humanSize(size), plural(files, "file"), plural(dirs, "folder"), mt.Format("2006-01-02 15:04"))
		}
		if len(items) > 1 && size > 0 {
			sb.WriteString("\n" + tr("Largest: "))
			for i, it := range items {
				if i == 4 {
					break
				}
				if i > 0 {
					sb.WriteString(",  ")
				}
				fmt.Fprintf(&sb, "%s %s (%.0f%%)", it.name, humanSize(it.size), float64(it.size)*100/float64(size))
			}
		}
		txt := sb.String()
		uiDo(func() {
			if ctx.Err() == nil {
				stats.SetText(txt)
			}
		})
	}()

	info := fmt.Sprintf(tr("Folder, %d items"), len(entries))
	if len(pics) > 0 {
		info += fmt.Sprintf(tr(", %d pictures shown"), len(pics))
	}
	return container.NewBorder(stats, nil, nil, nil, body), info
}

func (q *quickView) buildArchive(f vfs.FS, full string, e vfs.Entry) (fyne.CanvasObject, string) {
	a, err := vfs.OpenArchive(f, full)
	if err != nil {
		return centered(err.Error()), ""
	}
	defer a.Close()
	var sb strings.Builder
	var total, n int64
	_ = vfs.Walk(a, "/", func(p string, c vfs.Entry) error {
		if n < 500 {
			name := p
			if c.IsDir {
				name += "/"
			}
			fmt.Fprintf(&sb, "%10s  %s\n", map[bool]string{true: "", false: humanSize(c.Size)}[c.IsDir], name)
		}
		if !c.IsDir {
			total += c.Size
		}
		n++
		return nil
	})
	if n > 500 {
		fmt.Fprintf(&sb, tr("… %d more entries\n"), n-500)
	}
	return widget.NewTextGridFromString(sb.String()),
		fmt.Sprintf(tr("Archive %s, %d entries, %s unpacked — Enter to open"), humanSize(e.Size), n, humanSize(total))
}

// ---------------------------------------------------------------- app glue

// toggleQuickView shows a preview of the active panel's cursor item in the other panel.
func (a *App) toggleQuickView() {
	src := a.activePanel()
	target := src.other()
	if a.qvTarget != nil {
		a.closeQuickView()
		return
	}
	if target.doc != nil {
		target.doc.Close() // asks about unsaved changes
		if target.doc != nil {
			return
		}
	}
	a.qvTarget = target
	target.normal.Hide()
	target.qv.shown = ""
	target.qv.box.Show()
	a.cursorMoved(src)
	src.focus()
}

func (a *App) closeQuickView() {
	t := a.qvTarget
	if t == nil {
		return
	}
	a.qvTarget = nil
	if t.qv.cancel != nil {
		t.qv.cancel()
	}
	t.qv.gen++
	t.qv.sum.stop()
	if t.qv.media != nil {
		t.qv.media.close()
		t.qv.media = nil
	}
	t.qv.body.Objects = nil
	t.qv.box.Hide()
	t.normal.Show()
	t.refreshView()
}

// cursorMoved updates the quick view after the cursor changed in panel p.
func (a *App) cursorMoved(p *Panel) {
	if a.qvTarget == nil || p == a.qvTarget {
		return
	}
	t := p.tab()
	if t == nil || t.loading {
		return
	}
	e, ok := t.current()
	if !ok {
		return
	}
	a.qvTarget.qv.show(t.fs, t.path, e)
}

// attrNames spells out Windows attributes ("R-SA") for the properties form.
func attrNames(a string) string {
	var out []string
	for i, n := range []string{tr("Read-only"), tr("Hidden"), tr("System"), tr("Archive")} {
		if i < len(a) && a[i] != '-' {
			out = append(out, n)
		}
	}
	if len(out) == 0 {
		return "none"
	}
	return strings.Join(out, ", ")
}

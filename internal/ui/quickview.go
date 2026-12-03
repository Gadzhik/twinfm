package ui

import (
	"bytes"
	"context"
	"fmt"
	"image"
	"io"
	"sort"
	"strings"
	"time"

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
}

func newQuickView(a *App) *quickView {
	q := &quickView{app: a, title: widget.NewLabel("Quick view"), info: widget.NewLabel("")}
	q.title.TextStyle.Bold = true
	q.title.Truncation = fyne.TextTruncateEllipsis
	q.info.Truncation = fyne.TextTruncateEllipsis
	closeBtn := widget.NewButtonWithIcon("", theme.CancelIcon(), func() { a.toggleQuickView() })
	closeBtn.Importance = widget.LowImportance
	bar := canvas.NewRectangle(theme.Color(theme.ColorNameDisabled))
	bar.SetMinSize(fyne.NewSize(0, 3))
	header := container.NewVBox(bar, container.NewBorder(nil, nil, widget.NewIcon(theme.VisibilityIcon()), closeBtn, q.title))
	q.body = container.NewStack()
	q.box = container.NewBorder(header, q.info, nil, nil, q.body)
	return q
}

func (q *quickView) setBody(o fyne.CanvasObject) {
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
	// show a placeholder only if loading takes noticeable time
	go func() {
		time.Sleep(150 * time.Millisecond)
		fyne.Do(func() {
			if gen == q.gen && ctx.Err() == nil && len(q.body.Objects) == 0 {
				q.setBody(centered("Loading…"))
			}
		})
	}()
	go func() {
		obj, info := q.build(ctx, f, full, e)
		fyne.Do(func() {
			if gen != q.gen {
				return
			}
			q.setBody(obj)
			if info != "" {
				q.info.SetText(info)
			}
		})
	}()
}

// build runs off the UI thread and returns the preview widget and a status line.
func (q *quickView) build(ctx context.Context, f vfs.FS, full string, e vfs.Entry) (fyne.CanvasObject, string) {
	if e.IsDir {
		return q.buildDir(ctx, f, full, e)
	}
	if vfs.IsArchive(e.Name) {
		return q.buildArchive(f, full, e)
	}
	r, err := f.Open(full)
	if err != nil {
		return centered(err.Error()), ""
	}
	defer r.Close()
	limit := int64(qvTextLimit)
	if isImageName(e.Name) {
		if e.Size > qvImageLimit {
			return centered(fmt.Sprintf("Image too large to preview (%s)", humanSize(e.Size))), ""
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
	meta := fmt.Sprintf("%s   %s   %s", humanSize(e.Size), e.ModTime.Format("2006-01-02 15:04"), e.Mode)
	if img, format, err := image.Decode(bytes.NewReader(data)); err == nil {
		ci := canvas.NewImageFromImage(img)
		ci.FillMode = canvas.ImageFillContain
		ci.ScaleMode = canvas.ImageScaleSmooth
		b := img.Bounds()
		return ci, fmt.Sprintf("%s image %d×%d   %s", strings.ToUpper(format), b.Dx(), b.Dy(), meta)
	}
	if len(data) == 0 {
		return centered("(empty file)"), meta
	}
	grid := widget.NewTextGrid()
	if isBinary(data) {
		if len(data) > 64<<10 {
			data = data[:64<<10]
		}
		grid.SetText(hexDump(data))
		return grid, "binary   " + meta
	}
	grid.ShowLineNumbers = true
	txt := strings.ReplaceAll(strings.ToValidUTF8(string(data), "�"), "\t", "    ")
	if e.Size > int64(len(data)) {
		txt += fmt.Sprintf("\n\n… (first %s of %s)", humanSize(int64(len(data))), humanSize(e.Size))
	}
	grid.SetText(txt)
	return grid, meta
}

func isImageName(n string) bool {
	switch (vfs.Entry{Name: n}).Ext() {
	case "png", "jpg", "jpeg", "gif", "bmp", "webp":
		return true
	}
	return false
}

func (q *quickView) buildDir(ctx context.Context, f vfs.FS, full string, e vfs.Entry) (fyne.CanvasObject, string) {
	entries, err := f.List(full)
	if err != nil {
		return centered(err.Error()), ""
	}
	var size, files, dirs int64
	// largest items first: useful to see what takes the space
	type kv struct {
		name string
		size int64
		dir  bool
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
		size += s
		if ctx.Err() != nil {
			return centered(""), ""
		}
		items = append(items, kv{c.Name, s, c.IsDir})
	}
	sort.Slice(items, func(i, j int) bool { return items[i].size > items[j].size })
	var sb strings.Builder
	fmt.Fprintf(&sb, "Folder:   %s\nSize:     %s (%d bytes)\nContents: %d files, %d folders\nModified: %s\n",
		e.Name, humanSize(size), size, files, dirs, e.ModTime.Format("2006-01-02 15:04"))
	if len(items) > 0 {
		sb.WriteString("\nLargest items:\n")
		for i, it := range items {
			if i == 40 {
				fmt.Fprintf(&sb, "  … and %d more\n", len(items)-40)
				break
			}
			name := it.name
			if it.dir {
				name += "/"
			}
			share := 0.0
			if size > 0 {
				share = float64(it.size) * 100 / float64(size)
			}
			bar := strings.Repeat("█", int(share/5))
			fmt.Fprintf(&sb, "  %10s %5.1f%% %-20s %s\n", humanSize(it.size), share, bar, name)
		}
	}
	grid := widget.NewTextGridFromString(sb.String())
	return grid, fmt.Sprintf("%s in %d files", humanSize(size), files)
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
		fmt.Fprintf(&sb, "… %d more entries\n", n-500)
	}
	return widget.NewTextGridFromString(sb.String()),
		fmt.Sprintf("Archive %s, %d entries, %s unpacked — Enter to open", humanSize(e.Size), n, humanSize(total))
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

package ui

import (
	"bytes"
	"fmt"
	"image"
	"image/color"
	"io"
	"sync"
	"twinfm/internal/pics"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/canvas"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/driver/desktop"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"
	xdraw "golang.org/x/image/draw"

	"twinfm/internal/vfs"
)

const (
	thumbPx     = 256 // thumbnail resolution (HiDPI-friendly)
	tileW       = 132
	tileH       = 132
	thumbMaxSrc = 40 << 20
)

// ---------------------------------------------------------------- thumbnail cache

type thumbCache struct {
	mu      sync.Mutex
	imgs    map[string]image.Image // nil value = failed / not an image
	pending map[string]bool
	sem     chan struct{}
}

var thumbs = &thumbCache{imgs: map[string]image.Image{}, pending: map[string]bool{}, sem: make(chan struct{}, 4)}

func thumbKey(f vfs.FS, p string, e vfs.Entry) string {
	return fmt.Sprintf(tr("%s|%s|%d|%d"), f.ID(), p, e.Size, e.ModTime.UnixNano())
}

// get returns a cached thumbnail; if missing it starts generation and calls
// ready on the UI thread when done.
func (c *thumbCache) get(f vfs.FS, p string, e vfs.Entry, ready func()) (image.Image, bool) {
	key := thumbKey(f, p, e)
	c.mu.Lock()
	defer c.mu.Unlock()
	if img, ok := c.imgs[key]; ok {
		return img, true
	}
	if c.pending[key] {
		return nil, false
	}
	c.pending[key] = true
	if len(c.imgs) > 3000 { // crude bound on memory
		c.imgs = map[string]image.Image{}
	}
	go func() {
		c.sem <- struct{}{}
		img := makeThumb(f, p, e)
		<-c.sem
		c.mu.Lock()
		c.imgs[key] = img
		delete(c.pending, key)
		c.mu.Unlock()
		if img != nil {
			uiDo(ready)
		}
	}()
	return nil, false
}

func makeThumb(f vfs.FS, p string, e vfs.Entry) image.Image {
	if e.Size > thumbMaxSrc {
		return nil
	}
	r, err := f.Open(p)
	if err != nil {
		return nil
	}
	defer r.Close()
	data, err := io.ReadAll(io.LimitReader(r, thumbMaxSrc))
	if err != nil {
		return nil
	}
	src, _, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		return nil
	}
	orient := pics.Orientation(data) // turned after scaling: less work
	b := src.Bounds()
	w, h := b.Dx(), b.Dy()
	if w <= 0 || h <= 0 {
		return nil
	}
	scale := float64(thumbPx) / float64(max(w, h))
	if scale > 1 {
		scale = 1
	}
	tw, th := max(1, int(float64(w)*scale)), max(1, int(float64(h)*scale))
	dst := image.NewNRGBA(image.Rect(0, 0, tw, th))
	xdraw.ApproxBiLinear.Scale(dst, dst.Bounds(), src, b, xdraw.Src, nil)
	if orient > 1 {
		return pics.Orient(dst, orient)
	}
	return dst
}

// ---------------------------------------------------------------- tile widget

type thumbTile struct {
	widget.BaseWidget
	fl       *FileList
	index    int
	bg       *canvas.Rectangle
	img      *canvas.Image
	icon     *widget.Icon
	name     *canvas.Text
	full     string
	downDone bool // MouseDown already moved the cursor
}

func newThumbTile(fl *FileList) *thumbTile {
	t := &thumbTile{fl: fl, index: -1}
	t.bg = canvas.NewRectangle(color.Transparent)
	t.bg.CornerRadius = 6
	t.img = canvas.NewImageFromImage(nil)
	t.img.FillMode = canvas.ImageFillContain
	t.img.ScaleMode = canvas.ImageScaleSmooth
	t.icon = widget.NewIcon(theme.FileIcon())
	t.name = canvas.NewText("", theme.Color(theme.ColorNameForeground))
	t.name.Alignment = fyne.TextAlignCenter
	t.name.TextSize = theme.TextSize() - 1
	t.ExtendBaseWidget(t)
	return t
}

type tileLayout struct{ t *thumbTile }

func (l *tileLayout) MinSize([]fyne.CanvasObject) fyne.Size { return fyne.NewSize(tileW, tileH) }
func (l *tileLayout) Layout(_ []fyne.CanvasObject, size fyne.Size) {
	t := l.t
	t.bg.Resize(size)
	textH := t.name.MinSize().Height
	imgArea := fyne.NewSize(size.Width-12, size.Height-textH-14)
	t.img.Resize(imgArea)
	t.img.Move(fyne.NewPos(6, 6))
	iconSz := float32(64)
	t.icon.Resize(fyne.NewSize(iconSz, iconSz))
	t.icon.Move(fyne.NewPos((size.Width-iconSz)/2, 6+(imgArea.Height-iconSz)/2))
	t.name.Text = ellipsize(t.full, size.Width-8, t.name.TextSize, t.name.TextStyle)
	t.name.Resize(fyne.NewSize(size.Width-8, textH))
	t.name.Move(fyne.NewPos(4, size.Height-textH-4))
}

func (t *thumbTile) CreateRenderer() fyne.WidgetRenderer {
	return widget.NewSimpleRenderer(container.New(&tileLayout{t}, t.bg, t.img, t.icon, t.name))
}

// MouseDown moves the cursor at once, as on a row (see fileRow.MouseDown).
func (t *thumbTile) MouseDown(ev *desktop.MouseEvent) {
	if ev.Button == desktop.MouseButtonPrimary {
		t.downDone = true
		t.fl.panel.rowTapped(t.index, ev.Modifier)
	}
}

func (t *thumbTile) MouseUp(*desktop.MouseEvent) {}

func (t *thumbTile) Tapped(*fyne.PointEvent) {
	if t.downDone {
		t.downDone = false
		return
	}
	t.fl.panel.rowTapped(t.index, currentModifiers())
}
func (t *thumbTile) DoubleTapped(*fyne.PointEvent) {
	t.downDone = false
	t.fl.panel.rowActivated(t.index)
}
func (t *thumbTile) TappedSecondary(ev *fyne.PointEvent) {
	t.fl.panel.rowContextMenu(t.index, ev.AbsolutePosition)
}

func (fl *FileList) updateTile(id int, tile *thumbTile) {
	p := fl.panel
	t := p.tab()
	if t == nil || id >= len(t.items) {
		return
	}
	tile.index = id
	e := t.items[id]
	fg := theme.Color(theme.ColorNameForeground)
	if t.sel[e.Name] {
		fg = colSelected
	}
	switch {
	case fl.dropIndex == id:
		tile.bg.FillColor = dropColor()
	case id == t.cursor && p.isActive():
		c := theme.Color(theme.ColorNamePrimary)
		rr, gg, bb, _ := c.RGBA()
		tile.bg.FillColor = color.NRGBA{R: uint8(rr >> 8), G: uint8(gg >> 8), B: uint8(bb >> 8), A: 0x70}
	case id == t.cursor:
		tile.bg.FillColor = theme.Color(theme.ColorNameHover)
	case t.sel[e.Name]:
		tile.bg.FillColor = color.NRGBA{R: 0xff, G: 0xb3, B: 0x2e, A: 0x30}
	default:
		tile.bg.FillColor = color.Transparent
	}
	tile.full = e.Name
	tile.name.Color = fg
	tile.name.TextStyle = fyne.TextStyle{Bold: t.sel[e.Name]}

	var img image.Image
	if !e.IsDir && isImageName(e.Name) {
		full := t.fs.Join(t.path, e.Name)
		name := e.Name
		img, _ = thumbs.get(t.fs, full, e, func() {
			// refresh the tile if it still shows the same entry
			if cur := p.tab(); cur == t {
				for i, it := range cur.items {
					if it.Name == name {
						fl.refreshItem(i)
						break
					}
				}
			}
		})
	}
	if img != nil {
		tile.img.Image = img
		tile.img.Show()
		tile.icon.Hide()
	} else {
		tile.img.Image = nil
		tile.img.Hide()
		tile.icon.SetResource(iconFor(e))
		tile.icon.Show()
	}
	tile.Refresh()
}

// ---------------------------------------------------------------- mode switching

func (fl *FileList) thumbMode() bool {
	t := fl.panel.tab()
	return t != nil && t.thumbs
}

func (fl *FileList) applyMode() {
	if fl.thumbMode() {
		fl.listBox.Hide()
		fl.grid.Show()
	} else {
		fl.grid.Hide()
		fl.listBox.Show()
	}
}

func (fl *FileList) refreshItems() {
	fl.applyMode()
	if fl.thumbMode() {
		fl.grid.Refresh()
	} else {
		fl.list.Refresh()
	}
}

func (fl *FileList) refreshItem(i int) {
	if fl.thumbMode() {
		fl.grid.RefreshItem(i)
	} else {
		fl.list.RefreshItem(i)
	}
}

func (fl *FileList) scrollTo(i int) {
	if fl.thumbMode() {
		fl.grid.ScrollTo(i)
	} else {
		fl.list.ScrollTo(i)
	}
}

// columns returns how many tiles fit in a row (1 in list mode).
func (fl *FileList) columns() int {
	if fl.thumbMode() {
		if c := fl.grid.ColumnCount(); c > 0 {
			return c
		}
	}
	return 1
}

func (a *App) toggleThumbs() {
	p := a.activePanel()
	t := p.tab()
	t.thumbs = !t.thumbs
	p.list.refreshAll()
	p.list.scrollTo(t.cursor)
	p.focus()
}

package ui

import (
	"fmt"
	"image/color"
	"strings"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/canvas"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/driver/desktop"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"

	"twinfm/internal/gitstat"
	"twinfm/internal/ops"
	"twinfm/internal/platform"
	"twinfm/internal/vfs"
	"twinfm/internal/vmdisk"
)

// Column widths (name takes the rest).
const (
	colExt  = 56
	colSize = 84
	colDate = 140
	colPerm = 100
	iconW   = 20
)

// ---------------------------------------------------------------- row layout

type rowLayout struct {
	cols []float32 // fixed widths for columns after icon+name
	row  *fileRow  // nil for the header
}

func (l *rowLayout) MinSize(objs []fyne.CanvasObject) fyne.Size {
	h := float32(0)
	for _, o := range objs[1:] {
		if m := o.MinSize().Height; m > h {
			h = m
		}
	}
	return fyne.NewSize(120, h)
}

// visibleCols hides the least important columns when the panel is narrow
// (e.g. half of a tiled screen).
func visibleCols(cols []float32, width float32) []float32 {
	out := append([]float32(nil), cols...)
	if width < 680 && len(out) > 3 {
		out[3] = 0 // attributes
	}
	if width < 440 && len(out) > 2 {
		out[2] = 0 // date
	}
	if width < 300 && len(out) > 0 {
		out[0] = 0 // extension
	}
	return out
}

// objs: [0]=background, [1]=icon, [2]=name, [3..]=fixed columns
func (l *rowLayout) Layout(objs []fyne.CanvasObject, size fyne.Size) {
	objs[0].Resize(size)
	objs[0].Move(fyne.NewPos(0, 0))
	pad := float32(4)
	iconSz := float32(iconW)
	objs[1].Resize(fyne.NewSize(iconSz, iconSz))
	objs[1].Move(fyne.NewPos(pad, (size.Height-iconSz)/2))
	cols := visibleCols(l.cols, size.Width)
	fixed := float32(0)
	for _, w := range cols {
		fixed += w
	}
	x := pad + iconSz + pad
	nameW := size.Width - x - fixed - pad
	if nameW < 40 {
		nameW = 40
	}
	nameCol := nameW // the columns after the name keep their place
	// a row's tags at the right end of its name column, when there is room
	if l.row != nil && len(objs) > 3+len(l.cols) {
		m := objs[3+len(l.cols)]
		if l.row.hasMarks {
			ms := m.MinSize()
			if nameW-ms.Width-pad >= 60 {
				m.Show()
				m.Resize(ms)
				m.Move(fyne.NewPos(x+nameW-ms.Width-pad, (size.Height-ms.Height)/2))
				nameW -= ms.Width + pad
			} else {
				m.Hide()
			}
		} else {
			m.Hide()
		}
	}
	place := func(o fyne.CanvasObject, w float32, right bool) {
		if w == 0 {
			o.Hide()
			return
		}
		o.Show()
		ms := o.MinSize()
		y := (size.Height - ms.Height) / 2
		if t, ok := o.(*canvas.Text); ok && right {
			t.Alignment = fyne.TextAlignTrailing
		}
		o.Resize(fyne.NewSize(w-pad, ms.Height))
		o.Move(fyne.NewPos(x, y))
		x += w
	}
	place(objs[2], nameW, false)
	x += nameCol - nameW
	for i, w := range cols {
		if 3+i >= len(objs) {
			break
		}
		place(objs[3+i], w, i == 1)
	}
	if l.row != nil {
		l.row.nameW = nameW - pad
		l.row.fitName()
	}
}

// ellipsize shortens s with "…" so that it fits into width.
func ellipsize(s string, width float32, size float32, style fyne.TextStyle) string {
	if width <= 0 || fyne.MeasureText(s, size, style).Width <= width {
		return s
	}
	r := []rune(s)
	lo, hi := 0, len(r)
	for lo < hi { // binary search for the longest prefix that fits
		mid := (lo + hi + 1) / 2
		if fyne.MeasureText(string(r[:mid])+"…", size, style).Width <= width {
			lo = mid
		} else {
			hi = mid - 1
		}
	}
	return string(r[:lo]) + "…"
}

// ---------------------------------------------------------------- row widget

type fileRow struct {
	widget.BaseWidget
	fl    *FileList
	index int

	bg       *canvas.Rectangle
	icon     *widget.Icon
	texts    []*canvas.Text
	marks    *tagMarks
	box      *fyne.Container
	fullName string
	hasMarks bool
	nameW    float32
	downDone bool // MouseDown already moved the cursor: Tapped has nothing to do
}

func (r *fileRow) fitName() {
	t := r.texts[0]
	t.Text = ellipsize(r.fullName, r.nameW, t.TextSize, t.TextStyle)
	t.Refresh()
}

func newFileRow(fl *FileList) *fileRow {
	r := &fileRow{fl: fl, index: -1}
	r.bg = canvas.NewRectangle(color.Transparent)
	r.icon = widget.NewIcon(theme.FileIcon())
	for i := 0; i < 5; i++ {
		t := canvas.NewText("", theme.Color(theme.ColorNameForeground))
		t.TextSize = theme.TextSize()
		r.texts = append(r.texts, t)
	}
	r.marks = newTagMarks()
	r.ExtendBaseWidget(r)
	return r
}

func (r *fileRow) CreateRenderer() fyne.WidgetRenderer {
	objs := []fyne.CanvasObject{r.bg, r.icon}
	for _, t := range r.texts {
		objs = append(objs, t)
	}
	objs = append(objs, r.marks.box)
	r.box = container.New(&rowLayout{cols: []float32{colExt, colSize, colDate, colPerm}, row: r}, objs...)
	return widget.NewSimpleRenderer(r.box)
}

// A click moves the cursor as the button goes down. Fyne gives Tapped only
// after the double-click time (300 ms) to rows that also take double clicks,
// so a key pressed right after a click (F3, Enter, Del) acted on the file
// the cursor was on before, and the late tap then took the keys back from
// the view the key had opened.
func (r *fileRow) MouseDown(ev *desktop.MouseEvent) {
	if ev.Button == desktop.MouseButtonPrimary {
		r.downDone = true
		r.fl.panel.rowTapped(r.index, ev.Modifier)
	}
}

func (r *fileRow) MouseUp(*desktop.MouseEvent) {}

func (r *fileRow) Tapped(*fyne.PointEvent) {
	if r.downDone {
		r.downDone = false
		return
	}
	r.fl.panel.rowTapped(r.index, currentModifiers())
}

func (r *fileRow) DoubleTapped(*fyne.PointEvent) {
	r.downDone = false
	r.fl.panel.rowActivated(r.index)
}

func (r *fileRow) TappedSecondary(ev *fyne.PointEvent) {
	r.fl.panel.rowContextMenu(r.index, ev.AbsolutePosition)
}

func currentModifiers() fyne.KeyModifier {
	if d, ok := fyne.CurrentApp().Driver().(desktop.Driver); ok {
		return d.CurrentKeyModifiers()
	}
	return 0
}

// ---------------------------------------------------------------- header

// ---------------------------------------------------------------- FileList

// FileList renders the entries of a panel's active tab and receives keyboard focus.
type FileList struct {
	widget.BaseWidget
	panel   *Panel
	list    *widget.List
	grid    *widget.GridWrap
	listObj fyne.CanvasObject // the list and grid as placed: they take the taps below the rows
	gridObj fyne.CanvasObject
	listBox *fyne.Container
	header  *fyne.Container
	hdrBtns []*widget.Button
	border  *canvas.Rectangle
	focused bool

	dropIndex int        // row highlighted as a drop target (-1: none)
	rows      []*fileRow // created rows, to find the one under the mouse
	tiles     []*thumbTile
}

func newFileList(p *Panel) *FileList {
	fl := &FileList{panel: p, dropIndex: -1}
	lst := &panelList{fl: fl}
	lst.Length = func() int {
		if t := p.tab(); t != nil {
			return len(t.items)
		}
		return 0
	}
	lst.CreateItem = func() fyne.CanvasObject { r := newFileRow(fl); fl.rows = append(fl.rows, r); return r }
	lst.UpdateItem = func(id widget.ListItemID, o fyne.CanvasObject) { fl.updateRow(id, o.(*fileRow)) }
	lst.ExtendBaseWidget(lst)
	fl.list, fl.listObj = &lst.List, lst
	fl.list.HideSeparators = true
	grd := &panelGrid{fl: fl}
	grd.Length = lst.Length
	grd.CreateItem = func() fyne.CanvasObject { t := newThumbTile(fl); fl.tiles = append(fl.tiles, t); return t }
	grd.UpdateItem = func(id widget.GridWrapItemID, o fyne.CanvasObject) { fl.updateTile(id, o.(*thumbTile)) }
	grd.ExtendBaseWidget(grd)
	fl.grid, fl.gridObj = &grd.GridWrap, grd
	fl.grid.Hide()

	mk := func(label string, mode vfs.SortMode) *widget.Button {
		b := widget.NewButton(label, func() { p.setSort(mode) })
		b.Importance = widget.LowImportance
		b.Alignment = widget.ButtonAlignLeading
		return b
	}
	fl.hdrBtns = []*widget.Button{mk(tr("Name"), vfs.SortName), mk(tr("Ext"), vfs.SortExt), mk(tr("Size"), vfs.SortSize), mk(tr("Date"), vfs.SortTime)}
	permLbl := widget.NewButton(tr("Attr"), nil)
	permLbl.Importance = widget.LowImportance
	bg := canvas.NewRectangle(color.Transparent)
	icon := canvas.NewRectangle(color.Transparent)
	icon.SetMinSize(fyne.NewSize(16, 16))
	fl.header = container.New(&rowLayout{cols: []float32{colExt, colSize, colDate, colPerm}},
		bg, icon, fl.hdrBtns[0], fl.hdrBtns[1], fl.hdrBtns[2], fl.hdrBtns[3], permLbl)
	fl.listBox = container.NewBorder(fl.header, nil, nil, nil, fl.listObj)
	fl.border = canvas.NewRectangle(color.Transparent)
	fl.border.StrokeWidth = 2
	fl.ExtendBaseWidget(fl)
	return fl
}

func (fl *FileList) CreateRenderer() fyne.WidgetRenderer {
	fl.applyMode()
	return widget.NewSimpleRenderer(container.NewStack(fl.listBox, fl.gridObj, fl.border))
}

func (fl *FileList) updateHeader() {
	t := fl.panel.tab()
	if t == nil {
		return
	}
	names := []string{tr("Name"), tr("Ext"), tr("Size"), tr("Date")}
	for i, b := range fl.hdrBtns {
		txt := names[i]
		if vfs.SortMode(i) == t.sortMode {
			if t.sortDesc {
				txt += " ▼"
			} else {
				txt += " ▲"
			}
		}
		b.SetText(txt)
	}
}

var (
	colSelected = color.NRGBA{R: 0xff, G: 0xb3, B: 0x2e, A: 0xff}
	colOnlyHere = color.NRGBA{R: 0x4c, G: 0xd1, B: 0x6a, A: 0xff}
	colNewer    = color.NRGBA{R: 0x4d, G: 0xa3, B: 0xff, A: 0xff}
	colOlder    = color.NRGBA{R: 0x9a, G: 0x9a, B: 0x9a, A: 0xff}
	colDiff     = color.NRGBA{R: 0xe0, G: 0x6c, B: 0xff, A: 0xff}
)

func (fl *FileList) updateRow(id int, r *fileRow) {
	t := fl.panel.tab()
	if t == nil || id >= len(t.items) {
		return
	}
	r.index = id
	e := t.items[id]
	isUp := e.Name == ".."
	fg := theme.Color(theme.ColorNameForeground)
	if !isUp && e.Hidden() {
		fg = theme.Color(theme.ColorNameDisabled)
	}
	if c, ok := gitColor(gitstat.Lookup(t.git, e.Name)); ok && !isUp {
		fg = c
	}
	if st, ok := t.cmp[e.Name]; ok {
		switch st {
		case ops.CmpOnlyHere:
			fg = colOnlyHere
		case ops.CmpNewer:
			fg = colNewer
		case ops.CmpOlder:
			fg = colOlder
		case ops.CmpDiffSize:
			fg = colDiff
		}
	}
	bold := e.IsDir
	if t.sel[e.Name] {
		fg = colSelected
		bold = true
	}
	// background: drop target, cursor
	switch {
	case fl.dropIndex == id:
		r.bg.FillColor = dropColor()
	case id == t.cursor && fl.panel.isActive():
		c := theme.Color(theme.ColorNamePrimary)
		rr, gg, bb, _ := c.RGBA()
		r.bg.FillColor = color.NRGBA{R: uint8(rr >> 8), G: uint8(gg >> 8), B: uint8(bb >> 8), A: 0x70}
	case id == t.cursor:
		r.bg.FillColor = theme.Color(theme.ColorNameHover)
	default:
		r.bg.FillColor = color.Transparent
	}
	r.icon.SetResource(iconFor(e))

	name, ext := e.Name, e.Ext()
	if ext != "" && !e.IsDir && len(name) > len(ext)+1 {
		name = name[:len(name)-len(ext)-1]
	} else {
		ext = ""
	}
	if e.IsDir && !isUp {
		name = "[" + name + "]"
	}
	if e.IsLink {
		name += " →"
	}
	size := ""
	switch {
	case isUp:
		size = tr("<UP>")
	case e.IsDir:
		if s, ok := t.sizes[e.Name]; ok {
			size = humanSize(s)
		} else {
			size = tr("<DIR>")
		}
	default:
		size = humanSize(e.Size)
	}
	date := ""
	if !e.ModTime.IsZero() && !isUp {
		date = e.ModTime.Format("2006-01-02 15:04")
	}
	perm := ""
	if !isUp {
		if e.Attrs != "" {
			perm = e.Attrs // Windows: R H S A
		} else {
			perm = e.Mode.String()
			if len(perm) > 10 {
				perm = perm[len(perm)-10:]
			}
		}
	}
	vals := []string{name, ext, size, date, perm}
	for i, txt := range r.texts {
		txt.Text = vals[i]
		txt.Color = fg
		txt.TextStyle = fyne.TextStyle{Bold: bold && i == 0}
		if i == 3 || i == 4 {
			txt.TextStyle.Monospace = true
			txt.TextSize = theme.TextSize() - 1
		}
	}
	r.fullName = vals[0]
	had := r.hasMarks
	r.hasMarks = !isUp && r.marks.set(t.tags[e.Name])
	if (had || r.hasMarks) && r.box != nil {
		r.box.Refresh() // lays the row out again: the name gives the tags room
	}
	r.fitName()
	r.Refresh()
}

func humanSize(n int64) string {
	const unit = 1024
	if n < unit {
		return fmt.Sprintf(tr("%d B"), n)
	}
	div, exp := int64(unit), 0
	for m := n / unit; m >= unit; m /= unit {
		div *= unit
		exp++
	}
	units := [...]string{tr("KB"), tr("MB"), tr("GB"), tr("TB"), tr("PB"), tr("EB")}
	return fmt.Sprintf("%.1f %s", float64(n)/float64(div), units[exp])
}

// system icons (freedesktop theme / Windows shell), cached by icon key
var (
	useSystemIcons = true
	sysIconCache   = map[string]fyne.Resource{}
)

func systemIcon(e vfs.Entry) fyne.Resource {
	data, key, ok := platform.IconFor(e.Name, e.IsDir)
	if !ok {
		return nil
	}
	if r, found := sysIconCache[key]; found {
		return r
	}
	name := key
	if !strings.HasSuffix(name, ".svg") && !strings.HasSuffix(name, ".png") {
		name += ".png"
	}
	r := fyne.NewStaticResource(name, data)
	sysIconCache[key] = r
	return r
}

func iconFor(e vfs.Entry) fyne.Resource {
	if e.Name == ".." {
		return theme.NavigateBackIcon()
	}
	if r := iconSetFor(e); r != nil {
		return r
	}
	if useSystemIcons {
		if r := systemIcon(e); r != nil {
			return r
		}
	}
	if e.IsDir {
		return theme.FolderIcon()
	}
	if vfs.IsArchive(e.Name) || vmdisk.IsImage(e.Name) {
		return theme.StorageIcon()
	}
	switch e.Ext() {
	case "png", "jpg", "jpeg", "gif", "bmp", "webp", "svg", "ico", "tif", "tiff":
		return theme.FileImageIcon()
	case "mp4", "mkv", "avi", "mov", "webm", "wmv":
		return theme.FileVideoIcon()
	case "mp3", "flac", "ogg", "wav", "m4a", "opus", "aac":
		return theme.FileAudioIcon()
	case "txt", "md", "go", "py", "js", "ts", "c", "h", "cpp", "rs", "java", "json", "yaml", "yml",
		"toml", "ini", "conf", "cfg", "sh", "html", "css", "xml", "log", "csv", "sql":
		return theme.FileTextIcon()
	case "exe", "msi", "bat", "cmd", "appimage", "deb", "rpm":
		return theme.FileApplicationIcon()
	}
	return theme.FileIcon()
}

// ---- focus & keyboard

func (fl *FileList) FocusGained() {
	fl.focused = true
	fl.panel.app.setActive(fl.panel)
}
func (fl *FileList) FocusLost()       { fl.focused = false }
func (fl *FileList) AcceptsTab() bool { return true }
func (fl *FileList) TypedRune(r rune) { fl.panel.typedRune(r) }
func (fl *FileList) TypedKey(ev *fyne.KeyEvent) {
	fl.panel.app.handleKey(fl.panel, ev.Name, currentModifiers())
}
func (fl *FileList) TypedShortcut(s fyne.Shortcut) { fl.panel.app.handleShortcut(s) }

// Tapped on empty area focuses the list.
func (fl *FileList) Tapped(*fyne.PointEvent) { fl.panel.focus() }

// panelList and panelGrid are the list and the thumbnails with a tap of their
// own: a click below the last row lands on them, not on the FileList (Fyne
// gives it to the deepest focusable widget), and it must make the panel
// active, as on a row, or the keys go nowhere.
type panelList struct {
	widget.List
	fl *FileList
}

func (l *panelList) Tapped(*fyne.PointEvent) { l.fl.panel.focus() }

type panelGrid struct {
	widget.GridWrap
	fl *FileList
}

func (g *panelGrid) Tapped(*fyne.PointEvent) { g.fl.panel.focus() }

func (fl *FileList) refreshAll() {
	fl.updateHeader()
	fl.refreshItems()
}

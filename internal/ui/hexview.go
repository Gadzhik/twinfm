package ui

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"unicode/utf8"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/dialog"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"

	"twinfm/internal/hexedit"
	"twinfm/internal/vfs"
)

// The hex editor (Alt+H): the bytes of a file of any size, 16 a row, in
// hex and as text; typing overwrites them (the file keeps its size), the
// changed ones show in another colour until Ctrl+S writes them back.

const hexPerRow = 16

func init() { hexedit.Tr = func(s string) string { return tr(s) } }

type hexView struct {
	a     *App
	frame *docFrame
	h     *hexedit.File
	name  string

	top     int64 // first row's offset
	cur     int64 // the byte under the cursor
	nibble  int   // 1: the high half typed, the low one next
	inText  bool  // typing goes to the text column
	rows    int   // rows that fit
	offW    int   // offset digits
	barMode string
	lastPat []byte

	grid   *widget.TextGrid
	area   *hexArea
	bar    *dlgEntry
	status *widget.Label
	hint   *widget.Label
	title  *widget.Label
}

func (a *App) hexEdit() {
	p := a.activePanel()
	t := p.tab()
	e, ok := t.current()
	if !ok || e.IsDir {
		return
	}
	lp, local := t.fs.(vfs.LocalPather)
	if !local || t.fs.Scheme() != "local" || len(t.stack) > 0 || t.fs.ReadOnly() {
		a.info(tr("Hex editor"), tr("The hex editor works on files on this computer's drives: copy the file here first."))
		return
	}
	if _, err := a.showHexEdit(lp.LocalPath(t.fs.Join(t.path, e.Name))); err != nil {
		a.showError(err)
	}
}

func (a *App) showHexEdit(path string) (*hexView, error) {
	h, err := hexedit.Open(path)
	if err != nil {
		return nil, err
	}
	v := &hexView{a: a, h: h, name: vfs.Base(path), rows: 1, offW: 8}
	if h.Size > 0xffffffff {
		v.offW = 12
	}
	fr := newDocFrame(a)
	fr.owner, fr.ownTab = v, true
	v.frame = fr
	fr.onClosed = func() { h.Close() }
	fr.closeIntercept = v.askClose
	fr.onKey = v.key
	fr.onRune = v.typed
	for k, fn := range map[string]func(){
		"Ctrl+S": v.save, "Ctrl+Z": v.undo, "Ctrl+Y": v.redo, "Ctrl+Shift+Z": v.redo,
		"Ctrl+G": func() { v.ask("goto") }, "Ctrl+F": func() { v.ask("find") },
		"Ctrl+Home": func() { v.moveTo(0) }, "Ctrl+End": func() { v.moveTo(h.Size - 1) },
	} {
		fr.shortcuts[k] = fn
	}
	closeB := widget.NewButtonWithIcon("", theme.CancelIcon(), fr.Close)
	closeB.Importance = widget.LowImportance
	saveB := widget.NewButtonWithIcon(tr("Save"), theme.DocumentSaveIcon(), v.save)
	saveB.Importance = widget.LowImportance
	v.title = widget.NewLabel("")
	v.title.TextStyle.Bold = true
	v.title.Truncation = fyne.TextTruncateEllipsis
	v.bar = newDlgEntry()
	v.bar.onEnter = v.runBar
	v.bar.onEsc = func() { v.bar.SetText(""); v.barMode = ""; v.focusGrid() }
	v.bar.SetPlaceHolder(tr("Ctrl+G: go to an offset (1024, 0x400, -16)   Ctrl+F: find bytes (de ad be ef) or text"))
	v.grid = widget.NewTextGrid()
	v.area = newHexArea(v)
	v.status = widget.NewLabel("")
	v.status.Truncation = fyne.TextTruncateEllipsis
	v.hint = widget.NewLabel("")
	v.hint.Truncation = fyne.TextTruncateEllipsis
	top := container.NewBorder(nil, nil, nil, container.NewHBox(saveB, closeB), v.title)
	fr.SetContent(container.NewBorder(container.NewVBox(top, v.bar), container.NewVBox(v.status, v.hint), nil, nil, v.area))
	a.activePanel().other().openDoc(fr)
	fr.focus()
	v.draw()
	return v, nil
}

func (v *hexView) focusGrid() { v.a.win.Canvas().Focus(v.frame) }

// ---- drawing

func (v *hexView) hexCol(i int) int {
	c := v.offW + 2 + i*3
	if i >= 8 {
		c++
	}
	return c
}
func (v *hexView) textCol(i int) int { return v.hexCol(hexPerRow-1) + 4 + i }

func (v *hexView) draw() {
	if v.frame.closed {
		return
	}
	n := v.rows * hexPerRow
	data, mark, err := v.h.Read(v.top, n)
	if err != nil {
		v.status.SetText(err.Error())
		return
	}
	fg := theme.Color(theme.ColorNameForeground)
	dim := theme.Color(theme.ColorNamePlaceHolder)
	changed := &widget.CustomTextGridStyle{FGColor: theme.Color(theme.ColorNameError), TextStyle: fyne.TextStyle{Bold: true}}
	curOn := &widget.CustomTextGridStyle{FGColor: theme.Color(theme.ColorNameBackground), BGColor: theme.Color(theme.ColorNamePrimary)}
	curOff := &widget.CustomTextGridStyle{FGColor: fg, BGColor: theme.Color(theme.ColorNameSelection)}
	offStyle := &widget.CustomTextGridStyle{FGColor: dim}
	plain := &widget.CustomTextGridStyle{FGColor: fg}
	width := v.textCol(hexPerRow - 1)
	rows := make([]widget.TextGridRow, 0, v.rows)
	for r := 0; r < v.rows; r++ {
		at := r * hexPerRow
		if at >= len(data) && !(r == 0 && v.h.Size == 0) {
			break
		}
		cells := make([]widget.TextGridCell, width+1)
		for i := range cells {
			cells[i] = widget.TextGridCell{Rune: ' ', Style: plain}
		}
		for i, ch := range fmt.Sprintf("%0*x", v.offW, v.top+int64(at)) {
			cells[i] = widget.TextGridCell{Rune: ch, Style: offStyle}
		}
		cells[v.textCol(0)-1] = widget.TextGridCell{Rune: '│', Style: offStyle}
		for i := 0; i < hexPerRow && at+i < len(data); i++ {
			b := data[at+i]
			st := plain
			if mark[at+i] {
				st = changed
			}
			hs, ts := st, st
			if v.top+int64(at+i) == v.cur {
				hs, ts = curOn, curOff
				if v.inText {
					hs, ts = curOff, curOn
				}
			}
			const digits = "0123456789abcdef"
			c := v.hexCol(i)
			cells[c] = widget.TextGridCell{Rune: rune(digits[b>>4]), Style: hs}
			cells[c+1] = widget.TextGridCell{Rune: rune(digits[b&15]), Style: hs}
			ch := '.'
			if b >= 0x20 && b < 0x7f {
				ch = rune(b)
			}
			if ch == '.' && st == plain && ts == st {
				ts = &widget.CustomTextGridStyle{FGColor: dim}
			}
			cells[v.textCol(i)] = widget.TextGridCell{Rune: ch, Style: ts}
		}
		rows = append(rows, widget.TextGridRow{Cells: cells})
	}
	v.grid.Rows = rows
	v.grid.Refresh()
	title := fmt.Sprintf("%s — %s", v.name, humanSize(v.h.Size))
	if n := v.h.Changed(); n > 0 {
		title += "   ● " + fmt.Sprintf(tr("%s changed, not saved"), plural(n, "byte"))
	}
	v.title.SetText(title)
	if v.h.Size == 0 {
		v.status.SetText(tr("The file is empty: the hex editor only overwrites bytes, it does not add them."))
		return
	}
	b, _, _ := v.h.Read(v.cur, 4)
	val := fmt.Sprintf("0x%02x = %d = %08b", b[0], b[0], b[0])
	if len(b) >= 2 {
		val += fmt.Sprintf("   u16 %d", uint16(b[0])|uint16(b[1])<<8)
	}
	if len(b) == 4 {
		val += fmt.Sprintf("   u32 %d", uint32(b[0])|uint32(b[1])<<8|uint32(b[2])<<16|uint32(b[3])<<24)
	}
	if r, size := utf8.DecodeRune(b); r != utf8.RuneError && size > 1 {
		val += fmt.Sprintf("   UTF-8 %q", r)
	}
	col := tr("Typing: hex digits 0-9 a-f")
	if v.inText {
		col = tr("Typing: letters")
	}
	v.status.SetText(fmt.Sprintf(tr("Offset 0x%x (%d)   %s (little-endian)"), v.cur, v.cur, val))
	v.hint.SetText(col + "   " + tr("Tab: hex / text column   Ctrl+S: save   Ctrl+Z / Ctrl+Y: undo / redo   F3 / Shift+F3: next / back   Esc: close"))
}

// ---- moving

func (v *hexView) moveTo(off int64) {
	if v.h.Size == 0 {
		return
	}
	v.cur = max(0, min(off, v.h.Size-1))
	v.nibble = 0
	row := v.cur / hexPerRow * hexPerRow
	page := int64(v.rows) * hexPerRow
	if row < v.top {
		v.top = row
	} else if row >= v.top+page {
		v.top = row - page + hexPerRow
	}
	v.draw()
}

func (v *hexView) scroll(rows int64) {
	last := max(0, (v.h.Size-1)/hexPerRow*hexPerRow-int64(v.rows-1)*hexPerRow)
	v.top = max(0, min(v.top+rows*hexPerRow, last))
	page := int64(v.rows) * hexPerRow
	if v.cur < v.top {
		v.cur = v.top + v.cur%hexPerRow
	} else if v.cur >= v.top+page {
		v.cur = v.top + page - hexPerRow + v.cur%hexPerRow
	}
	v.cur = min(v.cur, max(0, v.h.Size-1))
	v.draw()
}

func (v *hexView) key(ev *fyne.KeyEvent) {
	shift := currentModifiers()&fyne.KeyModifierShift != 0
	page := int64(max(1, v.rows-1)) * hexPerRow
	switch ev.Name {
	case fyne.KeyEscape, fyne.KeyF10:
		v.frame.Close()
	case fyne.KeyTab:
		v.inText = !v.inText
		v.nibble = 0
		v.draw()
	case fyne.KeyLeft, fyne.KeyBackspace:
		v.moveTo(v.cur - 1)
	case fyne.KeyRight:
		v.moveTo(v.cur + 1)
	case fyne.KeyUp:
		v.moveTo(v.cur - hexPerRow)
	case fyne.KeyDown:
		if v.cur+hexPerRow < v.h.Size {
			v.moveTo(v.cur + hexPerRow)
		}
	case fyne.KeyPageUp:
		v.moveTo(v.cur - page)
	case fyne.KeyPageDown:
		v.moveTo(min(v.cur+page, v.h.Size-1))
	case fyne.KeyHome:
		v.moveTo(v.cur / hexPerRow * hexPerRow)
	case fyne.KeyEnd:
		v.moveTo(v.cur/hexPerRow*hexPerRow + hexPerRow - 1)
	case fyne.KeyF3:
		v.findNext(shift)
	}
}

// typed overwrites the byte under the cursor: two hex digits in the hex
// column, a character (its UTF-8 bytes) in the text one.
func (v *hexView) typed(r rune) {
	if v.h.Size == 0 {
		return
	}
	if v.inText {
		buf := []byte(string(r))
		if v.cur+int64(len(buf)) > v.h.Size {
			v.status.SetText(tr("That does not fit before the end of the file: the hex editor does not make files longer."))
			return
		}
		for i, b := range buf {
			if err := v.h.Set(v.cur+int64(i), b); err != nil {
				v.a.showError(err)
				return
			}
		}
		v.moveTo(v.cur + int64(len(buf)))
		return
	}
	d := strings.IndexRune("0123456789abcdef", r|0x20)
	if r > 0x7f || d < 0 {
		return
	}
	b, _, err := v.h.Read(v.cur, 1)
	if err != nil || len(b) == 0 {
		return
	}
	nb := b[0]&0x0f | byte(d)<<4
	if v.nibble == 1 {
		nb = b[0]&0xf0 | byte(d)
	}
	if err := v.h.Set(v.cur, nb); err != nil {
		v.a.showError(err)
		return
	}
	if v.nibble == 0 {
		v.nibble = 1
		v.draw()
		return
	}
	v.moveTo(v.cur + 1)
}

func (v *hexView) undo() {
	if off, ok := v.h.Undo(); ok {
		v.moveTo(off)
	}
}
func (v *hexView) redo() {
	if off, ok := v.h.Redo(); ok {
		v.moveTo(off)
	}
}

// ---- go to and find

func (v *hexView) ask(mode string) {
	v.barMode = mode
	if mode == "goto" {
		v.bar.SetPlaceHolder(tr("Go to: 1024, 0x400, 400h, or -16 from the end; Enter goes"))
	} else {
		v.bar.SetPlaceHolder(tr("Find: hex bytes (de ad be ef, 0x7f45) or text; Enter finds from the cursor"))
	}
	v.bar.SetText("")
	v.a.win.Canvas().Focus(v.bar)
}

func (v *hexView) runBar() {
	s := v.bar.Text
	switch v.barMode {
	case "goto":
		off, err := hexedit.ParseOffset(s, v.h.Size)
		if err != nil {
			v.status.SetText(err.Error())
			return
		}
		v.focusGrid()
		v.moveTo(off)
	default:
		pat, err := hexedit.Pattern(s, false)
		if err != nil {
			v.status.SetText(err.Error())
			return
		}
		v.lastPat = pat
		v.focusGrid()
		v.find(v.cur, false)
	}
}

func (v *hexView) findNext(back bool) {
	if v.lastPat == nil {
		v.ask("find")
		return
	}
	if back {
		v.find(v.cur, true)
	} else {
		v.find(v.cur+1, false)
	}
}

func (v *hexView) find(from int64, back bool) {
	pat := v.lastPat
	v.status.SetText(tr("Looking…"))
	go func() {
		at, err := v.h.Find(context.Background(), pat, from, back)
		uiDo(func() {
			switch {
			case err != nil:
				v.status.SetText(err.Error())
			case at < 0:
				v.status.SetText(fmt.Sprintf(tr("Not found: % x"), pat))
			default:
				v.moveTo(at)
			}
		})
	}()
}

// ---- saving

func (v *hexView) save() {
	if v.h.Changed() == 0 {
		return
	}
	n := v.h.Changed()
	if err := v.h.Save(); err != nil {
		if errors.Is(err, hexedit.ErrChanged) {
			err = errors.New(tr("The file changed on disk since it was opened, so the bytes were not written: close the editor (your changes are lost) and open the file again."))
		}
		v.a.showError(err)
		return
	}
	v.draw()
	v.status.SetText(fmt.Sprintf(tr("Saved: %s written into the file."), plural(n, "byte")))
}

func (v *hexView) askClose() {
	if v.h.Changed() == 0 {
		v.frame.forceClose()
		return
	}
	d := dialog.NewCustomConfirm(tr("Unsaved changes"), tr("Save"), tr("Close without saving"),
		widget.NewLabel(fmt.Sprintf(tr("%s changed are not saved yet."), plural(v.h.Changed(), "byte"))), func(save bool) {
			if save {
				v.save()
				if v.h.Changed() > 0 {
					return
				}
			}
			v.frame.forceClose()
		}, v.a.win)
	showDialog(v.a.win, d)
}

// ---- the grid's area: its size gives the rows, the wheel scrolls, a
// click puts the cursor

type hexArea struct {
	widget.BaseWidget
	v *hexView
}

func newHexArea(v *hexView) *hexArea {
	h := &hexArea{v: v}
	h.ExtendBaseWidget(h)
	return h
}

func (h *hexArea) CreateRenderer() fyne.WidgetRenderer {
	return widget.NewSimpleRenderer(container.NewStack(h.v.grid))
}

func (h *hexArea) MinSize() fyne.Size {
	c := h.cell()
	return fyne.NewSize(c.Width*float32(h.v.textCol(hexPerRow-1)+1), c.Height*4)
}

func (h *hexArea) cell() fyne.Size {
	return fyne.MeasureText("M", theme.TextSize(), fyne.TextStyle{Monospace: true})
}

func (h *hexArea) Resize(s fyne.Size) {
	h.BaseWidget.Resize(s)
	c := h.v.grid.PositionForCursorLocation(1, 0)
	rowH := c.Y
	if rowH <= 0 {
		rowH = h.cell().Height
	}
	if n := max(1, int(s.Height/rowH)); n != h.v.rows {
		h.v.rows = n
		h.v.moveTo(h.v.cur)
	}
}

func (h *hexArea) Scrolled(ev *fyne.ScrollEvent) {
	rows := int64(-ev.Scrolled.DY / 20)
	if rows == 0 {
		rows = map[bool]int64{true: -1, false: 1}[ev.Scrolled.DY > 0]
	}
	h.v.scroll(rows * 3)
}

func (h *hexArea) Tapped(ev *fyne.PointEvent) {
	v := h.v
	v.focusGrid()
	row, col := v.grid.CursorLocationForPosition(ev.Position)
	for i := 0; i < hexPerRow; i++ {
		inHex := col >= v.hexCol(i) && col <= v.hexCol(i)+1
		if inHex || col == v.textCol(i) {
			off := v.top + int64(row*hexPerRow+i)
			if off < v.h.Size {
				v.inText = !inHex
				v.moveTo(off)
			}
			return
		}
	}
}

package ui

import (
	"fmt"
	"image/color"
	"io"
	"strings"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/canvas"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/dialog"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"

	"twinfm/internal/diff"
	"twinfm/internal/pics"
	"twinfm/internal/vfs"
)

// File compare (Ctrl+Shift+F3, or "Diff with HEAD" from git): two texts
// side by side with the changed lines and words marked. Changes can be
// copied from one side to the other and saved.

const diffLimit = 20 << 20

// diffSource is one side of a comparison.
type diffSource struct {
	fs       vfs.FS // nil: not a file (e.g. a git revision)
	path     string
	title    string
	short    string // for the header line, if title is a long path
	data     []byte
	writable bool
	index    *gitIndex // the side is the git index: saving stages it
}

type diffSide struct {
	diffSource
	lines   []string
	crlf    bool // line ends were \r\n
	finalNL bool // the text ended with a line end
	dirty   bool
}

func newDiffSide(s diffSource) *diffSide {
	text := string(s.data)
	return &diffSide{diffSource: s, lines: diff.SplitLines(text), crlf: strings.Contains(text, "\r\n"),
		finalNL: strings.HasSuffix(text, "\n") || text == ""}
}

func (s *diffSide) text() string {
	nl := "\n"
	if s.crlf {
		nl = "\r\n"
	}
	t := strings.Join(s.lines, nl)
	if s.finalNL && len(s.lines) > 0 {
		t += nl
	}
	return t
}

// diffRow is one line of the side-by-side view.
type diffRow struct {
	kind   diff.Kind // Equal, Delete (left only), Insert (right only); changed: pair
	pair   bool      // a changed line shown next to its new version
	la, lb int       // line indexes, -1: nothing on that side
	hunk   int       // index into hunks, -1 for equal lines
}

type diffHunk struct {
	row0, row1     int
	a0, a1, b0, b1 int
}

type diffView struct {
	a      *App
	frame  *docFrame
	l, r   *diffSide
	rows   []diffRow
	hunks  []diffHunk
	cur    int
	ignWS  bool
	inline map[int][2][]diff.Span

	list   *docList
	status *widget.Label
	title  *widget.Label
	empty  *widget.Label
	charW  float32
	lineH  float32

	flip func() // I: from the unstaged changes to the staged ones and back
}

// compareFiles compares two files: the two selected in the active panel,
// or the file under the cursor with the other panel's file (the one under
// its cursor, or the one with the same name).
func (a *App) compareFiles() {
	p := a.activePanel()
	t := p.tab()
	var srcs [2]struct {
		fs vfs.FS
		p  string
	}
	if items := p.selectedItems(); len(items) == 2 && !items[0].Entry.IsDir && !items[1].Entry.IsDir {
		srcs[0].fs, srcs[0].p = t.fs, items[0].Path
		srcs[1].fs, srcs[1].p = t.fs, items[1].Path
	} else {
		e, ok := t.current()
		if !ok || e.IsDir {
			a.info(tr("Compare files"), tr("Put the cursor on a file (or select two files) to compare it with the file under the cursor in the other panel, or with the file of the same name there."))
			return
		}
		o := p.other()
		ot := o.tab()
		name := e.Name
		if oe, ok := ot.current(); ok && !oe.IsDir {
			name = oe.Name
		}
		if _, err := ot.fs.Stat(ot.fs.Join(ot.path, name)); err != nil {
			a.info(tr("Compare files"), fmt.Sprintf(tr("There is no %s in %s to compare with. Put the other panel's cursor on a file, or select two files here."), name, ot.Display()))
			return
		}
		srcs[0].fs, srcs[0].p = t.fs, t.fs.Join(t.path, e.Name)
		srcs[1].fs, srcs[1].p = ot.fs, ot.fs.Join(ot.path, name)
		if p.side == 1 { // keep left on the left
			srcs[0], srcs[1] = srcs[1], srcs[0]
		}
	}
	if pics.IsPicture(srcs[0].p) && pics.IsPicture(srcs[1].p) {
		a.comparePictures(srcs[0].fs, srcs[0].p, srcs[1].fs, srcs[1].p)
		return
	}
	a.runQuick(tr("Reading…"), func() (func(), error) {
		var out [2]diffSource
		for i, s := range srcs {
			b, err := readText(s.fs, s.p)
			if err != nil {
				return nil, err
			}
			out[i] = diffSource{fs: s.fs, path: s.p, title: locDisplay(s.fs, s.p), short: vfs.Base(s.p), data: b, writable: !s.fs.ReadOnly()}
		}
		if out[0].short == out[1].short { // same name: tell them apart by folder
			for i := range out {
				dir := vfs.Base(out[i].fs.Parent(out[i].path))
				out[i].short = dir + "/" + out[i].short
			}
		}
		return func() { a.showDiff(out[0], out[1]) }, nil
	})
}

// readText reads a whole text file for comparing.
func readText(f vfs.FS, p string) ([]byte, error) {
	r, err := f.Open(p)
	if err != nil {
		return nil, err
	}
	defer r.Close()
	b, err := io.ReadAll(io.LimitReader(r, diffLimit+1))
	if err != nil {
		return nil, err
	}
	if len(b) > diffLimit {
		return nil, fmt.Errorf(tr("%s is too large to compare (more than %s)"), vfs.Base(p), humanSize(diffLimit))
	}
	if isBinary(b) {
		return nil, fmt.Errorf(tr("%s is not a text file"), vfs.Base(p))
	}
	return b, nil
}

// showDiff opens the comparison over both panels.
func (a *App) showDiff(left, right diffSource) *diffView {
	v := &diffView{a: a, l: newDiffSide(left), r: newDiffSide(right)}
	f := newDocFrame(a)
	f.owner = v
	v.frame = f
	mono := fyne.TextStyle{Monospace: true}
	v.charW = fyne.MeasureText("M", theme.TextSize(), mono).Width
	v.lineH = fyne.MeasureText("M", theme.TextSize(), mono).Height + 4

	low := func(label string, icon fyne.Resource, fn func()) *widget.Button {
		b := widget.NewButtonWithIcon(label, icon, func() { fn(); f.Unfocus() })
		b.Importance = widget.LowImportance
		return b
	}
	ws := widget.NewCheck(tr("Ignore whitespace"), func(on bool) { v.ignWS = on; v.recompute(); f.Unfocus() })
	header, title := docHeader("",
		low("", theme.MoveUpIcon(), func() { v.jump(-1) }),
		low("", theme.MoveDownIcon(), func() { v.jump(1) }),
		low("", theme.NavigateNextIcon(), func() { v.copyHunk(true) }),
		low("", theme.NavigateBackIcon(), func() { v.copyHunk(false) }),
		low(tr("Save"), theme.DocumentSaveIcon(), v.save),
		ws,
		low("", theme.ViewFullScreenIcon(), func() { f.toggleMaximize() }),
		low("", theme.CancelIcon(), f.Close))
	v.title = title
	names := container.NewGridWithColumns(2, sideLabel(v.l.title), sideLabel(v.r.title))
	v.status = widget.NewLabel("")
	v.status.Truncation = fyne.TextTruncateEllipsis
	v.list = newDocList(v.frame,
		func() int { return len(v.rows) },
		func() fyne.CanvasObject { return newDiffRowW(v) },
		func(i widget.ListItemID, o fyne.CanvasObject) { o.(*diffRowW).set(i) },
	)
	v.list.HideSeparators = true
	v.list.OnSelected = func(i widget.ListItemID) { v.cur = i; v.updateStatus(); f.Unfocus() }
	v.empty = widget.NewLabel("")
	v.empty.Alignment = fyne.TextAlignCenter
	f.SetContent(container.NewBorder(container.NewVBox(header, names), v.status, nil, nil, container.NewStack(v.list, container.NewCenter(v.empty))))
	f.onKey = v.key
	f.onRune = v.rune
	f.shortcuts["Ctrl+S"] = v.save
	f.shortcuts["Alt+Right"] = func() { v.copyHunk(true) }
	f.shortcuts["Alt+Left"] = func() { v.copyHunk(false) }
	f.shortcuts["Alt+Down"] = func() { v.jump(1) }
	f.shortcuts["Alt+Up"] = func() { v.jump(-1) }
	f.shortcuts["Ctrl+I"] = func() { v.review() }
	f.closeIntercept = v.askClose
	v.recompute()
	a.activePanel().other().openDoc(f)
	f.toggleMaximize() // side by side needs the width
	f.focus()
	if len(v.hunks) > 0 {
		v.goRow(v.hunks[0].row0)
	}
	return v
}

func sideLabel(s string) fyne.CanvasObject {
	l := widget.NewLabel(s)
	l.TextStyle.Bold = true
	l.Truncation = fyne.TextTruncateEllipsis
	return l
}

func normWS(lines []string) []string {
	out := make([]string, len(lines))
	for i, l := range lines {
		out[i] = strings.Join(strings.Fields(l), " ")
	}
	return out
}

// recompute diffs the two sides again and rebuilds the rows.
func (v *diffView) recompute() {
	a, b := v.l.lines, v.r.lines
	if v.ignWS {
		a, b = normWS(a), normWS(b)
	}
	ops := diff.Lines(a, b)
	v.rows = v.rows[:0]
	v.hunks = v.hunks[:0]
	v.inline = map[int][2][]diff.Span{}
	for i := 0; i < len(ops); i++ {
		o := ops[i]
		if o.Kind == diff.Equal {
			for k := 0; k < o.A1-o.A0; k++ {
				v.rows = append(v.rows, diffRow{kind: diff.Equal, la: o.A0 + k, lb: o.B0 + k, hunk: -1})
			}
			continue
		}
		h := diffHunk{row0: len(v.rows), a0: o.A0, a1: o.A1, b0: o.B0, b1: o.B1}
		del, ins := o, diff.Op{Kind: diff.Insert, A0: o.A1, A1: o.A1, B0: o.B0, B1: o.B0}
		if o.Kind == diff.Insert {
			del, ins = diff.Op{Kind: diff.Delete, A0: o.A0, A1: o.A0, B0: o.B0, B1: o.B0}, o
		} else if i+1 < len(ops) && ops[i+1].Kind == diff.Insert {
			ins = ops[i+1]
			h.b0, h.b1 = ins.B0, ins.B1
			i++
		}
		nd, ni := del.A1-del.A0, ins.B1-ins.B0
		hi := len(v.hunks)
		for k := 0; k < max(nd, ni); k++ {
			r := diffRow{la: -1, lb: -1, hunk: hi}
			if k < nd {
				r.la = del.A0 + k
			}
			if k < ni {
				r.lb = ins.B0 + k
			}
			switch {
			case r.la >= 0 && r.lb >= 0:
				r.kind, r.pair = diff.Delete, true
			case r.la >= 0:
				r.kind = diff.Delete
			default:
				r.kind = diff.Insert
			}
			v.rows = append(v.rows, r)
		}
		h.row1 = len(v.rows)
		v.hunks = append(v.hunks, h)
	}
	v.cur = min(v.cur, max(0, len(v.rows)-1))
	v.list.Refresh()
	v.empty.SetText("")
	if len(v.hunks) == 0 {
		v.empty.SetText(tr("The files are identical"))
		if v.ignWS {
			v.empty.SetText(tr("The files differ only in whitespace"))
		}
	}
	if len(v.rows) > 0 {
		v.list.Select(v.cur)
	}
	short := func(s diffSource) string {
		if s.short != "" {
			return s.short
		}
		return s.title
	}
	title := short(v.l.diffSource) + "  —  " + short(v.r.diffSource)
	if v.l.dirty || v.r.dirty {
		title = "● " + title
	}
	v.title.SetText(title)
	v.updateStatus()
}

func (v *diffView) curHunk() int {
	if v.cur >= 0 && v.cur < len(v.rows) && v.rows[v.cur].hunk >= 0 {
		return v.rows[v.cur].hunk
	}
	return -1
}

func (v *diffView) updateStatus() {
	added, removed := 0, 0
	for _, h := range v.hunks {
		removed += h.a1 - h.a0
		added += h.b1 - h.b0
	}
	s := fmt.Sprintf(tr("%s   −%d +%d lines"), plural(len(v.hunks), "change"), removed, added)
	if h := v.curHunk(); h >= 0 {
		s = fmt.Sprintf(tr("change %d of %d   ·   "), h+1, len(v.hunks)) + s
	}
	switch {
	case v.l.index != nil:
		s += tr("   ·   S: stage this change   Alt+Right then Ctrl+S: undo it in the file   I: the staged changes   N / P: next / previous   Esc: close")
	case v.r.index != nil:
		s += tr("   ·   U: unstage this change   I: the changes not staged   N / P: next / previous   Esc: close")
	default:
		s += tr("   ·   N / P: next / previous change   Alt+Right / Alt+Left: copy the change to the right / left   Ctrl+S: save   W: whitespace   Esc: close")
	}
	v.status.SetText(s)
}

func (v *diffView) goRow(i int) {
	if len(v.rows) == 0 {
		return
	}
	v.cur = max(0, min(len(v.rows)-1, i))
	v.list.Select(v.cur)
	v.list.ScrollTo(max(0, v.cur-3))
	v.updateStatus()
}

// jump goes to the next (dir 1) or previous (-1) change.
func (v *diffView) jump(dir int) {
	if len(v.hunks) == 0 {
		return
	}
	cur := v.curHunk()
	if dir > 0 {
		for _, h := range v.hunks {
			if h.row0 > v.cur && (cur < 0 || h.row0 >= v.hunks[cur].row1) {
				v.goRow(h.row0)
				return
			}
		}
		return
	}
	for i := len(v.hunks) - 1; i >= 0; i-- {
		h := v.hunks[i]
		if h.row0 < v.cur && i != cur {
			v.goRow(h.row0)
			return
		}
	}
}

// copyHunk replaces the current change on one side with the other side's
// version (toRight: left → right).
func (v *diffView) copyHunk(toRight bool) {
	hi := v.curHunk()
	if hi < 0 {
		v.a.setStatusNote(tr("Put the cursor on a change first (N / P)"))
		return
	}
	h := v.hunks[hi]
	dst, src := v.r, v.l
	d0, d1, s0, s1 := h.b0, h.b1, h.a0, h.a1
	if !toRight {
		dst, src = v.l, v.r
		d0, d1, s0, s1 = h.a0, h.a1, h.b0, h.b1
	}
	if !dst.writable {
		v.a.setStatusNote(tr("That side cannot be changed"))
		return
	}
	repl := append([]string(nil), src.lines[s0:s1]...)
	dst.lines = append(dst.lines[:d0:d0], append(repl, dst.lines[d1:]...)...)
	dst.dirty = true
	row := h.row0
	v.recompute()
	v.goRow(row)
	// on to the next change, like most merge tools
	if hj := v.curHunk(); hj < 0 {
		v.jump(1)
	}
}

func (v *diffView) save() {
	for _, s := range []*diffSide{v.l, v.r} {
		if s.dirty && s.index != nil {
			if err := v.saveIndex(s); err != nil {
				v.a.showError(err)
				return
			}
			continue
		}
		if !s.dirty || s.fs == nil {
			continue
		}
		w, err := s.fs.Create(s.path)
		if err == nil {
			_, err = io.WriteString(w, s.text())
			if cerr := w.Close(); err == nil {
				err = cerr
			}
		}
		if err != nil {
			v.a.showError(err)
			return
		}
		s.dirty = false
	}
	v.recompute()
	v.a.setStatusNote(tr("Saved"))
	v.a.refreshBoth()
}

// askClose asks about unsaved copies before closing.
func (v *diffView) askClose() {
	if !v.l.dirty && !v.r.dirty {
		v.frame.forceClose()
		return
	}
	d := dialog.NewCustomConfirm(tr("Unsaved changes"), tr("Save"), tr("Close without saving"),
		widget.NewLabel(tr("Copied changes are not saved yet.")), func(save bool) {
			if save {
				v.save()
				if v.l.dirty || v.r.dirty {
					return // saving failed
				}
			}
			v.frame.forceClose()
		}, v.a.win)
	showDialog(v.a.win, d)
}

func (v *diffView) key(ev *fyne.KeyEvent) {
	alt := currentModifiers()&fyne.KeyModifierAlt != 0
	switch ev.Name {
	case fyne.KeyEscape, fyne.KeyF3, fyne.KeyF10:
		v.frame.Close()
	case fyne.KeyUp:
		if alt {
			v.jump(-1)
		} else {
			v.goRow(v.cur - 1)
		}
	case fyne.KeyDown:
		if alt {
			v.jump(1)
		} else {
			v.goRow(v.cur + 1)
		}
	case fyne.KeyRight:
		if alt {
			v.copyHunk(true)
		}
	case fyne.KeyLeft:
		if alt {
			v.copyHunk(false)
		}
	case fyne.KeyPageUp:
		v.goRow(v.cur - 30)
	case fyne.KeyPageDown:
		v.goRow(v.cur + 30)
	case fyne.KeyHome:
		v.goRow(0)
	case fyne.KeyEnd:
		v.goRow(len(v.rows) - 1)
	case fyne.KeyF7:
		if currentModifiers()&fyne.KeyModifierShift != 0 {
			v.jump(-1)
		} else {
			v.jump(1)
		}
	}
}

func (v *diffView) rune(r rune) {
	switch r {
	case 'n', 'N', 'т', 'Т':
		v.jump(1)
	case 'p', 'P', 'з', 'З':
		v.jump(-1)
	case 'w', 'W', 'ц', 'Ц':
		v.ignWS = !v.ignWS
		v.recompute()
	case 's', 'S', 'ы', 'Ы':
		if v.l.index != nil {
			v.moveHunkToIndex(false)
		}
	case 'u', 'U', 'г', 'Г':
		if v.r.index != nil {
			v.moveHunkToIndex(true)
		}
	case 'i', 'I', 'ш', 'Ш':
		if v.flip != nil {
			v.flip()
		}
	}
}

// spans returns the changed words of a paired row (cached).
func (v *diffView) spans(i int) [2][]diff.Span {
	if s, ok := v.inline[i]; ok {
		return s
	}
	r := v.rows[i]
	a, b := diff.Inline(v.l.lines[r.la], v.r.lines[r.lb])
	s := [2][]diff.Span{a, b}
	v.inline[i] = s
	return s
}

// ---------------------------------------------------------------- row widget

var (
	diffDelBg  = color.NRGBA{0xe0, 0x4f, 0x5f, 0x30}
	diffInsBg  = color.NRGBA{0x3f, 0xb9, 0x50, 0x30}
	diffDelHi  = color.NRGBA{0xe0, 0x4f, 0x5f, 0x80}
	diffInsHi  = color.NRGBA{0x3f, 0xb9, 0x50, 0x80}
	diffNoLine = color.NRGBA{0x80, 0x80, 0x80, 0x18}
)

type diffRowW struct {
	widget.BaseWidget
	v     *diffView
	index int
	box   *fyne.Container
	size  fyne.Size
}

func newDiffRowW(v *diffView) *diffRowW {
	r := &diffRowW{v: v, box: container.NewWithoutLayout()}
	r.ExtendBaseWidget(r)
	return r
}

type diffRowRenderer struct{ r *diffRowW }

func (d *diffRowRenderer) Layout(s fyne.Size) {
	d.r.size = s
	d.r.box.Resize(s)
	d.r.draw()
}
func (d *diffRowRenderer) MinSize() fyne.Size           { return fyne.NewSize(200, d.r.v.lineH) }
func (d *diffRowRenderer) Refresh()                     { d.r.draw() }
func (d *diffRowRenderer) Objects() []fyne.CanvasObject { return []fyne.CanvasObject{d.r.box} }
func (d *diffRowRenderer) Destroy()                     {}

func (r *diffRowW) CreateRenderer() fyne.WidgetRenderer { return &diffRowRenderer{r} }

func (r *diffRowW) set(i int) {
	r.index = i
	r.draw()
}

// diffTabs turns tabs into spaces; cols maps rune index → column.
func diffTabs(s string) (string, []int) {
	var b strings.Builder
	rs := []rune(s)
	cols := make([]int, len(rs)+1)
	col := 0
	for i, c := range rs {
		cols[i] = col
		if c == '\t' {
			n := 4 - col%4
			b.WriteString(strings.Repeat(" ", n))
			col += n
			continue
		}
		b.WriteRune(c)
		col++
	}
	cols[len(rs)] = col
	return b.String(), cols
}

func (r *diffRowW) draw() {
	v := r.v
	if r.index < 0 || r.index >= len(v.rows) || r.size.Width <= 0 {
		r.box.Objects = nil
		r.box.Refresh()
		return
	}
	row := v.rows[r.index]
	var objs []fyne.CanvasObject
	half := r.size.Width / 2
	numW := v.charW*5 + 6
	fg := theme.Color(theme.ColorNameForeground)
	dim := theme.Color(theme.ColorNameDisabled)
	mono := fyne.TextStyle{Monospace: true}
	ts := theme.TextSize()
	var spans [2][]diff.Span
	if row.pair {
		spans = v.spans(r.index)
	}
	side := func(x float32, lines []string, li int, bg, hi color.Color, sp []diff.Span) {
		if li < 0 {
			rect := canvas.NewRectangle(diffNoLine)
			rect.Move(fyne.NewPos(x, 0))
			rect.Resize(fyne.NewSize(half-1, r.size.Height))
			objs = append(objs, rect)
			return
		}
		if bg != nil {
			rect := canvas.NewRectangle(bg)
			rect.Move(fyne.NewPos(x, 0))
			rect.Resize(fyne.NewSize(half-1, r.size.Height))
			objs = append(objs, rect)
		}
		nc := dim
		if bg != nil { // the disabled grey vanishes on a coloured line
			c := color.NRGBAModel.Convert(fg).(color.NRGBA)
			c.A = 0xb0
			nc = c
		}
		num := canvas.NewText(fmt.Sprintf(tr("%5d"), li+1), nc)
		num.TextStyle, num.TextSize = mono, ts
		num.Move(fyne.NewPos(x+2, 2))
		objs = append(objs, num)
		text, cols := diffTabs(lines[li])
		maxCols := int((half - numW - 8) / v.charW)
		tx := x + numW + 4
		for _, s := range sp {
			c0, c1 := cols[min(s.From, len(cols)-1)], cols[min(s.To, len(cols)-1)]
			if c0 >= maxCols {
				continue
			}
			c1 = min(c1, maxCols)
			hr := canvas.NewRectangle(hi)
			hr.Move(fyne.NewPos(tx+float32(c0)*v.charW, 1))
			hr.Resize(fyne.NewSize(float32(c1-c0)*v.charW, r.size.Height-2))
			objs = append(objs, hr)
		}
		rs := []rune(text)
		if maxCols > 1 && len(rs) > maxCols {
			text = string(rs[:maxCols-1]) + "…"
		}
		t := canvas.NewText(text, fg)
		t.TextStyle, t.TextSize = mono, ts
		t.Move(fyne.NewPos(tx, 2))
		objs = append(objs, t)
	}
	var lbg, rbg color.Color
	switch {
	case row.pair:
		lbg, rbg = diffDelBg, diffInsBg
	case row.kind == diff.Delete:
		lbg = diffDelBg
	case row.kind == diff.Insert:
		rbg = diffInsBg
	}
	side(0, v.l.lines, row.la, lbg, diffDelHi, spans[0])
	side(half+1, v.r.lines, row.lb, rbg, diffInsHi, spans[1])
	sep := canvas.NewRectangle(theme.Color(theme.ColorNameSeparator))
	sep.Move(fyne.NewPos(half-1, 0))
	sep.Resize(fyne.NewSize(2, r.size.Height))
	objs = append(objs, sep)
	r.box.Objects = objs
	r.box.Refresh()
}

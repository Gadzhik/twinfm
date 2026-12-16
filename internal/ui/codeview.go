package ui

import (
	"image/color"
	"sort"
	"strconv"
	"strings"
	"unicode"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/canvas"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"
	"github.com/alecthomas/chroma/v2"
	"github.com/alecthomas/chroma/v2/lexers"
	"github.com/alecthomas/chroma/v2/styles"
)

// ---------------------------------------------------------------- highlighting

const (
	tabWidth        = 4
	highlightLimit  = 2 << 20 // larger files are shown without colours
	maxLineForColor = 4000    // minified one-liners are not tokenized
)

type span struct {
	s, e int // rune columns, end exclusive
	c    color.Color
	bold bool
}

type codeLine struct {
	text  []rune // tabs already expanded
	spans []span // coloured parts; the rest uses the default colour
}

func isDarkTheme() bool {
	c := theme.Color(theme.ColorNameBackground)
	r, g, b, _ := c.RGBA()
	return (r+g+b)/3 < 0x8000
}

// plainLines splits text into lines with expanded tabs.
func plainLines(text string) []codeLine {
	text = strings.ToValidUTF8(text, "�")
	text = strings.ReplaceAll(text, "\r\n", "\n")
	parts := strings.Split(text, "\n")
	if len(parts) > 1 && parts[len(parts)-1] == "" {
		parts = parts[:len(parts)-1]
	}
	out := make([]codeLine, len(parts))
	for i, p := range parts {
		out[i].text = expandTabs([]rune(p))
	}
	return out
}

func expandTabs(r []rune) []rune {
	if !containsRune(r, '\t') {
		return r
	}
	out := make([]rune, 0, len(r)+8)
	for _, c := range r {
		if c == '\t' {
			n := tabWidth - len(out)%tabWidth
			for i := 0; i < n; i++ {
				out = append(out, ' ')
			}
			continue
		}
		out = append(out, c)
	}
	return out
}

func containsRune(r []rune, x rune) bool {
	for _, c := range r {
		if c == x {
			return true
		}
	}
	return false
}

// highlight tokenizes text with chroma; it returns the lines and the
// language name ("" when shown as plain text).
func highlight(name, text string) ([]codeLine, string) {
	if len(text) > highlightLimit {
		return plainLines(text), ""
	}
	lexer := lexers.Match(name)
	if lexer == nil {
		lexer = lexers.Analyse(text)
	}
	if lexer == nil {
		return plainLines(text), ""
	}
	lang := lexer.Config().Name
	if lang == "plaintext" || lang == "Plaintext" {
		return plainLines(text), ""
	}
	lexer = chroma.Coalesce(lexer)
	text = strings.ToValidUTF8(strings.ReplaceAll(text, "\r\n", "\n"), "�")
	it, err := lexer.Tokenise(nil, text)
	if err != nil {
		return plainLines(text), ""
	}
	styleName := "github"
	if isDarkTheme() {
		styleName = "github-dark"
	}
	style := styles.Get(styleName)
	var lines []codeLine
	cur := codeLine{}
	for tok := it(); tok != chroma.EOF; tok = it() {
		entry := style.Get(tok.Type)
		var col color.Color
		if entry.Colour.IsSet() {
			col = color.NRGBA{R: entry.Colour.Red(), G: entry.Colour.Green(), B: entry.Colour.Blue(), A: 0xff}
		}
		bold := entry.Bold == chroma.Yes
		for i, piece := range strings.Split(tok.Value, "\n") {
			if i > 0 {
				lines = append(lines, cur)
				cur = codeLine{}
			}
			if piece == "" {
				continue
			}
			start := len(cur.text)
			for _, c := range piece {
				if c == '\t' {
					n := tabWidth - len(cur.text)%tabWidth
					for k := 0; k < n; k++ {
						cur.text = append(cur.text, ' ')
					}
					continue
				}
				cur.text = append(cur.text, c)
			}
			if (col != nil || bold) && len(cur.text) <= maxLineForColor {
				cur.spans = append(cur.spans, span{s: start, e: len(cur.text), c: col, bold: bold})
			}
		}
	}
	if len(cur.text) > 0 || len(cur.spans) > 0 {
		lines = append(lines, cur)
	}
	return lines, lang
}

// ---------------------------------------------------------------- view

type vrow struct{ line, s, e int }

type textMatch struct{ line, s, e int }

// codeView is a virtualized, read-only text view with line numbers, syntax
// colours, soft wrap and search highlighting.
type codeView struct {
	widget.BaseWidget
	list     *widget.List
	hbar     *widget.Slider
	box      *fyne.Container
	lines    []codeLine
	rows     []vrow
	wrap     bool
	numbers  bool
	cols     int
	xoff     int // horizontal scroll in columns (no-wrap mode)
	maxLen   int
	charW    float32
	lineH    float32
	textSize float32
	gap      float32 // extra space between lines (line spacing)
	want     float32 // the text size asked for
	gutter   float32
	matches  []textMatch
	byLine   map[int][]int
	cur      int
	onStatus func()
	onTap    func() // a click on the text (the viewer takes the keyboard back)
}

func newCodeView() *codeView {
	cv := &codeView{wrap: true, numbers: true, cur: -1}
	cv.textSize = theme.TextSize()
	sz := fyne.MeasureText("M", cv.textSize, fyne.TextStyle{Monospace: true})
	cv.charW = sz.Width
	cv.lineH = sz.Height + 2
	cv.list = widget.NewList(func() int { return len(cv.rows) },
		func() fyne.CanvasObject { return newCodeRow(cv) },
		func(id widget.ListItemID, o fyne.CanvasObject) { o.(*codeRow).set(id) })
	cv.list.HideSeparators = true
	cv.hbar = widget.NewSlider(0, 1)
	cv.hbar.OnChanged = func(v float64) {
		if int(v) != cv.xoff {
			cv.xoff = int(v)
			cv.list.Refresh()
		}
	}
	cv.hbar.Hide()
	cv.box = container.NewBorder(nil, cv.hbar, nil, nil, cv.list)
	cv.ExtendBaseWidget(cv)
	return cv
}

func (cv *codeView) CreateRenderer() fyne.WidgetRenderer {
	return widget.NewSimpleRenderer(cv.box)
}

// SetLineGap sets the extra space between lines.
func (cv *codeView) SetLineGap(g float32) {
	if g == cv.gap {
		return
	}
	cv.gap = g
	cv.textSize = 0 // measure anew
	cv.SetTextSize(cv.sizeWanted())
}

func (cv *codeView) sizeWanted() float32 {
	if cv.want > 0 {
		return cv.want
	}
	return theme.TextSize()
}

// SetTextSize changes the text's size, keeping the place.
func (cv *codeView) SetTextSize(s float32) {
	cv.want = s
	if s == cv.textSize {
		return
	}
	cv.textSize = s
	sz := fyne.MeasureText("M", s, fyne.TextStyle{Monospace: true})
	cv.charW, cv.lineH = sz.Width, sz.Height+2+cv.gap
	if cv.numbers {
		cv.gutter = float32(len(strconv.Itoa(max(1, len(cv.lines))))+1)*cv.charW + 6
	}
	cv.cols = -1 // wrap anew
	cv.relayout(false)
	cv.list.Refresh()
}

// SetLines replaces the content and resets search and scrolling.
func (cv *codeView) SetLines(lines []codeLine) {
	cv.lines = lines
	cv.maxLen = 0
	for _, l := range lines {
		cv.maxLen = max(cv.maxLen, len(l.text))
	}
	cv.gutter = 0
	if cv.numbers {
		cv.gutter = float32(len(strconv.Itoa(max(1, len(lines))))+1)*cv.charW + 6
	}
	cv.xoff = 0
	cv.matches, cv.byLine, cv.cur = nil, nil, -1
	cv.relayout(true)
	cv.list.ScrollToTop()
}

// SetText shows text, highlighted for the given file name.
func (cv *codeView) SetText(name, text string, colour bool) string {
	var lines []codeLine
	lang := ""
	if colour {
		lines, lang = highlight(name, text)
	} else {
		lines = plainLines(text)
	}
	cv.SetLines(lines)
	return lang
}

func (cv *codeView) Resize(s fyne.Size) {
	cv.BaseWidget.Resize(s)
	cv.box.Resize(s)
	cv.relayout(false)
}

func (cv *codeView) visibleCols() int {
	w := cv.list.Size().Width
	if w <= 0 {
		w = cv.Size().Width
	}
	return max(20, int((w-cv.gutter-theme.Padding()*2-12)/cv.charW))
}

// relayout recomputes visual rows (soft wrap) and the horizontal bar.
func (cv *codeView) relayout(force bool) {
	cols := cv.visibleCols()
	if !force && cols == cv.cols {
		return
	}
	topLine := -1
	if !force && len(cv.rows) > 0 {
		if i := int(cv.list.GetScrollOffset() / cv.pitch()); i >= 0 && i < len(cv.rows) {
			topLine = cv.rows[i].line
		}
	}
	cv.cols = cols
	cv.rows = cv.rows[:0]
	for i, l := range cv.lines {
		n := len(l.text)
		if !cv.wrap || n <= cols {
			cv.rows = append(cv.rows, vrow{i, 0, n})
			continue
		}
		for s := 0; s < n; s += cols {
			cv.rows = append(cv.rows, vrow{i, s, min(n, s+cols)})
		}
	}
	if !cv.wrap && cv.maxLen > cols {
		cv.hbar.Max = float64(cv.maxLen - cols + 4)
		cv.hbar.Show()
	} else {
		cv.xoff = 0
		cv.hbar.Hide()
	}
	cv.list.Refresh()
	if topLine >= 0 {
		cv.scrollToLine(topLine, 0)
	}
}

func (cv *codeView) SetWrap(on bool) {
	cv.wrap = on
	cv.relayout(true)
}

// rowFor returns the visual row showing column col of line.
func (cv *codeView) rowFor(line, col int) int {
	i := sort.Search(len(cv.rows), func(i int) bool { return cv.rows[i].line >= line })
	for j := i; j < len(cv.rows) && cv.rows[j].line == line; j++ {
		if col < cv.rows[j].e || j+1 == len(cv.rows) || cv.rows[j+1].line != line {
			return j
		}
	}
	return min(i, max(0, len(cv.rows)-1))
}

// pitch is the distance between rows of the list: widget.List puts
// theme padding between items, so it is more than lineH.
func (cv *codeView) pitch() float32 {
	return cv.lineH + cv.list.Theme().Size(theme.SizeNamePadding)
}

func (cv *codeView) scrollToLine(line, col int) {
	if len(cv.rows) == 0 {
		return
	}
	// put the row in the upper third instead of at the very edge
	r := cv.rowFor(line, col)
	top := cv.list.GetScrollOffset()
	y := float32(r) * cv.pitch()
	if h := cv.list.Size().Height; h > 0 && (y < top || y > top+h-cv.lineH*2) {
		cv.list.ScrollToOffset(max(0, y-h/3))
	} else if h <= 0 {
		cv.list.ScrollTo(r)
	}
	if !cv.wrap {
		cols := cv.visibleCols()
		if col < cv.xoff || col >= cv.xoff+cols-4 {
			cv.xoff = max(0, col-cols/3)
			cv.hbar.SetValue(float64(cv.xoff))
			cv.list.Refresh()
		}
	}
}

// Scroll moves the view by lines (negative = up).
func (cv *codeView) Scroll(lines int) {
	cv.list.ScrollToOffset(max(0, cv.list.GetScrollOffset()+float32(lines)*cv.pitch()))
}

func (cv *codeView) Page(dir int) {
	h := cv.list.Size().Height - cv.lineH*2
	cv.list.ScrollToOffset(max(0, cv.list.GetScrollOffset()+float32(dir)*h))
}

func (cv *codeView) ScrollH(cols int) {
	if cv.wrap || !cv.hbar.Visible() {
		return
	}
	cv.xoff = max(0, min(int(cv.hbar.Max), cv.xoff+cols))
	cv.hbar.SetValue(float64(cv.xoff))
	cv.list.Refresh()
}

func (cv *codeView) Home() { cv.list.ScrollToTop() }
func (cv *codeView) End()  { cv.list.ScrollToBottom() }

// ---------------------------------------------------------------- search

// Find highlights all matches of q and returns their number.
func (cv *codeView) Find(q string, icase bool) int {
	cv.matches, cv.byLine, cv.cur = nil, map[int][]int{}, -1
	needle := []rune(q)
	if len(needle) == 0 {
		cv.list.Refresh()
		return 0
	}
	if icase {
		for i, c := range needle {
			needle[i] = unicode.ToLower(c)
		}
	}
	for li, l := range cv.lines {
		t := l.text
		for s := 0; s+len(needle) <= len(t); s++ {
			ok := true
			for k, c := range needle {
				r := t[s+k]
				if icase {
					r = unicode.ToLower(r)
				}
				if r != c {
					ok = false
					break
				}
			}
			if ok {
				cv.byLine[li] = append(cv.byLine[li], len(cv.matches))
				cv.matches = append(cv.matches, textMatch{li, s, s + len(needle)})
				s += len(needle) - 1
			}
		}
	}
	cv.list.Refresh()
	return len(cv.matches)
}

// Next moves to the next (dir=1) or previous (dir=-1) match, starting from
// the top of the visible area when nothing was selected yet.
func (cv *codeView) Next(dir int) {
	if len(cv.matches) == 0 {
		return
	}
	if cv.cur < 0 {
		top := 0
		if i := int(cv.list.GetScrollOffset() / cv.pitch()); i >= 0 && i < len(cv.rows) {
			top = cv.rows[i].line
		}
		cv.cur = sort.Search(len(cv.matches), func(i int) bool { return cv.matches[i].line >= top })
		if dir < 0 {
			cv.cur--
		}
	} else {
		cv.cur += dir
	}
	cv.cur = (cv.cur%len(cv.matches) + len(cv.matches)) % len(cv.matches)
	m := cv.matches[cv.cur]
	cv.scrollToLine(m.line, m.s)
	cv.list.Refresh()
}

func (cv *codeView) MatchInfo() (cur, total int) { return cv.cur + 1, len(cv.matches) }

// ---------------------------------------------------------------- row widget

type codeRow struct {
	widget.BaseWidget
	cv  *codeView
	box *fyne.Container
}

func newCodeRow(cv *codeView) *codeRow {
	r := &codeRow{cv: cv, box: container.NewWithoutLayout()}
	r.ExtendBaseWidget(r)
	return r
}

func (r *codeRow) CreateRenderer() fyne.WidgetRenderer { return widget.NewSimpleRenderer(r.box) }
func (r *codeRow) MinSize() fyne.Size                  { return fyne.NewSize(10, r.cv.lineH) }

// Tapped keeps clicks from focusing the list, so viewer keys keep working.
func (r *codeRow) Tapped(*fyne.PointEvent) {
	if r.cv.onTap != nil {
		r.cv.onTap()
	}
}

func (r *codeRow) set(id int) {
	cv := r.cv
	if id >= len(cv.rows) {
		r.box.Objects = nil
		r.box.Refresh()
		return
	}
	row := cv.rows[id]
	line := cv.lines[row.line]
	var objs []fyne.CanvasObject
	fg := theme.Color(theme.ColorNameForeground)
	style := fyne.TextStyle{Monospace: true}
	from, to := row.s, row.e
	if !cv.wrap {
		from = max(row.s, cv.xoff)
		to = min(row.e, cv.xoff+cv.cols+2)
	}
	x0 := cv.gutter
	colX := func(c int) float32 { return x0 + float32(c-from)*cv.charW }

	// search highlights
	for _, mi := range cv.byLine[row.line] {
		m := cv.matches[mi]
		s, e := max(m.s, from), min(m.e, to)
		if s >= e {
			continue
		}
		c := color.NRGBA{R: 0xff, G: 0xd5, B: 0x4f, A: 0x70}
		if mi == cv.cur {
			c = color.NRGBA{R: 0xff, G: 0x8c, B: 0x00, A: 0xd0}
		}
		rect := canvas.NewRectangle(c)
		rect.Move(fyne.NewPos(colX(s), 0))
		rect.Resize(fyne.NewSize(float32(e-s)*cv.charW, cv.lineH))
		objs = append(objs, rect)
	}
	// line number on the first visual row of a line
	if cv.numbers && row.s == 0 {
		n := canvas.NewText(strconv.Itoa(row.line+1), theme.Color(theme.ColorNameDisabled))
		n.TextStyle = style
		n.TextSize = cv.textSize
		n.Alignment = fyne.TextAlignTrailing
		n.Move(fyne.NewPos(0, 1+cv.gap/2))
		n.Resize(fyne.NewSize(cv.gutter-8, cv.lineH))
		objs = append(objs, n)
	}
	// text runs
	add := func(s, e int, c color.Color, bold bool) {
		s, e = max(s, from), min(e, to)
		if s >= e {
			return
		}
		if c == nil {
			c = fg
		}
		t := canvas.NewText(string(line.text[s:e]), c)
		t.TextStyle = fyne.TextStyle{Monospace: true, Bold: bold}
		t.TextSize = cv.textSize
		t.Move(fyne.NewPos(colX(s), 1+cv.gap/2))
		objs = append(objs, t)
	}
	pos := from
	for _, sp := range line.spans {
		if sp.e <= from || sp.s >= to {
			continue
		}
		if sp.s > pos {
			add(pos, sp.s, nil, false)
		}
		add(max(sp.s, pos), sp.e, sp.c, sp.bold)
		pos = max(pos, sp.e)
	}
	if pos < to {
		add(pos, to, nil, false)
	}
	r.box.Objects = objs
	r.box.Refresh()
}

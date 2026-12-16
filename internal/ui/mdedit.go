package ui

import (
	"fmt"
	"io"
	"strings"
	"time"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"

	"twinfm/internal/vfs"
)

// editEntry is a multi-line Entry whose window shortcuts (Ctrl+S, Ctrl+B…)
// still work while it has focus: the plain Entry swallows all shortcuts.
type editEntry struct {
	widget.Entry
	shortcuts map[string]func()
	onEsc     func()
	onF11     func()
}

func newEditEntry() *editEntry {
	e := &editEntry{shortcuts: map[string]func(){}}
	e.MultiLine = true
	e.Wrapping = fyne.TextWrapWord
	e.ExtendBaseWidget(e)
	return e
}

func (e *editEntry) TypedShortcut(s fyne.Shortcut) {
	key := shortcutKey(s)
	if f, ok := e.shortcuts[key]; ok {
		f()
		return
	}
	// The plain Entry has no document start/end keys.
	switch key {
	case "Ctrl+Home", "Ctrl+End":
		e.Entry.TypedKey(&fyne.KeyEvent{Name: fyne.KeyLeft}) // drop the selection
		if key == "Ctrl+Home" {
			e.setOffset(0)
		} else {
			e.setOffset(len([]rune(e.Text)))
		}
		return
	}
	e.Entry.TypedShortcut(s)
}

// on registers a shortcut on the entry and on its frame.
func (e *editEntry) on(f *docFrame, key string, fn func()) {
	key = normalizeKey(key)
	e.shortcuts[key] = fn
	f.shortcuts[key] = fn
}

// TypedKey adds Escape (close) and F11 (maximize) to the plain Entry keys.
func (e *editEntry) TypedKey(ev *fyne.KeyEvent) {
	switch ev.Name {
	case fyne.KeyEscape:
		if e.onEsc != nil {
			e.onEsc()
			return
		}
	case fyne.KeyF11:
		if e.onF11 != nil {
			e.onF11()
			return
		}
	}
	e.Entry.TypedKey(ev)
}

// offset returns the cursor position as a rune offset in Text.
func (e *editEntry) offset() int { return e.CursorTextOffset() }

// setOffset moves the cursor to a rune offset. Entry rows are visual
// (wrapped) rows, so the row is found by binary search through
// CursorTextOffset, which knows the wrapping.
func (e *editEntry) setOffset(off int) {
	n := len([]rune(e.Text))
	off = max(0, min(off, n))
	posOf := func(row int) int {
		e.CursorRow, e.CursorColumn = row, 0
		return e.CursorTextOffset()
	}
	lo, hi := 0, strings.Count(e.Text, "\n")+n/2+1
	for lo < hi { // largest row whose start <= off
		mid := (lo + hi + 1) / 2
		if p := posOf(mid); p <= off && p >= 0 && (mid == 0 || p > posOf(mid-1)) {
			lo = mid
		} else {
			hi = mid - 1
		}
	}
	start := posOf(lo)
	e.CursorRow, e.CursorColumn = lo, off-start
	e.Refresh()
}

// selection returns the selected range [s, e) in runes (s == e if none).
func (e *editEntry) selection() (int, int) {
	cur := e.offset()
	sel := []rune(e.SelectedText())
	if len(sel) == 0 {
		return cur, cur
	}
	text := []rune(e.Text)
	// the cursor is at one end of the selection; find which
	if cur >= len(sel) && string(text[cur-len(sel):cur]) == string(sel) {
		return cur - len(sel), cur
	}
	return cur, min(len(text), cur+len(sel))
}

// replace swaps runes [s, e) for repl and puts the cursor at cursorAt
// (an offset inside the new text, relative to s).
func (e *editEntry) replace(s, end int, repl string, cursorAt int) {
	text := []rune(e.Text)
	nt := string(text[:s]) + repl + string(text[end:])
	e.SetText(nt) // fires OnChanged
	e.setOffset(s + cursorAt)
}

// wrapSel surrounds the selection with pre/post, or inserts them around the
// cursor; applying it again to wrapped text removes the markers.
func (e *editEntry) wrapSel(pre, post, placeholder string) {
	s, end := e.selection()
	text := []rune(e.Text)
	sel := string(text[s:end])
	if s >= len([]rune(pre)) && end+len([]rune(post)) <= len(text) &&
		string(text[s-len([]rune(pre)):s]) == pre && string(text[end:end+len([]rune(post))]) == post {
		e.replace(s-len([]rune(pre)), end+len([]rune(post)), sel, len([]rune(sel)))
		return
	}
	if sel == "" {
		sel = placeholder
	}
	e.replace(s, end, pre+sel+post, len([]rune(pre+sel)))
}

// linePrefix toggles a prefix ("# ", "- ", "> "…) on every selected line.
func (e *editEntry) linePrefix(prefix string, exclusive []string) {
	s, end := e.selection()
	text := []rune(e.Text)
	ls := s
	for ls > 0 && text[ls-1] != '\n' {
		ls--
	}
	le := end
	for le < len(text) && text[le] != '\n' {
		le++
	}
	lines := strings.Split(string(text[ls:le]), "\n")
	allHave := true
	for _, l := range lines {
		if !strings.HasPrefix(l, prefix) {
			allHave = false
		}
	}
	for i, l := range lines {
		if allHave {
			lines[i] = strings.TrimPrefix(l, prefix)
			continue
		}
		for _, x := range exclusive {
			if strings.HasPrefix(l, x) {
				l = strings.TrimPrefix(l, x)
				break
			}
		}
		lines[i] = prefix + l
	}
	repl := strings.Join(lines, "\n")
	e.replace(ls, le, repl, len([]rune(repl)))
}

// insertBlock inserts text on its own line(s) at the cursor.
func (e *editEntry) insertBlock(block string, cursorAt int) {
	s, end := e.selection()
	text := []rune(e.Text)
	pre := ""
	if s > 0 && text[s-1] != '\n' {
		pre = "\n\n"
	}
	e.replace(s, end, pre+block, len([]rune(pre))+cursorAt)
}

// ---------------------------------------------------------------- MD editor window

var headingPrefixes = []string{"###### ", "##### ", "#### ", "### ", "## ", "# "}

// showMDEditor opens a Markdown document for editing in the active panel,
// with a live rendered preview in the other panel ("Split" mode). "Edit"
// gives the other panel back to the file list, "Read" shows only the
// rendered text in the editor's panel.
func (a *App) showMDEditor(f vfs.FS, p string, text string) {
	w := newDocFrame(a)  // editor (active panel)
	pv := newDocFrame(a) // preview (other panel, split mode)
	ed := newEditEntry()
	ed.SetText(text)
	saved := text
	name := vfs.Base(p)
	preview := newMDView(f, f.Parent(p))
	preview.onLink = func(target string) {
		lp := preview.resolveLink(target)
		if e, err := f.Stat(lp); err == nil && !e.IsDir {
			a.openViewer(f, lp, e)
		}
	}
	preview.SetText(text, false)
	status := widget.NewLabel("")
	status.Truncation = fyne.TextTruncateEllipsis
	words := func() string {
		return fmt.Sprintf(tr("%d words · %d lines"), len(strings.Fields(ed.Text)), strings.Count(ed.Text, "\n")+1)
	}
	status.SetText(locDisplay(f, p) + "   " + words())

	closeBtn := widget.NewButtonWithIcon("", theme.CancelIcon(), w.Close)
	maxBtn := widget.NewButtonWithIcon("", theme.ViewFullScreenIcon(), w.toggleMaximize)
	saveBtn := widget.NewButtonWithIcon(tr("Save"), theme.DocumentSaveIcon(), nil)
	for _, b := range []*widget.Button{closeBtn, maxBtn} {
		b.Importance = widget.LowImportance
	}
	zoom := a.newZoomable()
	header, title := docHeader(tr("Edit — ")+name, append(zoom.buttons(), saveBtn, maxBtn, closeBtn)...)
	edBox, previewBox := zoom.wrap(ed), zoom.wrap(preview.scroll)
	preview.onRendered = zoom.refresh
	setDirty := func() {
		if ed.Text != saved {
			title.SetText(tr("Edit — ") + name + " *")
		} else {
			title.SetText(tr("Edit — ") + name)
		}
	}

	// live preview, debounced; it scrolls along with the cursor
	var timer *time.Timer
	syncScroll := func() {
		if lines := strings.Count(ed.Text, "\n"); lines > 0 {
			preview.ScrollToRatio(float32(ed.CursorRow) / float32(lines))
		}
	}
	ed.OnChanged = func(string) {
		setDirty()
		if timer != nil {
			timer.Stop()
		}
		timer = time.AfterFunc(250*time.Millisecond, func() {
			uiDo(func() {
				preview.SetText(ed.Text, true)
				syncScroll()
				status.SetText(locDisplay(f, p) + "   " + words())
			})
		})
	}
	ed.OnCursorChanged = syncScroll

	save := func() {
		wr, err := f.Create(p)
		if err == nil {
			_, err = io.WriteString(wr, ed.Text)
			if cerr := wr.Close(); err == nil {
				err = cerr
			}
		}
		if err != nil {
			showErrorIn(a.win, err, func() { w.focus() })
			return
		}
		saved = ed.Text
		setDirty()
		status.SetText(tr("Saved: ") + locDisplay(f, p) + "   " + words())
		a.refreshBoth()
	}
	saveBtn.OnTapped = save

	// preview frame for the other panel
	pvClose := widget.NewButtonWithIcon("", theme.CancelIcon(), nil)
	pvClose.Importance = widget.LowImportance
	pvHeader, _ := docHeader(tr("Preview — ")+name, pvClose)
	pvHolder := container.NewStack()
	pv.SetContent(container.NewBorder(pvHeader, nil, nil, nil, pvHolder))

	// modes
	body := container.NewStack()
	var modeBtns []*widget.Button
	mode := ""
	var setMode func(m string)
	setMode = func(m string) {
		if w.closed {
			return
		}
		mode = m
		pvHolder.Objects = nil
		body.Objects = nil
		switch m {
		case "edit":
			body.Objects = []fyne.CanvasObject{edBox}
			if pv.panel != nil && !pv.closed {
				pv.forceClose()
			}
		case "read":
			if pv.panel != nil && !pv.closed {
				pv.forceClose()
			}
			preview.SetText(ed.Text, true)
			body.Objects = []fyne.CanvasObject{previewBox}
		default: // split
			body.Objects = []fyne.CanvasObject{edBox}
			pvHolder.Objects = []fyne.CanvasObject{previewBox}
			if w.panel != nil && (pv.closed || pv.panel == nil) {
				pv.from = w.panel
				w.panel.other().openDoc(pv)
			}
		}
		pvHolder.Refresh()
		body.Refresh()
		for i, b := range modeBtns {
			if []string{"edit", "split", "read"}[i] == m {
				b.Importance = widget.HighImportance
			} else {
				b.Importance = widget.MediumImportance
			}
			b.Refresh()
		}
		if m == "read" {
			w.focusObj = nil
		} else {
			w.focusObj = ed
		}
		w.focus()
		a.cfg.MDMode = m
	}
	pvClose.OnTapped = func() { setMode("edit") }
	pv.onClosed = func() {
		if !w.closed && mode == "split" {
			// the preview panel was taken over (quick view, another file): keep editing
			mode = "edit"
			for i, b := range modeBtns {
				b.Importance = map[bool]widget.Importance{true: widget.HighImportance, false: widget.MediumImportance}[i == 0]
				b.Refresh()
			}
		}
	}
	modeBtns = []*widget.Button{
		widget.NewButtonWithIcon(tr("Edit"), theme.DocumentCreateIcon(), func() { setMode("edit") }),
		widget.NewButtonWithIcon(tr("Split"), theme.ViewRestoreIcon(), func() { setMode("split") }),
		widget.NewButtonWithIcon(tr("Read"), theme.VisibilityIcon(), func() { setMode("read") }),
	}

	// formatting
	tool := func(icon fyne.Resource, label string, fn func()) *widget.Button {
		b := widget.NewButton(label, func() {
			if mode == "read" {
				setMode("split")
			}
			fn()
			w.focus()
		})
		if icon != nil {
			b.SetIcon(icon)
		}
		b.Importance = widget.LowImportance
		return b
	}
	bold := func() { ed.wrapSel("**", "**", "bold") }
	italic := func() { ed.wrapSel("*", "*", "italic") }
	code := func() { ed.wrapSel("`", "`", "code") }
	link := func() {
		s, e := ed.selection()
		sel := string([]rune(ed.Text)[s:e])
		if sel == "" {
			sel = "text"
		}
		ed.replace(s, e, "["+sel+"](https://)", len([]rune("["+sel+"](https://")))
	}
	heading := func() {
		// cycle: none -> # -> ## -> ### -> none
		s, _ := ed.selection()
		text := []rune(ed.Text)
		ls := s
		for ls > 0 && text[ls-1] != '\n' {
			ls--
		}
		line := string(text[ls:])
		if i := strings.IndexRune(line, '\n'); i >= 0 {
			line = line[:i]
		}
		next := "# "
		switch {
		case strings.HasPrefix(line, "### "):
			next = ""
		case strings.HasPrefix(line, "## "):
			next = "### "
		case strings.HasPrefix(line, "# "):
			next = "## "
		}
		stripped := line
		for _, h := range headingPrefixes {
			if strings.HasPrefix(stripped, h) {
				stripped = strings.TrimPrefix(stripped, h)
				break
			}
		}
		repl := next + stripped
		ed.replace(ls, ls+len([]rune(line)), repl, len([]rune(repl)))
	}
	bullets := func() { ed.linePrefix("- ", []string{"- [ ] ", "- [x] ", "1. ", "* "}) }
	numbers := func() { ed.linePrefix("1. ", []string{"- [ ] ", "- [x] ", "- ", "* "}) }
	tasks := func() { ed.linePrefix("- [ ] ", []string{"- [x] ", "- ", "1. ", "* "}) }
	quote := func() { ed.linePrefix("> ", nil) }
	codeBlock := func() {
		s, e := ed.selection()
		sel := string([]rune(ed.Text)[s:e])
		ed.replace(s, e, "```\n"+sel+"\n```\n", len([]rune("```\n"+sel)))
	}
	table := func() {
		ed.insertBlock("| Column 1 | Column 2 |\n| -------- | -------- |\n| Cell     | Cell     |\n", 2)
	}
	rule := func() { ed.insertBlock("\n---\n", 5) }

	toolbar := container.NewHBox(
		tool(nil, "B", bold), tool(nil, "I", italic), tool(nil, "H", heading),
		tool(nil, "`", code), tool(nil, "```", codeBlock), tool(nil, tr("Link"), link),
		tool(theme.ListIcon(), "", bullets), tool(nil, "1.", numbers),
		tool(theme.CheckButtonCheckedIcon(), "", tasks), tool(nil, "❝", quote),
		tool(theme.GridIcon(), "", table), tool(nil, "—", rule),
	)
	help := widget.NewButtonWithIcon("", theme.HelpIcon(), func() {
		message(a.win, tr("Markdown editor"), tr("Modes: Ctrl+1 edit · Ctrl+2 split (preview in the other panel) · Ctrl+3 read\n")+
			tr("Ctrl+B bold · Ctrl+I italic · Ctrl+E code · Ctrl+K link · Ctrl+H heading (cycles #, ##, ###)\n")+
			tr("Ctrl+Shift+8 bullets · Ctrl+Shift+7 numbers · Ctrl+Shift+X tasks · Ctrl+Shift+Q quote · Ctrl+Shift+K code block\n")+
			tr("Ctrl+S save · Esc close · F11 maximize · Tab (in reading mode) switch panel\n")+
			tr("Ctrl+= / Ctrl+- text size, Ctrl+Alt+= / Ctrl+Alt+- line spacing, Ctrl+0 both as usual\n\n")+
			tr("The preview follows the cursor. Relative links open other documents."), w.focus)
	})
	help.Importance = widget.LowImportance
	modeRow := container.NewBorder(nil, nil, container.NewHBox(modeBtns[0], modeBtns[1], modeBtns[2]), help)
	top := container.NewVBox(header, modeRow, container.NewHScroll(toolbar))

	for k, fn := range map[string]func(){
		"Ctrl+S": save, "Ctrl+B": bold, "Ctrl+I": italic, "Ctrl+E": code, "Ctrl+K": link, "Ctrl+H": heading,
		"Ctrl+Shift+8": bullets, "Ctrl+Shift+7": numbers, "Ctrl+Shift+X": tasks, "Ctrl+Shift+Q": quote,
		"Ctrl+Shift+K": codeBlock,
		"Ctrl+1":       func() { setMode("edit") }, "Ctrl+2": func() { setMode("split") }, "Ctrl+3": func() { setMode("read") },
	} {
		ed.on(w, k, fn)
	}
	zoom.keys(func(k string, fn func()) { ed.on(w, k, fn) })
	ed.onEsc = w.Close
	ed.onF11 = w.toggleMaximize
	scrollKeys := func(ev *fyne.KeyEvent) bool {
		switch ev.Name {
		case fyne.KeyDown:
			preview.Scroll(40)
		case fyne.KeyUp:
			preview.Scroll(-40)
		case fyne.KeyPageDown, fyne.KeySpace:
			preview.Page(1)
		case fyne.KeyPageUp:
			preview.Page(-1)
		case fyne.KeyHome:
			preview.ScrollToRatio(0)
		case fyne.KeyEnd:
			preview.ScrollToRatio(1)
		default:
			return false
		}
		return true
	}
	// reading mode: the frame has the keyboard
	w.onKey = func(ev *fyne.KeyEvent) {
		if scrollKeys(ev) {
			return
		}
		switch ev.Name {
		case fyne.KeyEscape:
			w.Close()
		case fyne.KeyReturn, fyne.KeyEnter, fyne.KeyF4:
			setMode("split")
		}
	}
	// the preview panel: scroll keys, Esc returns to the editor
	pv.shortcuts = w.shortcuts
	pv.onKey = func(ev *fyne.KeyEvent) {
		if scrollKeys(ev) {
			return
		}
		if ev.Name == fyne.KeyEscape || ev.Name == fyne.KeyF4 {
			w.focus()
		}
	}

	w.SetContent(container.NewBorder(top, status, nil, nil, body))
	w.closeIntercept = func() {
		if ed.Text == saved {
			w.forceClose()
			return
		}
		confirm(a.win, tr("Unsaved changes"), tr("Discard changes to ")+name+"?", tr("Discard"), func(ok bool) {
			if ok {
				w.forceClose()
			} else {
				w.focus()
			}
		})
	}
	w.onClosed = func() {
		if timer != nil {
			timer.Stop()
		}
		if pv.panel != nil && !pv.closed {
			pv.forceClose()
		}
		_ = a.cfg.Save()
	}
	a.activePanel().openDoc(w)
	m := a.cfg.MDMode
	if m == "" {
		m = "split"
	}
	setMode(m)
}

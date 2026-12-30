package ui

import (
	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/canvas"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"
)

// docFrame hosts a viewer, editor or preview inside a panel, in place of its
// file list. It receives the keyboard while it has focus and mimics the few
// fyne.Window methods the viewer and editors need, so they do not have to
// open separate windows (those are blurry under fractional Wayland scaling
// and get lost behind the main window).
type docFrame struct {
	widget.BaseWidget
	app   *App
	panel *Panel // panel showing the frame
	from  *Panel // panel that was active when it was opened (focus returns there)
	body  *fyne.Container

	focusObj       fyne.Focusable // what receives focus (default: the frame)
	onKey          func(*fyne.KeyEvent)
	onRune         func(rune)
	shortcuts      map[string]func()
	closeIntercept func()
	onClosed       func()
	closed         bool
	maximized      bool
	title          string
	owner          any  // the viewer/editor shown (for tests)
	ownTab         bool // Tab goes to onKey, not to the other panel
}

func newDocFrame(a *App) *docFrame {
	f := &docFrame{app: a, body: container.NewStack(), shortcuts: map[string]func(){}}
	f.ExtendBaseWidget(f)
	return f
}

func (f *docFrame) CreateRenderer() fyne.WidgetRenderer {
	bg := canvas.NewRectangle(theme.Color(theme.ColorNameBackground))
	return widget.NewSimpleRenderer(container.NewStack(bg, f.body))
}

// ---- the subset of fyne.Window used by viewer/editors

func (f *docFrame) SetContent(o fyne.CanvasObject) {
	// a check box or a list to choose from clicked would keep the keys,
	// and Escape would no longer close the view
	keysHome(f.Canvas(), o, func() { f.Canvas().Focus(f) })
	f.body.Objects = []fyne.CanvasObject{o}
	f.body.Refresh()
}
func (f *docFrame) Canvas() fyne.Canvas       { return f.app.win.Canvas() }
func (f *docFrame) Clipboard() fyne.Clipboard { return f.app.win.Clipboard() }
func (f *docFrame) SetTitle(t string)         { f.title = t }
func (f *docFrame) FullScreen() bool          { return f.maximized }
func (f *docFrame) SetFullScreen(on bool) {
	if on != f.maximized {
		f.toggleMaximize()
	}
}

// Close asks the content first (unsaved changes) when it set an intercept.
func (f *docFrame) Close() {
	if f.closeIntercept != nil {
		f.closeIntercept()
		return
	}
	f.forceClose()
}

func (f *docFrame) forceClose() {
	if f.closed {
		return
	}
	f.closed = true
	if f.maximized {
		f.toggleMaximize()
	}
	p := f.panel
	if p != nil {
		p.closeDoc(f)
	}
	if f.onClosed != nil {
		f.onClosed()
	}
	switch {
	case f.from != nil && f.from != p:
		f.from.focus()
	case p != nil:
		p.focus()
	}
}

// focus gives the keyboard to the frame (or its main widget).
func (f *docFrame) focus() {
	if f.closed {
		return
	}
	if f.panel != nil {
		f.app.setActive(f.panel)
	}
	if f.focusObj != nil {
		if e, ok := f.focusObj.(*dlgEntry); ok && e.tabTo == nil {
			e.tabTo = func() { f.handleCommon(&fyne.KeyEvent{Name: fyne.KeyTab}) }
		}
		f.app.win.Canvas().Focus(f.focusObj)
		return
	}
	f.app.win.Canvas().Focus(f)
}

// Unfocus mirrors fyne.Canvas.Unfocus for content code: keys go back to the frame.
func (f *docFrame) Unfocus() { f.app.win.Canvas().Focus(f) }

// ---- keyboard

func (f *docFrame) FocusGained() {
	if f.panel != nil {
		f.app.setActive(f.panel)
	}
}
func (f *docFrame) FocusLost()       {}
func (f *docFrame) AcceptsTab() bool { return true }
func (f *docFrame) Tapped(*fyne.PointEvent) {
	f.app.win.Canvas().Focus(f)
}

func (f *docFrame) TypedKey(ev *fyne.KeyEvent) {
	if f.handleCommon(ev) {
		return
	}
	if f.onKey != nil {
		f.onKey(ev)
	}
}

// handleCommon processes keys every frame understands.
func (f *docFrame) handleCommon(ev *fyne.KeyEvent) bool {
	switch ev.Name {
	case fyne.KeyTab:
		if currentModifiers() == 0 && f.panel != nil && !f.maximized && !f.ownTab {
			f.panel.other().focus()
			return true
		}
	case fyne.KeyF11:
		f.toggleMaximize()
		return true
	}
	return false
}

func (f *docFrame) TypedRune(r rune) {
	if f.onRune != nil {
		f.onRune(r)
	}
}

func (f *docFrame) TypedShortcut(s fyne.Shortcut) {
	if fn, ok := f.shortcuts[shortcutKey(s)]; ok {
		fn()
		return
	}
	f.app.handleShortcut(s)
}

// ---- maximize over both panels (F11)

func (f *docFrame) toggleMaximize() {
	a := f.app
	p := f.panel
	if p == nil {
		return
	}
	if !f.maximized {
		f.maximized = true
		p.docBox.Objects = nil
		p.docBox.Refresh()
		a.maxSaved = a.center.Objects
		a.center.Objects = []fyne.CanvasObject{f}
		if v, ok := f.owner.(*viewer); ok {
			a.enterReading(f, v)
		}
	} else {
		f.maximized = false
		if v, ok := f.owner.(*viewer); ok {
			a.leaveReading(v)
		}
		a.center.Objects = a.maxSaved
		a.maxSaved = nil
		if !f.closed {
			p.docBox.Objects = []fyne.CanvasObject{f}
			p.docBox.Refresh()
		}
	}
	a.center.Refresh()
	if !f.closed {
		f.focus()
	}
}

// unmaximizeDocs restores the panels before the layout changes (terminal).
func (a *App) unmaximizeDocs() {
	for _, p := range a.panels {
		if p != nil && p.doc != nil && p.doc.maximized {
			p.doc.toggleMaximize()
		}
	}
}

// ---- panel side

// openDoc shows f in panel p instead of the file list.
func (p *Panel) openDoc(f *docFrame) {
	a := p.app
	if p.doc != nil && p.doc != f {
		old := p.doc
		old.forceClose()
	}
	if a.qvTarget == p {
		a.closeQuickView()
	}
	// a view over both panels (User commands) would hide p: the output
	// of a command run from it opened behind it
	for _, q := range a.panels {
		if q != p && q.doc != nil && q.doc != f && q.doc.maximized {
			q.doc.toggleMaximize()
		}
	}
	if f.from == nil {
		f.from = a.activePanel()
	}
	f.panel = p
	f.closed = false
	p.doc = f
	p.docBox.Objects = []fyne.CanvasObject{f}
	p.normal.Hide()
	p.qv.box.Hide()
	p.docBox.Show()
	p.docBox.Refresh()
}

// showFiles closes the view that covers p's file list, so that a folder
// opened in p from a view in the other panel (a process's program, a disk
// usage or duplicate entry, a container's files) is seen, not hidden behind
// it. A view with unsaved changes asks first.
func (p *Panel) showFiles() {
	if p.doc != nil && !p.doc.closed {
		p.doc.Close()
	}
}

// closeDoc puts the file list back.
func (p *Panel) closeDoc(f *docFrame) {
	if p.doc != f {
		return
	}
	p.doc = nil
	p.docBox.Objects = nil
	p.docBox.Hide()
	p.normal.Show()
	p.refreshView()
}

// docHeader is a slim title bar for frames that have none of their own.
func docHeader(title string, buttons ...fyne.CanvasObject) (fyne.CanvasObject, *widget.Label) {
	l := widget.NewLabel(title)
	l.TextStyle.Bold = true
	l.Truncation = fyne.TextTruncateEllipsis
	bar := canvas.NewRectangle(theme.Color(theme.ColorNamePrimary))
	bar.SetMinSize(fyne.NewSize(0, 2))
	return container.NewVBox(bar, container.NewBorder(nil, nil, nil, container.NewHBox(buttons...), l)), l
}

// docList is the list of a view (containers, processes, history…). A tap on
// a row, also on the row already selected, focuses a widget.List itself; it
// knows only the arrows and Space, so Enter, F3, Esc, Del and the letter
// commands of the view were lost until another row was chosen. docList
// passes the focus on to its view.
type docList struct {
	widget.List
	frame *docFrame
}

func newDocList(f *docFrame, length func() int, create func() fyne.CanvasObject, update func(widget.ListItemID, fyne.CanvasObject)) *docList {
	l := &docList{frame: f}
	l.Length, l.CreateItem, l.UpdateItem = length, create, update
	l.ExtendBaseWidget(l)
	return l
}

func (l *docList) FocusGained() { l.frame.focus() }

// focusAfterTap gives the frame the keys back after a tap on its list
// (the tap focuses the list itself). A row chosen by the code, as a
// refresh does, leaves the focus where it is: in another panel, for one.
func (f *docFrame) focusAfterTap(list fyne.Focusable) {
	if c := f.app.win.Canvas().Focused(); c == nil || c == list {
		f.focus()
	}
}

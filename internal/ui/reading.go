package ui

import (
	"image/color"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/canvas"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/driver/desktop"
	"fyne.io/fyne/v2/layout"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"
)

// Reading mode: a viewer maximized (F11) over both panels hides the
// window's menu, toolbar, command line and F-keys, and its own header and
// status line, leaving the text alone. They float back over the text while
// the mouse is at the top or the bottom edge, and go when it leaves them.
// Editors keep everything: they need their buttons.

// readEdge is how near the window's edge the mouse shows a bar (points).
const readEdge = 6

// hoverZone is an invisible area that reports the mouse over it. It is not
// tappable nor scrollable, so clicks and the wheel reach what is under it.
type hoverZone struct {
	widget.BaseWidget
	at func(fyne.Position) // the mouse came in or moved
}

func newHoverZone(at func(fyne.Position)) *hoverZone {
	z := &hoverZone{at: at}
	z.ExtendBaseWidget(z)
	return z
}

func (z *hoverZone) CreateRenderer() fyne.WidgetRenderer {
	return widget.NewSimpleRenderer(canvas.NewRectangle(color.Transparent))
}
func (z *hoverZone) MouseIn(ev *desktop.MouseEvent)    { z.at(ev.Position) }
func (z *hoverZone) MouseMoved(ev *desktop.MouseEvent) { z.at(ev.Position) }
func (z *hoverZone) MouseOut()                         {}

// readingLayer lays the bars over the document.
type readingLayer struct {
	top, bottom      *fyne.Container // the bars, each on a background
	topZone, botZone *hoverZone      // the edges
	watch            *hoverZone      // over everything while a bar is out: the mouse left it?
	pinTop           bool            // the find bar is open: the top bar stays
	box              *fyne.Container
}

func floatingBar(content fyne.CanvasObject, atTop bool) *fyne.Container {
	bg := canvas.NewRectangle(theme.Color(theme.ColorNameMenuBackground))
	bg.CornerRadius = theme.Size(theme.SizeNameMenuRadius)
	bg.Shadow.Color = theme.Color(theme.ColorNameShadow)
	bg.Shadow.BlurRadius = 8
	if atTop {
		bg.Shadow.Offset = fyne.NewPos(0, 3)
	} else {
		bg.Shadow.Offset = fyne.NewPos(0, -3)
	}
	return container.NewStack(bg, container.NewPadded(content))
}

func newReadingLayer(topContent, bottomContent fyne.CanvasObject) *readingLayer {
	r := &readingLayer{}
	r.top = floatingBar(topContent, true)
	r.bottom = floatingBar(bottomContent, false)
	r.topZone = newHoverZone(func(fyne.Position) { r.show(r.top) })
	r.botZone = newHoverZone(func(fyne.Position) { r.show(r.bottom) })
	r.watch = newHoverZone(r.mouseAt)
	r.top.Hide()
	r.bottom.Hide()
	r.watch.Hide()
	r.box = container.New(r, r.watch, r.topZone, r.botZone, r.top, r.bottom)
	return r
}

func (r *readingLayer) show(bar *fyne.Container) {
	if !bar.Hidden {
		return
	}
	bar.Show()
	r.watch.Show()
	r.box.Refresh()
}

func (r *readingLayer) hide(bar *fyne.Container) {
	if bar.Hidden || (bar == r.top && r.pinTop) {
		return
	}
	bar.Hide()
	if r.top.Hidden && r.bottom.Hidden {
		r.watch.Hide()
	}
	r.box.Refresh()
}

// setPinned keeps the top bar out (the find bar in it is in use).
func (r *readingLayer) setPinned(on bool) {
	r.pinTop = on
	if on {
		r.show(r.top)
	}
}

// mouseAt hides a bar the mouse went well away from.
func (r *readingLayer) mouseAt(p fyne.Position) {
	const slack = 24
	if !r.top.Hidden && p.Y > r.top.Size().Height+slack {
		r.hide(r.top)
	}
	if !r.bottom.Hidden && p.Y < r.box.Size().Height-r.bottom.Size().Height-slack {
		r.hide(r.bottom)
	}
}

// Layout implements fyne.Layout: the bars at the edges, full width.
func (r *readingLayer) Layout(_ []fyne.CanvasObject, size fyne.Size) {
	r.watch.Move(fyne.NewPos(0, 0))
	r.watch.Resize(size)
	r.topZone.Move(fyne.NewPos(0, 0))
	r.topZone.Resize(fyne.NewSize(size.Width, readEdge))
	r.botZone.Move(fyne.NewPos(0, size.Height-readEdge))
	r.botZone.Resize(fyne.NewSize(size.Width, readEdge))
	pad := theme.Padding()
	th := r.top.MinSize().Height
	r.top.Move(fyne.NewPos(pad, pad))
	r.top.Resize(fyne.NewSize(size.Width-2*pad, th))
	bh := r.bottom.MinSize().Height
	r.bottom.Move(fyne.NewPos(pad, size.Height-bh-pad))
	r.bottom.Resize(fyne.NewSize(size.Width-2*pad, bh))
}

// MinSize implements fyne.Layout.
func (r *readingLayer) MinSize([]fyne.CanvasObject) fyne.Size { return fyne.NewSize(0, 0) }

// ---- the window's side

// enterReading takes the window's bars and v's header and status into
// floating bars over f (maximized already).
func (a *App) enterReading(f *docFrame, v *viewer) {
	if a.reading != nil {
		return
	}
	menuBtn := widget.NewButtonWithIcon(tr("Menu"), theme.MenuIcon(), nil)
	menuBtn.Importance = widget.LowImportance
	menuBtn.OnTapped = func() {
		var items []*fyne.MenuItem
		for _, m := range a.buildMenu().Items {
			it := fyne.NewMenuItem(m.Label, nil)
			it.ChildMenu = m
			items = append(items, it)
		}
		pos := fyne.CurrentApp().Driver().AbsolutePositionForObject(menuBtn).Add(fyne.NewPos(0, menuBtn.Size().Height))
		widget.ShowPopUpMenuAtPosition(fyne.NewMenu("", items...), a.win.Canvas(), pos)
	}
	hint := widget.NewLabel(tr("Reading: F11 or Esc leaves it"))
	hint.Importance = widget.LowImportance
	a.mainBox.Objects = []fyne.CanvasObject{a.center}
	a.mainBox.Layout = layout.NewStackLayout()
	a.mainBox.Refresh()
	a.win.SetMainMenu(nil)
	a.win.SetPadded(false) // the edges are the window's own: the mouse at y = 0 reaches the bar
	// Fyne moves the content up and left for both, but keeps its size
	a.win.Content().Resize(a.win.Canvas().Size())
	v.w.SetContent(v.bodyBox)
	top := container.NewVBox(container.NewBorder(nil, nil, menuBtn, hint, a.toolbar), v.header)
	bottom := container.NewVBox(v.status, a.bottomBar)
	r := newReadingLayer(top, bottom)
	v.reading = r
	r.setPinned(!v.findBar.Hidden)
	a.reading = r
	a.center.Objects = []fyne.CanvasObject{f, r.box}
	a.center.Refresh()
}

// leaveReading puts everything back where it was.
func (a *App) leaveReading(v *viewer) {
	if a.reading == nil {
		return
	}
	a.reading = nil
	v.reading = nil
	// the floating bars are dropped with the layer: their parts go home
	v.w.SetContent(container.NewBorder(v.header, v.status, nil, nil, v.bodyBox))
	a.mainBox.Layout = layout.NewBorderLayout(a.toolbar, a.bottomBar, nil, nil)
	a.mainBox.Objects = []fyne.CanvasObject{a.center, a.toolbar, a.bottomBar}
	a.mainBox.Refresh()
	a.win.SetPadded(true)
	a.win.SetMainMenu(a.buildMenu())
}

// setMainMenu rebuilds the window's menu, unless reading mode hides it.
func (a *App) setMainMenu() {
	if a.reading == nil {
		a.win.SetMainMenu(a.buildMenu())
	}
}

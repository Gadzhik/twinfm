package ui

import (
	"fmt"
	"image/color"
	"strings"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/canvas"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/dialog"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"
)

// How the active panel is marked: a style is a set of pieces (a bar on
// top, tints, a stripe, a frame, the other panel dimmed), in its own
// colour unless the settings give another.

type frameKind int

const (
	frameNone frameKind = iota
	frameSolid
	frameGlow
	frameGradient
)

type hlStyle struct {
	id, name   string
	col, col2  color.NRGBA // col2: the gradient's other end
	accent     bool        // the theme's accent colour, not col
	bar        float32     // height of the bar on top, 0 none
	headerTint uint8       // alpha of the tint behind the address and tabs
	statusTint uint8       // alpha of the tint behind the status line
	panelTint  uint8       // alpha of a tint over the whole panel
	stripe     float32     // width of a stripe on the left
	frame      frameKind
	dimOther   uint8 // alpha of the veil over the other panel
}

func hl(r, g, b uint8) color.NRGBA { return color.NRGBA{R: r, G: g, B: b, A: 0xff} }

var hlStyles = []hlStyle{
	{id: "violet", name: "Violet bar on top, tinted header", col: hl(0x7c, 0x5c, 0xff), bar: 4, headerTint: 45},
	{id: "neon", name: "Neon: cyan glowing frame", col: hl(0x00, 0xe5, 0xff), frame: frameGlow},
	{id: "dim", name: "The other panel dimmed", col: hl(0x4d, 0xa3, 0xff), bar: 3, dimOther: 120},
	{id: "stripe", name: "Green stripe on the left, soft tint", col: hl(0x2e, 0xcc, 0x71), stripe: 4, panelTint: 18},
	{id: "gradient", name: "Gradient frame: violet to pink", col: hl(0x8a, 0x2b, 0xe2), col2: hl(0xff, 0x2e, 0x93), frame: frameGradient},
	{id: "amber", name: "Amber: header and status line coloured", col: hl(0xff, 0x9f, 0x1c), bar: 3, headerTint: 55, statusTint: 90},
	{id: "line", name: "Thin line in the theme's colour (classic)", accent: true, bar: 3},
	{id: "frame", name: "Plain frame in the theme's colour", accent: true, frame: frameSolid},
	{id: "pink", name: "Neon pink frame, the other panel a little dimmed", col: hl(0xff, 0x2b, 0xd6), frame: frameGlow, dimOther: 60},
	{id: "spotlight", name: "Spotlight: the other panel dark", col: hl(0xe6, 0xe6, 0xe6), frame: frameSolid, dimOther: 160},
	{id: "ocean", name: "Ocean: teal bar and tinted panel", col: hl(0x14, 0xb8, 0xa6), bar: 4, panelTint: 14, headerTint: 30},
	{id: "fire", name: "Fire: gradient frame red to amber, the other panel dimmed", col: hl(0xff, 0x3d, 0x3d), col2: hl(0xff, 0xb0, 0x20), frame: frameGradient, dimOther: 70},
	{id: "none", name: "No highlight (only the cursor shows it)"},
}

// hlColours are the colours one can give any style ("" its own).
var hlColours = []struct{ id, name string }{
	{"", "the style's own"}, {"accent", "the theme's accent"},
	{"#7c5cff", "violet"}, {"#00e5ff", "cyan"}, {"#2ecc71", "green"}, {"#ff2e93", "pink"},
	{"#ff9f1c", "amber"}, {"#ff4d4f", "red"}, {"#4da3ff", "blue"}, {"#14b8a6", "teal"}, {"#e6e6e6", "white"},
}

func findStyle(id string) hlStyle {
	for _, s := range hlStyles {
		if s.id == id {
			return s
		}
	}
	return hlStyles[0]
}

func parseHex(s string) (color.NRGBA, bool) {
	var r, g, b uint8
	if len(s) != 7 || s[0] != '#' {
		return color.NRGBA{}, false
	}
	if _, err := fmt.Sscanf(strings.ToLower(s[1:]), "%02x%02x%02x", &r, &g, &b); err != nil {
		return color.NRGBA{}, false
	}
	return hl(r, g, b), true
}

// styleColour is the main colour of the style with the settings applied.
func (a *App) styleColour(s hlStyle) color.NRGBA {
	accent := func() color.NRGBA {
		r, g, b, _ := theme.Color(theme.ColorNamePrimary).RGBA()
		return hl(uint8(r>>8), uint8(g>>8), uint8(b>>8))
	}
	switch c := a.cfg.HighlightColor; {
	case c == "accent":
		return accent()
	case c != "":
		if col, ok := parseHex(c); ok {
			return col
		}
	}
	if s.accent {
		return accent()
	}
	return s.col
}

func withAlpha(c color.NRGBA, a uint8) color.NRGBA { c.A = a; return c }

// panelMarks are the pieces of a panel that show it is the active one.
type panelMarks struct {
	headerTint, statusTint, stripe *canvas.Rectangle
	tint, dim                      *canvas.Rectangle
	glow                           []*canvas.Rectangle // frames from the outside in
	grad                           [2]*canvas.LinearGradient
	gradSide                       [2]*canvas.Rectangle
	layer                          *fyne.Container
}

var glowInsets = []float32{0, 1, 2, 4, 5}

func newPanelMarks() *panelMarks {
	m := &panelMarks{}
	rect := func() *canvas.Rectangle { return canvas.NewRectangle(color.Transparent) }
	m.headerTint, m.statusTint, m.stripe = rect(), rect(), rect()
	m.tint, m.dim = rect(), rect()
	objs := []fyne.CanvasObject{m.tint, m.dim}
	for range glowInsets {
		r := rect()
		m.glow = append(m.glow, r)
		objs = append(objs, r)
	}
	for i := range m.grad {
		m.grad[i] = canvas.NewHorizontalGradient(color.Transparent, color.Transparent)
		m.gradSide[i] = rect()
		objs = append(objs, m.grad[i], m.gradSide[i])
	}
	m.layer = container.New(&marksLayout{m}, objs...)
	return m
}

// marksLayout lays the frame pieces over the panel.
type marksLayout struct{ m *panelMarks }

func (l *marksLayout) Layout(_ []fyne.CanvasObject, s fyne.Size) {
	m := l.m
	for _, r := range []*canvas.Rectangle{m.tint, m.dim} {
		r.Move(fyne.NewPos(0, 0))
		r.Resize(s)
	}
	for i, r := range m.glow {
		in := glowInsets[i]
		r.Move(fyne.NewPos(in, in))
		r.Resize(fyne.NewSize(s.Width-2*in, s.Height-2*in))
	}
	const t = 3
	m.grad[0].Move(fyne.NewPos(0, 0))
	m.grad[0].Resize(fyne.NewSize(s.Width, t))
	m.grad[1].Move(fyne.NewPos(0, s.Height-t))
	m.grad[1].Resize(fyne.NewSize(s.Width, t))
	m.gradSide[0].Move(fyne.NewPos(0, 0))
	m.gradSide[0].Resize(fyne.NewSize(t, s.Height))
	m.gradSide[1].Move(fyne.NewPos(s.Width-t, 0))
	m.gradSide[1].Resize(fyne.NewSize(t, s.Height))
}

func (l *marksLayout) MinSize([]fyne.CanvasObject) fyne.Size { return fyne.Size{} }

// applyHighlight marks the active panel in the style of the settings.
func (a *App) applyHighlight() {
	s := findStyle(a.cfg.Highlight)
	col := a.styleColour(s)
	col2 := s.col2
	if a.cfg.HighlightColor != "" && s.frame == frameGradient {
		col2 = withAlpha(col, 0x90) // one colour given: a gradient of it
	}
	for _, p := range a.panels {
		if p == nil || p.marks == nil {
			continue
		}
		on := p.side == a.active
		m := p.marks
		set := func(r *canvas.Rectangle, c color.Color) { r.FillColor = c; r.Refresh() }
		off := color.Color(color.Transparent)
		pick := func(when bool, c color.Color) color.Color {
			if when {
				return c
			}
			return off
		}
		p.activeBar.SetMinSize(fyne.NewSize(0, max(s.bar, 1)))
		set(p.activeBar, pick(on && s.bar > 0, col))
		set(m.headerTint, pick(on && s.headerTint > 0, withAlpha(col, s.headerTint)))
		set(m.statusTint, pick(on && s.statusTint > 0, withAlpha(col, s.statusTint)))
		set(m.tint, pick(on && s.panelTint > 0, withAlpha(col, s.panelTint)))
		m.stripe.SetMinSize(fyne.NewSize(s.stripe, 0))
		set(m.stripe, pick(on && s.stripe > 0, col))
		// the veil is the background's own colour: dark themes darken,
		// light ones fade
		r, g, b, _ := theme.Color(theme.ColorNameBackground).RGBA()
		set(m.dim, pick(!on && s.dimOther > 0, color.NRGBA{R: uint8(r >> 8), G: uint8(g >> 8), B: uint8(b >> 8), A: s.dimOther}))
		for i, gr := range m.glow {
			gr.FillColor = color.Transparent
			gr.StrokeColor, gr.StrokeWidth = color.Transparent, 0
			if on {
				switch {
				case s.frame == frameSolid && i == 1:
					gr.StrokeColor, gr.StrokeWidth = col, 2
				case s.frame == frameGlow:
					alpha := []uint8{60, 120, 255, 110, 45}[i]
					w := float32(1)
					if i == 2 {
						w = 2
					}
					gr.StrokeColor, gr.StrokeWidth = withAlpha(col, alpha), w
				}
			}
			gr.Refresh()
		}
		gradOn := on && s.frame == frameGradient
		for i := range m.grad {
			if gradOn {
				m.grad[i].StartColor, m.grad[i].EndColor = col, col2
			} else {
				m.grad[i].StartColor, m.grad[i].EndColor = off, off
			}
			m.grad[i].Refresh()
		}
		set(m.gradSide[0], pick(gradOn, col))
		set(m.gradSide[1], pick(gradOn, col2))
		p.statusRow.Refresh()
	}
}

// showHighlight picks the style and colour of the active panel's marks:
// Up / Down the style, Left / Right the colour, shown at once.
func (a *App) showHighlight() {
	wasStyle, wasCol := a.cfg.Highlight, a.cfg.HighlightColor
	sel, csel := 0, 0
	for i, s := range hlStyles {
		if s.id == findStyle(wasStyle).id {
			sel = i
		}
	}
	for i, c := range hlColours {
		if c.id == wasCol {
			csel = i
		}
	}
	colLbl := widget.NewLabel("")
	showCol := func() {
		colLbl.SetText(fmt.Sprintf(tr("Colour: %s   (← / → to change)"), tr(hlColours[csel].name)))
	}
	apply := func() {
		a.cfg.Highlight, a.cfg.HighlightColor = hlStyles[sel].id, hlColours[csel].id
		if a.cfg.Highlight == hlStyles[0].id {
			a.cfg.Highlight = "" // the default
		}
		a.applyHighlight()
		showCol()
	}
	var k *keyCatcher
	list := widget.NewList(func() int { return len(hlStyles) },
		func() fyne.CanvasObject { return widget.NewLabel("") },
		func(i widget.ListItemID, o fyne.CanvasObject) { o.(*widget.Label).SetText(tr(hlStyles[i].name)) })
	list.OnSelected = func(i widget.ListItemID) {
		sel = i
		apply()
		if k != nil {
			a.win.Canvas().Focus(k)
		}
	}
	note := widget.NewLabel(tr("Up / Down: the style, Left / Right: the colour; the panels show it at once. Enter keeps it, Escape brings back what there was."))
	note.Wrapping = fyne.TextWrapWord
	var d *dialog.CustomDialog
	finish := func(keep bool) {
		if keep {
			apply()
			_ = a.cfg.Save()
		} else {
			a.cfg.Highlight, a.cfg.HighlightColor = wasStyle, wasCol
			a.applyHighlight()
		}
		d.Hide()
		a.focusActive()
	}
	box := container.NewBorder(nil, container.NewVBox(colLbl, note), nil, nil, list)
	var content fyne.CanvasObject
	content, k = withKeys(box, func() { finish(true) }, func() { finish(false) })
	k.keys = map[fyne.KeyName]func(){
		fyne.KeyUp:    func() { list.Select(max(0, sel-1)) },
		fyne.KeyDown:  func() { list.Select(min(len(hlStyles)-1, sel+1)) },
		fyne.KeyLeft:  func() { csel = (csel + len(hlColours) - 1) % len(hlColours); apply() },
		fyne.KeyRight: func() { csel = (csel + 1) % len(hlColours); apply() },
	}
	d = dialog.NewCustomWithoutButtons(tr("Active panel highlight"), content, a.win)
	d.SetButtons([]fyne.CanvasObject{
		widget.NewButtonWithIcon(tr("Cancel"), theme.CancelIcon(), func() { finish(false) }),
		&widget.Button{Text: tr("Keep"), Icon: theme.ConfirmIcon(), Importance: widget.HighImportance, OnTapped: func() { finish(true) }},
	})
	d.Resize(fyne.NewSize(560, 520))
	showDialog(a.win, d)
	list.Select(sel)
	showCol()
	a.win.Canvas().Focus(k)
}

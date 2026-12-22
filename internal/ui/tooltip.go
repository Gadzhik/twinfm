package ui

import (
	"strings"
	"time"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/canvas"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/driver/desktop"
	"fyne.io/fyne/v2/theme"
)

// tipDelay is how long the mouse rests on a button before its tip shows.
const tipDelay = 600 * time.Millisecond

// tipText gives a button's tip: a short name and the action's keys, as
// set now (the user may have changed them).
func (a *App) tipText(text, id string) string {
	s := tr(text)
	if id != "" {
		if keys := a.keysFor(id); len(keys) > 0 {
			s += " (" + strings.Join(keys, ", ") + ")"
		}
	}
	return s
}

// MouseIn starts the wait for the tip.
func (b *keyButton) MouseIn(ev *desktop.MouseEvent) {
	b.Button.MouseIn(ev)
	if b.tip == nil {
		return
	}
	b.hover++
	n := b.hover
	time.AfterFunc(tipDelay, func() {
		fyne.Do(func() {
			if b.hover == n && b.inside {
				b.a.showTip(b, b.tip())
			}
		})
	})
	b.inside = true
}

func (b *keyButton) MouseOut() {
	b.Button.MouseOut()
	b.inside = false
	b.hover++
	b.a.hideTip()
}

func (b *keyButton) Tapped(ev *fyne.PointEvent) {
	b.inside = false
	b.hover++
	b.a.hideTip()
	b.Button.Tapped(ev)
}

// showTip draws the tip under (or, at the bottom, over) a button, in the
// layer above everything; it takes no clicks.
func (a *App) showTip(o fyne.CanvasObject, text string) {
	a.hideTip()
	if text == "" || a.dragLayer == nil {
		return
	}
	size := theme.CaptionTextSize()
	label := canvas.NewText(text, theme.Color(theme.ColorNameForeground))
	label.TextSize = size
	pad := theme.Padding()
	ts := fyne.MeasureText(text, size, fyne.TextStyle{})
	bg := canvas.NewRectangle(theme.Color(theme.ColorNameOverlayBackground))
	bg.StrokeColor = theme.Color(theme.ColorNameInputBorder)
	bg.StrokeWidth = 1
	bg.CornerRadius = theme.InputRadiusSize()
	box := fyne.NewSize(ts.Width+3*pad, ts.Height+2*pad)
	tip := container.NewWithoutLayout(bg, label)
	bg.Resize(box)
	label.Move(fyne.NewPos(1.5*pad, pad))
	label.Resize(ts)

	d := fyne.CurrentApp().Driver()
	at := d.AbsolutePositionForObject(o)
	win := a.win.Canvas().Size()
	pos := fyne.NewPos(at.X, at.Y+o.Size().Height+2)
	if pos.Y+box.Height > win.Height {
		pos.Y = at.Y - box.Height - 2
	}
	if pos.X+box.Width > win.Width {
		pos.X = win.Width - box.Width - 2
	}
	if pos.X < 2 {
		pos.X = 2
	}
	tip.Move(pos)
	tip.Resize(box)
	a.tip = tip
	a.dragLayer.Add(tip)
	a.dragLayer.Refresh()
}

func (a *App) hideTip() {
	if a.tip == nil || a.dragLayer == nil {
		return
	}
	a.dragLayer.Remove(a.tip)
	a.tip = nil
	a.dragLayer.Refresh()
}

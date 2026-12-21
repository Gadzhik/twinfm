package ui

import (
	"context"
	"fmt"
	"strings"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"

	"twinfm/internal/ports"
)

// Open ports: what waits for connections, and who could connect.

// portsList gives the listeners; tests replace it.
var portsList = ports.List

type portsView struct {
	a       *App
	frame   *docFrame
	items   []ports.Listener
	list    *docList
	summary *widget.Label
}

func reachText(r ports.Reach) string {
	switch r {
	case ports.Everyone:
		return tr("open to every network this computer is on")
	case ports.Specific:
		return tr("open on one address of this computer")
	}
	return tr("this computer only")
}

func portLine(l ports.Listener) string {
	addr := l.Addr
	if strings.Contains(addr, ":") {
		addr = "[" + addr + "]"
	}
	s := fmt.Sprintf("%s %s:%d", l.Proto, addr, l.Port)
	if l.Service != "" {
		s += " (" + l.Service + ")"
	}
	s += "  —  " + reachText(l.Reach)
	switch {
	case l.Program != "":
		s += fmt.Sprintf("  ·  %s [%d]", l.Program, l.PID)
	case l.PID > 0:
		s += fmt.Sprintf("  ·  [%d]", l.PID)
	default:
		s += "  ·  " + tr("another user's or the system's program")
	}
	return s
}

func (a *App) showPorts() {
	p := a.activePanel()
	v := &portsView{a: a}
	f := newDocFrame(a)
	f.owner = v
	v.frame = f
	low := func(b *widget.Button) *widget.Button { b.Importance = widget.LowImportance; return b }
	header, _ := docHeader(tr("Open ports"),
		low(widget.NewButtonWithIcon(tr("Check again"), theme.ViewRefreshIcon(), v.load)),
		low(widget.NewButtonWithIcon("", theme.ViewFullScreenIcon(), func() { f.toggleMaximize() })),
		low(widget.NewButtonWithIcon("", theme.CancelIcon(), f.Close)))
	v.summary = widget.NewLabel("")
	v.summary.Wrapping = fyne.TextWrapWord
	v.list = newDocList(f,
		func() int { return len(v.items) },
		func() fyne.CanvasObject {
			l := widget.NewLabel("")
			l.Truncation = fyne.TextTruncateEllipsis
			return l
		},
		func(i widget.ListItemID, o fyne.CanvasObject) {
			l := o.(*widget.Label)
			it := v.items[i]
			l.SetText(portLine(it))
			switch {
			case it.Reach != ports.Local && it.Risky:
				l.Importance = widget.DangerImportance
			case it.Reach != ports.Local:
				l.Importance = widget.WarningImportance
			default:
				l.Importance = widget.MediumImportance
			}
			l.Refresh()
		},
	)
	f.SetContent(container.NewBorder(header, v.summary, nil, nil, v.list))
	f.onKey = func(ev *fyne.KeyEvent) {
		if ev.Name == fyne.KeyEscape {
			f.Close()
		}
	}
	p.other().openDoc(f)
	f.focus()
	v.load()
}

func (v *portsView) load() {
	v.summary.SetText(tr("Reading…"))
	go func() {
		items, err := portsList(context.Background())
		uiDo(func() {
			if err != nil {
				v.summary.SetText(err.Error())
				return
			}
			v.items = items
			v.list.Refresh()
			open, risky, hidden := 0, 0, 0
			for _, l := range items {
				if l.Reach != ports.Local {
					open++
					if l.Risky {
						risky++
					}
				}
				if l.PID == 0 {
					hidden++
				}
			}
			s := fmt.Sprintf(tr("%d listening, %d reachable from a network, %d of them services that should not face one unprotected (databases, remote desktops, model servers…). A firewall may still block them."), len(items), open, risky)
			if hidden > 0 {
				s += " " + fmt.Sprintf(tr("%d belong to other users or the system: their programs are seen only by an administrator."), hidden)
			}
			v.summary.SetText(s)
		})
	}()
}

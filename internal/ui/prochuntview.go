package ui

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"

	"twinfm/internal/prochunt"
	"twinfm/internal/procs"
	"twinfm/internal/vfs"
)

// Suspicious processes: the signs malware leaves among running programs.

var (
	prochuntScan = prochunt.Scan
	prochuntKill = procs.Kill
)

func prochuntLine(f prochunt.Finding) (widget.Importance, string) {
	mark, imp := "i", widget.MediumImportance
	switch f.Status {
	case prochunt.Bad:
		mark, imp = "✗", widget.DangerImportance
	case prochunt.Warn:
		mark, imp = "!", widget.WarningImportance
	}
	who := ""
	if f.PID > 0 {
		who = fmt.Sprintf("%d %s", f.PID, f.Name)
		if f.User != "" {
			who += " (" + f.User + ")"
		}
		who += " · "
	}
	return imp, fmt.Sprintf("%s  %s%s: %s", mark, who, tr(f.Kind), fmt.Sprintf(tr(f.Detail), f.Args...))
}

func (a *App) showProcHunt() {
	p := a.activePanel()
	a.runQuick(tr("Looking at the processes…"), func() (func(), error) {
		r, err := prochuntScan(context.Background())
		if err != nil {
			return nil, err
		}
		return func() { a.prochuntDoc(p, r) }, nil
	})
}

func (a *App) prochuntDoc(p *Panel, r *prochunt.Result) {
	f := newDocFrame(a)
	items := r.Findings
	sel := 0
	list := newDocList(f,
		func() int { return len(items) },
		func() fyne.CanvasObject {
			l := widget.NewLabel("")
			l.Truncation = fyne.TextTruncateEllipsis
			return l
		},
		func(i widget.ListItemID, o fyne.CanvasObject) {
			l := o.(*widget.Label)
			l.Importance, l.Text = prochuntLine(items[i])
			l.Refresh()
		})
	list.OnSelected = func(i widget.ListItemID) { sel = i; f.Unfocus() }
	low := func(b *widget.Button) *widget.Button { b.Importance = widget.LowImportance; return b }
	header, _ := docHeader(tr("Suspicious processes"),
		low(widget.NewButtonWithIcon(tr("Again"), theme.ViewRefreshIcon(), func() { f.Close(); a.showProcHunt() })),
		low(widget.NewButtonWithIcon("", theme.ViewFullScreenIcon(), func() { f.toggleMaximize() })),
		low(widget.NewButtonWithIcon("", theme.CancelIcon(), f.Close)))
	bad, warn := 0, 0
	for _, x := range items {
		switch x.Status {
		case prochunt.Bad:
			bad++
		case prochunt.Warn:
			warn++
		}
	}
	text := fmt.Sprintf(tr("%d processes looked at: %d serious signs, %d to look at."), r.Scanned, bad, warn)
	if r.Unreadable > 0 {
		text += " " + fmt.Sprintf(tr("%d processes of other users (the system's) are closed without an administrator."), r.Unreadable)
	}
	if r.HiddenDone && len(r.Hidden) == 0 {
		text += " " + tr("No hidden processes.")
	}
	text += " " + tr("Enter shows the program's file; K ends the process, after asking. A sign is a reason to look, not proof.")
	sum := widget.NewLabel(text)
	sum.Wrapping = fyne.TextWrapWord
	var body fyne.CanvasObject = list
	if len(items) == 0 {
		body = centered(tr("Nothing suspicious among the processes that could be read."))
	}
	f.owner = list
	f.SetContent(container.NewBorder(container.NewVBox(header, sum), nil, nil, nil, body))
	cur := func() (prochunt.Finding, bool) {
		if sel < 0 || sel >= len(items) {
			return prochunt.Finding{}, false
		}
		return items[sel], true
	}
	f.onKey = func(ev *fyne.KeyEvent) {
		switch ev.Name {
		case fyne.KeyEscape:
			f.Close()
		case fyne.KeyReturn, fyne.KeyEnter:
			x, ok := cur()
			if !ok {
				return
			}
			exe := strings.TrimSuffix(x.Exe, " (deleted)")
			if _, err := os.Stat(exe); err == nil && filepath.IsAbs(exe) {
				p.navigate(a.local, vfs.FromOS(filepath.Dir(exe)), nil, filepath.Base(exe))
				p.showFiles()
			} else {
				a.setStatusNote(tr("The program's file is not on the disk"))
			}
		case fyne.KeyUp, fyne.KeyDown:
			if len(items) == 0 {
				return
			}
			d := 1
			if ev.Name == fyne.KeyUp {
				d = -1
			}
			sel = max(0, min(len(items)-1, sel+d))
			list.Select(sel)
			list.ScrollTo(sel)
		}
	}
	f.onRune = func(r rune) {
		if r != 'k' && r != 'K' && r != 'л' && r != 'Л' {
			return
		}
		x, ok := cur()
		if !ok || x.PID <= 0 {
			return
		}
		confirm(a.win, tr("End the process"), fmt.Sprintf(tr("End %d %s (%s)? Unsaved work in it is lost."), x.PID, x.Name, x.Exe), tr("End"), func(yes bool) {
			if !yes {
				return
			}
			switch err := prochuntKill(context.Background(), x.PID, false); {
			case errors.Is(err, procs.ErrGone):
				a.setStatusNote(fmt.Sprintf(tr("%s (%d) has already ended."), x.Name, x.PID))
			case err != nil:
				a.showError(err)
				return
			default:
				a.setStatusNote(fmt.Sprintf(tr("Process %d was asked to end"), x.PID))
			}
			// its lines go: a process that has ended is no longer a sign to look at
			kept := make([]prochunt.Finding, 0, len(items))
			for _, y := range items {
				if y.PID != x.PID {
					kept = append(kept, y)
				}
			}
			items = kept
			sel = min(sel, len(items)-1)
			list.UnselectAll()
			list.Refresh()
			if sel >= 0 {
				list.Select(sel)
			}
		})
	}
	p.other().openDoc(f)
	f.focus()
	if len(items) > 0 {
		list.Select(0)
	}
}

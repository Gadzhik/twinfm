package ui

import (
	"context"
	"fmt"
	"sort"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"

	"twinfm/internal/harden"
)

// The system hardening audit: what a user may read of the kernel's
// settings, the boot, the disks, the firewall, SSH, accounts, updates.

var hardenRun = harden.Run

func hardenLine(c harden.Check) (widget.Importance, string) {
	mark, imp := "✓", widget.SuccessImportance
	switch c.Status {
	case harden.Warn:
		mark, imp = "!", widget.WarningImportance
	case harden.Bad:
		mark, imp = "✗", widget.DangerImportance
	case harden.Info:
		mark, imp = "i", widget.MediumImportance
	case harden.Unknown:
		mark, imp = "?", widget.LowImportance
	}
	return imp, fmt.Sprintf("%s  %s · %s: %s", mark, tr(c.Area), tr(c.Title), fmt.Sprintf(tr(c.Detail), c.Args...))
}

func (a *App) showHarden() {
	p := a.activePanel()
	a.runQuick(tr("Checking the system…"), func() (func(), error) {
		r := hardenRun(context.Background())
		return func() { a.hardenDoc(p, r) }, nil
	})
}

func (a *App) hardenDoc(p *Panel, r *harden.Report) {
	f := newDocFrame(a)
	checks := append([]harden.Check(nil), r.Checks...)
	rank := map[harden.Status]int{harden.Bad: 0, harden.Warn: 1, harden.Good: 2, harden.Info: 3, harden.Unknown: 4}
	sort.SliceStable(checks, func(i, j int) bool { return rank[checks[i].Status] < rank[checks[j].Status] })
	sel := 0
	list := newDocList(f,
		func() int { return len(checks) },
		func() fyne.CanvasObject {
			l := widget.NewLabel("")
			l.Truncation = fyne.TextTruncateEllipsis
			return l
		},
		func(i widget.ListItemID, o fyne.CanvasObject) {
			l := o.(*widget.Label)
			l.Importance, l.Text = hardenLine(checks[i])
			l.Refresh()
		})
	list.OnSelected = func(i widget.ListItemID) { sel = i; f.Unfocus() }
	fixes := r.Fixes()
	copyFixes := func() {
		a.fa.Clipboard().SetContent(fixes)
		a.setStatusNote(tr("The fixes were copied: read them, then run them yourself as administrator"))
	}
	low := func(b *widget.Button) *widget.Button { b.Importance = widget.LowImportance; return b }
	fixBtn := low(widget.NewButtonWithIcon(tr("Copy the fixes"), theme.ContentCopyIcon(), copyFixes))
	if fixes == "" {
		fixBtn.Disable()
	}
	header, _ := docHeader(tr("System hardening"), fixBtn,
		low(widget.NewButtonWithIcon(tr("Again"), theme.ViewRefreshIcon(), func() { f.Close(); a.showHarden() })),
		low(widget.NewButtonWithIcon("", theme.ViewFullScreenIcon(), func() { f.toggleMaximize() })),
		low(widget.NewButtonWithIcon("", theme.CancelIcon(), f.Close)))
	good, rated := r.Score()
	bad, warn := 0, 0
	for _, c := range checks {
		switch c.Status {
		case harden.Bad:
			bad++
		case harden.Warn:
			warn++
		}
	}
	sum := widget.NewLabel(fmt.Sprintf(tr("%d of %d checks are good; %d serious, %d to look at. Nothing was changed: \"Copy the fixes\" gives the settings and commands to run yourself. Enter copies the fix of a line."), good, rated, bad, warn))
	sum.Wrapping = fyne.TextWrapWord
	f.owner = list
	f.SetContent(container.NewBorder(container.NewVBox(header, sum), nil, nil, nil, list))
	f.onKey = func(ev *fyne.KeyEvent) {
		switch ev.Name {
		case fyne.KeyEscape:
			f.Close()
		case fyne.KeyReturn, fyne.KeyEnter:
			if sel < len(checks) && checks[sel].Fix != "" {
				a.fa.Clipboard().SetContent(checks[sel].Fix)
				a.setStatusNote(tr("Copied"))
			}
		case fyne.KeyUp, fyne.KeyDown:
			d := 1
			if ev.Name == fyne.KeyUp {
				d = -1
			}
			sel = max(0, min(len(checks)-1, sel+d))
			list.Select(sel)
			list.ScrollTo(sel)
		}
	}
	p.other().openDoc(f)
	f.focus()
	if len(checks) > 0 {
		list.Select(0)
	}
}

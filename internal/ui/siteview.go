package ui

import (
	"context"
	"fmt"
	"strings"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/dialog"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"

	"twinfm/internal/sitecheck"
)

// The check of the user's own website: asked for, each request listed
// before it is made.

var siteOptions = sitecheck.Options{} // tests give their roots and HTTP address

func (a *App) showSiteCheck() {
	p := a.activePanel()
	entry := newDlgEntry()
	entry.SetText(a.lastSite)
	entry.SetPlaceHolder("example.com")
	d := dialog.NewForm(tr("Check my site"), tr("Next"), tr("Cancel"), []*widget.FormItem{widget.NewFormItem(tr("Site"), entry)}, func(ok bool) {
		if !ok {
			a.focusActive()
			return
		}
		u, err := sitecheck.Target(entry.Text)
		if err != nil {
			a.showError(err)
			return
		}
		a.lastSite = entry.Text
		msg := fmt.Sprintf(tr("TwinFM will make these requests to %s, and only these:"), u.Host) + "\n\n• " +
			strings.Join(sitecheck.Requests(u, siteOptions, tr), "\n• ") + "\n\n" +
			tr("Nothing is sent but these requests: no forms, no passwords, no attacks. Check only a site that is yours or that you are allowed to test: to its owner the file requests look like a scan.")
		confirm(a.win, tr("Check my site"), msg, tr("Check"), func(yes bool) {
			if !yes {
				return
			}
			a.runQuick(fmt.Sprintf(tr("Checking %s…"), u.Host), func() (func(), error) {
				rep, err := sitecheck.Check(context.Background(), u, siteOptions)
				if err != nil {
					return nil, err
				}
				return func() { a.siteDoc(p, rep) }, nil
			})
		})
	}, a.win)
	d.Resize(fyne.NewSize(460, 150))
	armForm(a.win, d, entry, entry)
}

func siteRows(rep *sitecheck.Report) []mailRow {
	var rows []mailRow
	for _, s := range rep.Sections {
		rows = append(rows, mailRow{text: tr(s.Title), head: true})
		for _, f := range s.Findings {
			rows = append(rows, mailFindingRow(f, "      "))
		}
	}
	return rows
}

func (a *App) siteDoc(host *Panel, rep *sitecheck.Report) {
	rows := siteRows(rep)
	f := newDocFrame(a)
	sel := -1
	detail := widget.NewLabel("")
	detail.Wrapping = fyne.TextWrapWord
	detail.TextStyle = fyne.TextStyle{Monospace: true}
	list := newDocList(f,
		func() int { return len(rows) },
		func() fyne.CanvasObject {
			l := widget.NewLabel("")
			l.Truncation = fyne.TextTruncateEllipsis
			return l
		},
		func(i widget.ListItemID, o fyne.CanvasObject) {
			l := o.(*widget.Label)
			l.Text, l.Importance = rows[i].text, rows[i].imp
			l.TextStyle = fyne.TextStyle{Bold: rows[i].head}
			l.Refresh()
		})
	list.OnSelected = func(i widget.ListItemID) {
		sel = i
		detail.SetText(rows[i].detail)
		f.Unfocus()
	}
	copyAll := func() {
		var s []string
		for _, r := range rows {
			s = append(s, r.text)
		}
		a.fa.Clipboard().SetContent(rep.URL + "\n" + strings.Join(s, "\n"))
		a.setStatusNote(tr("The report was copied."))
	}
	low := func(b *widget.Button) *widget.Button { b.Importance = widget.LowImportance; return b }
	header, _ := docHeader(tr("Site check — ")+rep.Host,
		low(widget.NewButtonWithIcon(tr("Copy (C)"), theme.ContentCopyIcon(), copyAll)),
		low(widget.NewButtonWithIcon("", theme.ViewFullScreenIcon(), func() { f.toggleMaximize() })),
		low(widget.NewButtonWithIcon("", theme.CancelIcon(), f.Close)))
	hl := widget.NewLabel(tr("✗ needs fixing, ! is worth fixing, i is for your information. Select a line to see what the server sent."))
	hl.Wrapping = fyne.TextWrapWord
	f.owner = list
	f.SetContent(container.NewBorder(container.NewVBox(header, hl), container.NewVScroll(detail), nil, nil, list))
	f.onKey = func(ev *fyne.KeyEvent) {
		switch ev.Name {
		case fyne.KeyEscape:
			f.Close()
		case fyne.KeyUp, fyne.KeyDown:
			d := 1
			if ev.Name == fyne.KeyUp {
				d = -1
			}
			sel = max(0, min(len(rows)-1, sel+d))
			list.Select(sel)
		}
	}
	f.onRune = func(ch rune) {
		if ch == 'c' || ch == 'C' || ch == 'с' || ch == 'С' {
			copyAll()
		}
	}
	host.other().openDoc(f)
	f.focus()
}

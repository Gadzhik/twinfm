package ui

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"

	"twinfm/internal/lan"
	"twinfm/internal/maldoc"
)

// The overview of the user's own local network, asked for first.

var (
	lanFind    = lan.Find
	lanOptions = lan.Options{} // tests give their hosts and tables
)

func (a *App) showLAN() {
	p := a.activePanel()
	n, err := lanFind()
	if errors.Is(err, lan.ErrNotPrivate) {
		err = errors.New(tr(err.Error()))
	}
	if err != nil {
		a.showError(err)
		return
	}
	hosts := len(n.Hosts())
	if lanOptions.Hosts != nil {
		hosts = len(lanOptions.Hosts)
	}
	var names []string
	for _, pn := range lan.More() {
		names = append(names, fmt.Sprint(pn))
	}
	first, each := lan.Attempts(hosts)
	msg := fmt.Sprintf(tr("TwinFM will look at the network %s (interface %s): it tries %d addresses on ports 80, 443, 22 and 445, then each device found on these ports too:"), n.Prefix, n.Iface, hosts) +
		"\n" + strings.Join(names, ", ") + "\n\n" +
		fmt.Sprintf(tr("%d connections, then at most %d for each device found and for this computer. It only connects and reads what a service says first: it sends nothing, tries no passwords. Look only at a network that is yours or that you are allowed to scan: on others, a scan may break the rules."), first, each)
	confirm(a.win, tr("Look at my network"), msg, tr("Look"), func(yes bool) {
		if !yes {
			return
		}
		a.runQuick(fmt.Sprintf(tr("Looking at %s…"), n.Prefix), func() (func(), error) {
			o := lanOptions
			o.Known = lan.NewKnown(a.cfg.LANFile())
			devs, err := lan.Scan(context.Background(), n, o)
			if err != nil {
				return nil, err
			}
			return func() { a.lanDoc(p, n, devs) }, nil
		})
	})
}

func lanRows(n *lan.Network, devs []*lan.Device) []mailRow {
	rows := []mailRow{{text: tr("Network"), head: true}}
	info := func(s string) { rows = append(rows, mailRow{text: "      " + s}) }
	info(fmt.Sprintf(tr("%s on %s, this computer %s"), n.Whole, n.Iface, n.Self))
	if n.Gateway.IsValid() {
		info(fmt.Sprintf(tr("router %s"), n.Gateway))
	}
	if len(n.DNS) > 0 {
		info(fmt.Sprintf(tr("name servers %s"), strings.Join(n.DNS, ", ")))
	}
	info(fmt.Sprintf(tr("devices found: %d"), len(devs)))
	for _, f := range lan.NetFindings(n, devs) {
		rows = append(rows, mailFindingRow(f, "      "))
	}
	byN := map[int]lan.Port{}
	for _, pt := range lan.Ports {
		byN[pt.N] = pt
	}
	for _, d := range devs {
		var who []string
		switch {
		case d.Self:
			who = append(who, tr("this computer"))
		case d.Gateway:
			who = append(who, tr("router"))
		}
		if d.Name != "" {
			who = append(who, d.Name)
		}
		if d.Vendor != "" {
			who = append(who, d.Vendor)
		} else if d.Random {
			who = append(who, tr("made-up MAC (a phone or computer hiding its own)"))
		}
		head := d.Addr.String()
		if len(who) > 0 {
			head += "  —  " + strings.Join(who, ", ")
		}
		var det []string
		if d.MAC != "" {
			det = append(det, "MAC "+d.MAC)
		}
		for _, pn := range d.Open {
			if b := d.Banners[pn]; b != "" {
				det = append(det, fmt.Sprintf("%d: %s", pn, b))
			}
		}
		rows = append(rows, mailRow{text: head, head: true, detail: strings.Join(det, "\n")})
		if len(d.Open) > 0 {
			var ps []string
			for _, pn := range d.Open {
				ps = append(ps, fmt.Sprintf("%d %s", pn, byN[pn].Name))
			}
			rows = append(rows, mailRow{text: "      " + tr("open: ") + strings.Join(ps, ", "), detail: strings.Join(det, "\n")})
		} else {
			rows = append(rows, mailRow{text: "      " + tr("no port of the list is open")})
		}
		if d.Self && len(d.Open) > 0 {
			rows = append(rows, mailRow{text: "      " + tr("i tried from this computer itself: its firewall may still keep the others out")})
		}
		fs := append([]maldoc.Finding(nil), d.Findings...)
		sort.SliceStable(fs, func(i, j int) bool { return fs[i].Level > fs[j].Level })
		for _, f := range fs {
			r := mailFindingRow(f, "      ")
			if f.Where != "" {
				r.text += "  (" + f.Where + ")"
			}
			rows = append(rows, r)
		}
	}
	return rows
}

func (a *App) lanDoc(host *Panel, n *lan.Network, devs []*lan.Device) {
	rows := lanRows(n, devs)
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
		a.fa.Clipboard().SetContent(strings.Join(s, "\n"))
		a.setStatusNote(tr("The report was copied."))
	}
	low := func(b *widget.Button) *widget.Button { b.Importance = widget.LowImportance; return b }
	header, _ := docHeader(tr("My network — ")+n.Prefix.String(),
		low(widget.NewButtonWithIcon(tr("Copy (C)"), theme.ContentCopyIcon(), copyAll)),
		low(widget.NewButtonWithIcon("", theme.ViewFullScreenIcon(), func() { f.toggleMaximize() })),
		low(widget.NewButtonWithIcon("", theme.CancelIcon(), f.Close)))
	hl := widget.NewLabel(tr("✗ needs fixing, ! is worth fixing, i is for your information. A device that turns down every port is still found by its MAC. Select a device to see what its services said."))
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

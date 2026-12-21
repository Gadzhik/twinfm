package ui

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"time"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"

	"twinfm/internal/logins"
)

// Who signed in, who failed to, who used sudo, pkexec or su: the last 30
// days of the journal and the login records.

const loginsDays = 30

// loginsRead gives the events; tests replace it.
var loginsRead = func(since time.Time) ([]logins.Event, []string) {
	var es []logins.Event
	var notes []string
	if w, err := logins.ReadWtmp("/var/log/wtmp", since); err == nil {
		es = append(es, w...)
	}
	j, err := logins.ReadJournal(context.Background(), since)
	if err != nil {
		notes = append(notes, err.Error())
	}
	return append(es, j...), notes
}

type loginsView struct {
	a       *App
	frame   *docFrame
	all     []logins.Event
	shown   []logins.Event
	only    *widget.Check
	list    *docList
	summary *widget.Label
	body    *fyne.Container
}

func loginKind(k logins.Kind) string {
	switch k {
	case logins.Login:
		return tr("signed in")
	case logins.Failed:
		return tr("FAILED")
	case logins.Sudo:
		return "sudo"
	case logins.Refused:
		return tr("sudo without a password: refused")
	case logins.Elevated:
		return tr("became another user")
	case logins.Boot:
		return tr("system started")
	}
	return string(k)
}

func (a *App) showLogins() {
	p := a.activePanel()
	v := &loginsView{a: a}
	f := newDocFrame(a)
	f.owner = v
	v.frame = f
	low := func(b *widget.Button) *widget.Button { b.Importance = widget.LowImportance; return b }
	v.only = widget.NewCheck(tr("Only failures and sign-ins from the network"), func(bool) { v.filter() })
	header, _ := docHeader(tr("Sign-ins"),
		v.only,
		low(widget.NewButtonWithIcon(tr("Check again"), theme.ViewRefreshIcon(), v.load)),
		low(widget.NewButtonWithIcon("", theme.ViewFullScreenIcon(), func() { f.toggleMaximize() })),
		low(widget.NewButtonWithIcon("", theme.CancelIcon(), f.Close)))
	v.summary = widget.NewLabel("")
	v.summary.Wrapping = fyne.TextWrapWord
	v.list = newDocList(f,
		func() int { return len(v.shown) },
		func() fyne.CanvasObject {
			l := widget.NewLabel("")
			l.Truncation = fyne.TextTruncateEllipsis
			return l
		},
		func(i widget.ListItemID, o fyne.CanvasObject) {
			l := o.(*widget.Label)
			e := v.shown[i]
			l.SetText(loginLine(e))
			switch {
			case e.Kind == logins.Failed:
				l.Importance = widget.DangerImportance
			case e.Remote():
				l.Importance = widget.WarningImportance
			case e.Kind == logins.Boot:
				l.Importance = widget.LowImportance
			default:
				l.Importance = widget.MediumImportance
			}
			l.Refresh()
		},
	)
	v.body = container.NewStack(v.list)
	f.SetContent(container.NewBorder(header, v.summary, nil, nil, v.body))
	f.onKey = func(ev *fyne.KeyEvent) {
		if ev.Name == fyne.KeyEscape {
			f.Close()
		}
	}
	p.other().openDoc(f)
	f.focus()
	v.load()
}

func loginLine(e logins.Event) string {
	parts := []string{e.Time.Local().Format("2006-01-02 15:04"), loginKind(e.Kind)}
	who := e.User
	if e.As != "" && e.As != e.User {
		who += " → " + e.As
	}
	if who != "" {
		parts = append(parts, who)
	}
	if e.Service != "" {
		parts = append(parts, e.Service)
	}
	if e.From != "" {
		parts = append(parts, tr("from ")+e.From)
	}
	if !e.End.IsZero() {
		parts = append(parts, tr("until ")+e.End.Local().Format("15:04"))
	}
	if e.Detail != "" {
		d := e.Detail
		if len(d) > 160 {
			d = d[:160] + "…"
		}
		parts = append(parts, d)
	}
	return strings.Join(parts, "  ·  ")
}

func (v *loginsView) load() {
	v.summary.SetText(tr("Reading…"))
	go func() {
		es, notes := loginsRead(time.Now().AddDate(0, 0, -loginsDays))
		logins.Sort(es)
		uiDo(func() {
			v.all = es
			v.filter()
			s := logins.Summarize(es)
			txt := fmt.Sprintf(tr("The last %d days: %d failed attempts, %d sign-ins (%d from the network), sudo %d times, another user %d times."), loginsDays, s.Failed, s.Logins, s.Remote, s.Sudo, s.Elevated)
			if len(s.FailedBy) > 0 {
				type kv struct {
					k string
					n int
				}
				var top []kv
				for k, n := range s.FailedBy {
					top = append(top, kv{k, n})
				}
				sort.Slice(top, func(i, j int) bool { return top[i].n > top[j].n || (top[i].n == top[j].n && top[i].k < top[j].k) })
				var ss []string
				for _, t := range top[:min(5, len(top))] {
					ss = append(ss, fmt.Sprintf("%s ×%d", t.k, t.n))
				}
				txt += " " + tr("Failures most from: ") + strings.Join(ss, ", ") + "."
			}
			for _, n := range notes {
				txt += "\n" + n
			}
			v.summary.SetText(txt)
		})
	}()
}

func (v *loginsView) filter() {
	v.shown = v.shown[:0]
	for _, e := range v.all {
		if v.only.Checked && e.Kind != logins.Failed && !e.Remote() {
			continue
		}
		v.shown = append(v.shown, e)
	}
	if len(v.shown) == 0 {
		v.body.Objects = []fyne.CanvasObject{centered(tr("Nothing to show."))}
	} else {
		v.body.Objects = []fyne.CanvasObject{v.list}
	}
	v.body.Refresh()
	v.list.Refresh()
}

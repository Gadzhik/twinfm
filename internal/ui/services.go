package ui

import (
	"context"
	"fmt"
	"os/exec"
	"strings"
	"time"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"

	"twinfm/internal/services"
)

// svcView lists systemd services in a panel. Letters typed filter the
// list; the actions are on Ctrl keys.
type svcView struct {
	a       *App
	mgr     services.Manager
	frame   *docFrame
	title   *widget.Label
	list    *docList
	filterL *widget.Label
	body    *fyne.Container
	status  *widget.Label
	all     []services.Service
	items   []services.Service // all, filtered
	filter  string
	cur     int
	err     error
	busy    string
	gen     int // bumped when the scope changes: older lists are dropped
	ctx     context.Context
	cancel  context.CancelFunc
}

// showServices opens the system's services in the other panel.
func (a *App) showServices() {
	mgr, ok := services.Find(false)
	if !ok {
		a.info(tr("Services"), tr("systemctl was not found: services are shown for Linux with systemd, and for Windows."))
		return
	}
	a.openServices(mgr)
}

func (a *App) openServices(mgr services.Manager) *svcView {
	v := &svcView{a: a, mgr: mgr}
	v.ctx, v.cancel = context.WithCancel(context.Background())
	fr := newDocFrame(a)
	fr.owner = v
	fr.title = tr("Services")
	v.frame = fr
	fr.onClosed = v.cancel
	btn := func(label string, icon fyne.Resource, fn func()) *widget.Button {
		b := widget.NewButtonWithIcon(label, icon, func() { fn(); fr.focus() })
		b.Importance = widget.LowImportance
		return b
	}
	scope := btn(tr("System / user (Ctrl+U)"), theme.AccountIcon(), v.toggleScope)
	if _, ok := services.Find(!mgr.User); !ok { // Windows: one list
		scope.Hide()
	}
	header, title := docHeader("",
		scope,
		btn("", theme.MediaPlayIcon(), v.startStop),
		btn("", theme.MediaReplayIcon(), func() { v.do("restart") }),
		btn("", theme.ListIcon(), func() { v.journal() }),
		btn(aiName, theme.QuestionIcon(), func() { v.askClaude() }),
		btn("", theme.ViewFullScreenIcon(), func() { fr.toggleMaximize() }),
		btn("", theme.CancelIcon(), fr.Close))
	v.title = title
	v.setTitle()
	v.list = newDocList(v.frame, func() int { return len(v.items) },
		func() fyne.CanvasObject {
			dot := widget.NewLabel("●")
			name := widget.NewLabel("")
			name.TextStyle.Bold = true
			name.Truncation = fyne.TextTruncateEllipsis
			state := widget.NewLabel("")
			state.Truncation = fyne.TextTruncateEllipsis
			en := widget.NewLabel("")
			en.Truncation = fyne.TextTruncateEllipsis
			desc := widget.NewLabel("")
			desc.Truncation = fyne.TextTruncateEllipsis
			desc.Importance = widget.LowImportance
			return container.NewBorder(nil, nil, dot, nil,
				container.NewGridWithColumns(2, name, container.NewGridWithColumns(3, state, en, desc)))
		},
		func(i widget.ListItemID, o fyne.CanvasObject) {
			if i >= len(v.items) {
				return
			}
			s := v.items[i]
			b := o.(*fyne.Container)
			grid := b.Objects[0].(*fyne.Container)
			right := grid.Objects[1].(*fyne.Container)
			dot := b.Objects[1].(*widget.Label)
			switch {
			case s.Active == "failed":
				dot.Importance = widget.DangerImportance
			case s.Running():
				dot.Importance = widget.SuccessImportance
			default:
				dot.Importance = widget.LowImportance
			}
			dot.Refresh()
			grid.Objects[0].(*widget.Label).SetText(s.Name())
			right.Objects[0].(*widget.Label).SetText(s.Active + " (" + s.Sub + ")")
			right.Objects[1].(*widget.Label).SetText(s.Enabled)
			right.Objects[2].(*widget.Label).SetText(s.Description)
		})
	v.list.OnSelected = func(i widget.ListItemID) { v.cur = i; v.updateStatus(); fr.focusAfterTap(v.list) }
	v.filterL = widget.NewLabel("")
	v.filterL.Hide()
	v.status = widget.NewLabel("")
	v.status.Truncation = fyne.TextTruncateEllipsis
	v.body = container.NewBorder(container.NewVBox(header, v.filterL), v.status, nil, nil, v.list)
	fr.SetContent(v.body)
	fr.onKey = v.key
	fr.onRune = func(r rune) {
		if r == ' ' && v.filter == "" {
			return
		}
		v.setFilter(v.filter + string(r))
	}
	fr.shortcuts["Ctrl+S"] = v.startStop
	fr.shortcuts["Ctrl+R"] = func() { v.do("restart") }
	fr.shortcuts["Ctrl+E"] = v.enableDisable
	fr.shortcuts["Ctrl+U"] = v.toggleScope
	fr.shortcuts["Ctrl+I"] = func() { v.askClaude() }
	a.activePanel().other().openDoc(fr)
	fr.focus()
	v.updateStatus()
	go v.poll()
	return v
}

func (v *svcView) setTitle() {
	if v.mgr.Windows() {
		v.title.SetText(tr("Services — Windows"))
		return
	}
	if v.mgr.User {
		v.title.SetText(tr("Services — user"))
	} else {
		v.title.SetText(tr("Services — system"))
	}
}

func (v *svcView) key(ev *fyne.KeyEvent) {
	move := func(to int) {
		if len(v.items) == 0 {
			return
		}
		v.list.Select(max(0, min(to, len(v.items)-1)))
	}
	switch ev.Name {
	case fyne.KeyUp:
		move(v.cur - 1)
	case fyne.KeyDown:
		move(v.cur + 1)
	case fyne.KeyHome:
		move(0)
	case fyne.KeyEnd:
		move(len(v.items) - 1)
	case fyne.KeyPageUp:
		move(v.cur - 15)
	case fyne.KeyPageDown:
		move(v.cur + 15)
	case fyne.KeyReturn, fyne.KeyEnter:
		v.journal()
	case fyne.KeyF3:
		v.showStatus()
	case fyne.KeyBackspace:
		if r := []rune(v.filter); len(r) > 0 {
			v.setFilter(string(r[:len(r)-1]))
		}
	case fyne.KeyEscape:
		if v.filter != "" {
			v.setFilter("")
			return
		}
		v.frame.Close()
	case fyne.KeyF10:
		v.frame.Close()
	}
}

func (v *svcView) setFilter(f string) {
	v.filter = f
	if f == "" {
		v.filterL.Hide()
	} else {
		v.filterL.SetText(tr("Filter: ") + f + "   " + tr("(Esc clears)"))
		v.filterL.Show()
	}
	v.body.Refresh() // the list moves down or up
	v.apply()
}

// apply filters the list, keeping the cursor on the same service.
func (v *svcView) apply() {
	unit := ""
	if s, ok := v.current(); ok {
		unit = s.Unit
	}
	f := strings.ToLower(v.filter)
	v.items = v.items[:0:0]
	for _, s := range v.all {
		if f == "" || strings.Contains(strings.ToLower(s.Unit), f) || strings.Contains(strings.ToLower(s.Description), f) {
			v.items = append(v.items, s)
		}
	}
	v.cur = min(v.cur, max(0, len(v.items)-1))
	for i, s := range v.items {
		if s.Unit == unit {
			v.cur = i
		}
	}
	v.list.Refresh()
	if len(v.items) > 0 {
		v.list.Select(v.cur)
	} else {
		v.list.UnselectAll()
	}
	v.updateStatus()
}

func (v *svcView) poll() {
	for {
		v.load()
		select {
		case <-v.ctx.Done():
			return
		case <-time.After(3 * time.Second):
		}
	}
}

func (v *svcView) load() {
	var mgr services.Manager
	var gen int
	uiDoWait(func() { mgr, gen = v.mgr, v.gen })
	ctx, cancel := context.WithTimeout(v.ctx, 20*time.Second)
	list, err := mgr.List(ctx)
	cancel()
	uiDo(func() {
		if v.ctx.Err() != nil || gen != v.gen {
			return
		}
		v.err = err
		if err == nil {
			v.all = list
			v.apply()
		}
		v.updateStatus()
	})
}

func (v *svcView) toggleScope() {
	m, ok := services.Find(!v.mgr.User)
	if !ok {
		return
	}
	v.mgr = m
	v.gen++
	v.all, v.cur = nil, 0
	v.setTitle()
	v.apply()
	go v.load()
}

func (v *svcView) current() (services.Service, bool) {
	if v.cur < 0 || v.cur >= len(v.items) {
		return services.Service{}, false
	}
	return v.items[v.cur], true
}

func (v *svcView) updateStatus() {
	if v.err != nil {
		v.status.Importance = widget.DangerImportance
		v.status.SetText(v.err.Error())
		return
	}
	v.status.Importance = widget.MediumImportance
	running, failed := 0, 0
	for _, s := range v.all {
		switch {
		case s.Active == "failed":
			failed++
		case s.Running():
			running++
		}
	}
	s := fmt.Sprintf(tr("%d services, %d running, %d failed"), len(v.all), running, failed)
	if v.filter != "" {
		s = fmt.Sprintf(tr("%d of %d"), len(v.items), len(v.all)) + " · " + s
	}
	if v.busy != "" {
		s += "   " + v.busy
	}
	if v.mgr.Windows() {
		v.status.SetText(s + "   " + trAI("type to filter   Enter: event log   F3: status   Ctrl+S: start / stop   Ctrl+R: restart   Ctrl+E: automatic / manual start   Ctrl+I: ask Claude"))
		return
	}
	v.status.SetText(s + "   " + trAI("type to filter   Enter: journal   F3: status   Ctrl+S: start / stop   Ctrl+R: restart   Ctrl+E: enable / disable   Ctrl+I: ask Claude"))
}

func (v *svcView) do(verb string) {
	s, ok := v.current()
	if !ok {
		return
	}
	mgr := v.mgr
	v.busy = fmt.Sprintf(tr("%s: %s…"), s.Name(), verb)
	v.updateStatus()
	go func() {
		// for the system's services systemd may ask for the password: time to type it
		ctx, cancel := context.WithTimeout(v.ctx, 3*time.Minute)
		err := mgr.Do(ctx, verb, s.Unit)
		cancel()
		uiDo(func() {
			v.busy = ""
			if err != nil && v.ctx.Err() == nil {
				v.a.showError(err)
			}
			v.updateStatus()
		})
		v.load()
	}()
}

func (v *svcView) startStop() {
	s, ok := v.current()
	if !ok {
		return
	}
	if s.Running() {
		confirm(v.a.win, tr("Stop service"), fmt.Sprintf(tr("Stop %s?"), s.Name()), tr("Stop"), func(ok bool) {
			if ok {
				v.do("stop")
			}
			v.frame.focus()
		})
		return
	}
	v.do("start")
}

func (v *svcView) enableDisable() {
	s, ok := v.current()
	if !ok {
		return
	}
	switch s.Enabled {
	case "enabled":
		v.do("disable") // Windows: manual start
	case "disabled", "manual": // manual: Windows, to automatic start
		v.do("enable")
	default:
		v.a.info(tr("Services"), fmt.Sprintf(tr("%s is %q: it is started by other units, not enabled or disabled itself."), s.Name(), s.Enabled))
	}
}

func (v *svcView) journal() *logView {
	s, ok := v.current()
	if !ok {
		return nil
	}
	mgr := v.mgr
	return v.a.showCommandLog(mgr.JournalTitle(s.Unit), s.Name(),
		func(ctx context.Context) *exec.Cmd { return mgr.FollowJournal(ctx, s.Unit, 1000) })
}

func (v *svcView) showStatus() {
	s, ok := v.current()
	if !ok {
		return
	}
	mgr := v.mgr
	go func() {
		st := mgr.Status(v.ctx, s.Unit)
		uiDo(func() { v.a.showText(mgr.StatusTitle(s.Unit), st) })
	}()
}

// askClaude starts a conversation about the service: its status and the
// end of its journal.
func (v *svcView) askClaude() {
	s, ok := v.current()
	if !ok {
		return
	}
	mgr := v.mgr
	go func() {
		st := mgr.Status(v.ctx, s.Unit)
		j, _ := mgr.Journal(v.ctx, s.Unit, logAskLines)
		var sb strings.Builder
		fmt.Fprintf(&sb, "<service unit=%q user=\"%v\" active=%q sub=%q enabled=%q>\n<status>\n%s\n</status>\n<journal>\n%s\n</journal>\n</service>\n",
			s.Unit, mgr.User, s.Active, s.Sub, s.Enabled, strings.TrimRight(st, "\n"), strings.TrimRight(j, "\n"))
		uiDo(func() {
			ask := v.a.showAsk(s.Name(), sb.String(),
				fmt.Sprintf(tr("the status of %s and the last %d lines of its journal"), s.Name(), logAskLines))
			ask.input.SetText(tr("Is this service all right? If something is wrong, what and how do I fix it?"))
		})
	}()
}

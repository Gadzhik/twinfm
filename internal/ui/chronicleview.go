package ui

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/dialog"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"

	"twinfm/internal/chronicle"
	"twinfm/internal/vfs"
)

// The chronicle: TwinFM keeps a journal of what is created, changed,
// deleted and moved in the folders chosen, while it runs (and finds what
// happened while it was closed at the next start).

// chronDB is the journal's file; tests set their own.
var chronDB = func(a *App) string { return filepath.Join(filepath.Dir(a.cfg.Path()), "chronicle.db") }

type chronService struct {
	r    *chronicle.Recorder
	stop chan struct{}
	err  error // of the live watch: "" when on, or why not
}

func (a *App) chronExclude() []string {
	if a.cfg.Chronicle.Exclude != nil {
		return a.cfg.Chronicle.Exclude
	}
	return chronicle.DefaultExclude
}

func (a *App) chronInterval() time.Duration {
	if m := a.cfg.Chronicle.Interval; m > 0 {
		return time.Duration(m) * time.Minute
	}
	return 5 * time.Minute
}

// chronStart starts recording (at start, or when turned on).
func (a *App) chronStart() error {
	a.chronStop()
	r, err := chronicle.Open(chronDB(a))
	if err != nil {
		return err
	}
	r.Ignore(versionsDir(a)) // the versions' store changes by itself
	if err := r.SetRoots(a.cfg.Chronicle.Roots, a.chronExclude()); err != nil {
		r.Close()
		return err
	}
	s := &chronService{r: r, stop: make(chan struct{})}
	a.chron = s
	// what the live watch records shows at once in an open window, read
	// again at most twice a second
	var pending atomic.Bool
	r.OnLive = func() {
		if pending.Swap(true) {
			return
		}
		time.AfterFunc(500*time.Millisecond, func() {
			pending.Store(false)
			uiDo(func() {
				if a.chron == s {
					a.chronRefresh()
				}
			})
		})
	}
	every := a.chronInterval()
	go func() {
		// first a look (what happened while TwinFM was closed), then live
		r.Scan(context.Background())
		err := r.StartLive()
		uiDo(func() {
			if a.chron == s {
				s.err = err
				a.chronRefresh()
			}
		})
		t := time.NewTicker(every)
		defer t.Stop()
		for {
			select {
			case <-s.stop:
				return
			case <-t.C:
				r.Scan(context.Background())
				uiDo(a.chronRefresh)
			}
		}
	}()
	return nil
}

func (a *App) chronStop() {
	if a.chron != nil {
		close(a.chron.stop)
		a.chron.r.Close()
		a.chron = nil
	}
}

func (a *App) startChronicleAtLaunch() {
	if a.cfg.Chronicle.On && len(a.cfg.Chronicle.Roots) > 0 {
		if err := a.chronStart(); err != nil {
			a.setStatusNote(tr("The chronicle of changes is not recording: ") + err.Error())
		}
	}
}

func (a *App) chronRefresh() {
	if a.chronView != nil {
		a.chronView.apply()
	}
}

// ---------------------------------------------------------------- the window

type chronView struct {
	a      *App
	frame  *docFrame
	period *widget.Select
	kind   *widget.Select
	text   *dlgEntry
	here   *widget.Check
	status *widget.Label
	list   *docList
	evs    []chronicle.Event
	sel    int
	from   *Panel // the panel beside the window
	body   *fyne.Container
}

var chronPeriods = []string{"Last hour", "Today", "Yesterday", "Last 7 days", "Last 30 days", "Everything kept"}

func periodRange(name string, now time.Time) (time.Time, time.Time) {
	day := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, now.Location())
	switch name {
	case "Last hour":
		return now.Add(-time.Hour), time.Time{}
	case "Today":
		return day, time.Time{}
	case "Yesterday":
		return day.AddDate(0, 0, -1), day.Add(-time.Nanosecond)
	case "Last 7 days":
		return day.AddDate(0, 0, -6), time.Time{}
	case "Last 30 days":
		return day.AddDate(0, 0, -29), time.Time{}
	}
	return time.Time{}, time.Time{}
}

var chronKinds = []string{"All changes", "Created", "Changed", "Deleted", "Moved"}

func (a *App) showChronicle() {
	p := a.activePanel()
	v := &chronView{a: a, from: p}
	f := newDocFrame(a)
	f.owner = v
	v.frame = f
	var periods, kinds []string
	for _, x := range chronPeriods {
		periods = append(periods, tr(x))
	}
	for _, x := range chronKinds {
		kinds = append(kinds, tr(x))
	}
	v.period = widget.NewSelect(periods, func(string) { v.apply() })
	v.kind = widget.NewSelect(kinds, func(string) { v.apply() })
	v.text = newDlgEntry()
	v.text.SetPlaceHolder(tr("name or path, or *.pdf"))
	v.text.OnChanged = func(string) { v.apply() }
	v.text.onEsc = f.Close
	v.here = widget.NewCheck(tr("only in the folder of the other panel"), func(bool) { v.apply() })
	v.status = widget.NewLabel("")
	v.status.Wrapping = fyne.TextWrapWord
	low := func(b *widget.Button) *widget.Button { b.Importance = widget.LowImportance; return b }
	header, _ := docHeader(tr("Chronicle of changes"),
		low(widget.NewButtonWithIcon("", theme.ViewFullScreenIcon(), func() { f.toggleMaximize() })),
		low(widget.NewButtonWithIcon("", theme.CancelIcon(), f.Close)))
	buttons := container.NewGridWithColumns(3,
		low(widget.NewButtonWithIcon(tr("Look now"), theme.ViewRefreshIcon(), v.lookNow)),
		low(widget.NewButtonWithIcon(tr("Folders…"), theme.FolderIcon(), v.folders)),
		low(widget.NewButtonWithIcon(tr("Recording on / off"), theme.MediaRecordIcon(), v.onOff)))
	v.list = newDocList(f,
		func() int { return len(v.evs) },
		func() fyne.CanvasObject {
			l := widget.NewLabel("")
			l.Truncation = fyne.TextTruncateEllipsis
			return l
		},
		func(i widget.ListItemID, o fyne.CanvasObject) { v.setRow(o.(*widget.Label), v.evs[i]) })
	v.list.OnSelected = func(i widget.ListItemID) { v.sel = i; f.focusAfterTap(v.list) }
	controls := container.NewVBox(buttons,
		container.NewGridWithColumns(2, v.period, v.kind),
		container.NewBorder(nil, nil, nil, v.here, v.text), v.status)
	v.body = container.NewBorder(container.NewVBox(header, controls), nil, nil, nil, v.list)
	f.SetContent(v.body)
	f.onKey = func(ev *fyne.KeyEvent) {
		switch ev.Name {
		case fyne.KeyEscape:
			f.Close()
		case fyne.KeyReturn, fyne.KeyEnter:
			v.goTo()
		case fyne.KeyUp, fyne.KeyDown:
			if len(v.evs) == 0 {
				return
			}
			d := 1
			if ev.Name == fyne.KeyUp {
				d = -1
			}
			v.sel = max(0, min(len(v.evs)-1, v.sel+d))
			v.list.Select(v.sel)
			v.list.ScrollTo(v.sel)
		case fyne.KeyF5:
			v.lookNow()
		}
	}
	f.onRune = func(r rune) {
		switch r {
		case 'f', 'F':
			v.folders()
		case 'o', 'O':
			v.onOff()
		case '/':
			a.win.Canvas().Focus(v.text)
		}
	}
	f.onClosed = func() { a.chronView = nil }
	a.chronView = v
	v.period.SetSelected(tr("Today"))
	v.kind.SetSelected(tr("All changes"))
	p.other().openDoc(f)
	f.focus()
	if a.chron == nil {
		v.offer()
	}
}

// offer: not recording yet; the home folder is proposed.
func (v *chronView) offer() {
	a := v.a
	home, _ := os.UserHomeDir()
	roots := a.cfg.Chronicle.Roots
	if len(roots) == 0 && home != "" {
		roots = []string{home}
	}
	if len(roots) == 0 {
		v.folders()
		return
	}
	confirm(a.win, tr("Chronicle of changes"), fmt.Sprintf(tr("Start recording what is created, changed, deleted and moved in %s?\n\nTwinFM keeps the journal on this computer only (90 days), while it runs, and at the next start finds what happened while it was closed. Caches, node_modules, .git and the trash are left out; Folders… changes it."), strings.Join(roots, ", ")), tr("Start"), func(ok bool) {
		if ok {
			a.cfg.Chronicle.Roots = roots
			a.cfg.Chronicle.On = true
			_ = a.cfg.Save()
			if err := a.chronStart(); err != nil {
				a.showError(err)
			}
			v.apply()
		}
		v.frame.focus()
	})
}

func (v *chronView) setRow(l *widget.Label, e chronicle.Event) {
	when := e.Time.Format("15:04:05")
	if !sameDay(e.Time, time.Now()) {
		when = e.Time.Format("2006-01-02 15:04")
	}
	if !e.After.IsZero() {
		layout := "15:04"
		if !sameDay(e.After, e.Time) {
			layout = "01-02 15:04"
		}
		when = fmt.Sprintf(tr("between %s and %s"), e.After.Format(layout), e.Time.Format(layout))
	}
	what := map[chronicle.Kind]string{chronicle.Created: tr("created"), chronicle.Changed: tr("changed"), chronicle.Deleted: tr("deleted"), chronicle.Moved: tr("moved")}[e.Kind]
	name := v.short(e.Path)
	if e.Dir {
		name += string(filepath.Separator)
	}
	if e.Kind == chronicle.Moved {
		name = v.short(e.From) + "  →  " + name
	}
	s := fmt.Sprintf("%s   %s   %s", when, what, name)
	if !e.Dir && e.Kind != chronicle.Moved {
		s += "   " + humanSize(e.Size)
	}
	l.Importance = widget.MediumImportance
	if e.Kind == chronicle.Deleted {
		l.Importance = widget.WarningImportance
	}
	l.SetText(s)
}

// short writes a path under the folder watched (with its name before,
// when there are several).
func (v *chronView) short(p string) string {
	roots := v.a.cfg.Chronicle.Roots
	for _, r := range roots {
		if rel, err := filepath.Rel(r, p); err == nil && !strings.HasPrefix(rel, "..") {
			if len(roots) == 1 {
				return rel
			}
			return filepath.Join(filepath.Base(r), rel)
		}
	}
	return p
}

func sameDay(a, b time.Time) bool {
	return a.Year() == b.Year() && a.YearDay() == b.YearDay()
}

func (v *chronView) apply() {
	a := v.a
	if v.list == nil {
		return
	}
	if a.chron == nil {
		v.evs = nil
		v.list.Refresh()
		v.status.SetText(tr("Not recording. Recording on / off (O) starts it; Folders… (F) chooses what is watched."))
		return
	}
	var name string
	for i, x := range chronPeriods {
		if tr(x) == v.period.Selected {
			name = chronPeriods[i]
		}
	}
	from, to := periodRange(name, time.Now())
	fl := chronicle.Filter{From: from, To: to, Text: v.text.Text}
	for i, x := range chronKinds {
		if i > 0 && tr(x) == v.kind.Selected {
			fl.Kinds = []chronicle.Kind{[]chronicle.Kind{chronicle.Created, chronicle.Changed, chronicle.Deleted, chronicle.Moved}[i-1]}
		}
	}
	if v.here.Checked {
		if dir, ok := v.from.currentDirLocal(); ok {
			fl.Under = dir
		}
	}
	evs, err := a.chron.r.Query(fl)
	if err != nil {
		v.status.SetText(err.Error())
		return
	}
	v.evs = evs
	v.sel = min(v.sel, len(evs)-1)
	v.list.Refresh()
	st := a.chron.r.Status()
	live := tr("as they happen, and")
	if a.chron.err != nil || !st.Live {
		live = tr("not as they happen here (") + liveWhy(a.chron.err) + tr("), but")
	}
	look := tr("not yet")
	if !st.LastScan.IsZero() {
		look = st.LastScan.Format("15:04")
	}
	v.status.SetText(fmt.Sprintf(tr("%d changes shown. Watching %s (%d files): changes are recorded %s by a look every %d minutes (the last at %s). Enter: show the file in the panel. F5: look now, F: folders, O: on / off, /: filter."),
		len(evs), strings.Join(a.cfg.Chronicle.Roots, ", "), st.Files, live, int(a.chronInterval().Minutes()), look))
	v.body.Refresh() // the list moves down when the text takes more lines
}

func liveWhy(err error) string {
	switch {
	case err == nil:
		return tr("starting")
	case errors.Is(err, chronicle.ErrTooMany):
		return tr("too many folders")
	}
	return tr("not on this system")
}

// goTo shows the file in the panel beside the window (its folder for one
// deleted).
func (v *chronView) goTo() {
	if v.sel < 0 || v.sel >= len(v.evs) {
		return
	}
	e := v.evs[v.sel]
	dir, name := filepath.Dir(e.Path), filepath.Base(e.Path)
	if _, err := os.Stat(dir); err != nil {
		v.status.SetText(fmt.Sprintf(tr("%s is not there any more."), dir))
		return
	}
	v.from.navigate(v.a.local, vfs.FromOS(dir), nil, name)
	v.from.focus()
}

func (v *chronView) lookNow() {
	a := v.a
	if a.chron == nil {
		v.offer()
		return
	}
	r := a.chron.r
	v.status.SetText(tr("Looking…"))
	go func() {
		n, err := r.Scan(context.Background())
		uiDo(func() {
			v.apply()
			if err != nil {
				v.status.SetText(err.Error())
			} else if n == 0 {
				v.status.SetText(tr("Nothing new found by the look.") + "  " + v.status.Text)
			}
		})
	}()
}

func (v *chronView) onOff() {
	a := v.a
	if a.chron != nil {
		a.chronStop()
		a.cfg.Chronicle.On = false
		_ = a.cfg.Save()
		v.apply()
		return
	}
	v.offer()
}

// folders: what is watched, what is left out, how often to look.
func (v *chronView) folders() {
	a := v.a
	roots := newDlgEntry()
	roots.MultiLine = true
	roots.SetMinRowsVisible(3)
	roots.SetText(strings.Join(a.cfg.Chronicle.Roots, "\n"))
	excl := newDlgEntry()
	excl.SetText(strings.Join(a.chronExclude(), ", "))
	every := newDlgEntry()
	every.SetText(strconv.Itoa(int(a.chronInterval().Minutes())))
	addHere := widget.NewButton(tr("Add the folder of the other panel"), func() {
		if dir, ok := v.from.currentDirLocal(); ok {
			t := strings.TrimSpace(roots.Text)
			if t != "" {
				t += "\n"
			}
			roots.SetText(t + dir)
		}
	})
	d := dialog.NewForm(tr("Chronicle: folders"), tr("Save"), tr("Cancel"), []*widget.FormItem{
		widget.NewFormItem(tr("Folders"), roots),
		widget.NewFormItem("", addHere),
		widget.NewFormItem(tr("Left out"), excl),
		widget.NewFormItem(tr("Look every (minutes)"), every),
	}, func(ok bool) {
		defer v.frame.focus()
		if !ok {
			return
		}
		var rs []string
		for _, l := range strings.Split(roots.Text, "\n") {
			l = strings.TrimSpace(l)
			if l == "" {
				continue
			}
			if fi, err := os.Stat(l); err != nil || !fi.IsDir() {
				a.showError(fmt.Errorf(tr("%s is not a folder of this computer."), l))
				return
			}
			rs = append(rs, filepath.Clean(l))
		}
		var ex []string
		for _, x := range strings.Split(excl.Text, ",") {
			if x = strings.TrimSpace(x); x != "" {
				ex = append(ex, x)
			}
		}
		n, err := strconv.Atoi(strings.TrimSpace(every.Text))
		if err != nil || n < 1 || n > 1440 {
			a.showError(errors.New(tr("Look every: 1 to 1440 minutes.")))
			return
		}
		a.cfg.Chronicle.Roots, a.cfg.Chronicle.Exclude, a.cfg.Chronicle.Interval = rs, ex, n
		if ex == nil {
			a.cfg.Chronicle.Exclude = []string{}
		}
		if len(rs) == 0 {
			a.cfg.Chronicle.On = false
		}
		_ = a.cfg.Save()
		if a.cfg.Chronicle.On || a.chron != nil {
			a.chronStop()
			if len(rs) > 0 {
				a.cfg.Chronicle.On = true
				_ = a.cfg.Save()
				if err := a.chronStart(); err != nil {
					a.showError(err)
				}
			}
		}
		v.apply()
	}, a.win)
	d.Resize(fyne.NewSize(620, 0))
	armForm(a.win, d, roots, excl, every)
}

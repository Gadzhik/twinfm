package ui

import (
	"context"
	"errors"
	"fmt"
	"time"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/dialog"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"

	"twinfm/internal/ops"
)

// Operations (copy, move, delete, pack…) are jobs. A job either starts at
// once (with a progress dialog that can be sent to the background) or waits
// in the queue: queued jobs run one after another. Ctrl+J lists them all in
// the other panel, with pause, cancel and reordering.

// uiDo / uiDoWait run code on the UI thread (tests serialize them, as the
// Fyne test driver runs it at once on the calling goroutine).
var (
	uiDo     = fyne.Do
	uiDoWait = fyne.DoAndWait
)

type jobState int

const (
	jobQueued jobState = iota
	jobRunning
	jobDone
	jobFailed
	jobCancelled
)

func (s jobState) String() string {
	return [...]string{"queued", "running", "done", "failed", "cancelled"}[s]
}

type job struct {
	id     int
	title  string
	queued bool // runs in the queue (one at a time)
	fn     func(ctx context.Context, pr *ops.Progress) error
	done   func(err error)

	pr     *ops.Progress
	ctx    context.Context
	cancel context.CancelFunc
	state  jobState
	err    error
	ended  time.Time

	// progress dialog of jobs started at once
	dlg       dialog.Dialog
	dlgShown  bool
	dlgHidden bool // sent to the background
	bar       *widget.ProgressBar
	cur       *widget.Label
	stats     *widget.Label
	pauseBtn  *widget.Button
	keys      *keyCatcher
}

func (j *job) active() bool { return j.state == jobQueued || j.state == jobRunning }

type jobManager struct {
	a       *App
	list    []*job
	nextID  int
	ticking bool

	indicator *widget.Button // toolbar: "2 jobs · 40%"
	indBox    *fyne.Container
	view      *jobsView // the open Ctrl+J list, if any
}

// runJob starts an operation now; the progress dialog appears if it takes a while.
func (a *App) runJob(title string, fn func(ctx context.Context, pr *ops.Progress) error, done func(err error)) {
	a.jobs.add(title, fn, done, false)
}

// queueJob adds an operation to the queue; it starts when the jobs before it end.
func (a *App) queueJob(title string, fn func(ctx context.Context, pr *ops.Progress) error, done func(err error)) {
	a.jobs.add(title, fn, done, true)
	a.setStatusNote(fmt.Sprintf(tr("%s: queued (Ctrl+J shows the operations)"), title))
}

func (m *jobManager) add(title string, fn func(ctx context.Context, pr *ops.Progress) error, done func(err error), queued bool) *job {
	m.nextID++
	j := &job{id: m.nextID, title: title, fn: fn, done: done, queued: queued, state: jobQueued,
		pr: &ops.Progress{}}
	j.ctx, j.cancel = context.WithCancel(context.Background())
	m.list = append(m.list, j)
	if queued {
		m.pump()
	} else {
		m.start(j)
	}
	m.changed()
	return j
}

// pump starts the next queued job when no queued job is running.
func (m *jobManager) pump() {
	for _, j := range m.list {
		if j.queued && j.state == jobRunning {
			return
		}
	}
	for _, j := range m.list {
		if j.queued && j.state == jobQueued {
			m.start(j)
			return
		}
	}
}

func (m *jobManager) start(j *job) {
	a := m.a
	j.state = jobRunning
	j.pr.Start()
	if !j.queued {
		m.makeDialog(j)
		// Show the dialog only if the job takes a while, and not over a
		// question it asked (it would hide it and take its keys).
		var show func()
		show = func() {
			uiDo(func() {
				if j.state != jobRunning || j.dlgHidden {
					return
				}
				if a.asking > 0 {
					go func() { time.Sleep(200 * time.Millisecond); show() }()
					return
				}
				j.dlgShown = true
				j.dlg.Show()
				a.win.Canvas().Focus(j.dlgKeys())
			})
		}
		go func() { time.Sleep(300 * time.Millisecond); show() }()
	}
	go func() {
		err := j.fn(j.ctx, j.pr)
		if ferr := a.flushArchives(); err == nil { // write changed archives
			err = ferr
		}
		uiDo(func() { m.finish(j, err) })
	}()
	m.tick()
}

func (m *jobManager) finish(j *job, err error) {
	a := m.a
	j.cancel()
	j.ended = time.Now()
	j.err = err
	switch {
	case errors.Is(err, context.Canceled):
		j.state = jobCancelled
	case err != nil:
		j.state = jobFailed
	default:
		j.state = jobDone
	}
	focus := j.dlgShown && !j.dlgHidden
	if j.dlg != nil {
		j.dlg.Hide()
	}
	if j.state == jobFailed {
		a.showError(fmt.Errorf(tr("%s: %w"), j.title, err))
	}
	if j.done != nil {
		j.done(err)
	}
	if focus || (!j.queued && !j.dlgShown) {
		a.focusActive()
	}
	if j.queued && j.state == jobDone {
		a.setStatusNote(j.title + tr(": done"))
	}
	m.pump()
	m.changed()
}

// makeDialog builds the progress dialog of a job started at once.
func (m *jobManager) makeDialog(j *job) {
	a := m.a
	j.bar = widget.NewProgressBar()
	j.cur = widget.NewLabel("")
	j.cur.Truncation = fyne.TextTruncateEllipsis
	j.stats = widget.NewLabel("")
	cancelBtn := widget.NewButtonWithIcon(tr("Cancel"), theme.CancelIcon(), func() { j.cancel() })
	j.pauseBtn = widget.NewButtonWithIcon(tr("Pause"), theme.MediaPauseIcon(), func() { m.togglePause(j) })
	bgBtn := widget.NewButtonWithIcon(tr("Background"), theme.MoveDownIcon(), func() { m.background(j) })
	hint := widget.NewLabel(tr("Esc / B: background   P: pause   Ctrl+J: all operations"))
	hint.Importance = widget.LowImportance
	content := container.NewVBox(j.cur, j.bar, j.stats, container.NewHBox(bgBtn, j.pauseBtn, cancelBtn), hint)
	keyed, kc := withKeys(container.NewGridWrap(fyne.NewSize(560, content.MinSize().Height), content),
		func() { m.background(j) }, func() { m.background(j) })
	kc.runes = map[rune]func(){
		'b': func() { m.background(j) }, 'и': func() { m.background(j) },
		'p': func() { m.togglePause(j) }, 'з': func() { m.togglePause(j) },
	}
	j.dlg = dialog.NewCustomWithoutButtons(j.title, keyed, a.win)
	j.keys = kc
}

func (j *job) dlgKeys() fyne.Focusable { return j.keys }

func (m *jobManager) background(j *job) {
	j.dlgHidden = true
	if j.dlg != nil {
		j.dlg.Hide()
	}
	m.a.focusActive()
	m.changed()
}

func (m *jobManager) togglePause(j *job) {
	if j.state != jobRunning {
		return
	}
	if j.pr.Paused() {
		j.pr.Resume()
	} else {
		j.pr.Pause()
	}
	m.refresh()
}

func (m *jobManager) cancelJob(j *job) {
	switch j.state {
	case jobRunning:
		j.pr.Resume()
		j.cancel()
	case jobQueued:
		j.cancel()
		j.state = jobCancelled
		j.ended = time.Now()
		m.changed()
	}
}

// move shifts a queued job up (-1) or down (+1) among the queued ones.
func (m *jobManager) move(j *job, d int) {
	if j.state != jobQueued {
		return
	}
	i := m.index(j)
	for k := i + d; k >= 0 && k < len(m.list); k += d {
		if m.list[k].state == jobQueued {
			m.list[i], m.list[k] = m.list[k], m.list[i]
			m.changed()
			return
		}
	}
}

func (m *jobManager) index(j *job) int {
	for i, o := range m.list {
		if o == j {
			return i
		}
	}
	return -1
}

// clearFinished forgets ended jobs.
func (m *jobManager) clearFinished() {
	var keep []*job
	for _, j := range m.list {
		if j.active() {
			keep = append(keep, j)
		}
	}
	m.list = keep
	m.changed()
}

func (m *jobManager) activeCount() (running, queued int) {
	for _, j := range m.list {
		switch j.state {
		case jobRunning:
			running++
		case jobQueued:
			queued++
		}
	}
	return
}

// changed rebuilds the list view and the indicator.
func (m *jobManager) changed() {
	if m.view != nil {
		m.view.rebuild()
	}
	m.refresh()
}

// tick refreshes progress while something runs.
func (m *jobManager) tick() {
	if m.ticking {
		return
	}
	m.ticking = true
	go func() {
		t := time.NewTicker(250 * time.Millisecond)
		defer t.Stop()
		for range t.C {
			stop := false
			uiDoWait(func() {
				m.refresh()
				if r, _ := m.activeCount(); r == 0 {
					m.ticking = false
					stop = true
				}
			})
			if stop {
				return
			}
		}
	}()
}

func jobStats(j *job) string {
	pr := j.pr
	s := fmt.Sprintf(tr("%d / %d files   %s / %s"), pr.DoneFiles.Load(), pr.TotalFiles.Load(),
		humanSize(pr.DoneBytes.Load()), humanSize(pr.TotalBytes.Load()))
	if j.state == jobRunning {
		if pr.Paused() {
			s += "   paused"
		} else {
			s += fmt.Sprintf(tr("   %s/s"), humanSize(int64(pr.Speed())))
		}
	}
	return s
}

// refresh updates the numbers (dialogs, indicator, list).
func (m *jobManager) refresh() {
	for _, j := range m.list {
		if j.state != jobRunning || j.dlg == nil {
			continue
		}
		j.bar.SetValue(j.pr.Fraction())
		j.cur.SetText(j.pr.Current())
		j.stats.SetText(jobStats(j))
		if j.pr.Paused() {
			j.pauseBtn.SetText(tr("Resume"))
			j.pauseBtn.SetIcon(theme.MediaPlayIcon())
		} else {
			j.pauseBtn.SetText(tr("Pause"))
			j.pauseBtn.SetIcon(theme.MediaPauseIcon())
		}
	}
	if m.indicator != nil {
		r, q := m.activeCount()
		was := m.indicator.Visible()
		defer func() {
			if m.indicator.Visible() != was || m.indicator.Visible() {
				m.indBox.Refresh() // re-layout the toolbar row
			}
		}()
		if r+q == 0 {
			m.indicator.Hide()
		} else {
			txt := fmt.Sprintf(tr("%d running"), r)
			if q > 0 {
				txt += fmt.Sprintf(tr(", %d queued"), q)
			}
			var frac float64
			n := 0
			for _, j := range m.list {
				if j.state == jobRunning {
					frac += j.pr.Fraction()
					n++
				}
			}
			if n > 0 {
				txt += fmt.Sprintf(tr(" · %d%%"), int(frac/float64(n)*100))
			}
			m.indicator.SetText(txt)
			m.indicator.Show()
		}
	}
	if m.view != nil {
		m.view.update()
	}
}

// ---------------------------------------------------------------- Ctrl+J list

type jobsView struct {
	m     *jobManager
	frame *docFrame
	box   *fyne.Container
	rows  map[*job]*jobRow
	sel   int
	empty *widget.Label
}

type jobRow struct {
	j                                  *job
	title                              *widget.Label
	cur                                *widget.Label
	bar                                *widget.ProgressBar
	stats                              *widget.Label
	pauseBtn                           *widget.Button
	cancelBtn, upBtn, downBtn, showBtn *widget.Button
	obj                                fyne.CanvasObject
}

func (a *App) toggleJobs() {
	m := &a.jobs
	if m.view != nil {
		m.view.frame.Close()
		return
	}
	v := &jobsView{m: m, rows: map[*job]*jobRow{}}
	f := newDocFrame(a)
	v.frame = f
	f.owner = v
	clearBtn := widget.NewButtonWithIcon(tr("Clear finished"), theme.DeleteIcon(), m.clearFinished)
	closeBtn := widget.NewButtonWithIcon("", theme.CancelIcon(), f.Close)
	clearBtn.Importance, closeBtn.Importance = widget.LowImportance, widget.LowImportance
	header, _ := docHeader(tr("Operations"), clearBtn, closeBtn)
	v.box = container.NewVBox()
	v.empty = widget.NewLabel(tr("No operations. F5 / F6 → \"Queue\" (F2) puts a copy or move in the queue: queued operations run one after another."))
	v.empty.Wrapping = fyne.TextWrapWord
	help := widget.NewLabel(tr("↑/↓ select   Space: pause / resume   Del: cancel   Ctrl+↑/↓: reorder queue   Esc: close"))
	help.Importance = widget.LowImportance
	help.Truncation = fyne.TextTruncateEllipsis
	f.SetContent(container.NewBorder(header, help, nil, nil, container.NewVScroll(container.NewVBox(v.empty, v.box))))
	f.onKey = v.key
	f.onClosed = func() { m.view = nil }
	m.view = v
	v.rebuild()
	a.activePanel().other().openDoc(f)
	f.focus()
}

// order is how the list shows jobs: running, then the queue in the order
// it will run, then finished ones (newest first).
func (v *jobsView) order() []*job {
	var run, queue, fin []*job
	for _, j := range v.m.list {
		switch j.state {
		case jobRunning:
			run = append(run, j)
		case jobQueued:
			queue = append(queue, j)
		default:
			fin = append([]*job{j}, fin...)
		}
	}
	return append(append(run, queue...), fin...)
}

func (v *jobsView) rebuild() {
	v.box.Objects = nil
	for _, j := range v.order() {
		r := v.rows[j]
		if r == nil {
			r = v.newRow(j)
			v.rows[j] = r
		}
		v.box.Objects = append(v.box.Objects, r.obj)
	}
	if len(v.m.list) > 0 {
		v.empty.Hide()
	} else {
		v.empty.Show()
	}
	v.sel = min(max(v.sel, 0), max(len(v.m.list)-1, 0))
	v.box.Refresh()
	v.update()
}

// selected returns the job under the keyboard selection.
func (v *jobsView) selected() *job {
	o := v.order()
	if v.sel < 0 || v.sel >= len(o) {
		return nil
	}
	return o[v.sel]
}

func (v *jobsView) newRow(j *job) *jobRow {
	m := v.m
	r := &jobRow{j: j}
	r.title = widget.NewLabel("")
	r.title.TextStyle.Bold = true
	r.title.Truncation = fyne.TextTruncateEllipsis
	r.cur = widget.NewLabel("")
	r.cur.Truncation = fyne.TextTruncateEllipsis
	r.bar = widget.NewProgressBar()
	r.stats = widget.NewLabel("")
	r.pauseBtn = widget.NewButtonWithIcon("", theme.MediaPauseIcon(), func() { m.togglePause(j) })
	cancel := widget.NewButtonWithIcon("", theme.CancelIcon(), func() { m.cancelJob(j) })
	up := widget.NewButtonWithIcon("", theme.MoveUpIcon(), func() { m.move(j, -1) })
	down := widget.NewButtonWithIcon("", theme.MoveDownIcon(), func() { m.move(j, 1) })
	show := widget.NewButtonWithIcon("", theme.VisibilityIcon(), func() {
		if j.dlg != nil && j.state == jobRunning {
			j.dlgHidden = false
			j.dlgShown = true
			j.dlg.Show()
			m.a.win.Canvas().Focus(j.dlgKeys())
		}
	})
	for _, b := range []*widget.Button{r.pauseBtn, cancel, up, down, show} {
		b.Importance = widget.LowImportance
	}
	r.cancelBtn, r.upBtn, r.downBtn, r.showBtn = cancel, up, down, show
	btns := container.NewHBox(r.pauseBtn, cancel, up, down, show)
	r.obj = container.NewVBox(container.NewBorder(nil, nil, nil, btns, r.title), r.cur, r.bar, r.stats, widget.NewSeparator())
	return r
}

func (v *jobsView) update() {
	for i, j := range v.order() {
		r := v.rows[j]
		if r == nil {
			continue
		}
		mark := ""
		if i == v.sel {
			mark = "▸ "
		}
		setVisible(r.pauseBtn, j.state == jobRunning)
		setVisible(r.cancelBtn, j.active())
		setVisible(r.upBtn, j.state == jobQueued)
		setVisible(r.downBtn, j.state == jobQueued)
		setVisible(r.showBtn, j.state == jobRunning && j.dlg != nil)
		setVisible(r.bar, j.state != jobQueued)
		kind := ""
		if j.queued {
			kind = " (queue)"
		}
		r.title.SetText(fmt.Sprintf(tr("%s#%d %s%s — %s"), mark, j.id, j.title, kind, j.state))
		switch j.state {
		case jobQueued:
			r.cur.SetText(tr("waiting for the operations before it"))
			r.bar.SetValue(0)
			r.stats.SetText("")
		case jobRunning:
			r.cur.SetText(j.pr.Current())
			r.bar.SetValue(j.pr.Fraction())
			r.stats.SetText(jobStats(j))
		default:
			if j.state == jobDone {
				r.bar.SetValue(1)
			} else {
				r.bar.SetValue(j.pr.Fraction())
			}
			msg := fmt.Sprintf(tr("%s   finished %s"), jobStats(j), j.ended.Format("15:04:05"))
			if j.err != nil && j.state == jobFailed {
				msg = j.err.Error()
			}
			r.cur.SetText("")
			r.stats.SetText(msg)
		}
		if j.state == jobRunning && j.pr.Paused() {
			r.pauseBtn.SetIcon(theme.MediaPlayIcon())
		} else {
			r.pauseBtn.SetIcon(theme.MediaPauseIcon())
		}
	}
}

func setVisible(o fyne.CanvasObject, on bool) {
	if on && !o.Visible() {
		o.Show()
	} else if !on && o.Visible() {
		o.Hide()
	}
}

func (v *jobsView) key(ev *fyne.KeyEvent) {
	ctrl := currentModifiers()&fyne.KeyModifierControl != 0
	j := v.selected()
	switch ev.Name {
	case fyne.KeyEscape:
		v.frame.Close()
	case fyne.KeyDown:
		if ctrl && j != nil {
			v.m.move(j, 1)
			v.sel = min(v.sel+1, len(v.m.list)-1)
			v.update()
			return
		}
		v.sel = min(v.sel+1, max(len(v.m.list)-1, 0))
		v.update()
	case fyne.KeyUp:
		if ctrl && j != nil {
			v.m.move(j, -1)
			v.sel = max(v.sel-1, 0)
			v.update()
			return
		}
		v.sel = max(v.sel-1, 0)
		v.update()
	case fyne.KeySpace:
		if j != nil {
			v.m.togglePause(j)
		}
	case fyne.KeyDelete:
		if j != nil {
			v.m.cancelJob(j)
		}
	}
}

// ---------------------------------------------------------------- toolbar indicator

func (a *App) jobsIndicator() fyne.CanvasObject {
	b := widget.NewButtonWithIcon("", theme.HistoryIcon(), a.toggleJobs)
	b.Importance = widget.LowImportance
	b.Hide()
	a.jobs.indicator = b
	return container.NewCenter(b)
}

// setStatusNote shows a short note in the active panel's status line.
// clearStatusNote takes the note away if the status still shows it, and
// shows the panel's usual status line again.
func (a *App) clearStatusNote(s string) {
	if p := a.activePanel(); p != nil && p.status.Text == s {
		p.updateStatus()
	}
}

func (a *App) setStatusNote(s string) {
	// a tool shown over the panel (processes, machines, devices) shows it
	// in its own status line: the panel's is hidden under it
	if f := a.activeDoc(); f != nil {
		if n, ok := f.owner.(interface{ showNote(string) }); ok {
			n.showNote(s)
			return
		}
	}
	if p := a.activePanel(); p != nil {
		p.status.SetText(s)
	}
}

// viewNote is a short message a tool's status line shows for a while.
type viewNote struct {
	text string
	at   time.Time
}

// prefix is the note and a new line while it is fresh, else "".
func (n *viewNote) prefix() string {
	if n.text == "" || time.Since(n.at) > 20*time.Second {
		return ""
	}
	return n.text + "\n"
}

func (n *viewNote) set(s string) { n.text, n.at = s, time.Now() }

package ui

import (
	"context"
	"errors"
	"fmt"
	"os"
	osuser "os/user"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"time"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/dialog"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"

	"twinfm/internal/procs"
	"twinfm/internal/services"
	"twinfm/internal/vfs"
)

// procCols are the columns' shares of the row's width.
var procCols = []float32{0.07, 0.14, 0.12, 0.07, 0.09, 0.1, 0.41}

// procColMin is the text each column must fit whatever the panel's width
// (PID, CPU, memory); "" for none.
var procColMin = []string{"9999999", "", "", "100.0", "999.9 MB", "", ""}

// colsLayout places objects side by side, each with its share of the width.
// A column with a minimum text keeps at least its width; the others share
// what is left. In a half-window panel at 150 % a share alone cut PIDs to
// "43…".
type colsLayout struct {
	shares []float32
	mins   []string
}

func (l colsLayout) widths(total float32) []float32 {
	ws := make([]float32, len(l.shares))
	fixed, rest := float32(0), float32(0)
	for i, sh := range l.shares {
		ws[i] = total * sh
		if i < len(l.mins) && l.mins[i] != "" {
			m := fyne.MeasureText(l.mins[i], theme.TextSize(), fyne.TextStyle{Monospace: true}).Width + 2*theme.InnerPadding()
			ws[i] = max(ws[i], m)
			fixed += ws[i]
		} else {
			rest += sh
		}
	}
	if left := total - fixed; rest > 0 && left > 0 {
		for i, sh := range l.shares {
			if i >= len(l.mins) || l.mins[i] == "" {
				ws[i] = left * sh / rest
			}
		}
	}
	return ws
}

func (l colsLayout) Layout(objs []fyne.CanvasObject, size fyne.Size) {
	ws := l.widths(size.Width)
	x := float32(0)
	for i, o := range objs {
		o.Move(fyne.NewPos(x, 0))
		o.Resize(fyne.NewSize(ws[i], size.Height))
		x += ws[i]
	}
}

func (l colsLayout) MinSize(objs []fyne.CanvasObject) fyne.Size {
	h := float32(0)
	for _, o := range objs {
		h = max(h, o.MinSize().Height)
	}
	return fyne.NewSize(100, h)
}

// procView lists the running processes in a panel.
type procView struct {
	a       *App
	frame   *docFrame
	list    *docList
	filterL *widget.Label
	status  *widget.Label
	body    *fyne.Container
	heads   []*widget.Button
	headTxt []string
	sampler *procs.Sampler
	all     []procs.Proc
	items   []procs.Proc
	filter  string
	sortBy  int // column: 0 PID, 1 name, 2 user, 3 CPU, 4 memory
	mine    bool
	me      string
	cur     int
	err     error
	ctx     context.Context
	cancel  context.CancelFunc
	note    viewNote
}

func (a *App) showProcesses() { a.openProcesses() }

func (a *App) openProcesses() *procView {
	v := &procView{a: a, sampler: procs.NewSampler(), sortBy: 3}
	if u, err := osuser.Current(); err == nil {
		v.me = u.Username
	}
	v.ctx, v.cancel = context.WithCancel(context.Background())
	fr := newDocFrame(a)
	fr.owner = v
	fr.title = tr("Processes")
	v.frame = fr
	fr.onClosed = v.cancel
	btn := func(label string, icon fyne.Resource, fn func()) *widget.Button {
		b := widget.NewButtonWithIcon(label, icon, func() { fn(); fr.focus() })
		b.Importance = widget.LowImportance
		return b
	}
	mineB := btn(tr("Only mine (Ctrl+U)"), theme.AccountIcon(), v.toggleMine)
	header, _ := docHeader(tr("Processes"),
		mineB,
		btn("", theme.DeleteIcon(), func() { v.end(false) }),
		btn("", theme.InfoIcon(), v.details),
		btn(aiName, theme.QuestionIcon(), func() { v.askClaude() }),
		btn("", theme.ViewFullScreenIcon(), func() { fr.toggleMaximize() }),
		btn("", theme.CancelIcon(), fr.Close))
	names := []string{tr("PID"), tr("Name"), tr("User"), tr("CPU"), tr("Memory"), tr("Ports"), tr("Command line")}
	var headObjs []fyne.CanvasObject
	for i, n := range names {
		i := i
		b := widget.NewButton(n, func() { v.setSort(i); fr.focus() })
		b.Importance = widget.LowImportance
		b.Alignment = widget.ButtonAlignLeading
		if i > 4 {
			b.Disable() // not sortable
		}
		v.heads = append(v.heads, b)
		v.headTxt = append(v.headTxt, n)
		headObjs = append(headObjs, b)
	}
	v.markSort()
	v.list = newDocList(v.frame, func() int { return len(v.items) },
		func() fyne.CanvasObject {
			var cells []fyne.CanvasObject
			for i := range procCols {
				l := widget.NewLabel("")
				l.Truncation = fyne.TextTruncateEllipsis
				switch i {
				case 1:
					l.TextStyle.Bold = true
				case 0, 3, 4:
					l.TextStyle.Monospace = true
				case 6:
					l.Importance = widget.LowImportance
				}
				cells = append(cells, l)
			}
			return container.New(colsLayout{procCols, procColMin}, cells...)
		},
		func(i widget.ListItemID, o fyne.CanvasObject) {
			if i >= len(v.items) {
				return
			}
			p := v.items[i]
			c := o.(*fyne.Container).Objects
			cpu := c[3].(*widget.Label)
			switch {
			case p.CPU >= 50:
				cpu.Importance = widget.DangerImportance
			case p.CPU >= 10:
				cpu.Importance = widget.WarningImportance
			default:
				cpu.Importance = widget.MediumImportance
			}
			c[0].(*widget.Label).SetText(strconv.Itoa(int(p.PID)))
			c[1].(*widget.Label).SetText(p.Name)
			c[2].(*widget.Label).SetText(p.User)
			cpu.SetText(fmt.Sprintf("%.1f", p.CPU))
			c[4].(*widget.Label).SetText(humanSize(int64(p.RSS)))
			c[5].(*widget.Label).SetText(strings.Join(p.Ports, ", "))
			c[6].(*widget.Label).SetText(p.Short(300))
		})
	v.list.OnSelected = func(i widget.ListItemID) { v.cur = i; v.updateStatus(); fr.focusAfterTap(v.list) }
	v.filterL = widget.NewLabel("")
	v.filterL.Hide()
	v.status = widget.NewLabel("")
	v.status.Truncation = fyne.TextTruncateEllipsis
	v.body = container.NewBorder(container.NewVBox(header, v.filterL, container.New(colsLayout{procCols, procColMin}, headObjs...)),
		v.status, nil, nil, v.list)
	fr.SetContent(v.body)
	fr.onKey = v.key
	fr.onRune = func(r rune) {
		if r == ' ' && v.filter == "" {
			return
		}
		v.setFilter(v.filter + string(r))
	}
	fr.shortcuts["Ctrl+U"] = v.toggleMine
	if runtime.GOOS == "linux" {
		fr.shortcuts["Ctrl+O"] = v.procFolder
		fr.shortcuts["Ctrl+Y"] = v.toService
		fr.shortcuts["Ctrl+K"] = func() { v.signalMenu() }
	}
	fr.shortcuts["Ctrl+I"] = func() { v.askClaude() }
	fr.shortcuts["Ctrl+M"] = v.memory
	a.activePanel().other().openDoc(fr)
	fr.focus()
	v.updateStatus()
	go v.poll()
	return v
}

func (v *procView) key(ev *fyne.KeyEvent) {
	move := func(to int) {
		if len(v.items) > 0 {
			v.list.Select(max(0, min(to, len(v.items)-1)))
		}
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
		v.goToProgram()
	case fyne.KeyF3:
		v.details()
	case fyne.KeyDelete, fyne.KeyF8:
		v.end(currentModifiers()&fyne.KeyModifierShift != 0)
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

func (v *procView) setFilter(f string) {
	v.filter = f
	if f == "" {
		v.filterL.Hide()
	} else {
		v.filterL.SetText(tr("Filter: ") + f + "   " + tr("(Esc clears)"))
		v.filterL.Show()
	}
	v.body.Refresh()
	v.apply()
}

func (v *procView) setSort(col int) {
	v.sortBy = col
	v.markSort()
	v.apply()
}

func (v *procView) markSort() {
	for i, b := range v.heads {
		if i == v.sortBy {
			b.SetText(v.headTxt[i] + " ▾")
		} else {
			b.SetText(v.headTxt[i])
		}
	}
}

func (v *procView) toggleMine() {
	v.mine = !v.mine
	v.apply()
}

// matches tells whether the process fits the filter: its name, user,
// command line, PID or a port (":8080" or "8080").
func (v *procView) matches(p procs.Proc, f string) bool {
	if f == "" {
		return true
	}
	if strings.Contains(strings.ToLower(p.Name), f) || strings.Contains(strings.ToLower(p.Cmdline), f) ||
		strings.Contains(strings.ToLower(p.User), f) || strconv.Itoa(int(p.PID)) == f {
		return true
	}
	port := strings.TrimPrefix(f, ":")
	for _, pt := range p.Ports {
		if strings.HasSuffix(pt, " "+port) {
			return true
		}
	}
	return false
}

// apply filters and sorts, keeping the cursor on the same process.
func (v *procView) apply() {
	var pid int32 = -1
	if p, ok := v.current(); ok {
		pid = p.PID
	}
	f := strings.ToLower(v.filter)
	v.items = v.items[:0:0]
	for _, p := range v.all {
		if (!v.mine || p.User == v.me) && v.matches(p, f) {
			v.items = append(v.items, p)
		}
	}
	less := map[int]func(a, b procs.Proc) bool{
		0: func(a, b procs.Proc) bool { return a.PID < b.PID },
		1: func(a, b procs.Proc) bool { return strings.ToLower(a.Name) < strings.ToLower(b.Name) },
		2: func(a, b procs.Proc) bool { return a.User < b.User },
		3: func(a, b procs.Proc) bool { return a.CPU > b.CPU },
		4: func(a, b procs.Proc) bool { return a.RSS > b.RSS },
	}[v.sortBy]
	sort.SliceStable(v.items, func(i, j int) bool { return less(v.items[i], v.items[j]) })
	v.cur = min(v.cur, max(0, len(v.items)-1))
	for i, p := range v.items {
		if p.PID == pid {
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

func (v *procView) poll() {
	for {
		ctx, cancel := context.WithTimeout(v.ctx, 20*time.Second)
		ps, err := v.sampler.Sample(ctx)
		cancel()
		uiDo(func() {
			if v.ctx.Err() != nil {
				return
			}
			v.err = err
			if err == nil {
				v.all = ps
				v.apply()
			}
			v.updateStatus()
		})
		select {
		case <-v.ctx.Done():
			return
		case <-time.After(3 * time.Second):
		}
	}
}

func (v *procView) current() (procs.Proc, bool) {
	if v.cur < 0 || v.cur >= len(v.items) {
		return procs.Proc{}, false
	}
	return v.items[v.cur], true
}

func (v *procView) updateStatus() {
	if v.err != nil {
		v.status.Importance = widget.DangerImportance
		v.status.SetText(v.err.Error())
		return
	}
	v.status.Importance = widget.MediumImportance
	s := fmt.Sprintf(tr("%d processes"), len(v.all))
	if len(v.items) != len(v.all) {
		s = fmt.Sprintf(tr("%d of %d"), len(v.items), len(v.all)) + " · " + s
	}
	if v.mine {
		s += " · " + tr("only mine")
	}
	keys := trAI("type to filter (name, command, user, PID, :port)   Enter: the program's folder   F3: details   Del: end   Shift+Del: kill   Ctrl+I: ask Claude")
	if runtime.GOOS == "linux" {
		keys += "   " + tr("Ctrl+O: its /proc folder   Ctrl+Y: its service   Ctrl+K: signal, pause, priority")
	}
	keys += "   " + tr("Ctrl+M: its memory")
	v.status.SetText(v.note.prefix() + s + "   " + keys)
}

// end asks, then ends the process: politely, or at once with force.
func (v *procView) end(force bool) {
	p, ok := v.current()
	if !ok {
		return
	}
	title, msg, okText := tr("End process"), fmt.Sprintf(tr("End %s (PID %d)? It is asked to quit and may save its work first."), p.Name, p.PID), tr("End")
	if force {
		title, msg, okText = tr("Kill process"), fmt.Sprintf(tr("Kill %s (PID %d) at once? It cannot save anything."), p.Name, p.PID), tr("Kill")
	}
	confirm(v.a.win, title, msg, okText, func(ok bool) {
		v.frame.focus()
		if !ok {
			return
		}
		sig := "TERM"
		if force {
			sig = "KILL"
		}
		go func() {
			err := procs.Kill(v.ctx, p.PID, force)
			uiDo(func() {
				if err != nil && runtime.GOOS == "linux" && errors.Is(err, os.ErrPermission) {
					v.asAdmin(p, func(ctx context.Context) error { return procs.Signal(ctx, p.PID, sig, true) })
					return
				}
				if err != nil {
					v.a.showError(err)
				}
			})
		}()
	})
}

// goToProgram opens the folder of the process's program in the panel the
// view was opened from, with the cursor on it.
func (v *procView) goToProgram() {
	p, ok := v.current()
	if !ok || p.Exe == "" {
		return
	}
	pn := v.frame.from
	if pn == nil || pn == v.frame.panel {
		pn = v.frame.panel.other()
	}
	pn.showFiles()
	v.a.navigateAddress(pn, filepath.Dir(p.Exe))
	pn.focus()
}

func (v *procView) details() {
	p, ok := v.current()
	if !ok {
		return
	}
	v.a.showText(fmt.Sprintf("%s (PID %d)", p.Name, p.PID), v.describe(p))
}

// describe is the process in plain text, with its parents and children.
func (v *procView) describe(p procs.Proc) string {
	byPID := map[int32]procs.Proc{}
	for _, x := range v.all {
		byPID[x.PID] = x
	}
	var sb strings.Builder
	fmt.Fprintf(&sb, "%s\nPID %d, %s %s\n", p.Name, p.PID, tr("user"), p.User)
	fmt.Fprintf(&sb, "CPU %.1f %%, %s %s\n", p.CPU, tr("memory"), humanSize(int64(p.RSS)))
	if !p.Started.IsZero() {
		fmt.Fprintf(&sb, "%s %s\n", tr("started"), p.Started.Format("2006-01-02 15:04:05"))
	}
	if p.Exe != "" {
		fmt.Fprintf(&sb, "%s %s\n", tr("program"), p.Exe)
	}
	if len(p.Ports) > 0 {
		fmt.Fprintf(&sb, "%s %s\n", tr("listens on"), strings.Join(p.Ports, ", "))
	} else if runtime.GOOS == "linux" && os.Geteuid() != 0 && p.User != "" && p.User != currentUser() {
		sb.WriteString(tr("ports: only root sees the sockets of another user's process") + "\n")
	}
	if runtime.GOOS == "linux" {
		if u, user := procs.Unit(p.PID); u != "" {
			scope := tr("system service")
			if user {
				scope = tr("user service")
			}
			fmt.Fprintf(&sb, "%s %s (%s, Ctrl+Y)\n", tr("runs in"), u, scope)
		}
	}
	fmt.Fprintf(&sb, "\n%s\n%s\n", tr("Command line:"), p.Cmdline)
	sb.WriteString("\n" + tr("Parents:") + "\n")
	for pp, n := p.PPID, 0; pp > 0 && n < 30; n++ {
		x, ok := byPID[pp]
		if !ok {
			fmt.Fprintf(&sb, "  %d\n", pp)
			break
		}
		fmt.Fprintf(&sb, "  %d %s\n", x.PID, x.Short(120))
		pp = x.PPID
	}
	var kids []string
	for _, x := range v.all {
		if x.PPID == p.PID {
			kids = append(kids, fmt.Sprintf("  %d %s", x.PID, x.Short(120)))
		}
	}
	if len(kids) > 0 {
		sb.WriteString("\n" + tr("Children:") + "\n" + strings.Join(kids, "\n") + "\n")
	}
	if runtime.GOOS == "linux" {
		sb.WriteString(openFilesText(p.PID))
	}
	return sb.String()
}

// askClaude starts a conversation about the process.
func (v *procView) askClaude() {
	p, ok := v.current()
	if !ok {
		return
	}
	material := "<process>\n" + v.describe(p) + "</process>\n"
	ask := v.a.showAsk(p.Name, material, fmt.Sprintf(tr("the details of %s, with its command line"), p.Name))
	ask.input.SetText(tr("What is this process? Is it all right that it runs and uses this much?"))
}

// openFilesText lists the files a process holds open, sockets and pipes
// counted: what keeps a file or a disk busy.
func openFilesText(pid int32) string {
	fs, err := procs.OpenFiles(pid)
	if err != nil {
		if errors.Is(err, os.ErrPermission) {
			return "\n" + tr("Open files: only root sees them for another user's process.") + "\n"
		}
		return ""
	}
	var files []string
	other := map[string]int{}
	for _, o := range fs {
		if o.IsPath() {
			files = append(files, fmt.Sprintf("  %d  %s", o.FD, o.Target))
			continue
		}
		kind, _, _ := strings.Cut(o.Target, ":")
		other[kind]++
	}
	var sb strings.Builder
	fmt.Fprintf(&sb, "\n%s (%d)\n", tr("Open files:"), len(files))
	const most = 60
	for i, f := range files {
		if i == most {
			fmt.Fprintf(&sb, "  … %d %s\n", len(files)-most, tr("more (Ctrl+O, fd folder)"))
			break
		}
		sb.WriteString(f + "\n")
	}
	if len(other) > 0 {
		var kinds []string
		for k, n := range other {
			kinds = append(kinds, fmt.Sprintf("%s %d", k, n))
		}
		sort.Strings(kinds)
		sb.WriteString("  " + strings.Join(kinds, ", ") + "\n")
	}
	return sb.String()
}

// procFolder shows the process's /proc folder read-only in the panel
// next to the list: open files (fd), cwd, environ, status, maps, limits.
func (v *procView) procFolder() {
	p, ok := v.current()
	if !ok {
		return
	}
	f := vfs.NewProcFS(int(p.PID), p.Name)
	pn := v.frame.panel.other()
	pn.showFiles()
	pn.navigate(f, vfs.ProcDir(int(p.PID)), nil, "")
	v.a.setActive(pn)
	pn.focus()
}

// toService opens the Services view on the unit the process runs in.
func (v *procView) toService() {
	p, ok := v.current()
	if !ok {
		return
	}
	u, user := procs.Unit(p.PID)
	if u == "" {
		v.a.setStatusNote(fmt.Sprintf(tr("%s runs in no systemd service"), p.Name))
		return
	}
	mgr, ok := services.Find(user)
	if !ok {
		v.a.setStatusNote(tr("systemctl was not found"))
		return
	}
	sv := v.a.openServices(mgr)
	sv.setFilter(strings.TrimSuffix(u, ".service"))
}

// procAction is one choice of the signal menu.
type procAction struct {
	key   rune
	label string
	do    func(ctx context.Context, admin bool) error
}

// signalMenu offers the signals and priority changes for the process
// under the cursor: reload, pause, resume, lower or raise its priority.
func (v *procView) signalMenu() *dialog.CustomDialog {
	p, ok := v.current()
	if !ok {
		return nil
	}
	nice, _ := procs.Nice(p.PID)
	sig := func(s string) func(context.Context, bool) error {
		return func(ctx context.Context, admin bool) error { return procs.Signal(ctx, p.PID, s, admin) }
	}
	acts := []procAction{
		{'1', tr("Reload its settings (SIGHUP)"), sig("HUP")},
		{'2', tr("Pause it (SIGSTOP)"), sig("STOP")},
		{'3', tr("Resume it (SIGCONT)"), sig("CONT")},
		{'4', fmt.Sprintf(tr("Lower its priority (nice %d → %d)"), nice, min(19, nice+5)), func(ctx context.Context, admin bool) error {
			return procs.Renice(ctx, p.PID, nice+5, admin)
		}},
		{'5', fmt.Sprintf(tr("Raise its priority (nice %d → %d, administrator)"), nice, max(-20, nice-5)), func(ctx context.Context, admin bool) error {
			return procs.Renice(ctx, p.PID, nice-5, admin)
		}},
	}
	var d *dialog.CustomDialog
	box := container.NewVBox()
	k := newKeyCatcher()
	k.runes = map[rune]func(){}
	for _, act := range acts {
		act := act
		run := func() {
			d.Hide()
			v.runAction(p, act)
		}
		b := widget.NewButton(string(act.key)+"   "+act.label, run)
		b.Alignment = widget.ButtonAlignLeading
		box.Add(b)
		k.runes[act.key] = run
	}
	k.onEsc = func() { d.Hide() }
	d = dialog.NewCustom(fmt.Sprintf("%s (PID %d)", p.Name, p.PID), tr("Cancel"), container.NewStack(k, box), v.a.win)
	d.SetOnClosed(func() { v.frame.focus() })
	showDialog(v.a.win, d)
	v.a.win.Canvas().Focus(k)
	return d
}

// runAction does a menu choice; a process of another user is offered to
// the administrator.
func (v *procView) runAction(p procs.Proc, act procAction) {
	go func() {
		err := act.do(v.ctx, false)
		uiDo(func() {
			if errors.Is(err, procs.ErrNotYours) {
				v.asAdmin(p, func(ctx context.Context) error { return act.do(ctx, true) })
				return
			}
			if err != nil {
				v.a.showError(err)
				return
			}
			v.a.setStatusNote(fmt.Sprintf(tr("%s: %s"), p.Name, strings.TrimSpace(act.label)))
		})
	}()
}

// asAdmin asks, then does fn as the administrator (the desktop's password
// dialog), for a process of another user or a higher priority.
func (v *procView) asAdmin(p procs.Proc, fn func(ctx context.Context) error) {
	msg := fmt.Sprintf(tr("%s (PID %d) belongs to %s, or this needs the administrator. Do it as the administrator? The system asks for the password."), p.Name, p.PID, p.User)
	confirm(v.a.win, tr("Administrator"), msg, tr("Continue"), func(ok bool) {
		v.frame.focus()
		if !ok {
			return
		}
		go func() {
			ctx, cancel := context.WithTimeout(v.ctx, 3*time.Minute)
			err := fn(ctx)
			cancel()
			uiDo(func() {
				if err != nil {
					v.a.showError(err)
				}
			})
		}()
	})
}

// currentUser is the login name TwinFM runs as.
func currentUser() string {
	if u, err := osuser.Current(); err == nil {
		return u.Username
	}
	return ""
}

func (v *procView) showNote(s string) { v.note.set(s); v.updateStatus() }

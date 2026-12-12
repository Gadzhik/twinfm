package ui

import (
	"context"
	"encoding/json"
	"fmt"
	"os/exec"
	"strings"
	"time"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"

	"twinfm/internal/containers"
)

// ctrView lists the containers of Docker or Podman in a panel.
type ctrView struct {
	a      *App
	eng    containers.Engine
	frame  *docFrame
	list   *docList
	status *widget.Label
	items  []containers.Container
	cur    int
	err    error
	busy   string // the action running, for the status line
	ctx    context.Context
	cancel context.CancelFunc
}

// showContainers opens the container list in the other panel.
func (a *App) showContainers() {
	eng, ok := containers.Detect()
	if !ok {
		a.info(tr("Containers"), tr("Neither docker nor podman was found in PATH."))
		return
	}
	a.openContainers(eng)
}

func (a *App) openContainers(eng containers.Engine) *ctrView {
	return a.openContainersIn(eng, a.activePanel().other())
}

// openContainersIn opens the container list in panel p.
func (a *App) openContainersIn(eng containers.Engine, p *Panel) *ctrView {
	v := &ctrView{a: a, eng: eng}
	v.ctx, v.cancel = context.WithCancel(context.Background())
	fr := newDocFrame(a)
	fr.owner = v
	fr.title = tr("Containers")
	v.frame = fr
	fr.onClosed = v.cancel
	btn := func(label string, icon fyne.Resource, fn func()) *widget.Button {
		b := widget.NewButtonWithIcon(label, icon, func() { fn(); fr.focus() })
		b.Importance = widget.LowImportance
		return b
	}
	header, _ := docHeader(fmt.Sprintf(tr("Containers — %s"), eng.Name),
		btn("", theme.MediaPlayIcon(), v.startStop), // the keys are in the status line
		btn("", theme.MediaReplayIcon(), func() { v.do("restart") }),
		btn("", theme.ListIcon(), func() { v.logs() }),
		btn("", theme.ComputerIcon(), v.shell),
		btn("", theme.FolderOpenIcon(), v.files),
		btn(tr("Images (2)"), nil, func() { a.openResources(v.eng, "images", fr.panel) }),
		btn(tr("Volumes (3)"), nil, func() { a.openResources(v.eng, "volumes", fr.panel) }),
		btn(aiName, theme.QuestionIcon(), func() { v.askClaude() }),
		btn("", theme.ViewRefreshIcon(), v.refresh),
		btn("", theme.ViewFullScreenIcon(), func() { fr.toggleMaximize() }),
		btn("", theme.CancelIcon(), fr.Close))
	v.list = newDocList(v.frame, func() int { return len(v.items) },
		func() fyne.CanvasObject {
			state := widget.NewLabel("●")
			name := widget.NewLabel("")
			name.TextStyle.Bold = true
			name.Truncation = fyne.TextTruncateEllipsis
			img := widget.NewLabel("")
			img.Truncation = fyne.TextTruncateEllipsis
			st := widget.NewLabel("")
			st.Truncation = fyne.TextTruncateEllipsis
			ports := widget.NewLabel("")
			ports.Truncation = fyne.TextTruncateEllipsis
			ports.Importance = widget.LowImportance
			return container.NewBorder(nil, nil, state, nil, container.NewGridWithColumns(4, name, img, st, ports))
		},
		func(i widget.ListItemID, o fyne.CanvasObject) {
			if i >= len(v.items) {
				return
			}
			c := v.items[i]
			b := o.(*fyne.Container)
			grid := b.Objects[0].(*fyne.Container)
			state := b.Objects[1].(*widget.Label)
			switch c.State {
			case "running":
				state.Importance = widget.SuccessImportance
			case "paused", "restarting":
				state.Importance = widget.WarningImportance
			case "dead":
				state.Importance = widget.DangerImportance
			default:
				state.Importance = widget.LowImportance
			}
			state.Refresh()
			grid.Objects[0].(*widget.Label).SetText(c.Name)
			grid.Objects[1].(*widget.Label).SetText(c.Image)
			grid.Objects[2].(*widget.Label).SetText(c.Status)
			grid.Objects[3].(*widget.Label).SetText(c.Ports)
		})
	v.list.OnSelected = func(i widget.ListItemID) { v.cur = i; v.updateStatus(); fr.focusAfterTap(v.list) }
	v.status = widget.NewLabel("")
	v.status.Truncation = fyne.TextTruncateEllipsis
	fr.SetContent(container.NewBorder(header, v.status, nil, nil, v.list))
	fr.onKey = v.key
	fr.onRune = func(r rune) {
		switch r {
		case 's', 'S':
			v.startStop()
		case 'r', 'R':
			v.do("restart")
		case 'p', 'P':
			v.pause()
		case 't', 'T':
			v.shell()
		case 'f', 'F':
			v.files()
		case '2':
			a.openResources(v.eng, "images", fr.panel)
		case '3':
			a.openResources(v.eng, "volumes", fr.panel)
		case 'i', 'I':
			v.inspect()
		}
	}
	fr.shortcuts["Ctrl+I"] = func() { v.askClaude() }
	fr.shortcuts["Ctrl+R"] = v.refresh
	p.openDoc(fr)
	fr.focus()
	v.updateStatus()
	go v.poll()
	return v
}

func (v *ctrView) key(ev *fyne.KeyEvent) {
	move := func(to int) {
		if len(v.items) == 0 {
			return
		}
		to = max(0, min(to, len(v.items)-1))
		v.list.Select(to) // sets v.cur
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
		move(v.cur - 10)
	case fyne.KeyPageDown:
		move(v.cur + 10)
	case fyne.KeyReturn, fyne.KeyEnter:
		v.logs()
	case fyne.KeyDelete, fyne.KeyF8:
		v.remove()
	case fyne.KeyF3:
		v.inspect()
	case fyne.KeyEscape, fyne.KeyF10:
		v.frame.Close()
	}
}

// poll lists the containers now and every 3 seconds while the view is open.
func (v *ctrView) poll() {
	for {
		v.load()
		select {
		case <-v.ctx.Done():
			return
		case <-time.After(3 * time.Second):
		}
	}
}

func (v *ctrView) load() {
	ctx, cancel := context.WithTimeout(v.ctx, 20*time.Second)
	cs, err := v.eng.List(ctx)
	cancel()
	if v.ctx.Err() != nil {
		return
	}
	uiDo(func() { v.set(cs, err) })
}

// set shows a new list, keeping the cursor on the same container.
func (v *ctrView) set(cs []containers.Container, err error) {
	if v.ctx.Err() != nil {
		return
	}
	v.err = err
	if err != nil {
		v.updateStatus()
		return
	}
	id := ""
	if c, ok := v.current(); ok {
		id = c.ID
	}
	v.items = cs
	v.cur = min(v.cur, max(0, len(cs)-1))
	for i, c := range cs {
		if c.ID == id {
			v.cur = i
		}
	}
	v.list.Refresh()
	if len(cs) > 0 {
		v.list.Select(v.cur)
	}
	v.updateStatus()
}

func (v *ctrView) refresh() { go v.load() }

func (v *ctrView) current() (containers.Container, bool) {
	if v.cur < 0 || v.cur >= len(v.items) {
		return containers.Container{}, false
	}
	return v.items[v.cur], true
}

func (v *ctrView) updateStatus() {
	if v.err != nil {
		v.status.SetText(v.err.Error())
		v.status.Importance = widget.DangerImportance
		v.status.Refresh()
		return
	}
	v.status.Importance = widget.MediumImportance
	running := 0
	for _, c := range v.items {
		if c.Running() {
			running++
		}
	}
	s := fmt.Sprintf(tr("%d containers, %d running"), len(v.items), running)
	if v.busy != "" {
		s += "   " + v.busy
	}
	v.status.SetText(s + "   " + trAI("Enter: log   S: start / stop   R: restart   P: pause   T: shell   F: files   2: images   3: volumes   F3: details   Del: remove   Ctrl+I: ask Claude"))
}

// do runs an action on the current container, then lists them again.
func (v *ctrView) do(verb string) {
	c, ok := v.current()
	if !ok {
		return
	}
	v.busy = fmt.Sprintf(tr("%s: %s…"), c.Name, verb)
	v.updateStatus()
	go func() {
		ctx, cancel := context.WithTimeout(v.ctx, 2*time.Minute)
		err := v.eng.Do(ctx, verb, c.ID)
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

func (v *ctrView) startStop() {
	c, ok := v.current()
	if !ok {
		return
	}
	switch {
	case c.State == "paused":
		v.do("unpause")
	case c.Running():
		v.do("stop")
	default:
		v.do("start")
	}
}

func (v *ctrView) pause() {
	c, ok := v.current()
	if !ok {
		return
	}
	if c.State == "paused" {
		v.do("unpause")
	} else if c.State == "running" {
		v.do("pause")
	}
}

func (v *ctrView) remove() {
	c, ok := v.current()
	if !ok {
		return
	}
	if c.Running() {
		v.a.info(tr("Remove container"), fmt.Sprintf(tr("%s is running: stop it first (S)."), c.Name))
		return
	}
	confirm(v.a.win, tr("Remove container"),
		fmt.Sprintf(tr("Remove the container %s (%s)? Its own files are lost; the image and volumes stay."), c.Name, c.Image),
		tr("Remove"), func(ok bool) {
			if ok {
				v.do("rm")
			}
			v.frame.focus()
		})
}

// logs follows the container's log in the panel of the list.
func (v *ctrView) logs() *logView {
	c, ok := v.current()
	if !ok {
		return nil
	}
	return v.a.showCommandLog(fmt.Sprintf("%s logs %s", v.eng.Name, c.Name), c.Name,
		func(ctx context.Context) *exec.Cmd { return v.eng.FollowLogs(ctx, c.ID, 1000) })
}

func (v *ctrView) inspect() {
	c, ok := v.current()
	if !ok {
		return
	}
	go func() {
		js, err := v.eng.Inspect(v.ctx, c.ID)
		uiDo(func() {
			if err != nil {
				v.a.showError(err)
				return
			}
			v.a.showText(fmt.Sprintf("%s inspect %s", v.eng.Name, c.Name), js)
		})
	}()
}

func (v *ctrView) shell() {
	c, ok := v.current()
	if !ok {
		return
	}
	if c.State != "running" {
		v.a.info(tr("Shell in a container"), fmt.Sprintf(tr("%s is not running: start it first (S)."), c.Name))
		return
	}
	v.a.term.runCommand(v.eng.ShellCommand(c.ID))
}

// files opens the container's files in the panel next to the list, to
// copy to and from it with F5 like any folder.
func (v *ctrView) files() {
	c, ok := v.current()
	if !ok {
		return
	}
	if c.State != "running" {
		v.a.info(tr("Container files"), fmt.Sprintf(tr("%s is not running: start it first (S)."), c.Name))
		return
	}
	p := v.frame.panel.other()
	p.showFiles()
	p.navigate(v.eng.Files(c), "/", nil, "")
	v.a.setActive(p)
	p.focus()
}

// askClaude starts a conversation about the container: its settings
// (without the environment variables, which often hold passwords) and the
// end of its log.
func (v *ctrView) askClaude() {
	c, ok := v.current()
	if !ok {
		return
	}
	go func() {
		js, err := v.eng.Inspect(v.ctx, c.ID)
		if err != nil {
			uiDo(func() { v.a.showError(err) })
			return
		}
		logs, _ := v.eng.Logs(v.ctx, c.ID, logAskLines)
		material := ctrMaterial(v.eng.Name, c, js, logs)
		uiDo(func() {
			ask := v.a.showAsk(c.Name, material,
				fmt.Sprintf(tr("the settings of %s without its environment variables, and the last %d lines of its log"), c.Name, logAskLines))
			ask.input.SetText(tr("Is this container all right? If something is wrong, what and how do I fix it?"))
		})
	}()
}

// ctrMaterial is what Claude gets about a container.
func ctrMaterial(engine string, c containers.Container, inspect, logs string) string {
	var sb strings.Builder
	fmt.Fprintf(&sb, "<container engine=%q name=%q image=%q state=%q status=%q ports=%q>\n", engine, c.Name, c.Image, c.State, c.Status, c.Ports)
	sb.WriteString("<inspect note=\"environment variables removed\">\n" + withoutEnv(inspect) + "\n</inspect>\n")
	sb.WriteString("<log>\n" + strings.TrimRight(logs, "\n") + "\n</log>\n</container>\n")
	return sb.String()
}

// withoutEnv drops Config.Env (and Podman's top-level Env) from the inspect
// JSON. If it cannot be read, nothing of it is sent.
func withoutEnv(js string) string {
	var arr []map[string]any
	if err := json.Unmarshal([]byte(js), &arr); err != nil {
		return "(not shown)"
	}
	for _, m := range arr {
		delete(m, "Env")
		if cfg, ok := m["Config"].(map[string]any); ok {
			delete(cfg, "Env")
		}
	}
	b, _ := json.MarshalIndent(arr, "", " ")
	return string(b)
}

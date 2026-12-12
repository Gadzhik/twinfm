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

	"twinfm/internal/containers"
)

// resView lists the images or the volumes of Docker or Podman.
type resView struct {
	a      *App
	eng    containers.Engine
	kind   string // "images" or "volumes"
	frame  *docFrame
	list   *docList
	status *widget.Label
	images []containers.Image
	vols   []containers.Volume
	cur    int
	err    error
	busy   string
}

func (a *App) openResources(eng containers.Engine, kind string, p *Panel) *resView {
	v := &resView{a: a, eng: eng, kind: kind}
	fr := newDocFrame(a)
	fr.owner = v
	v.frame = fr
	btn := func(label string, icon fyne.Resource, fn func()) *widget.Button {
		b := widget.NewButtonWithIcon(label, icon, func() { fn(); fr.focus() })
		b.Importance = widget.LowImportance
		return b
	}
	title := tr("Images — %s")
	if kind == "volumes" {
		title = tr("Volumes — %s")
	}
	fr.title = fmt.Sprintf(title, eng.Name)
	buttons := []fyne.CanvasObject{
		btn(tr("Containers (1)"), nil, func() { a.openContainersIn(eng, fr.panel) }),
	}
	if kind == "images" {
		buttons = append(buttons, btn(tr("Volumes (3)"), nil, func() { a.openResources(eng, "volumes", fr.panel) }),
			btn("", theme.DownloadIcon(), v.pull))
	} else {
		buttons = append(buttons, btn(tr("Images (2)"), nil, func() { a.openResources(eng, "images", fr.panel) }))
	}
	buttons = append(buttons, btn("", theme.DeleteIcon(), v.remove),
		btn(aiName, theme.QuestionIcon(), func() { v.askClaude() }),
		btn("", theme.ViewRefreshIcon(), v.refresh),
		btn("", theme.ViewFullScreenIcon(), func() { fr.toggleMaximize() }),
		btn("", theme.CancelIcon(), fr.Close))
	header, _ := docHeader(fr.title, buttons...)
	v.list = newDocList(v.frame, v.count,
		func() fyne.CanvasObject {
			name := widget.NewLabel("")
			name.TextStyle.Bold = true
			name.Truncation = fyne.TextTruncateEllipsis
			a2, a3, users := widget.NewLabel(""), widget.NewLabel(""), widget.NewLabel("")
			users.Truncation = fyne.TextTruncateEllipsis
			return container.NewGridWithColumns(4, name, a2, a3, users)
		},
		func(i widget.ListItemID, o fyne.CanvasObject) {
			g := o.(*fyne.Container).Objects
			lbl := func(k int) *widget.Label { return g[k].(*widget.Label) }
			var cols [4]string
			var users []string
			if v.kind == "images" {
				if i >= len(v.images) {
					return
				}
				im := v.images[i]
				cols = [4]string{im.Ref(), im.Size, im.Created, ""}
				users = im.Users
				if im.Dangling() {
					cols[3] = tr("no name (left by a newer build)")
				}
			} else {
				if i >= len(v.vols) {
					return
				}
				vol := v.vols[i]
				cols = [4]string{vol.Name, vol.Driver, "", ""}
				users = vol.Users
			}
			if len(users) > 0 {
				cols[3] = tr("used by ") + strings.Join(users, ", ")
				lbl(3).Importance = widget.SuccessImportance
			} else {
				if cols[3] == "" {
					cols[3] = tr("not used")
				}
				lbl(3).Importance = widget.LowImportance
			}
			for k, s := range cols {
				lbl(k).SetText(s)
			}
			lbl(3).Refresh()
		})
	v.list.OnSelected = func(i widget.ListItemID) { v.cur = i; v.updateStatus(); fr.focusAfterTap(v.list) }
	v.status = widget.NewLabel("")
	v.status.Truncation = fyne.TextTruncateEllipsis
	fr.SetContent(container.NewBorder(header, v.status, nil, nil, v.list))
	fr.onKey = v.key
	fr.onRune = func(r rune) {
		switch r {
		case '1':
			a.openContainersIn(eng, fr.panel)
		case '2':
			if kind != "images" {
				a.openResources(eng, "images", fr.panel)
			}
		case '3':
			if kind != "volumes" {
				a.openResources(eng, "volumes", fr.panel)
			}
		case 'u', 'U', 'г', 'Г':
			v.pull()
		}
	}
	fr.shortcuts["Ctrl+I"] = func() { v.askClaude() }
	fr.shortcuts["Ctrl+R"] = v.refresh
	p.openDoc(fr)
	fr.focus()
	v.status.SetText(tr("Reading…"))
	v.refresh()
	return v
}

func (v *resView) count() int {
	if v.kind == "images" {
		return len(v.images)
	}
	return len(v.vols)
}

func (v *resView) refresh() {
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		var is []containers.Image
		var vs []containers.Volume
		var err error
		if v.kind == "images" {
			var cs []containers.Container
			if cs, err = v.eng.List(ctx); err == nil {
				is, err = v.eng.Images(ctx, cs)
			}
		} else {
			vs, err = v.eng.Volumes(ctx)
		}
		uiDo(func() {
			if v.frame.closed {
				return
			}
			v.err = err
			if err == nil {
				v.images, v.vols = is, vs
				v.cur = min(v.cur, max(0, v.count()-1))
				v.list.Refresh()
				if v.count() > 0 {
					v.list.Select(v.cur)
				}
			}
			v.updateStatus()
		})
	}()
}

func (v *resView) updateStatus() {
	if v.err != nil {
		v.status.SetText(v.err.Error())
		v.status.Importance = widget.DangerImportance
		v.status.Refresh()
		return
	}
	v.status.Importance = widget.MediumImportance
	unused := 0
	var s, keys string
	if v.kind == "images" {
		for _, i := range v.images {
			if len(i.Users) == 0 {
				unused++
			}
		}
		s = fmt.Sprintf(tr("%d images, %d not used by any container"), len(v.images), unused)
		keys = trAI("1: containers   3: volumes   U: pull again   F3: details   Del: remove   Ctrl+I: ask Claude what to clean up")
	} else {
		for _, vol := range v.vols {
			if len(vol.Users) == 0 {
				unused++
			}
		}
		s = fmt.Sprintf(tr("%d volumes, %d not mounted by any container"), len(v.vols), unused)
		keys = trAI("1: containers   2: images   F3: details   Del: remove   Ctrl+I: ask Claude what to clean up")
	}
	if v.busy != "" {
		s += "   " + v.busy
	}
	v.status.SetText(s + "   " + keys)
}

func (v *resView) key(ev *fyne.KeyEvent) {
	move := func(to int) {
		if n := v.count(); n > 0 {
			v.list.Select(max(0, min(to, n-1)))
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
		move(v.count() - 1)
	case fyne.KeyPageUp:
		move(v.cur - 10)
	case fyne.KeyPageDown:
		move(v.cur + 10)
	case fyne.KeyF3, fyne.KeyReturn, fyne.KeyEnter:
		v.inspect()
	case fyne.KeyDelete, fyne.KeyF8:
		v.remove()
	case fyne.KeyEscape, fyne.KeyF10:
		v.frame.Close()
	}
}

// name is the current image's reference or volume's name.
func (v *resView) name() (string, []string, bool) {
	if v.cur < 0 || v.cur >= v.count() {
		return "", nil, false
	}
	if v.kind == "images" {
		return v.images[v.cur].Ref(), v.images[v.cur].Users, true
	}
	return v.vols[v.cur].Name, v.vols[v.cur].Users, true
}

func (v *resView) inspect() {
	n, _, ok := v.name()
	if !ok {
		return
	}
	kind := "image"
	if v.kind == "volumes" {
		kind = "volume"
	}
	go func() {
		js, err := v.eng.InspectObject(context.Background(), kind, n)
		uiDo(func() {
			if err != nil {
				v.a.showError(err)
				return
			}
			v.a.showText(fmt.Sprintf("%s %s inspect %s", v.eng.Name, kind, n), js)
		})
	}()
}

func (v *resView) remove() {
	n, users, ok := v.name()
	if !ok {
		return
	}
	title, msg := tr("Remove image"), fmt.Sprintf(tr("Remove the image %s? It can be pulled again later."), n)
	if v.kind == "volumes" {
		title, msg = tr("Remove volume"), fmt.Sprintf(tr("Remove the volume %s? THE DATA IN IT IS LOST."), n)
	}
	if len(users) > 0 {
		v.a.info(title, fmt.Sprintf(tr("%s is used by %s: remove the container first."), n, strings.Join(users, ", ")))
		return
	}
	confirm(v.a.win, title, msg, tr("Remove"), func(ok bool) {
		defer v.frame.focus()
		if !ok {
			return
		}
		v.busy = fmt.Sprintf(tr("removing %s…"), n)
		v.updateStatus()
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
			defer cancel()
			var err error
			if v.kind == "images" {
				err = v.eng.RemoveImage(ctx, n)
			} else {
				err = v.eng.RemoveVolume(ctx, n)
			}
			uiDo(func() {
				v.busy = ""
				if err != nil {
					v.a.showError(err)
				}
				v.updateStatus()
			})
			v.refresh()
		}()
	})
}

// pull downloads the current image again (a newer one under the same tag).
func (v *resView) pull() {
	if v.kind != "images" {
		return
	}
	n, _, ok := v.name()
	if !ok {
		return
	}
	if v.images[v.cur].Dangling() {
		v.a.info(tr("Pull"), tr("An image without a name cannot be pulled again."))
		return
	}
	v.a.showCommandLog(fmt.Sprintf("%s pull %s", v.eng.Name, n), n,
		func(ctx context.Context) *exec.Cmd { return v.eng.Pull(ctx, n) })
}

// askClaude asks what can be cleaned up: the list with who uses what.
func (v *resView) askClaude() *askView {
	var b strings.Builder
	if v.kind == "images" {
		b.WriteString("Images (reference, size, created, used by):\n")
		for _, i := range v.images {
			fmt.Fprintf(&b, "%s\t%s\t%s\t%s\n", i.Ref(), i.Size, i.Created, strings.Join(i.Users, ","))
		}
	} else {
		b.WriteString("Volumes (name, driver, mounted by):\n")
		for _, vol := range v.vols {
			fmt.Fprintf(&b, "%s\t%s\t%s\n", vol.Name, vol.Driver, strings.Join(vol.Users, ","))
		}
	}
	what := tr("the list of images: names, sizes and the containers using them")
	if v.kind == "volumes" {
		what = tr("the list of volumes: names and the containers mounting them")
	}
	ask := v.a.showAsk(v.frame.title, b.String(), what)
	q := tr("Which of these can I remove safely, what would it free, and which should I keep?")
	ask.input.SetText(q)
	return ask
}

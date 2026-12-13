package ui

import (
	"context"
	"fmt"
	"os"
	"runtime"
	"strings"
	"time"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"

	"twinfm/internal/devices"
	"twinfm/internal/procs"
	"twinfm/internal/vfs"
)

// devView lists disks and partitions; removable ones can be mounted and
// ejected.
type devView struct {
	a      *App
	frame  *docFrame
	ctx    context.Context
	cancel context.CancelFunc
	items  []devices.Device
	cur    int
	err    error
	busy   string // the action running, for the status line
	list   *docList
	status *widget.Label
	note   viewNote
}

// showDevices opens the disks and partitions in the other panel.
func (a *App) showDevices() *devView {
	if !devices.Have() {
		a.info(tr("Devices"), tr("lsblk was not found: devices are shown for Linux and Windows."))
		return nil
	}
	v := &devView{a: a}
	v.ctx, v.cancel = context.WithCancel(context.Background())
	fr := newDocFrame(a)
	fr.owner = v
	fr.title = tr("Devices")
	v.frame = fr
	fr.onClosed = v.cancel
	btn := func(label string, icon fyne.Resource, fn func()) *widget.Button {
		b := widget.NewButtonWithIcon(label, icon, func() { fn(); fr.focus() })
		b.Importance = widget.LowImportance
		return b
	}
	mountB := btn(tr("Mount (M)"), theme.LoginIcon(), func() { v.mount(false) })
	unmountB := btn(tr("Unmount (U)"), theme.LogoutIcon(), v.unmount)
	if !devices.CanMount() { // Windows mounts volumes itself
		mountB.Hide()
		unmountB.Hide()
	}
	header, _ := docHeader(tr("Devices"),
		btn(tr("Open (Enter)"), theme.FolderOpenIcon(), v.open),
		mountB,
		unmountB,
		btn(tr("Eject (E)"), theme.UploadIcon(), v.eject),
		btn(aiName, theme.QuestionIcon(), func() { v.askClaude() }),
		btn("", theme.ViewRefreshIcon(), func() { go v.load() }),
		btn("", theme.ViewFullScreenIcon(), func() { fr.toggleMaximize() }),
		btn("", theme.CancelIcon(), fr.Close))
	v.list = newDocList(v.frame, func() int { return len(v.items) },
		func() fyne.CanvasObject {
			lbl := func(bold bool) *widget.Label {
				l := widget.NewLabel("")
				l.TextStyle.Bold = bold
				l.Truncation = fyne.TextTruncateEllipsis
				return l
			}
			// size and free space need the most room: "952.1 GB, 106.3 GB free"
			return container.NewGridWithColumns(2, lbl(true), container.New(colsLayout{shares: []float32{0.5, 0.25, 0.25}}, lbl(false), lbl(false), lbl(false)))
		},
		func(i widget.ListItemID, o fyne.CanvasObject) {
			if i >= len(v.items) {
				return
			}
			d := v.items[i]
			g := o.(*fyne.Container)
			right := g.Objects[1].(*fyne.Container)
			name := g.Objects[0].(*widget.Label)
			name.SetText(strings.Repeat("    ", d.Depth) + devName(d))
			size := humanSize(d.Size)
			if d.Free > 0 {
				size = fmt.Sprintf(tr("%s, %s free"), size, humanSize(d.Free))
			}
			right.Objects[0].(*widget.Label).SetText(size)
			fs := right.Objects[1].(*widget.Label)
			fs.SetText(strings.TrimSpace(d.FSType + "  " + d.Label))
			mp := right.Objects[2].(*widget.Label)
			mp.Importance = widget.MediumImportance
			switch {
			case d.Mounted():
				mp.Importance = widget.SuccessImportance
				mp.SetText(strings.Join(d.Mounts, ", "))
			case len(d.Mounts) > 0:
				mp.SetText(strings.Join(d.Mounts, ", "))
			case d.Mountable():
				mp.Importance = widget.LowImportance
				mp.SetText(tr("not mounted"))
			default:
				mp.SetText("")
			}
		})
	v.list.OnSelected = func(i widget.ListItemID) { v.cur = i; v.updateStatus(); fr.focusAfterTap(v.list) }
	v.status = widget.NewLabel("")
	v.status.Truncation = fyne.TextTruncateEllipsis
	fr.SetContent(container.NewBorder(header, v.status, nil, nil, v.list))
	fr.onKey = v.key
	fr.onRune = func(r rune) {
		switch r {
		case 'm', 'M', 'ь', 'Ь':
			if devices.CanMount() {
				v.mount(false)
			}
		case 'u', 'U', 'г', 'Г':
			if devices.CanMount() {
				v.unmount()
			}
		case 'e', 'E', 'у', 'У':
			v.eject()
		}
	}
	fr.shortcuts["Ctrl+I"] = func() { v.askClaude() }
	fr.shortcuts["Ctrl+R"] = func() { go v.load() }
	a.activePanel().other().openDoc(fr)
	fr.focus()
	v.updateStatus()
	go v.poll()
	return v
}

// devName is how a device is called in the list: a disk by its model and
// connection, the rest by name.
func devName(d devices.Device) string {
	if d.Depth > 0 || d.Model == "" {
		return d.Name
	}
	s := d.Name + " — " + d.Model
	if d.Tran != "" {
		s += " (" + strings.ToUpper(d.Tran) + ")"
	}
	return s
}

func (v *devView) current() (devices.Device, bool) {
	if v.cur < 0 || v.cur >= len(v.items) {
		return devices.Device{}, false
	}
	return v.items[v.cur], true
}

func (v *devView) key(ev *fyne.KeyEvent) {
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
	case fyne.KeyReturn, fyne.KeyEnter:
		v.open()
	case fyne.KeyF5:
		go v.load()
	case fyne.KeyEscape, fyne.KeyF10:
		v.frame.Close()
	}
}

func (v *devView) poll() {
	for {
		v.load()
		select {
		case <-v.ctx.Done():
			return
		case <-time.After(3 * time.Second):
		}
	}
}

func (v *devView) load() {
	ctx, cancel := context.WithTimeout(v.ctx, 10*time.Second)
	list, err := devices.List(ctx)
	cancel()
	uiDo(func() {
		if v.ctx.Err() != nil {
			return
		}
		v.err = err
		if err == nil {
			path := ""
			if d, ok := v.current(); ok {
				path = d.Path
			}
			v.items = list
			v.cur = min(v.cur, max(0, len(list)-1))
			for i, d := range list {
				if d.Path == path {
					v.cur = i
				}
			}
			v.list.Refresh()
			if len(list) > 0 {
				v.list.Select(v.cur)
			}
		}
		v.updateStatus()
	})
}

func (v *devView) updateStatus() {
	s := ""
	switch {
	case v.busy != "":
		s = v.busy
	case v.err != nil:
		s = v.err.Error()
	default:
		if d, ok := v.current(); ok {
			s = d.Path
			if d.UUID != "" {
				s += "   UUID " + d.UUID
			}
			if d.ReadOnly {
				s += "   " + tr("read-only")
			}
			if d.Removable {
				s += "   " + tr("removable")
			}
			s += "   ·   "
		}
		if devices.CanMount() {
			s += trAI("Enter: open (mounts first)   M: mount   U: unmount   E: eject   Ctrl+I: ask Claude   Esc: close")
		} else {
			s += trAI("Enter: open   E: safely remove   Ctrl+I: ask Claude   Esc: close")
		}
	}
	v.status.SetText(v.note.prefix() + s)
}

// act runs fn off the UI thread with a note in the status line, then
// reloads; done (may be nil) runs on the UI thread after a success.
func (v *devView) act(note string, fn func(ctx context.Context) error, done func()) {
	if v.busy != "" {
		return
	}
	v.busy = note
	v.updateStatus()
	go func() {
		ctx, cancel := context.WithTimeout(v.ctx, time.Minute)
		err := fn(ctx)
		cancel()
		v.load()
		uiDo(func() {
			v.busy = ""
			v.updateStatus()
			if err != nil {
				v.a.showError(err)
				return
			}
			if done != nil {
				done()
			}
		})
	}()
}

// open shows the device's files in the other panel, mounting it first.
func (v *devView) open() {
	d, ok := v.current()
	if !ok {
		return
	}
	if d.Mounted() {
		v.openAt(d.MountPoint())
		return
	}
	v.mount(true)
}

func (v *devView) openAt(dir string) {
	p := v.frame.panel.other()
	p.showFiles()
	p.navigate(v.a.local, vfs.FromOS(dir), nil, "")
	v.a.setActive(p)
	p.focus()
}

func (v *devView) mount(thenOpen bool) {
	d, ok := v.current()
	if !ok {
		return
	}
	switch {
	case d.Mounted():
		if thenOpen {
			v.openAt(d.MountPoint())
		}
		return
	case !devices.CanMount():
		if d.Type != "disk" {
			v.a.info(tr("Devices"), fmt.Sprintf(tr("%s is not ready: no disc or card in it, or a file system Windows does not read."), d.Name))
		}
		return
	case !d.Mountable():
		msg := fmt.Sprintf(tr("%s has no file system to mount."), d.Name)
		if d.FSType == "crypto_LUKS" {
			msg = fmt.Sprintf(tr("%s is encrypted (LUKS): unlock it first, e.g. udisksctl unlock -b %s."), d.Name, d.Path)
		}
		v.a.info(tr("Devices"), msg)
		return
	}
	var at string
	v.act(fmt.Sprintf(tr("Mounting %s…"), d.Path), func(ctx context.Context) error {
		var err error
		at, err = devices.Mount(ctx, d.Path)
		return err
	}, func() {
		v.a.setStatusNote(fmt.Sprintf(tr("%s is mounted at %s"), d.Path, at))
		if thenOpen && at != "" {
			v.openAt(at)
		}
	})
}

// leave moves panels that show something under dir to the home folder,
// so that they do not keep it busy.
func (v *devView) leave(dirs []string) {
	home, err := os.UserHomeDir()
	if err != nil {
		home = "/"
	}
	for _, p := range v.a.panels {
		t := p.tab()
		if _, local := t.fs.(*vfs.Local); !local {
			continue
		}
		for _, d := range dirs {
			if d != "" && !strings.HasPrefix(d, "[") && under(vfs.FromOS(d), t.path) {
				p.navigate(t.fs, vfs.FromOS(home), nil, "")
				break
			}
		}
	}
}

func under(dir, path string) bool {
	return path == dir || strings.HasPrefix(path, strings.TrimSuffix(dir, "/")+"/")
}

func (v *devView) unmount() {
	d, ok := v.current()
	if !ok || !d.Mounted() {
		return
	}
	v.leave(d.Mounts)
	v.act(fmt.Sprintf(tr("Unmounting %s…"), d.Path), func(ctx context.Context) error {
		return whoHolds(devices.Unmount(ctx, d.Path), d.Mounts)
	}, func() { v.a.setStatusNote(fmt.Sprintf(tr("%s is unmounted"), d.Path)) })
}

func (v *devView) eject() {
	d, ok := v.current()
	if !ok {
		return
	}
	if !d.Removable || d.Disk == "" {
		name := d.Disk
		if name == "" {
			name = d.Name
		}
		v.a.info(tr("Devices"), fmt.Sprintf(tr("%s is not a removable device: it is not ejected."), name))
		return
	}
	all := append([]devices.Device(nil), v.items...)
	var mounts []string
	for _, x := range all {
		if x.Disk == d.Disk {
			mounts = append(mounts, x.Mounts...)
		}
	}
	v.leave(mounts)
	v.act(fmt.Sprintf(tr("Ejecting %s…"), d.Disk), func(ctx context.Context) error {
		return whoHolds(devices.Eject(ctx, all, d.Disk), mounts)
	}, func() { v.a.setStatusNote(fmt.Sprintf(tr("%s can be pulled out now"), d.Disk)) })
}

// askClaude sends the device list (no UUIDs) to a conversation.
func (v *devView) askClaude() *askView {
	if len(v.items) == 0 {
		return nil
	}
	var sb strings.Builder
	sb.WriteString("<devices>\n")
	for _, d := range v.items {
		fmt.Fprintf(&sb, "%s%s type=%s size=%s", strings.Repeat("  ", d.Depth), d.Path, d.Type, humanSize(d.Size))
		for _, kv := range [][2]string{{"fs", d.FSType}, {"label", d.Label}, {"model", d.Model}, {"tran", d.Tran}, {"mounts", strings.Join(d.Mounts, ",")}} {
			if kv[1] != "" {
				fmt.Fprintf(&sb, " %s=%q", kv[0], kv[1])
			}
		}
		if d.Removable {
			sb.WriteString(" removable")
		}
		if d.ReadOnly {
			sb.WriteString(" read-only")
		}
		sb.WriteByte('\n')
	}
	sb.WriteString("</devices>\n")
	ask := v.a.showAsk(tr("devices"), sb.String(), fmt.Sprintf(tr("the list of %d disks and partitions (without UUIDs)"), len(v.items)))
	if d, ok := v.current(); ok {
		ask.input.SetText(fmt.Sprintf(tr("What is %s, and what can I do with it?"), d.Path))
	}
	return ask
}

// whoHolds adds to a "target is busy" error the processes that keep the
// mount points busy (Linux: their open files and working folders).
func whoHolds(err error, mounts []string) error {
	if err == nil || runtime.GOOS != "linux" || len(mounts) == 0 {
		return err
	}
	msg := strings.ToLower(err.Error())
	if !strings.Contains(msg, "busy") && !strings.Contains(msg, "holds") {
		return err
	}
	hs := procs.Holding(mounts)
	if len(hs) == 0 {
		return fmt.Errorf("%w\n\n%s", err, tr("None of your processes uses it: a process of another user or the system may (sudo fuser -vm <mount point>)."))
	}
	var sb strings.Builder
	for i, h := range hs {
		if i == 12 {
			fmt.Fprintf(&sb, "  …\n")
			break
		}
		fmt.Fprintf(&sb, "  %s (PID %d): %s\n", h.Name, h.PID, h.What)
	}
	return fmt.Errorf("%w\n\n%s\n%s%s", err, tr("It is used by:"), sb.String(), tr("Close them (or end them in Processes, Ctrl+Shift+E) and try again."))
}

func (v *devView) showNote(s string) { v.note.set(s); v.updateStatus() }

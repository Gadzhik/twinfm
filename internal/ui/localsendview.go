package ui

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strings"
	"time"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/dialog"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"

	"twinfm/internal/localsend"
	"twinfm/internal/ops"
	"twinfm/internal/vfs"
)

// LocalSend: TwinFM is one more device for the LocalSend app (phones and
// computers on the same network). Every offer of files is asked.

// lsAskTimeout: an offer not answered in this time is declined.
var lsAskTimeout = 2 * time.Minute

// lsPort is the port asked for (0: LocalSend's own); tests change it.
var lsPort = 0

// lsMulticast: off in tests, which find each other directly.
var lsMulticast = true

// lsBind: the address listened on, every one ("") but in tests (the
// loopback: Windows' firewall asks about nothing there).
var lsBind = ""

func (a *App) lsName() string {
	if n := strings.TrimSpace(a.cfg.LocalSend.Name); n != "" {
		return n
	}
	return a.peerName()
}

// lsInbox is where received files go: the folder set, else Downloads.
func (a *App) lsInbox() string {
	if d := strings.TrimSpace(a.cfg.LocalSend.Inbox); d != "" {
		return d
	}
	return downloadsDir()
}

func downloadsDir() string {
	home, _ := os.UserHomeDir()
	if d := os.Getenv("XDG_DOWNLOAD_DIR"); d != "" {
		return d
	}
	// the folder named in user-dirs.dirs (it has another name in other languages)
	cfg := os.Getenv("XDG_CONFIG_HOME")
	if cfg == "" {
		cfg = filepath.Join(home, ".config")
	}
	if f, err := os.Open(filepath.Join(cfg, "user-dirs.dirs")); err == nil {
		defer f.Close()
		sc := bufio.NewScanner(f)
		for sc.Scan() {
			l := strings.TrimSpace(sc.Text())
			if v, ok := strings.CutPrefix(l, "XDG_DOWNLOAD_DIR="); ok {
				v = strings.Trim(v, `"`)
				v = strings.Replace(v, "$HOME", home, 1)
				if filepath.IsAbs(v) {
					return v
				}
			}
		}
	}
	return filepath.Join(home, "Downloads")
}

func (a *App) lsNode() *localsend.Node {
	a.lsMu.Lock()
	defer a.lsMu.Unlock()
	return a.ls
}

// lsStart starts TwinFM on the LocalSend network (if not on yet).
func (a *App) lsStart() error {
	a.lsMu.Lock()
	defer a.lsMu.Unlock()
	if a.ls != nil {
		return nil
	}
	n, err := localsend.Start(localsend.Config{
		Alias:       a.lsName(),
		Port:        lsPort,
		HTTP:        a.cfg.LocalSend.Plain,
		CertFile:    a.cfg.LocalSendCert(),
		NoMulticast: !lsMulticast,
		Bind:        lsBind,
		Ask:         a.lsAsk,
		Received:    a.lsReceived,
		Changed: func() {
			uiDo(func() {
				if a.lsView != nil {
					a.lsView.reload()
				}
			})
		},
	})
	if err != nil {
		return err
	}
	a.ls = n
	return nil
}

func (a *App) lsStop() {
	a.lsMu.Lock()
	n := a.ls
	a.ls = nil
	a.lsMu.Unlock()
	if n != nil {
		n.Close()
	}
}

func (a *App) startLocalSendAtLaunch() {
	if !a.cfg.LocalSend.On {
		return
	}
	go func() {
		if err := a.lsStart(); err != nil {
			uiDo(func() { a.setStatusNote(tr("LocalSend is not on: ") + err.Error()) })
		}
	}()
}

// lsAsk asks whether to take the files offered; it runs on the server's
// goroutine and waits for the answer.
func (a *App) lsAsk(o localsend.Offer) (string, bool) {
	inbox := a.lsInbox()
	type answer struct {
		dir string
		ok  bool
	}
	ch := make(chan answer, 1)
	var d *dialog.CustomDialog
	uiDo(func() {
		from := o.From.Alias
		if m := o.From.Model(); m != "" {
			from += " (" + m + ")"
		}
		var names []string
		for i, f := range o.Files {
			if i == 8 {
				names = append(names, fmt.Sprintf(tr("…and %d more"), len(o.Files)-i))
				break
			}
			names = append(names, "• "+f.FileName+"  "+humanSize(f.Size))
		}
		msg := fmt.Sprintf(tr("%s at %s wants to send you %s, %s:"), from, o.From.IP, plural(len(o.Files), "file"), humanSize(o.Size())) +
			"\n" + strings.Join(names, "\n") + "\n\n" + fmt.Sprintf(tr("Accept saves them in %s."), inbox)
		lbl := widget.NewLabel(msg)
		lbl.Wrapping = fyne.TextWrapWord
		reply := func(dir string, ok bool) {
			select {
			case ch <- answer{dir, ok}:
			default:
			}
			d.Hide()
		}
		btns := []fyne.CanvasObject{
			widget.NewButtonWithIcon(tr("Decline"), theme.CancelIcon(), func() { reply("", false) }),
		}
		here, local := a.activePanel().currentDirLocal()
		if local && here != inbox {
			b := widget.NewButtonWithIcon(tr("Into the panel's folder"), theme.FolderIcon(), func() { reply(here, true) })
			btns = append(btns, b)
		}
		take := widget.NewButtonWithIcon(tr("Accept"), theme.ConfirmIcon(), func() { reply(inbox, true) })
		take.Importance = widget.HighImportance
		btns = append(btns, take)
		content, k := withKeys(lbl, func() { reply(inbox, true) }, func() { reply("", false) })
		d = dialog.NewCustomWithoutButtons(tr("LocalSend: files offered"), container.NewBorder(nil, container.NewHBox(btns...), nil, nil, content), a.win)
		d.Resize(fyne.NewSize(min(messageWidth(msg), 560), 0))
		showDialog(a.win, d)
		a.win.Canvas().Focus(k)
		a.win.RequestFocus()
	})
	select {
	case r := <-ch:
		if r.ok {
			if err := os.MkdirAll(r.dir, 0o755); err != nil {
				uiDo(func() { a.showError(err) })
				return "", false
			}
		}
		return r.dir, r.ok
	case <-time.After(lsAskTimeout):
		uiDo(func() {
			if d != nil {
				d.Hide()
			}
			a.setStatusNote(fmt.Sprintf(tr("LocalSend: the files from %s were declined (no answer)."), o.From.Alias))
		})
		return "", false
	}
}

func (a *App) lsReceived(o localsend.Offer, saved []string, err error) {
	uiDo(func() {
		switch {
		case err != nil && len(saved) == 0:
			a.setStatusNote(fmt.Sprintf(tr("LocalSend: nothing was received from %s: %s"), o.From.Alias, err.Error()))
		case err != nil:
			a.setStatusNote(fmt.Sprintf(tr("LocalSend: %s of %d received from %s (%s), in %s."), plural(len(saved), "file"), len(o.Files), o.From.Alias, err.Error(), filepath.Dir(saved[0])))
		default:
			a.setStatusNote(fmt.Sprintf(tr("LocalSend: %s received from %s, in %s."), plural(len(saved), "file"), o.From.Alias, filepath.Dir(saved[0])))
		}
		a.refreshBoth()
	})
}

// lsErr says a sending error in words.
func lsErr(d localsend.Device, err error) error {
	switch {
	case errors.Is(err, localsend.ErrRejected):
		return fmt.Errorf(tr("%s declined the files."), d.Alias)
	case errors.Is(err, localsend.ErrBusy):
		return fmt.Errorf(tr("%s is busy with another transfer: try again when it ends."), d.Alias)
	case errors.Is(err, localsend.ErrTooMany):
		return fmt.Errorf(tr("%s got too many requests: try again in a minute."), d.Alias)
	case errors.Is(err, localsend.ErrWrongKey):
		return fmt.Errorf(tr("The device at %s is not the %s found before (its certificate is another): nothing was sent. Look for the devices again."), d.IP, d.Alias)
	case errors.Is(err, localsend.ErrChecksum):
		return errors.New(tr("A file arrived damaged: send it again."))
	case errors.Is(err, context.DeadlineExceeded), isTimeout(err):
		return fmt.Errorf(tr("%s did not answer in time."), d.Alias)
	}
	return err
}

func isTimeout(err error) bool {
	var ne net.Error
	return errors.As(err, &ne) && ne.Timeout()
}

// lsFiles: the selected files and folders of the panel, else the one
// under the cursor.
func lsFiles(p *Panel) ([]string, error) {
	t := p.tab()
	lp, ok := t.fs.(vfs.LocalPather)
	if !ok {
		return nil, errors.New(tr("LocalSend sends the files of this computer: copy them here first."))
	}
	var out []string
	for _, e := range t.items {
		if t.sel[e.Name] && e.Name != ".." {
			out = append(out, lp.LocalPath(t.fs.Join(t.path, e.Name)))
		}
	}
	if len(out) == 0 {
		if e, ok := t.current(); ok && e.Name != ".." {
			out = append(out, lp.LocalPath(t.fs.Join(t.path, e.Name)))
		}
	}
	if len(out) == 0 {
		return nil, errors.New(tr("Choose the files to send in the panel first."))
	}
	return out, nil
}

// ---------------------------------------------------------------- the window

type lsView struct {
	a       *App
	frame   *docFrame
	src     *Panel // where the files to send are chosen
	list    *docList
	devs    []localsend.Device
	sel     int
	head    *widget.Label
	status  *widget.Label
	body    *fyne.Container
	sending bool
}

func (a *App) showLocalSend() {
	if v := a.lsView; v != nil {
		v.frame.focus()
		return
	}
	if err := a.lsStart(); err != nil {
		a.showError(fmt.Errorf(tr("LocalSend cannot start: %w"), err))
		return
	}
	p := a.activePanel()
	v := &lsView{a: a, src: p}
	f := newDocFrame(a)
	f.owner = v
	v.frame = f
	low := func(b *widget.Button) *widget.Button { b.Importance = widget.LowImportance; return b }
	header, _ := docHeader(tr("LocalSend"),
		low(widget.NewButtonWithIcon("", theme.ViewFullScreenIcon(), func() { f.toggleMaximize() })),
		low(widget.NewButtonWithIcon("", theme.CancelIcon(), f.Close)))
	buttons := container.NewGridWithColumns(3,
		low(widget.NewButtonWithIcon(tr("Send"), theme.MailSendIcon(), v.send)),
		low(widget.NewButtonWithIcon(tr("Look again"), theme.ViewRefreshIcon(), v.again)),
		low(widget.NewButtonWithIcon(tr("Look through the network…"), theme.SearchIcon(), v.scan)),
		low(widget.NewButtonWithIcon(tr("Receiving on / off"), theme.DownloadIcon(), v.onOff)),
		low(widget.NewButtonWithIcon(tr("Settings…"), theme.SettingsIcon(), v.settings)),
		low(widget.NewButtonWithIcon(tr("Open the received"), theme.FolderOpenIcon(), v.openInbox)))
	v.head = widget.NewLabel("")
	v.head.Wrapping = fyne.TextWrapWord
	v.status = widget.NewLabel(tr("Choose files in the panel, then Enter on a device sends them. R: look again, N: look through the network, O: receiving on / off, S: settings, D: open the received files."))
	v.status.Wrapping = fyne.TextWrapWord
	v.list = newDocList(f,
		func() int { return len(v.devs) },
		func() fyne.CanvasObject { return newTunnelItem() },
		func(i widget.ListItemID, o fyne.CanvasObject) { v.setItem(o.(*tunnelItem), v.devs[i]) },
	)
	v.list.OnSelected = func(i widget.ListItemID) { v.sel = i; f.focusAfterTap(v.list) }
	v.body = container.NewBorder(container.NewVBox(header, buttons, v.head), v.status, nil, nil, v.list)
	f.SetContent(v.body)
	f.onKey = func(ev *fyne.KeyEvent) {
		switch ev.Name {
		case fyne.KeyEscape:
			f.Close()
		case fyne.KeyUp:
			v.move(-1)
		case fyne.KeyDown:
			v.move(1)
		case fyne.KeyReturn, fyne.KeyEnter, fyne.KeyF5:
			v.send()
		}
	}
	f.onRune = func(r rune) {
		switch r {
		case 'r', 'R':
			v.again()
		case 'n', 'N':
			v.scan()
		case 'o', 'O':
			v.onOff()
		case 's', 'S':
			v.settings()
		case 'd', 'D':
			v.openInbox()
		}
	}
	f.onClosed = func() {
		a.lsView = nil
		if !a.cfg.LocalSend.On {
			go a.lsStop() // only seen while the window is open
		}
	}
	a.lsView = v
	v.reload()
	p.other().openDoc(f)
	f.focus()
}

func (v *lsView) say(s string) {
	v.status.SetText(s)
	v.body.Refresh()
}

func (v *lsView) reload() {
	a := v.a
	n := a.lsNode()
	if n == nil {
		v.devs = nil
		v.head.SetText(tr("LocalSend is off."))
		v.list.Refresh()
		v.body.Refresh()
		return
	}
	v.devs = n.Devices()
	var at []string
	for _, ip := range localAddrs() {
		if net.ParseIP(ip).To4() != nil {
			at = append(at, ip)
		}
	}
	enc := tr("encrypted")
	if a.cfg.LocalSend.Plain {
		enc = tr("not encrypted")
	}
	me := fmt.Sprintf(tr("This computer is seen as %s (%s, port %d, %s)."), a.lsName(), strings.Join(at, ", "), n.Port(), enc)
	if a.cfg.LocalSend.On {
		me += " " + tr("Receiving is on while TwinFM runs; each offer of files is asked.")
	} else {
		me += " " + tr("Offers of files are taken only while this window is open, and each is asked.")
	}
	if !n.Multicast() {
		me += "\n" + tr("Devices cannot be found by multicast here: use Look through the network.")
	}
	if len(v.devs) == 0 {
		me += "\n\n" + tr("No device found yet. Open LocalSend on the phone or computer: it must be on the same network (Wi-Fi). If it does not appear, a firewall may keep port 53317 (TCP and UDP) closed, or the network keeps its devices apart (guest Wi-Fi); then try Look through the network.")
	}
	v.head.SetText(me)
	v.sel = max(0, min(v.sel, len(v.devs)-1))
	v.list.Refresh()
	v.body.Refresh()
}

func (v *lsView) setItem(t *tunnelItem, d localsend.Device) {
	switch d.Type() {
	case "mobile":
		t.icon.SetResource(theme.AccountIcon())
	case "web":
		t.icon.SetResource(theme.ComputerIcon())
	default:
		t.icon.SetResource(theme.ComputerIcon())
	}
	t.what.SetText(d.Alias)
	state := d.IP
	if m := d.Model(); m != "" {
		state = m + "   " + state
	}
	if d.Protocol == "http" {
		state += "   " + tr("not encrypted")
	}
	t.state.SetText(state)
	t.what.Refresh()
	t.state.Refresh()
}

func (v *lsView) move(d int) {
	if len(v.devs) == 0 {
		return
	}
	v.sel = max(0, min(len(v.devs)-1, v.sel+d))
	v.list.Select(v.sel)
	v.list.ScrollTo(v.sel)
}

func (v *lsView) cur() (localsend.Device, bool) {
	if v.sel < 0 || v.sel >= len(v.devs) {
		return localsend.Device{}, false
	}
	return v.devs[v.sel], true
}

func (v *lsView) again() {
	if n := v.a.lsNode(); n != nil {
		n.Announce()
		v.say(tr("Looking for the devices again…"))
		time.AfterFunc(3*time.Second, func() { uiDo(func() { v.reload() }) })
	}
}

// scan asks each address of this computer's networks: only when the
// person says so.
func (v *lsView) scan() {
	a := v.a
	n := a.lsNode()
	if n == nil {
		return
	}
	var own []string
	for _, ip := range localAddrs() {
		if p := net.ParseIP(ip); p != nil && p.To4() != nil && p.IsPrivate() {
			own = append(own, ip)
		}
	}
	ips := localsend.Neighbours(own)
	if len(ips) == 0 {
		v.say(tr("This computer is in no home or office network to look through."))
		return
	}
	var nets []string
	for _, ip := range own {
		q := net.ParseIP(ip).To4()
		nets = append(nets, fmt.Sprintf("%d.%d.%d.0/24", q[0], q[1], q[2]))
	}
	msg := fmt.Sprintf(tr("TwinFM will ask each of the %d addresses of %s, on port %d, whether LocalSend is there. Do it only in your own network."), len(ips), strings.Join(nets, ", "), localsend.DefaultPort)
	confirm(a.win, tr("Look through the network"), msg, tr("Look"), func(ok bool) {
		if !ok {
			return
		}
		v.say(tr("Looking through the network…"))
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
			defer cancel()
			k := n.Scan(ctx, ips, localsend.DefaultPort)
			uiDo(func() {
				v.reload()
				v.say(fmt.Sprintf(tr("Looked through %d addresses: LocalSend answered at %d."), len(ips), k))
			})
		}()
	})
}

func (v *lsView) onOff() {
	a := v.a
	a.cfg.LocalSend.On = !a.cfg.LocalSend.On
	_ = a.cfg.Save()
	if a.cfg.LocalSend.On {
		v.say(tr("Receiving is on: TwinFM is seen and offered files while it runs, also with this window closed."))
	} else {
		v.say(tr("Receiving is off when this window closes."))
	}
	v.reload()
}

func (v *lsView) openInbox() {
	dir := v.a.lsInbox()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		v.say(err.Error())
		return
	}
	v.src.navigate(v.a.local, vfs.FromOS(dir), nil, "")
	v.a.setActive(v.src)
}

func (v *lsView) settings() {
	a := v.a
	name := newDlgEntry()
	name.SetText(a.cfg.LocalSend.Name)
	name.SetPlaceHolder(a.peerName())
	inbox := newDlgEntry()
	inbox.SetText(a.cfg.LocalSend.Inbox)
	inbox.SetPlaceHolder(downloadsDir())
	plain := widget.NewCheck(tr("Without encryption (only for devices with LocalSend's Encryption off)"), nil)
	plain.SetChecked(a.cfg.LocalSend.Plain)
	items := []*widget.FormItem{
		widget.NewFormItem(tr("Name"), name),
		widget.NewFormItem(tr("Received files go to"), inbox),
		widget.NewFormItem("", plain),
	}
	d := dialog.NewForm(tr("LocalSend settings"), tr("Save"), tr("Cancel"), items, func(ok bool) {
		if !ok {
			return
		}
		dir := strings.TrimSpace(inbox.Text)
		if dir != "" && !filepath.IsAbs(dir) {
			a.showError(errors.New(tr("The folder for received files must be a full path.")))
			return
		}
		a.cfg.LocalSend.Name = strings.TrimSpace(name.Text)
		a.cfg.LocalSend.Inbox = dir
		a.cfg.LocalSend.Plain = plain.Checked
		_ = a.cfg.Save()
		go func() { // the name and encryption are told at start
			a.lsStop()
			err := a.lsStart()
			uiDo(func() {
				if err != nil {
					a.showError(err)
				}
				if a.lsView == v {
					v.reload()
				}
			})
		}()
	}, a.win)
	d.Resize(fyne.NewSize(560, 0))
	armForm(a.win, d, name, name, inbox)
}

func (v *lsView) send() {
	a := v.a
	d, ok := v.cur()
	if !ok {
		v.say(tr("No device to send to: open LocalSend on it first."))
		return
	}
	if v.sending {
		v.say(tr("Files are being sent already."))
		return
	}
	paths, err := lsFiles(v.src)
	if err != nil {
		v.say(err.Error())
		return
	}
	items, err := localsend.Items(paths)
	if err != nil {
		a.showError(err)
		return
	}
	if len(items) == 0 {
		v.say(tr("There are no files in what is chosen."))
		return
	}
	v.sendItems(d, items, "")
}

func (v *lsView) sendItems(d localsend.Device, items []localsend.Item, pin string) {
	a := v.a
	n := a.lsNode()
	if n == nil {
		return
	}
	v.sending = true
	v.say(fmt.Sprintf(tr("Sending %s to %s: it is asked there…"), plural(len(items), "file"), d.Alias))
	title := fmt.Sprintf(tr("LocalSend to %s"), d.Alias)
	a.runJob(title, func(ctx context.Context, pr *ops.Progress) error {
		var total int64
		for _, it := range items {
			if fi, err := os.Stat(it.Path); err == nil {
				total += fi.Size()
			}
		}
		pr.TotalBytes.Store(total)
		pr.TotalFiles.Store(int64(len(items)))
		return n.Send(ctx, d, items, pin, func(done, _ int64) { pr.DoneBytes.Store(done) })
	}, func(err error) {
		v.sending = false
		switch {
		case err == nil:
			v.say(fmt.Sprintf(tr("Sent %s to %s."), plural(len(items), "file"), d.Alias))
		case errors.Is(err, context.Canceled):
			v.say(tr("The sending was stopped."))
		case errors.Is(err, localsend.ErrPIN):
			v.askPIN(d, items, pin != "")
		default:
			e := lsErr(d, err)
			v.say(e.Error())
			a.showError(e)
		}
	})
}

func (v *lsView) askPIN(d localsend.Device, items []localsend.Item, wrong bool) {
	a := v.a
	pin := newDlgEntry()
	pin.Password = true
	msg := fmt.Sprintf(tr("%s asks for its PIN (it is in LocalSend's settings there)."), d.Alias)
	if wrong {
		msg = tr("The PIN is wrong.") + " " + msg
	}
	lbl := widget.NewLabel(msg)
	lbl.Wrapping = fyne.TextWrapWord
	dlg := dialog.NewForm(tr("PIN"), tr("Send"), tr("Cancel"),
		[]*widget.FormItem{widget.NewFormItem("", lbl), widget.NewFormItem(tr("PIN"), pin)}, func(ok bool) {
			if ok && pin.Text != "" {
				v.sendItems(d, items, pin.Text)
			}
		}, a.win)
	dlg.Resize(fyne.NewSize(440, 0))
	armForm(a.win, dlg, pin, pin)
}

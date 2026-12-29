package ui

import (
	"errors"
	"fmt"
	"net"
	"os"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/dialog"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"
	"golang.org/x/crypto/ssh"

	"twinfm/internal/config"
	"twinfm/internal/sshconf"
	"twinfm/internal/tunnels"
	"twinfm/internal/vfs"
)

// Hosts of ~/.ssh/config open in a panel with one click, and their
// LocalForward / RemoteForward lines (and tunnels added here) are
// switched on and off in the Tunnels window.

// sshConfig reads the user's ~/.ssh/config. A variable: tests give theirs.
var sshConfig = func() *sshconf.Config {
	c, err := sshconf.Default()
	if err != nil {
		return &sshconf.Config{}
	}
	return c
}

// sshParams turns a configured name into connection settings, its jump
// hosts too (each also looked up in the configuration, as ssh does).
func sshParams(c *sshconf.Config, alias string) vfs.ConnParams {
	h := c.Resolve(alias)
	p := paramsOf(h)
	if h.ProxyJump != "" {
		for _, hop := range strings.Split(h.ProxyJump, ",") {
			p.Jumps = append(p.Jumps, jumpParams(c, strings.TrimSpace(hop)))
		}
	}
	return p
}

func paramsOf(h sshconf.Host) vfs.ConnParams {
	p := vfs.ConnParams{Name: h.Alias, Proto: "sftp", Host: h.HostName, Port: h.Port, User: h.User}
	for _, k := range h.IdentityFiles {
		if _, err := os.Stat(k); err == nil {
			p.KeyFiles = append(p.KeyFiles, k)
		}
	}
	if p.User == "" {
		p.User = os.Getenv("USER")
		if p.User == "" {
			p.User = os.Getenv("USERNAME")
		}
	}
	return p
}

// jumpParams reads "[user@]host[:port]"; host may be a configured name.
func jumpParams(c *sshconf.Config, hop string) vfs.ConnParams {
	user := ""
	if i := strings.LastIndex(hop, "@"); i >= 0 {
		user, hop = hop[:i], hop[i+1:]
	}
	port := 0
	if h, p, err := net.SplitHostPort(hop); err == nil {
		hop = h
		port, _ = strconv.Atoi(p)
	}
	p := paramsOf(c.Resolve(hop))
	if user != "" {
		p.User = user
	}
	if port != 0 {
		p.Port = port
	}
	return p
}

// sshHostItems are the servers menu's entries for ~/.ssh/config.
func (a *App) sshHostItems(p *Panel) []*fyne.MenuItem {
	c := sshConfig()
	var items []*fyne.MenuItem
	for _, alias := range c.Hosts() {
		alias := alias
		items = append(items, fyne.NewMenuItem("🔑 "+alias, func() { a.connectSSH(p, sshParams(c, alias)) }))
	}
	return items
}

// connectSSH opens a configured host in the panel; when it does not
// open (a password is needed), the connection dialog comes, filled in.
func (a *App) connectSSH(p *Panel, c vfs.ConnParams) {
	a.runQuick(tr("Connecting to ")+c.Name+"…", func() (func(), error) {
		f, err := vfs.Dial(c, a.hostKeyPrompt)
		if err != nil {
			return func() {
				c.Name = "" // not saved unless the user names it
				a.showConnect(c)
				a.setStatusNote(fmt.Sprintf(tr("%s did not open with the keys: %v"), c.Host, err))
			}, nil
		}
		return func() {
			if old, ok := a.conns[f.ID()]; ok {
				f.Close()
				f = old
			} else {
				a.conns[f.ID()] = f
			}
			start := "/"
			if h, ok := f.(vfs.Homer); ok {
				start = h.Home()
			}
			p.navigate(f, start, nil, "")
			p.focus()
		}, nil
	})
}

// ---------------------------------------------------------------- tunnels

// tunnelRow is a tunnel the window shows: from the configuration or the
// user's own, running or not.
type tunnelRow struct {
	host string // an alias of ~/.ssh/config, or user@host[:port]
	spec tunnels.Spec
	own  bool // added here (saved in TwinFM's settings), not from ~/.ssh/config
}

func (r tunnelRow) key() string {
	return r.host + " " + string(r.spec.Kind) + " " + r.spec.Bind + " " + r.spec.Target
}

// tunnelSet holds the running tunnels and their SSH connections (one per
// host, shared), for the life of the app.
type tunnelSet struct {
	passwords map[string]string // asked this session, never saved
	mu        sync.Mutex
	clients   map[string]*ssh.Client
	running   map[string]*tunnels.Tunnel
}

func (a *App) tunnelSet() *tunnelSet {
	if a.tunnels == nil {
		a.tunnels = &tunnelSet{clients: map[string]*ssh.Client{}, running: map[string]*tunnels.Tunnel{}, passwords: map[string]string{}}
	}
	return a.tunnels
}

func (s *tunnelSet) get(k string) *tunnels.Tunnel {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.running[k]
}

// hostParams are the connection settings of a tunnel's host.
func hostParams(c *sshconf.Config, host string) vfs.ConnParams {
	for _, h := range c.Hosts() {
		if h == host {
			return sshParams(c, host)
		}
	}
	p := jumpParams(c, host)
	p.Name = host
	return p
}

// start runs a tunnel, connecting to its host first when no tunnel uses
// that host yet. It runs on a worker goroutine.
func (s *tunnelSet) start(a *App, r tunnelRow) error {
	s.mu.Lock()
	client := s.clients[r.host]
	pw := s.passwords[r.host]
	s.mu.Unlock()
	if client == nil {
		p := hostParams(sshConfig(), r.host)
		p.Password = pw
		var err error
		client, err = vfs.DialSSH(p, a.hostKeyPrompt)
		if err != nil {
			if strings.Contains(err.Error(), "unable to authenticate") {
				return errNeedPassword
			}
			return fmt.Errorf("%s: %w", r.host, err)
		}
		s.mu.Lock()
		s.clients[r.host] = client
		s.mu.Unlock()
		go func() { // the connection drops: its tunnels stop
			client.Wait()
			s.mu.Lock()
			if s.clients[r.host] == client {
				delete(s.clients, r.host)
			}
			s.mu.Unlock()
		}()
	}
	t, err := tunnels.Start(client, r.spec)
	if err != nil {
		return err
	}
	s.mu.Lock()
	s.running[r.key()] = t
	s.mu.Unlock()
	return nil
}

// errNeedPassword: the host took neither the keys nor the agent.
var errNeedPassword = errors.New("needs a password")

// stop ends a tunnel, and the host's connection when no tunnel uses it.
func (s *tunnelSet) stop(r tunnelRow) {
	s.mu.Lock()
	t := s.running[r.key()]
	delete(s.running, r.key())
	used := false
	for k := range s.running {
		used = used || strings.HasPrefix(k, r.host+" ")
	}
	var c *ssh.Client
	if !used {
		c = s.clients[r.host]
		delete(s.clients, r.host)
	}
	s.mu.Unlock()
	if t != nil {
		t.Stop()
	}
	if c != nil {
		c.Close()
	}
}

// stopAll ends every tunnel (the app quits).
func (s *tunnelSet) stopAll() {
	s.mu.Lock()
	ts, cs := s.running, s.clients
	s.running, s.clients = map[string]*tunnels.Tunnel{}, map[string]*ssh.Client{}
	s.mu.Unlock()
	for _, t := range ts {
		t.Stop()
	}
	for _, c := range cs {
		c.Close()
	}
}

type tunnelsView struct {
	a        *App
	frame    *docFrame
	rows     []tunnelRow
	list     *docList
	sel      int
	status   *widget.Label
	starting map[string]bool
}

// rowsNow are the configured forwards and the user's own, in order.
func (a *App) tunnelRows() []tunnelRow {
	c := sshConfig()
	var out []tunnelRow
	for _, alias := range c.Hosts() {
		h := c.Resolve(alias)
		for _, f := range h.LocalForwards {
			out = append(out, tunnelRow{host: alias, spec: tunnels.Spec{Kind: tunnels.Local, Bind: f.Bind, Target: f.Target}})
		}
		for _, f := range h.RemoteForwards {
			out = append(out, tunnelRow{host: alias, spec: tunnels.Spec{Kind: tunnels.Remote, Bind: f.Bind, Target: f.Target}})
		}
	}
	for _, t := range a.cfg.Tunnels {
		out = append(out, tunnelRow{host: t.Host, spec: tunnels.Spec{Kind: tunnels.Kind(t.Kind), Bind: t.Bind, Target: t.Target}, own: true})
	}
	return out
}

func (a *App) showTunnels() {
	p := a.activePanel()
	v := &tunnelsView{a: a, starting: map[string]bool{}}
	f := newDocFrame(a)
	f.owner = v
	v.frame = f
	low := func(b *widget.Button) *widget.Button { b.Importance = widget.LowImportance; return b }
	header, _ := docHeader(tr("SSH tunnels"),
		low(widget.NewButtonWithIcon(tr("Add…"), theme.ContentAddIcon(), v.add)),
		low(widget.NewButtonWithIcon(tr("On / off"), theme.MediaPlayIcon(), v.toggleSel)),
		low(widget.NewButtonWithIcon(tr("Remove"), theme.DeleteIcon(), v.remove)),
		low(widget.NewButtonWithIcon("", theme.ViewFullScreenIcon(), func() { f.toggleMaximize() })),
		low(widget.NewButtonWithIcon("", theme.CancelIcon(), f.Close)))
	v.status = widget.NewLabel("")
	v.status.Wrapping = fyne.TextWrapWord
	v.rows = a.tunnelRows()
	v.list = newDocList(f,
		func() int { return len(v.rows) },
		func() fyne.CanvasObject { return newTunnelItem() },
		func(i widget.ListItemID, o fyne.CanvasObject) { o.(*tunnelItem).set(v, v.rows[i]) },
	)
	v.list.OnSelected = func(i widget.ListItemID) { v.sel = i; f.Unfocus() }
	body := fyne.CanvasObject(v.list)
	if len(v.rows) == 0 {
		v.status.SetText(tr("No tunnels yet: add one, or write LocalForward / RemoteForward lines for a host in ~/.ssh/config."))
	} else {
		v.status.SetText(tr("Space or Enter: on / off. A tunnel keeps running when this window closes, until TwinFM quits."))
	}
	f.SetContent(container.NewBorder(header, v.status, nil, nil, body))
	f.onKey = func(ev *fyne.KeyEvent) {
		switch ev.Name {
		case fyne.KeyEscape:
			f.Close()
		case fyne.KeyUp:
			v.move(-1)
		case fyne.KeyDown:
			v.move(1)
		case fyne.KeyReturn, fyne.KeyEnter:
			v.toggleSel()
		case fyne.KeyDelete:
			v.remove()
		}
	}
	f.onRune = func(r rune) {
		if r == ' ' {
			v.toggleSel()
		}
	}
	tick, done := time.NewTicker(time.Second), make(chan struct{})
	go func() {
		for {
			select {
			case <-done:
				return
			case <-tick.C:
				uiDo(func() { v.list.Refresh() })
			}
		}
	}()
	f.onClosed = func() { tick.Stop(); close(done) }
	p.other().openDoc(f)
	f.focus()
	if len(v.rows) > 0 {
		v.list.Select(0)
	}
}

func (v *tunnelsView) move(d int) {
	if len(v.rows) == 0 {
		return
	}
	v.sel = max(0, min(len(v.rows)-1, v.sel+d))
	v.list.Select(v.sel)
	v.list.ScrollTo(v.sel)
}

func (v *tunnelsView) toggleSel() {
	if v.sel >= 0 && v.sel < len(v.rows) {
		v.toggle(v.rows[v.sel])
	}
}

func (v *tunnelsView) toggle(r tunnelRow) {
	set := v.a.tunnelSet()
	if set.get(r.key()) != nil {
		set.stop(r)
		v.status.SetText(fmt.Sprintf(tr("Stopped: %s, %s"), r.host, tunnelText(r.spec)))
		v.list.Refresh()
		return
	}
	if v.starting[r.key()] {
		return
	}
	v.starting[r.key()] = true
	v.list.Refresh()
	go func() {
		err := set.start(v.a, r)
		uiDo(func() {
			delete(v.starting, r.key())
			if errors.Is(err, errNeedPassword) {
				v.list.Refresh()
				v.askPassword(r)
				return
			}
			if err != nil {
				v.status.SetText(tr("Not started: ") + err.Error())
			} else if t := set.get(r.key()); t != nil {
				v.status.SetText(fmt.Sprintf(tr("Running: %s, %s (listens on %s)"), r.host, tunnelText(r.spec), t.Addr))
			}
			v.list.Refresh()
		})
	}()
}

// askPassword asks the host's password (kept in memory till TwinFM
// quits) and starts the tunnel again.
func (v *tunnelsView) askPassword(r tunnelRow) {
	pw := newDlgPassword()
	var d *dialog.FormDialog
	d = dialog.NewForm(fmt.Sprintf(tr("Password for %s"), r.host), tr("Connect"), tr("Cancel"),
		[]*widget.FormItem{widget.NewFormItem(tr("Password"), pw),
			widget.NewFormItem("", widget.NewLabel(tr("The keys and the agent were not taken. Kept in memory until TwinFM quits, never saved.")))},
		func(ok bool) {
			if !ok || pw.Text == "" {
				v.status.SetText(tr("Not started: ") + r.host + tr(" needs a password"))
				return
			}
			set := v.a.tunnelSet()
			set.mu.Lock()
			set.passwords[r.host] = pw.Text
			set.mu.Unlock()
			v.toggle(r)
		}, v.a.win)
	d.Resize(fyne.NewSize(520, 0))
	armForm(v.a.win, d, pw, pw)
}

func (v *tunnelsView) remove() {
	if v.sel < 0 || v.sel >= len(v.rows) {
		return
	}
	r := v.rows[v.sel]
	if !r.own {
		v.status.SetText(tr("This tunnel is a line of ~/.ssh/config: change it there."))
		return
	}
	v.a.tunnelSet().stop(r)
	var keep []config.Tunnel
	for _, t := range v.a.cfg.Tunnels {
		if !(t.Host == r.host && t.Kind == string(r.spec.Kind) && t.Bind == r.spec.Bind && t.Target == r.spec.Target) {
			keep = append(keep, t)
		}
	}
	v.a.cfg.Tunnels = keep
	_ = v.a.cfg.Save()
	v.rows = v.a.tunnelRows()
	v.sel = min(v.sel, len(v.rows)-1)
	v.list.Refresh()
}

func (v *tunnelsView) add() {
	hosts := sshConfig().Hosts()
	sort.Strings(hosts)
	host := newDlgSelectEntry(hosts)
	host.SetPlaceHolder(tr("a host of ~/.ssh/config, or user@host[:port]"))
	kind := widget.NewRadioGroup([]string{tr("Here → the server's side (-L)"), tr("The server → here (-R)")}, nil)
	kind.SetSelected(tr("Here → the server's side (-L)"))
	bind, target := newDlgEntry(), newDlgEntry()
	bind.SetPlaceHolder(tr("port, or address:port (a port alone listens on localhost only)"))
	target.SetPlaceHolder(tr("host:port, e.g. localhost:5432"))
	note := widget.NewLabel(tr("-L: a program here connects to the port here and reaches what the server reaches (a database behind it). -R: someone on the server connects to the port there and reaches this computer."))
	note.Wrapping = fyne.TextWrapWord
	d := dialog.NewForm(tr("Add a tunnel"), tr("Add"), tr("Cancel"), []*widget.FormItem{
		widget.NewFormItem(tr("Host"), host), widget.NewFormItem(tr("Direction"), kind),
		widget.NewFormItem(tr("Listen on"), bind), widget.NewFormItem(tr("Connect to"), target), widget.NewFormItem("", note),
	}, func(ok bool) {
		if !ok {
			return
		}
		k := tunnels.Local
		if kind.Selected != tr("Here → the server's side (-L)") {
			k = tunnels.Remote
		}
		t := config.Tunnel{Host: strings.TrimSpace(host.Text), Kind: string(k), Bind: strings.TrimSpace(bind.Text), Target: strings.TrimSpace(target.Text)}
		if t.Host == "" {
			v.a.showError(errors.New(tr("Give the host.")))
			return
		}
		if err := (tunnels.Spec{Kind: k, Bind: t.Bind, Target: t.Target}).Check(); err != nil {
			v.a.showError(err)
			return
		}
		v.a.cfg.Tunnels = append(v.a.cfg.Tunnels, t)
		_ = v.a.cfg.Save()
		v.rows = v.a.tunnelRows()
		v.list.Refresh()
		v.sel = len(v.rows) - 1
		v.list.Select(v.sel)
	}, v.a.win)
	d.Resize(fyne.NewSize(640, 0))
	host.onEnter, host.onEsc = d.Submit, d.Dismiss
	keysBack(v.a.win, kind, func() fyne.Focusable { return bind })
	armForm(v.a.win, d, host, bind, target)
}

type tunnelItem struct {
	widget.BaseWidget
	icon  *widget.Icon
	what  *widget.Label
	state *widget.Label
}

func newTunnelItem() *tunnelItem {
	t := &tunnelItem{icon: widget.NewIcon(theme.MediaStopIcon()), what: widget.NewLabel(""), state: widget.NewLabel("")}
	t.what.Truncation = fyne.TextTruncateEllipsis
	t.state.Truncation = fyne.TextTruncateEllipsis
	t.state.Importance = widget.LowImportance
	t.ExtendBaseWidget(t)
	return t
}

func (t *tunnelItem) CreateRenderer() fyne.WidgetRenderer {
	return widget.NewSimpleRenderer(container.NewBorder(nil, nil, t.icon, nil, container.NewGridWithColumns(2, t.what, t.state)))
}

func (t *tunnelItem) set(v *tunnelsView, r tunnelRow) {
	what := r.host + ":  " + tunnelText(r.spec)
	if !r.own {
		what += tr("  (~/.ssh/config)")
	}
	t.what.SetText(what)
	run := v.a.tunnelSet().get(r.key())
	switch {
	case v.starting[r.key()]:
		t.icon.SetResource(theme.MediaReplayIcon())
		t.state.SetText(tr("connecting…"))
	case run == nil:
		t.icon.SetResource(theme.MediaStopIcon())
		t.state.SetText(tr("off"))
	default:
		select {
		case <-run.Done():
			t.icon.SetResource(theme.ErrorIcon())
			t.state.SetText(tr("stopped: the connection dropped"))
			return
		default:
		}
		t.icon.SetResource(theme.MediaPlayIcon())
		s := fmt.Sprintf(tr("on %s · %d open, %d in all · %s in, %s out"), run.Addr, run.Active.Load(), run.Total.Load(), humanSize(run.BytesIn.Load()), humanSize(run.BytesOut.Load()))
		if e := run.LastError(); e != "" {
			s += " · " + tr("last error ") + e
		}
		t.state.SetText(s)
	}
}

func tunnelText(s tunnels.Spec) string {
	if s.Kind == tunnels.Remote {
		return fmt.Sprintf(tr("server %s → here %s"), s.Bind, s.Target)
	}
	return fmt.Sprintf(tr("here %s → server's %s"), s.Bind, s.Target)
}

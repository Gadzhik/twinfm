package ui

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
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
	"github.com/zalando/go-keyring"

	"twinfm/internal/config"
	"twinfm/internal/peer"
	"twinfm/internal/vfs"
)

// TwinFM to TwinFM: this computer shares folders with the computers it
// paired with, and opens the folders of others in a panel.

const (
	keyringPeer  = "peer-key"
	keyringRelay = "relay-password"
)

// pairingTime is how long a pairing code works.
const pairingTime = 10 * time.Minute

// peerHost is the sharing side: what the server reads from its own
// goroutines, kept apart from the settings the UI changes.
type peerHost struct {
	mu       sync.Mutex
	srv      *peer.Server
	addr     string // listening on
	relay    *peer.RelayListener
	shares   []peer.Share
	allowed  map[string]string
	onPaired func(key, name string)
}

// peerIdentity is this install's key, kept in the system keyring (made
// the first time).
func (a *App) peerIdentity() (*peer.Identity, error) {
	if a.peerID != nil {
		return a.peerID, nil
	}
	if s, err := keyring.Get(keyringService, keyringPeer); err == nil {
		b, err := base64.StdEncoding.DecodeString(s)
		if err != nil {
			return nil, err
		}
		id, err := peer.FromKey(b)
		if err != nil {
			return nil, err
		}
		a.peerID = id
		return id, nil
	} else if !errors.Is(err, keyring.ErrNotFound) {
		return nil, fmt.Errorf(tr("the system keyring is needed to keep this computer's key: %w"), err)
	}
	id, err := peer.NewIdentity()
	if err != nil {
		return nil, err
	}
	if err := keyring.Set(keyringService, keyringPeer, base64.StdEncoding.EncodeToString(id.Seed())); err != nil {
		return nil, fmt.Errorf(tr("the system keyring is needed to keep this computer's key: %w"), err)
	}
	a.peerID = id
	return id, nil
}

func (a *App) peerName() string {
	if n := strings.TrimSpace(a.cfg.Peers.Name); n != "" {
		return n
	}
	if h, err := os.Hostname(); err == nil && h != "" {
		return h
	}
	return "TwinFM"
}

// peerBind: the address listened on, every one ("") but in tests (the
// loopback: Windows' firewall asks about nothing there).
var peerBind = ""

func (a *App) peerPort() int {
	if p := a.cfg.Peers.Port; p > 0 && p < 65536 {
		return p
	}
	return peer.DefaultPort
}

func (a *App) peerHost() *peerHost {
	if a.peers == nil {
		a.peers = &peerHost{allowed: map[string]string{}}
	}
	return a.peers
}

// peerSync hands the settings to the server (and to phone access):
// called after each change.
func (a *App) peerSync() {
	a.webSync()
	h := a.peerHost()
	h.mu.Lock()
	defer h.mu.Unlock()
	h.shares = h.shares[:0]
	for _, s := range a.cfg.Peers.Shares {
		h.shares = append(h.shares, peer.Share{Name: s.Name, Path: s.Path, ReadOnly: s.ReadOnly})
	}
	h.allowed = map[string]string{}
	for _, k := range a.cfg.Peers.Allowed {
		h.allowed[k.Key] = k.Name
	}
}

// peerRunning gives the address sharing listens on, or "".
func (a *App) peerRunning() string {
	h := a.peerHost()
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.srv == nil {
		return ""
	}
	return h.addr
}

// peerStart starts sharing (on every network of this computer).
func (a *App) peerStart() error {
	if a.peerRunning() != "" {
		return nil
	}
	id, err := a.peerIdentity()
	if err != nil {
		return err
	}
	a.peerSync()
	l, err := net.Listen("tcp", net.JoinHostPort(peerBind, strconv.Itoa(a.peerPort())))
	if err != nil {
		return fmt.Errorf(tr("cannot listen on port %d: %w"), a.peerPort(), err)
	}
	h := a.peerHost()
	srv := &peer.Server{ID: id, Name: a.peerName()}
	srv.Shares = func() []peer.Share {
		h.mu.Lock()
		defer h.mu.Unlock()
		return append([]peer.Share(nil), h.shares...)
	}
	srv.Allowed = func(k string) (string, bool) {
		h.mu.Lock()
		defer h.mu.Unlock()
		n, ok := h.allowed[k]
		return n, ok
	}
	srv.OnPaired = func(k, n string) {
		h.mu.Lock()
		h.allowed[k] = n // at once: it may connect before the UI keeps it
		cb := h.onPaired
		h.mu.Unlock()
		uiDo(func() {
			a.peerAllow(k, n)
			if cb != nil {
				cb(k, n)
			}
		})
	}
	srv.OnEvent = func(e peer.Event) { uiDo(func() { a.peerEvent(e) }) }
	var rl *peer.RelayListener
	if a.cfg.Peers.Relay != "" {
		rl = peer.ListenRelay(a.relayAddr(), relayPassword(), id)
		go srv.Serve(rl)
	}
	h.mu.Lock()
	h.srv, h.addr, h.relay = srv, l.Addr().String(), rl
	h.mu.Unlock()
	go srv.Serve(l)
	return nil
}

func (a *App) relayAddr() string {
	r := strings.TrimSpace(a.cfg.Peers.Relay)
	if r == "" {
		return ""
	}
	if _, _, err := net.SplitHostPort(r); err == nil {
		return r
	}
	return net.JoinHostPort(strings.Trim(r, "[]"), fmt.Sprint(peer.DefaultRelayPort))
}

func relayPassword() string {
	s, _ := keyring.Get(keyringService, keyringRelay)
	return s
}

// relayState says how this computer stands at the relay ("" no relay).
func (a *App) relayState() string {
	if a.cfg.Peers.Relay == "" {
		return ""
	}
	h := a.peerHost()
	h.mu.Lock()
	rl := h.relay
	h.mu.Unlock()
	switch {
	case rl == nil:
		return fmt.Sprintf(tr("Relay %s: used when sharing is on."), a.relayAddr())
	case rl.State() == nil:
		return fmt.Sprintf(tr("Relay %s: connected, the computers let in can come through it."), a.relayAddr())
	}
	return fmt.Sprintf(tr("Relay %s: not connected (%v); trying again."), a.relayAddr(), rl.State())
}

func (a *App) peerStop() {
	h := a.peerHost()
	h.mu.Lock()
	srv := h.srv
	h.srv, h.addr, h.relay = nil, "", nil // the server closes the relay listener too
	h.mu.Unlock()
	if srv != nil {
		srv.Close()
	}
}

// peerAllow keeps a computer that paired with this one.
func (a *App) peerAllow(key, name string) {
	ks := a.cfg.Peers.Allowed[:0:0]
	for _, k := range a.cfg.Peers.Allowed {
		if k.Key != key {
			ks = append(ks, k)
		}
	}
	a.cfg.Peers.Allowed = append(ks, config.PeerKey{Key: key, Name: name, Added: time.Now()})
	_ = a.cfg.Save()
	a.peerSync()
	if a.peerView != nil {
		a.peerView.reload()
	}
}

func (a *App) peerEvent(e peer.Event) {
	host, _, _ := net.SplitHostPort(e.Addr)
	switch e.Kind {
	case "connected":
		a.setStatusNote(fmt.Sprintf(tr("%s (%s) opened the folders you share"), e.Name, host))
	case "refused":
		a.setStatusNote(fmt.Sprintf(tr("A computer not paired with this one tried to open your shared folders (%s): refused"), host))
	case "wrongcode":
		a.setStatusNote(fmt.Sprintf(tr("A wrong pairing code came from %s"), host))
	case "paired":
		a.setStatusNote(fmt.Sprintf(tr("Paired with %s (%s)"), e.Name, host))
	}
}

// startPeersAtLaunch shares again if sharing was on when TwinFM quit.
func (a *App) startPeersAtLaunch() {
	if !a.cfg.Peers.On {
		return
	}
	go func() {
		err := a.peerStart()
		if err != nil {
			uiDo(func() { a.setStatusNote(tr("Sharing with other computers is not on: ") + err.Error()) })
		}
	}()
}

// localAddrs lists this computer's addresses others may reach, IPv4 first.
func localAddrs() []string {
	var v4, v6 []string
	ifs, _ := net.Interfaces()
	for _, i := range ifs {
		if i.Flags&net.FlagUp == 0 || i.Flags&net.FlagLoopback != 0 {
			continue
		}
		as, _ := i.Addrs()
		for _, ad := range as {
			n, ok := ad.(*net.IPNet)
			if !ok || n.IP.IsLoopback() || n.IP.IsLinkLocalUnicast() {
				continue
			}
			if n.IP.To4() != nil {
				v4 = append(v4, n.IP.String())
			} else {
				v6 = append(v6, n.IP.String())
			}
		}
	}
	sort.Strings(v4)
	return append(v4, v6...)
}

// ---------------------------------------------------------------- the window

type peerRow struct {
	kind byte // 'c' a computer opened from here, 's' a shared folder, 'a' a computer let in
	i    int
}

type peersView struct {
	a      *App
	frame  *docFrame
	list   *docList
	rows   []peerRow
	sel    int
	head   *widget.Label
	status *widget.Label
}

func (a *App) showPeers() {
	if _, err := a.peerIdentity(); err != nil {
		a.showError(err)
		return
	}
	p := a.activePanel()
	v := &peersView{a: a}
	f := newDocFrame(a)
	f.owner = v
	v.frame = f
	low := func(b *widget.Button) *widget.Button { b.Importance = widget.LowImportance; return b }
	header, _ := docHeader(tr("Other computers (TwinFM)"),
		low(widget.NewButtonWithIcon("", theme.ViewFullScreenIcon(), func() { f.toggleMaximize() })),
		low(widget.NewButtonWithIcon("", theme.CancelIcon(), f.Close)))
	// six buttons do not fit beside the title in half a window
	buttons := container.NewGridWithColumns(3,
		low(widget.NewButtonWithIcon(tr("Open"), theme.FolderOpenIcon(), v.open)),
		low(widget.NewButtonWithIcon(tr("Add a computer…"), theme.ContentAddIcon(), v.add)),
		low(widget.NewButtonWithIcon(tr("Share a folder…"), theme.FolderNewIcon(), v.share)),
		low(widget.NewButtonWithIcon(tr("Let a computer in…"), theme.LoginIcon(), v.letIn)),
		low(widget.NewButtonWithIcon(tr("Sharing on / off"), theme.MediaPlayIcon(), v.onOff)),
		low(widget.NewButtonWithIcon(tr("Remove"), theme.DeleteIcon(), v.remove)),
		low(widget.NewButtonWithIcon(tr("Relay…"), theme.UploadIcon(), v.relay)))
	v.head = widget.NewLabel("")
	v.head.Wrapping = fyne.TextWrapWord
	v.status = widget.NewLabel(tr("Enter: open the computer, or read-only on / off for a folder. A: add a computer, S: share a folder, L: let a computer in, O: sharing on / off, R: relay, F2: a computer's address, Del: remove."))
	v.status.Wrapping = fyne.TextWrapWord
	v.list = newDocList(f,
		func() int { return len(v.rows) },
		func() fyne.CanvasObject { return newTunnelItem() },
		func(i widget.ListItemID, o fyne.CanvasObject) { v.setItem(o.(*tunnelItem), v.rows[i]) },
	)
	v.list.OnSelected = func(i widget.ListItemID) { v.sel = i; f.focusAfterTap(v.list) }
	f.SetContent(container.NewBorder(container.NewVBox(header, buttons, v.head), v.status, nil, nil, v.list))
	f.onKey = func(ev *fyne.KeyEvent) {
		switch ev.Name {
		case fyne.KeyEscape:
			f.Close()
		case fyne.KeyUp:
			v.move(-1)
		case fyne.KeyDown:
			v.move(1)
		case fyne.KeyReturn, fyne.KeyEnter:
			v.enter()
		case fyne.KeyDelete:
			v.remove()
		case fyne.KeyF2:
			v.readdress()
		}
	}
	f.onRune = func(r rune) {
		switch r {
		case 'a', 'A':
			v.add()
		case 's', 'S':
			v.share()
		case 'l', 'L':
			v.letIn()
		case 'o', 'O':
			v.onOff()
		case 'r', 'R':
			v.relay()
		case ' ':
			v.enter()
		}
	}
	tick, done := time.NewTicker(2*time.Second), make(chan struct{})
	go func() {
		for {
			select {
			case <-done:
				return
			case <-tick.C:
				uiDo(func() {
					if a.peerView == v {
						v.reload()
					}
				})
			}
		}
	}()
	f.onClosed = func() { tick.Stop(); close(done); a.peerView = nil }
	a.peerView = v
	v.reload()
	p.other().openDoc(f)
	f.focus()
	if len(v.rows) > 0 {
		v.list.Select(0)
	}
}

func (v *peersView) reload() {
	a := v.a
	v.rows = v.rows[:0]
	for i := range a.cfg.Peers.Known {
		v.rows = append(v.rows, peerRow{'c', i})
	}
	for i := range a.cfg.Peers.Shares {
		v.rows = append(v.rows, peerRow{'s', i})
	}
	for i := range a.cfg.Peers.Allowed {
		v.rows = append(v.rows, peerRow{'a', i})
	}
	id, _ := a.peerIdentity()
	me := fmt.Sprintf(tr("This computer: %s, its key %s."), a.peerName(), peer.Short(id.ID()))
	if addr := a.peerRunning(); addr != "" {
		_, port, _ := net.SplitHostPort(addr)
		var at []string
		for _, ip := range localAddrs() {
			at = append(at, net.JoinHostPort(ip, port))
		}
		me += " " + fmt.Sprintf(tr("Sharing is on, at %s."), strings.Join(at, ", "))
	} else {
		me += " " + tr("Sharing is off: the computers let in cannot open your folders now.")
	}
	if rs := a.relayState(); rs != "" {
		me += "\n" + rs
	}
	if len(v.rows) == 0 {
		me += "\n\n" + tr("To open another computer's folders: start TwinFM there, share a folder and let this computer in (it shows a code), then add that computer here. Both computers must reach each other: the same network, or a VPN between them.") + firewallNote(a.peerPort())
	}
	v.head.SetText(me)
	v.sel = min(v.sel, len(v.rows)-1)
	v.list.Refresh()
}

func (v *peersView) setItem(t *tunnelItem, r peerRow) {
	a := v.a
	t.state.Importance = widget.LowImportance
	switch r.kind {
	case 'c':
		k := a.cfg.Peers.Known[r.i]
		t.icon.SetResource(theme.ComputerIcon())
		t.what.SetText(k.Name)
		where := k.Addr
		if where == "" {
			where = tr("through the relay")
		}
		state := where + "   " + tr("key") + " " + peer.Short(k.Key)
		if f, ok := a.conns["twinfm://"+k.Key]; ok && f != nil {
			state = tr("open") + "   " + state
		}
		t.state.SetText(state)
	case 's':
		s := a.cfg.Peers.Shares[r.i]
		t.icon.SetResource(theme.FolderIcon())
		mode := tr("read and write")
		if s.ReadOnly {
			mode = tr("read only")
		}
		t.what.SetText(tr("Shared: ") + s.Name + "  (" + mode + ")")
		t.state.SetText(s.Path)
	case 'a':
		k := a.cfg.Peers.Allowed[r.i]
		t.icon.SetResource(theme.LoginIcon())
		t.what.SetText(tr("Let in: ") + k.Name)
		state := tr("key") + " " + peer.Short(k.Key)
		if !k.Added.IsZero() {
			state += "   " + tr("since") + " " + k.Added.Format("2006-01-02")
		}
		t.state.SetText(state)
	}
	t.what.Refresh()
	t.state.Refresh()
}

func (v *peersView) move(d int) {
	if len(v.rows) == 0 {
		return
	}
	v.sel = max(0, min(len(v.rows)-1, v.sel+d))
	v.list.Select(v.sel)
	v.list.ScrollTo(v.sel)
}

func (v *peersView) cur() (peerRow, bool) {
	if v.sel < 0 || v.sel >= len(v.rows) {
		return peerRow{}, false
	}
	return v.rows[v.sel], true
}

func (v *peersView) enter() {
	r, ok := v.cur()
	if !ok {
		return
	}
	switch r.kind {
	case 'c':
		v.open()
	case 's':
		s := &v.a.cfg.Peers.Shares[r.i]
		s.ReadOnly = !s.ReadOnly
		_ = v.a.cfg.Save()
		v.a.peerSync()
		v.reload()
	}
}

// open shows the chosen computer's shared folders in the active panel.
func (v *peersView) open() {
	r, ok := v.cur()
	if !ok || r.kind != 'c' {
		v.status.SetText(tr("Choose a computer to open (add one first)."))
		return
	}
	v.a.openPeer(v.a.cfg.Peers.Known[r.i])
}

func (a *App) openPeer(k config.PeerKey) {
	id, err := a.peerIdentity()
	if err != nil {
		a.showError(err)
		return
	}
	p := a.lastPanel()
	a.runQuick(fmt.Sprintf(tr("Connecting to %s…"), k.Name), func() (func(), error) {
		if old, ok := a.conns["twinfm://"+k.Key]; ok {
			return func() { p.navigate(old, "/", nil, ""); p.focus() }, nil
		}
		f, err := a.dialPeer(id, k)
		if err != nil {
			return nil, err
		}
		return func() {
			a.conns[f.ID()] = f
			p.navigate(f, "/", nil, "")
			p.focus()
			if a.peerView != nil {
				a.peerView.list.Refresh()
			}
		}, nil
	})
}

// dialPeer connects to a computer: at its address first, then through
// the relay (the key is checked at the end either way).
func (a *App) dialPeer(id *peer.Identity, k config.PeerKey) (*peer.FS, error) {
	var direct error
	if k.Addr != "" {
		wait := 20 * time.Second
		if a.cfg.Peers.Relay != "" {
			wait = 5 * time.Second // the relay is there if the address fails
		}
		ctx, cancel := context.WithTimeout(context.Background(), wait)
		f, err := peer.Open(ctx, id, nil, peer.WithPort(k.Addr), k.Key, k.Name)
		cancel()
		if err == nil {
			return f, nil
		}
		direct = peerErr(k, err)
		if a.cfg.Peers.Relay == "" || errors.Is(err, peer.ErrWrongKey) || errors.Is(err, os.ErrPermission) {
			return nil, direct
		}
	}
	if a.cfg.Peers.Relay == "" {
		return nil, fmt.Errorf(tr("%s has no address and no relay is set (R)."), k.Name)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	f, err := peer.Open(ctx, id, peer.RelayDialer(a.relayAddr(), relayPassword(), k.Key), "", k.Key, k.Name)
	if err != nil {
		err = relayErr(k, err)
		if direct != nil {
			return nil, fmt.Errorf("%v\n\n%s %v", direct, tr("Through the relay:"), err)
		}
		return nil, err
	}
	return f, nil
}

func relayErr(k config.PeerKey, err error) error {
	switch {
	case errors.Is(err, peer.ErrNotAtRelay):
		return fmt.Errorf(tr("%s is not at the relay now: is TwinFM running there, with sharing on and the same relay set?"), k.Name)
	case strings.Contains(err.Error(), "relay refused the password"):
		return errors.New(tr("The relay refused the password: set the same one as on the relay (R)."))
	case errors.Is(err, os.ErrPermission), errors.Is(err, peer.ErrWrongKey):
		return peerErr(k, err)
	}
	return err
}

// peerErr says what to do when a computer is not reached.
func peerErr(k config.PeerKey, err error) error {
	switch {
	case errors.Is(err, peer.ErrWrongKey):
		return err
	case errors.Is(err, os.ErrPermission):
		return fmt.Errorf(tr("%s did not let this computer in: it was removed there. Pair again (Let a computer in… there, Add a computer… here)."), k.Name)
	}
	var ne net.Error
	if errors.As(err, &ne) || errors.Is(err, context.DeadlineExceeded) || strings.Contains(err.Error(), "refused") {
		return fmt.Errorf(tr("%s is not reached at %s: is TwinFM running there with sharing on, and is it on this network (or the VPN)? Its address may have changed (F2).\n\n%v"), k.Name, k.Addr, err)
	}
	return err
}

// lastPanel is the panel that is not the window (the side the view is
// not on), else the active one.
func (a *App) lastPanel() *Panel {
	if a.peerView != nil {
		for _, q := range a.panels {
			if q.doc == a.peerView.frame {
				return q.other()
			}
		}
	}
	return a.activePanel()
}

// add pairs with another computer, which shows the code.
func (v *peersView) add() {
	a := v.a
	addr, code, name := newDlgEntry(), newDlgEntry(), newDlgEntry()
	addr.SetPlaceHolder("192.168.1.20")
	code.SetPlaceHolder("XXXX-XXXX-XXXX-XXXX")
	name.SetPlaceHolder(tr("as that computer calls itself"))
	hint := tr("On the other computer: Network → Other computers → Let a computer in…. It shows its address and a code; the code works once, for 10 minutes.")
	if a.cfg.Peers.Relay != "" {
		hint += " " + tr("Leave the address empty to pair through the relay (both computers must use it).")
	}
	note := widget.NewLabel(hint)
	note.Wrapping = fyne.TextWrapWord
	d := dialog.NewForm(tr("Add a computer"), tr("Pair"), tr("Cancel"), []*widget.FormItem{
		widget.NewFormItem(tr("Address"), addr),
		widget.NewFormItem(tr("Code"), code),
		widget.NewFormItem(tr("Name here"), name),
		widget.NewFormItem("", note),
	}, func(ok bool) {
		if !ok || (strings.TrimSpace(addr.Text) == "" && a.cfg.Peers.Relay == "") {
			return
		}
		v.pair(strings.TrimSpace(addr.Text), code.Text, strings.TrimSpace(name.Text))
	}, a.win)
	d.Resize(fyne.NewSize(560, 0))
	armForm(a.win, d, addr, addr, code, name)
}

func (v *peersView) pair(addr, code, name string) {
	a := v.a
	id, err := a.peerIdentity()
	if err != nil {
		a.showError(err)
		return
	}
	full, dial := "", peer.Dialer(nil)
	if addr != "" {
		full = peer.WithPort(addr)
	} else {
		dial = peer.RelayDialer(a.relayAddr(), relayPassword(), peer.PairRendezvous(code))
	}
	a.runQuick(tr("Pairing…"), func() (func(), error) {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		got, err := peer.Pair(ctx, id, dial, full, code, a.peerName())
		if err != nil {
			if errors.Is(err, peer.ErrWrongCode) {
				return nil, fmt.Errorf(tr("Not paired: %w. Five wrong codes end that pairing: then start a new one there."), err)
			}
			if full == "" {
				if errors.Is(err, peer.ErrNotAtRelay) {
					return nil, errors.New(tr("No computer waits at the relay with that code: check the code, and that the other computer shows it with the same relay set."))
				}
				return nil, relayErr(config.PeerKey{Name: tr("The other computer")}, err)
			}
			return nil, peerErr(config.PeerKey{Name: addr, Addr: full}, err)
		}
		return func() {
			if name == "" {
				name = got.Name
			}
			k := config.PeerKey{Key: got.Key, Name: name, Addr: full, Added: time.Now()}
			ks := a.cfg.Peers.Known[:0:0]
			for _, o := range a.cfg.Peers.Known {
				if o.Key != k.Key {
					ks = append(ks, o)
				}
			}
			a.cfg.Peers.Known = append(ks, k)
			_ = a.cfg.Save()
			v.reload()
			v.status.SetText(fmt.Sprintf(tr("Paired with %s. Its key: %s (the same is shown there)."), name, peer.Short(k.Key)))
			a.openPeer(k)
		}, nil
	})
}

// readdress changes the address of a computer (its key stays).
func (v *peersView) readdress() {
	r, ok := v.cur()
	if !ok || r.kind != 'c' {
		return
	}
	a := v.a
	k := &a.cfg.Peers.Known[r.i]
	e := newDlgEntry()
	e.SetText(k.Addr)
	d := dialog.NewForm(fmt.Sprintf(tr("Address of %s"), k.Name), tr("Save"), tr("Cancel"),
		[]*widget.FormItem{widget.NewFormItem(tr("Address"), e)}, func(ok bool) {
			if ok {
				k.Addr = ""
				if strings.TrimSpace(e.Text) != "" {
					k.Addr = peer.WithPort(e.Text)
				}
				_ = a.cfg.Save()
				v.reload()
			}
		}, a.win)
	d.Resize(fyne.NewSize(460, 0))
	armForm(a.win, d, e, e)
}

// share adds the active panel's folder (a local one) to the shares.
func (v *peersView) share() {
	a := v.a
	p := a.lastPanel()
	t := p.tab()
	lp, ok := t.fs.(vfs.LocalPather)
	if !ok || len(t.stack) > 0 {
		v.status.SetText(tr("Only a folder of this computer can be shared: open it in the other panel first."))
		return
	}
	dir := lp.LocalPath(t.path)
	for _, s := range a.cfg.Peers.Shares {
		if s.Path == dir {
			v.status.SetText(tr("That folder is shared already."))
			return
		}
	}
	name := newDlgEntry()
	name.SetText(peerShareName(a.cfg.Peers.Shares, filepath.Base(dir)))
	ro := widget.NewCheck(tr("Read only (the others can copy from it, not change it)"), nil)
	ro.SetChecked(true)
	d := dialog.NewForm(tr("Share a folder"), tr("Share"), tr("Cancel"), []*widget.FormItem{
		widget.NewFormItem(tr("Folder"), widget.NewLabel(dir)),
		widget.NewFormItem(tr("Name"), name),
		widget.NewFormItem("", ro),
	}, func(ok bool) {
		n := strings.TrimSpace(name.Text)
		if !ok || n == "" {
			return
		}
		if strings.ContainsAny(n, `/\`) || n == "." || n == ".." {
			v.status.SetText(tr("A name without / and \\, please."))
			return
		}
		if peerShareName(a.cfg.Peers.Shares, n) != n {
			v.status.SetText(tr("A shared folder has that name already."))
			return
		}
		a.cfg.Peers.Shares = append(a.cfg.Peers.Shares, config.PeerShare{Name: n, Path: dir, ReadOnly: ro.Checked})
		_ = a.cfg.Save()
		a.peerSync()
		v.reload()
		if a.peerRunning() == "" {
			v.status.SetText(tr("Shared. Sharing is off: O turns it on, L lets a computer in."))
		}
	}, a.win)
	d.Resize(fyne.NewSize(560, 0))
	armForm(a.win, d, name, name)
}

// peerShareName makes a name not taken yet.
func peerShareName(have []config.PeerShare, base string) string {
	if base == "" || base == "/" || base == `\` || base == "." || strings.HasSuffix(base, `:\`) {
		base = "disk"
	}
	n := base
	for i := 2; ; i++ {
		taken := false
		for _, s := range have {
			if strings.EqualFold(s.Name, n) {
				taken = true
			}
		}
		if !taken {
			return n
		}
		n = fmt.Sprintf("%s %d", base, i)
	}
}

func (v *peersView) onOff() {
	a := v.a
	if a.peerRunning() != "" {
		a.peerStop()
		a.cfg.Peers.On = false
		_ = a.cfg.Save()
		v.reload()
		v.status.SetText(tr("Sharing is off."))
		return
	}
	if err := a.peerStart(); err != nil {
		v.status.SetText(err.Error())
		return
	}
	a.cfg.Peers.On = true
	_ = a.cfg.Save()
	v.reload()
	v.status.SetText(tr("Sharing is on: the computers let in can open your shared folders, and it stays on at the next start."))
}

// letIn shows a one-time code for another computer to pair with this one.
func (v *peersView) letIn() {
	a := v.a
	if a.peerRunning() == "" {
		if err := a.peerStart(); err != nil {
			a.showError(err)
			return
		}
		a.cfg.Peers.On = true
		_ = a.cfg.Save()
		v.reload()
	}
	h := a.peerHost()
	h.mu.Lock()
	srv := h.srv
	h.mu.Unlock()
	code := srv.StartPairing(pairingTime)
	h.mu.Lock()
	rl := h.relay
	h.mu.Unlock()
	if rl != nil {
		rl.SetPairing(code)
	}
	_, port, _ := net.SplitHostPort(a.peerRunning())
	var at []string
	for _, ip := range localAddrs() {
		at = append(at, net.JoinHostPort(ip, port))
	}
	if len(at) == 0 {
		at = []string{tr("(no network found)")}
	}
	id, _ := a.peerIdentity()
	big := widget.NewLabelWithStyle(code, fyne.TextAlignCenter, fyne.TextStyle{Bold: true, Monospace: true})
	big.SizeName = theme.SizeNameHeadingText
	text := widget.NewLabel(fmt.Sprintf(tr("On the other computer: Network → Other computers → Add a computer, and type\n\naddress: %s\ncode: as above\n\nThe code works once, for 10 minutes, and five wrong codes end it. The computer let in can open the folders you share (as you set each: read only or not), until you remove it here.\n\nThis computer's key: %s"), strings.Join(at, "  or  "), peer.Short(id.ID())))
	text.Wrapping = fyne.TextWrapWord
	if rl != nil {
		text.SetText(text.Text + "\n\n" + fmt.Sprintf(tr("Through the relay %s: leave the address empty there (that computer must use the same relay)."), a.relayAddr()))
	}
	if len(a.cfg.Peers.Shares) == 0 {
		text.SetText(text.Text + "\n\n" + tr("No folder is shared yet: share one (S) for the other computer to see something."))
	}
	var d *dialog.CustomDialog
	content, k := withKeys(container.NewVBox(big, text), func() { d.Hide() }, func() { d.Hide() })
	d = dialog.NewCustom(tr("Let a computer in"), tr("Close"), content, a.win)
	d.Resize(fyne.NewSize(600, 0))
	h.mu.Lock()
	h.onPaired = func(_, name string) {
		big.SetText(fmt.Sprintf(tr("Paired with %s"), name))
		text.SetText(fmt.Sprintf(tr("%s can open your shared folders now. Its key: compare it with the one shown there."), name))
	}
	h.mu.Unlock()
	d.SetOnClosed(func() {
		srv.StopPairing()
		if rl != nil {
			rl.SetPairing("")
		}
		h.mu.Lock()
		h.onPaired = nil
		h.mu.Unlock()
		v.frame.focus()
	})
	showDialog(a.win, d)
	a.win.Canvas().Focus(k)
}

func (v *peersView) remove() {
	r, ok := v.cur()
	if !ok {
		return
	}
	a := v.a
	var title, msg string
	var do func()
	switch r.kind {
	case 'c':
		k := a.cfg.Peers.Known[r.i]
		title, msg = tr("Remove a computer"), fmt.Sprintf(tr("Forget %s? To open it again, pair again."), k.Name)
		do = func() {
			if f, ok := a.conns["twinfm://"+k.Key]; ok {
				f.Close()
				delete(a.conns, "twinfm://"+k.Key)
			}
			a.cfg.Peers.Known = append(a.cfg.Peers.Known[:r.i:r.i], a.cfg.Peers.Known[r.i+1:]...)
		}
	case 's':
		s := a.cfg.Peers.Shares[r.i]
		title, msg = tr("Stop sharing"), fmt.Sprintf(tr("Stop sharing %s? The folder itself stays as it is."), s.Path)
		do = func() { a.cfg.Peers.Shares = append(a.cfg.Peers.Shares[:r.i:r.i], a.cfg.Peers.Shares[r.i+1:]...) }
	case 'a':
		k := a.cfg.Peers.Allowed[r.i]
		title, msg = tr("Remove a computer"), fmt.Sprintf(tr("%s will no longer open your shared folders, from its next request on. Remove it?"), k.Name)
		do = func() { a.cfg.Peers.Allowed = append(a.cfg.Peers.Allowed[:r.i:r.i], a.cfg.Peers.Allowed[r.i+1:]...) }
	}
	confirm(a.win, title, msg, tr("Remove"), func(ok bool) {
		if ok {
			do()
			_ = a.cfg.Save()
			a.peerSync()
			v.reload()
		}
		v.frame.focus()
	})
}

// relay sets the relay both computers connect out to, and its password
// (kept in the keyring).
func (v *peersView) relay() {
	a := v.a
	addr, pw := newDlgEntry(), newDlgPassword()
	addr.SetText(a.cfg.Peers.Relay)
	addr.SetPlaceHolder(fmt.Sprintf("relay.example.org:%d", peer.DefaultRelayPort))
	if relayPassword() != "" {
		pw.SetPlaceHolder(tr("kept; type to change"))
	}
	note := widget.NewLabel(tr("For computers that cannot reach each other: both connect out to a relay, your own server running twinfm-relay (see the guide). It passes encrypted bytes and sees no file or name. Set the same relay and password on both. An empty address turns the relay off."))
	note.Wrapping = fyne.TextWrapWord
	d := dialog.NewForm(tr("Relay"), tr("Save"), tr("Cancel"), []*widget.FormItem{
		widget.NewFormItem(tr("Address"), addr),
		widget.NewFormItem(tr("Password"), pw),
		widget.NewFormItem("", note),
	}, func(ok bool) {
		if !ok {
			v.frame.focus()
			return
		}
		if pw.Text != "" {
			if err := keyring.Set(keyringService, keyringRelay, pw.Text); err != nil {
				a.showError(fmt.Errorf(tr("the system keyring is needed to keep the relay's password: %w"), err))
				return
			}
		}
		a.cfg.Peers.Relay = strings.TrimSpace(addr.Text)
		if a.cfg.Peers.Relay == "" {
			_ = keyring.Delete(keyringService, keyringRelay)
		}
		_ = a.cfg.Save()
		if a.peerRunning() != "" { // again, with the relay as set now
			a.peerStop()
			if err := a.peerStart(); err != nil {
				v.status.SetText(err.Error())
			}
		}
		v.reload()
		v.frame.focus()
	}, a.win)
	d.Resize(fyne.NewSize(560, 0))
	armForm(a.win, d, addr, addr, pw)
}

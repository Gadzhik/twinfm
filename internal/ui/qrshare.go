package ui

import (
	"errors"
	"fmt"
	"sync"
	"time"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/canvas"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/dialog"
	"fyne.io/fyne/v2/widget"

	"twinfm/internal/platform"
	"twinfm/internal/share"
)

// Send to a phone: the selected files are served on this computer's
// network address under a random path, shown as a QR code. The phone's
// camera opens it and the browser downloads them. Nothing goes through
// the internet; it stops when the window closes, or after shareLife.

var shareLife = 30 * time.Minute

// shareAddresses is overridable in tests.
var shareAddresses = share.Addresses

// shareDialog is the open window, for tests.
var shareDialog func(*share.Server)

func (a *App) sendToPhone() {
	p := a.activePanel()
	t := p.tab()
	if t == nil {
		return
	}
	fs := t.fs
	var paths []string
	for _, it := range p.selectedItems() {
		if it.Entry.Name != ".." && !it.Entry.IsDir {
			paths = append(paths, it.Path)
		}
	}
	if len(paths) == 0 {
		a.showError(errors.New(tr("Select files to send: folders are not sent (pack them to an archive first).")))
		return
	}
	ips := shareAddresses()
	if len(ips) == 0 {
		a.showError(errors.New(tr("This computer has no network address a phone could reach: connect it to Wi-Fi or a network first.")))
		return
	}
	a.runQuick(tr("Preparing…"), func() (func(), error) {
		var local []string
		for _, p := range paths {
			lp, err := a.localCopy(fs, p) // a file on a server or in an archive is fetched first
			if err != nil {
				return nil, err
			}
			local = append(local, lp)
		}
		s, err := share.Start(local, shareLife)
		if err != nil {
			return nil, err
		}
		return func() { a.showShare(s, ips, len(local)) }, nil
	})
}

func (a *App) showShare(s *share.Server, ips []string, n int) {
	img := canvas.NewImageFromImage(nil)
	img.FillMode = canvas.ImageFillContain
	img.ScaleMode = canvas.ImageScalePixels
	img.SetMinSize(fyne.NewSize(300, 300))
	link := widget.NewEntry() // selectable, to type it in by hand
	info := widget.NewLabel("")
	info.Wrapping = fyne.TextWrapWord
	show := func(ip string) {
		u := s.URL(ip)
		q, err := share.QR(u, 8)
		if err != nil {
			info.SetText(err.Error())
			return
		}
		img.Image = q
		img.Refresh()
		link.SetText(u)
	}
	addr := widget.NewSelect(ips, show)
	addr.SetSelected(ips[0])
	msg := fmt.Sprintf(tr("Point the phone's camera at the code; the phone must be on the same Wi-Fi or network. Nothing goes through the internet. Sending stops when this window closes, or in %d minutes. If the phone cannot open it, try another address, or allow TwinFM in the firewall."), int(shareLife.Minutes()))
	msg += firewallNote(s.Port())
	note := widget.NewLabel(msg)
	note.Selectable = true // the command can be copied
	note.Wrapping = fyne.TextWrapWord
	top := fyne.CanvasObject(link)
	if len(ips) > 1 {
		top = container.NewBorder(nil, nil, addr, nil, link)
	}
	body := container.NewVBox(container.NewCenter(img), top, info, note)
	d := dialog.NewCustom(fmt.Sprintf(tr("Send to a phone: %s"), plural(n, "file")), tr("Stop"), body, a.win)
	d.Resize(fyne.NewSize(560, 0))
	tick := time.NewTicker(time.Second)
	update := func() {
		info.SetText(fmt.Sprintf(tr("Downloads started: %d"), s.Downloads()))
	}
	update()
	go func() {
		defer tick.Stop()
		for {
			select {
			case <-s.Done():
				uiDo(func() { d.Hide() })
				return
			case <-tick.C:
				uiDo(update)
			}
		}
	}()
	d.SetOnClosed(func() {
		s.Stop()
		a.focusActive()
	})
	d.Show()
	if shareDialog != nil {
		shareDialog(s)
	}
}

// firewallPorts is platform.FirewallOpen; tests replace it.
var firewallPorts = platform.FirewallOpen

var (
	fwMu   sync.Mutex
	fwSeen = map[string]struct {
		name, cmd string
		at        time.Time
	}{}
)

// firewallNote says, when a firewall (ufw, firewalld) is on, that it keeps
// phones and other computers out and the command that lets them in.
func firewallNote(ports ...int) string {
	key := fmt.Sprint(ports)
	fwMu.Lock()
	r, ok := fwSeen[key]
	fwMu.Unlock()
	if !ok || time.Since(r.at) > 30*time.Second { // systemctl not on every refresh
		r.name, r.cmd = firewallPorts(ports...)
		r.at = time.Now()
		fwMu.Lock()
		fwSeen[key] = r
		fwMu.Unlock()
	}
	name, c := r.name, r.cmd
	if name == "" {
		return ""
	}
	return "\n\n" + fmt.Sprintf(tr("The firewall (%s) is on: unless it allows this port, it keeps other devices out. To let them in once and for all (it asks for your password):"), name) + "\n" + c
}

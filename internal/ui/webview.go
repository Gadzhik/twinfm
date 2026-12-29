package ui

import (
	"errors"
	"fmt"
	"strings"
	"time"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/canvas"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/dialog"
	"fyne.io/fyne/v2/widget"

	"twinfm/internal/config"
	"twinfm/internal/peer"
	"twinfm/internal/share"
	"twinfm/internal/vfs"
	"twinfm/internal/webaccess"
)

// Phone access: the shared folders (the same as for other computers) in a
// browser on the same network. Runs in the background until stopped, an
// hour unused, or TwinFM quits; each new browser is allowed here first.

const (
	webPort = 47392
	webIdle = time.Hour
)

// webBind is "" (every network); tests set 127.0.0.1.
var webBind = ""

func (a *App) webShares() []peer.Share {
	a.webMu.Lock()
	defer a.webMu.Unlock()
	return append([]peer.Share(nil), a.webShareList...)
}

// webSync hands the shares to the web server (after each change of them).
func (a *App) webSync() {
	var list []peer.Share
	for _, s := range a.cfg.Peers.Shares {
		list = append(list, peer.Share{Name: s.Name, Path: s.Path, ReadOnly: s.ReadOnly})
	}
	a.webMu.Lock()
	a.webShareList = list
	a.webMu.Unlock()
}

func (a *App) showWebAccess() {
	if a.web != nil {
		a.webDialog()
		return
	}
	if len(a.cfg.Peers.Shares) > 0 {
		a.webStart()
		return
	}
	// nothing shared yet: offer the folder of the active panel
	p := a.activePanel()
	t := p.tab()
	lp, ok := t.fs.(vfs.LocalPather)
	if !ok || len(t.stack) > 0 {
		a.showError(errors.New(tr("No folder is shared: open a folder of this computer and try again, or share folders in Network → Other computers (S).")))
		return
	}
	dir := lp.LocalPath(t.path)
	confirm(a.win, tr("Phone access"), fmt.Sprintf(tr("No folder is shared yet. Share %s, read only? (Change it in Network → Other computers: Enter switches read-only, S shares more.)"), dir), tr("Share"), func(ok bool) {
		if !ok {
			a.focusActive()
			return
		}
		a.cfg.Peers.Shares = append(a.cfg.Peers.Shares, config.PeerShare{Name: peerShareName(nil, baseName(dir)), Path: dir, ReadOnly: true})
		_ = a.cfg.Save()
		a.peerSync() // and webSync
		if a.peerView != nil {
			a.peerView.reload()
		}
		a.webStart()
	})
}

func baseName(dir string) string {
	dir = strings.TrimRight(dir, `/\`)
	if i := strings.LastIndexAny(dir, `/\`); i >= 0 {
		return dir[i+1:]
	}
	return dir
}

func (a *App) webStart() {
	if len(shareAddresses()) == 0 && webBind == "" {
		a.showError(errors.New(tr("This computer has no network address a phone could reach: connect it to Wi-Fi or a network first.")))
		return
	}
	a.webSync()
	cfg := webaccess.Config{Port: webPort, Bind: webBind, HTTPS: a.cfg.Peers.WebHTTPS, Idle: webIdle, Shares: a.webShares,
		Ask: func(d webaccess.Device) { uiDo(func() { a.webAsk(d) }) }}
	s, err := webaccess.Start(cfg)
	if err != nil { // the port is taken: any other
		cfg.Port = 0
		s, err = webaccess.Start(cfg)
	}
	if err != nil {
		a.showError(err)
		return
	}
	a.web = s
	go func() {
		<-s.Done()
		uiDo(func() {
			if a.web == s {
				a.web = nil
				a.setStatusNote(tr("Phone access is off."))
			}
		})
	}()
	a.webDialog()
}

func (a *App) webStop() {
	if a.web != nil {
		s := a.web
		a.web = nil
		s.Stop()
	}
}

// webAsk asks whether a browser that came with the link may in.
func (a *App) webAsk(d webaccess.Device) {
	if a.web == nil {
		return
	}
	s := a.web
	msg := fmt.Sprintf(tr("A browser asks to open your shared folders:\n\n%s\nfrom %s\ncode on its screen: %s\n\nAllow it? Only if it is yours: whoever has the link can ask."), agentName(d.Agent), d.Addr, d.ID)
	confirm(a.win, tr("Phone access"), msg, tr("Allow"), func(ok bool) {
		if ok {
			s.Allow(d.ID)
			a.setStatusNote(fmt.Sprintf(tr("Allowed: %s (%s)"), agentName(d.Agent), d.Addr))
		} else {
			s.Deny(d.ID)
		}
		if a.webRefresh != nil {
			a.webRefresh()
		}
		a.focusActive()
	})
}

// agentName makes "Chrome on Android" of a browser's User-Agent.
func agentName(ua string) string {
	os := ""
	switch {
	case strings.Contains(ua, "Android"):
		os = "Android"
	case strings.Contains(ua, "iPhone"):
		os = "iPhone"
	case strings.Contains(ua, "iPad"):
		os = "iPad"
	case strings.Contains(ua, "Windows"):
		os = "Windows"
	case strings.Contains(ua, "Mac OS X"):
		os = "Mac"
	case strings.Contains(ua, "Linux"):
		os = "Linux"
	}
	br := ""
	switch {
	case strings.Contains(ua, "Edg/"):
		br = "Edge"
	case strings.Contains(ua, "Firefox/"), strings.Contains(ua, "FxiOS/"):
		br = "Firefox"
	case strings.Contains(ua, "SamsungBrowser/"):
		br = "Samsung Internet"
	case strings.Contains(ua, "Chrome/"), strings.Contains(ua, "CriOS/"):
		br = "Chrome"
	case strings.Contains(ua, "Safari/"):
		br = "Safari"
	}
	switch {
	case br != "" && os != "":
		return fmt.Sprintf(tr("%s on %s"), br, os)
	case br+os != "":
		return br + os
	}
	return tr("a browser")
}

// webDialog shows the link as a QR code, the browsers that came, and Stop.
func (a *App) webDialog() {
	s := a.web
	ips := shareAddresses()
	if len(ips) == 0 {
		ips = []string{"127.0.0.1"}
	}
	img := canvas.NewImageFromImage(nil)
	img.FillMode = canvas.ImageFillContain
	img.ScaleMode = canvas.ImageScalePixels
	img.SetMinSize(fyne.NewSize(280, 280))
	link := widget.NewEntry()
	show := func(ip string) {
		u := s.URL(ip)
		if q, err := share.QR(u, 8); err == nil {
			img.Image = q
			img.Refresh()
		}
		link.SetText(u)
	}
	addr := widget.NewSelect(ips, show)
	addr.SetSelected(ips[0])
	devices := widget.NewLabel("")
	devices.Wrapping = fyne.TextWrapWord
	refresh := func() {
		var lines []string
		for _, d := range s.Devices() {
			state := tr("waiting")
			if d.Allowed {
				state = tr("allowed")
			} else if d.Denied {
				state = tr("refused")
			}
			lines = append(lines, fmt.Sprintf("%s, %s, %s: %s", agentName(d.Agent), d.Addr, d.ID, state))
		}
		if len(lines) == 0 {
			devices.SetText(tr("No browser yet."))
		} else {
			devices.SetText(strings.Join(lines, "\n"))
		}
	}
	refresh()
	a.webRefresh = refresh
	var names []string
	for _, sh := range a.cfg.Peers.Shares {
		n := sh.Name
		if !sh.ReadOnly {
			n += tr(" (uploads allowed)")
		}
		names = append(names, n)
	}
	enc := tr("Without HTTPS the files cross your network unencrypted: fine at home, not on a public Wi-Fi.")
	if s.CertHash() != "" {
		enc = fmt.Sprintf(tr("HTTPS: the browser warns once that it does not know the certificate. Its SHA-256 begins %s."), s.CertHash())
	}
	note := widget.NewLabel(fmt.Sprintf(tr("Point the phone's camera at the code (the same Wi-Fi or network). Each new browser is asked about here. Shared: %s.\n%s\nAccess stays on when this window closes; it stops with Stop, after an hour unused, or when TwinFM quits."), strings.Join(names, ", "), enc) + firewallNote(webPort))
	note.Selectable = true
	note.Wrapping = fyne.TextWrapWord
	https := widget.NewCheck(tr("HTTPS (a new link)"), nil)
	https.SetChecked(a.cfg.Peers.WebHTTPS)
	top := fyne.CanvasObject(link)
	if len(ips) > 1 {
		top = container.NewBorder(nil, nil, addr, nil, link)
	}
	body := container.NewVBox(container.NewCenter(img), top, https, devices, note)
	var d *dialog.CustomDialog
	stop := widget.NewButton(tr("Stop"), func() {
		a.webStop()
		d.Hide()
		a.setStatusNote(tr("Phone access is off."))
	})
	stop.Importance = widget.DangerImportance
	closeB := widget.NewButton(tr("Close"), func() { d.Hide() })
	d = dialog.NewCustomWithoutButtons(tr("Phone access"), body, a.win)
	d.SetButtons([]fyne.CanvasObject{stop, closeB})
	https.OnChanged = func(on bool) {
		a.cfg.Peers.WebHTTPS = on
		_ = a.cfg.Save()
		d.Hide()
		a.webStop()
		a.webStart()
	}
	d.Resize(fyne.NewSize(580, 0))
	tick := time.NewTicker(2 * time.Second)
	done := make(chan struct{})
	closed := false // read and set on the UI thread
	go func() {
		defer tick.Stop()
		for {
			select {
			case <-done:
				return
			case <-s.Done():
				uiDo(func() {
					if !closed {
						d.Hide()
					}
				})
				return
			case <-tick.C:
				uiDo(refresh)
			}
		}
	}()
	d.SetOnClosed(func() {
		if closed { // Stop hides it, and then the server's end does again
			return
		}
		closed = true
		close(done)
		a.webRefresh = nil
		a.focusActive()
	})
	showDialog(a.win, d)
}

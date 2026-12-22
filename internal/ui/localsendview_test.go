package ui

import (
	"context"
	"errors"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"twinfm/internal/localsend"
)

func freeTCP(t *testing.T) int {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	return l.Addr().(*net.TCPAddr).Port
}

func TestLocalSend(t *testing.T) {
	dir := t.TempDir()
	inbox := t.TempDir()
	put(t, filepath.Join(dir, "report.txt"), []byte("for the phone"))
	oldPort, oldMC := lsPort, lsMulticast
	lsPort, lsMulticast = freeTCP(t), false
	defer func() { lsPort, lsMulticast = oldPort, oldMC }()

	a := duApp(t, dir)
	a.cfg.LocalSend.Inbox = inbox
	a.cfg.LocalSend.Name = "TwinFM test"
	p := a.panels[0]
	uiDoWait(func() { a.setActive(p) })
	waitLoaded(t, p)
	cursorOn(t, p, "report.txt")
	uiDoWait(func() { a.runAction("localsend") })
	var v *lsView
	waitFor(t, func() bool { uiDoWait(func() { v = a.lsView }); return v != nil })
	if a.lsNode() == nil {
		t.Fatal("not started")
	}

	// a phone: it takes what TwinFM sends, and offers its own
	phoneBox := t.TempDir()
	got := make(chan []string, 2)
	phone, err := localsend.Start(localsend.Config{Alias: "Phone", Port: freeTCP(t), Bind: "127.0.0.1", NoMulticast: true,
		CertFile: filepath.Join(t.TempDir(), "c.pem"),
		Ask:      func(localsend.Offer) (string, bool) { return phoneBox, true },
		Received: func(_ localsend.Offer, s []string, err error) { got <- s }})
	if err != nil {
		t.Fatal(err)
	}
	defer phone.Close()
	if k := phone.Scan(context.Background(), []string{"127.0.0.1"}, a.lsNode().Port()); k != 1 {
		t.Fatal("TwinFM not found", k)
	}
	waitFor(t, func() bool { var n int; uiDoWait(func() { n = len(v.devs) }); return n == 1 })
	uiDoWait(func() {
		if v.devs[0].Alias != "Phone" {
			t.Error(v.devs[0])
		}
		v.send()
	})
	if s := <-got; len(s) != 1 {
		t.Fatal(s)
	}
	if b, _ := os.ReadFile(filepath.Join(phoneBox, "report.txt")); string(b) != "for the phone" {
		t.Fatal(string(b))
	}
	waitFor(t, func() bool {
		var s string
		uiDoWait(func() { s = v.status.Text })
		return strings.Contains(s, "Sent 1 file to Phone")
	})

	// the phone sends: TwinFM asks first
	tw := phone.Devices()[0]
	if tw.Alias != "TwinFM test" {
		t.Fatal(tw)
	}
	pic := filepath.Join(t.TempDir(), "photo.jpg")
	put(t, pic, []byte("jpeg"))
	items, _ := localsend.Items([]string{pic})
	sent := make(chan error, 1)
	go func() { sent <- phone.Send(context.Background(), tw, items, "", nil) }()
	waitFor(t, func() bool {
		return strings.Contains(overlayText(a), "Phone (TwinFM) at 127.0.0.1 wants to send you 1 file") && strings.Contains(overlayText(a), "Accept saves them in")
	})
	tapButton(t, a, "Accept")
	if err := <-sent; err != nil {
		t.Fatal(err)
	}
	waitFor(t, func() bool { b, _ := os.ReadFile(filepath.Join(inbox, "photo.jpg")); return string(b) == "jpeg" })

	// declined
	go func() { sent <- phone.Send(context.Background(), tw, items, "", nil) }()
	waitFor(t, func() bool { return strings.Contains(overlayText(a), "wants to send you") })
	tapButton(t, a, "Decline")
	if err := <-sent; !errors.Is(err, localsend.ErrRejected) {
		t.Fatal(err)
	}
	if es, _ := os.ReadDir(inbox); len(es) != 1 {
		t.Fatal(es)
	}

	// closing the window takes TwinFM off the network (receiving is off)
	uiDoWait(func() { v.frame.Close() })
	waitFor(t, func() bool { return a.lsNode() == nil })
}

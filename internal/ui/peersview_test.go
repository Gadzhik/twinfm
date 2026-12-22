package ui

import (
	"context"
	"net"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/zalando/go-keyring"

	"twinfm/internal/peer"
	"twinfm/internal/vfs"
)

func freePort(t *testing.T) int {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	return l.Addr().(*net.TCPAddr).Port
}

// Share a folder, let a computer in with the code, then (this TwinFM as
// the other computer too) add it and open its folders in a panel.
func TestPeers(t *testing.T) {
	keyring.MockInit() // never the system keyring
	share := t.TempDir()
	put(t, filepath.Join(share, "report.txt"), []byte("numbers"))
	a := duApp(t, t.TempDir())
	defer uiDoWait(func() { a.peerStop() })
	a.cfg.Peers.Port = freePort(t)
	a.cfg.Peers.Name = "desk"
	uiDoWait(func() {
		a.panels[0].navigate(a.local, vfs.FromOS(share), nil, "")
		a.setActive(a.panels[0]) // the window opens on the other side
		a.runAction("peers")
	})
	waitFor(t, func() bool { return a.peerView != nil })
	v := a.peerView
	if !strings.Contains(v.head.Text, "This computer: desk") || !strings.Contains(v.head.Text, "Sharing is off") {
		t.Fatal(v.head.Text)
	}
	// the key is kept, and the same next time
	id1 := a.peerID
	a.peerID = nil
	if id2, err := a.peerIdentity(); err != nil || id2.ID() != id1.ID() {
		t.Fatal("the key changed", err)
	}

	// S: the folder of the panel beside the window, read-only at first
	waitLoaded(t, a.panels[0])
	uiDoWait(func() { v.frame.onRune('s') })
	tapButton(t, a, "Share")
	waitFor(t, func() bool { return len(a.cfg.Peers.Shares) == 1 })
	if s := a.cfg.Peers.Shares[0]; s.Name != filepath.Base(share) || !s.ReadOnly {
		t.Fatalf("%+v", s)
	}
	uiDoWait(func() { v.sel = 0; v.enter() }) // read-only off
	if a.cfg.Peers.Shares[0].ReadOnly {
		t.Fatal("Enter did not switch read-only")
	}

	// L: sharing goes on, a code is shown
	uiDoWait(func() { v.frame.onRune('l') })
	var code string
	re := regexp.MustCompile(`[A-Z2-7]{4}-[A-Z2-7]{4}-[A-Z2-7]{4}-[A-Z2-7]{4}`)
	waitFor(t, func() bool { code = re.FindString(overlayText(a)); return code != "" })
	if a.peerRunning() == "" || !a.cfg.Peers.On {
		t.Fatal("sharing is not on")
	}
	addr := "127.0.0.1:" + strings.Split(a.peerRunning(), ":")[len(strings.Split(a.peerRunning(), ":"))-1]

	// another computer pairs with it
	other, _ := peer.NewIdentity()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	got, err := peer.Pair(ctx, other, nil, addr, code, "laptop")
	if err != nil || got.Name != "desk" || got.Key != a.peerID.ID() {
		t.Fatal(got, err)
	}
	waitFor(t, func() bool { return strings.Contains(overlayText(a), "Paired with laptop") })
	if len(a.cfg.Peers.Allowed) != 1 || a.cfg.Peers.Allowed[0].Name != "laptop" {
		t.Fatalf("%+v", a.cfg.Peers.Allowed)
	}
	tapButton(t, a, "Close")
	// and opens the share
	f, err := peer.Open(ctx, other, nil, addr, got.Key, "desk")
	if err != nil {
		t.Fatal(err)
	}
	es, err := f.List("/" + filepath.Base(share))
	if err != nil || len(es) != 1 || es[0].Name != "report.txt" {
		t.Fatal(es, err)
	}
	f.Close()

	// A: this TwinFM adds a computer (itself here) with a new code
	uiDoWait(func() { v.frame.onRune('l') })
	var code2 string
	waitFor(t, func() bool { code2 = re.FindString(overlayText(a)); return code2 != "" && code2 != code })
	uiDoWait(func() { v.pair(addr, strings.ToLower(code2), "") })
	waitFor(t, func() bool { return len(a.cfg.Peers.Known) == 1 })
	tapButton(t, a, "Close")
	if k := a.cfg.Peers.Known[0]; k.Name != "desk" || k.Addr != addr {
		t.Fatalf("%+v", k)
	}
	// it opens in the panel the window is not on
	if a.panels[1].doc != v.frame {
		t.Fatal("the window is not on the right")
	}
	p := a.panels[0]
	waitFor(t, func() bool { return p.tab().fs.Scheme() == "twinfm" })
	waitLoaded(t, p)
	cursorOn(t, p, filepath.Base(share))

	// removing the computer let in shuts it out
	uiDoWait(func() {
		for i, r := range v.rows {
			if r.kind == 'a' && a.cfg.Peers.Allowed[r.i].Name == "laptop" {
				v.sel = i
			}
		}
		v.remove()
	})
	tapButton(t, a, "Remove")
	waitFor(t, func() bool { return len(a.cfg.Peers.Allowed) == 1 })
	if _, err := peer.Open(ctx, other, nil, addr, got.Key, ""); err == nil {
		t.Fatal("a removed computer was let in")
	}

	// O: sharing off
	uiDoWait(func() { v.frame.onRune('o') })
	if a.peerRunning() != "" || a.cfg.Peers.On {
		t.Fatal("still sharing")
	}
}

// Through a relay: the password is kept in the keyring, pairing needs no
// address, and the computer opens through the relay.
func TestPeersRelay(t *testing.T) {
	keyring.MockInit()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	r := &peer.Relay{Secret: "relay pw"}
	go r.Serve(l)
	defer r.Close()

	share := t.TempDir()
	put(t, filepath.Join(share, "far.txt"), []byte("far away"))
	a := duApp(t, share)
	defer uiDoWait(func() { a.peerStop() })
	a.cfg.Peers.Port = freePort(t)
	uiDoWait(func() { a.setActive(a.panels[0]); a.runAction("peers") })
	waitFor(t, func() bool { return a.peerView != nil })
	v := a.peerView

	// R: the relay and its password
	uiDoWait(func() { v.frame.onRune('r') })
	es := overlayEntries(a)
	if len(es) != 2 {
		t.Fatalf("%d entries", len(es))
	}
	uiDoWait(func() { es[0].SetText(l.Addr().String()); es[1].SetText("relay pw") })
	tapButton(t, a, "Save")
	waitFor(t, func() bool { return a.cfg.Peers.Relay != "" })
	if relayPassword() != "relay pw" {
		t.Fatal("the password is not in the keyring")
	}
	if b, _ := os.ReadFile(a.cfg.Path()); strings.Contains(string(b), "relay pw") {
		t.Fatal("the password is in the settings file")
	}

	uiDoWait(func() { v.frame.onRune('s') })
	tapButton(t, a, "Share")
	waitFor(t, func() bool { return len(a.cfg.Peers.Shares) == 1 })
	uiDoWait(func() { v.frame.onRune('l') })
	var code string
	re := regexp.MustCompile(`[A-Z2-7]{4}-[A-Z2-7]{4}-[A-Z2-7]{4}-[A-Z2-7]{4}`)
	waitFor(t, func() bool { code = re.FindString(overlayText(a)); return code != "" })
	if !strings.Contains(overlayText(a), "Through the relay") {
		t.Error("the code window does not mention the relay")
	}
	waitFor(t, func() bool { return strings.Contains(a.relayState(), "connected,") })

	// no address: through the relay
	uiDoWait(func() { v.pair("", code, "far PC") })
	waitFor(t, func() bool { return len(a.cfg.Peers.Known) == 1 })
	tapButton(t, a, "Close")
	if k := a.cfg.Peers.Known[0]; k.Addr != "" || k.Name != "far PC" {
		t.Fatalf("%+v", k)
	}
	p := a.panels[0]
	waitFor(t, func() bool { return p.tab().fs.Scheme() == "twinfm" })
	waitLoaded(t, p)
	cursorOn(t, p, filepath.Base(share))

	// a wrong relay password is told plainly
	keyring.Set(keyringService, keyringRelay, "wrong")
	k := a.cfg.Peers.Known[0]
	if _, err := a.dialPeer(a.peerID, k); err == nil || !strings.Contains(err.Error(), "refused the password") {
		t.Fatal(err)
	}
	keyring.Set(keyringService, keyringRelay, "relay pw")

	// a known address that does not answer falls back to the relay
	k.Addr = "127.0.0.1:" + strconv.Itoa(freePort(t))
	f, err := a.dialPeer(a.peerID, k)
	if err != nil {
		t.Fatal("no way through the relay:", err)
	}
	f.Close()
}

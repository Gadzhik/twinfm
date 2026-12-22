package ui

import (
	"net"
	"net/netip"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"twinfm/internal/lan"
	"twinfm/internal/maldoc"
)

func TestLANView(t *testing.T) {
	var asked atomic.Int32
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	go func() {
		for {
			c, err := l.Accept()
			if err != nil {
				return
			}
			asked.Add(1)
			c.Write([]byte("Made Up Telnet\r\n"))
			c.Close()
		}
	}()
	port := l.Addr().(*net.TCPAddr).Port
	gw := netip.MustParseAddr("127.0.0.1")
	n := &lan.Network{Iface: "test0", Self: netip.MustParseAddr("127.0.0.2"), Prefix: netip.MustParsePrefix("127.0.0.0/30"), Whole: netip.MustParsePrefix("127.0.0.0/30"), Gateway: gw}
	oldF, oldO := lanFind, lanOptions
	lanFind = func() (*lan.Network, error) { return n, nil }
	lanOptions = lan.Options{Hosts: []netip.Addr{gw}, Quick: []int{port}, Timeout: 300 * time.Millisecond,
		Ports:     []lan.Port{{N: port, Name: "Telnet", Risk: maldoc.Bad, Why: "Telnet sends passwords unencrypted and is how botnets take over cameras and routers"}},
		Neighbors: func() map[netip.Addr]string { return map[netip.Addr]string{gw: "02:00:00:00:00:01"} },
		Names:     func(netip.Addr) string { return "" }}
	t.Cleanup(func() { lanFind, lanOptions = oldF, oldO })
	app := duApp(t, t.TempDir())
	uiDoWait(func() { app.runAction("lan") })
	waitFor(t, func() bool { return strings.Contains(overlayText(app), "TwinFM will look at the network 127.0.0.0/30") })
	if asked.Load() != 0 {
		t.Fatal("connected before the yes")
	}
	tapButton(t, app, "Look")
	waitFor(t, func() bool { return app.panels[1].doc != nil && strings.Contains(docText(app), "My network") })
	rows := listRows(app, 1)
	for _, w := range []string{"127.0.0.1  —  router, made-up MAC", "✗  Telnet sends passwords unencrypted", "127.0.0.2  —  this computer", "router 127.0.0.1"} {
		if !strings.Contains(rows, w) {
			t.Errorf("no %q in\n%s", w, rows)
		}
	}
	if _, err := os.Stat(app.cfg.LANFile()); err != nil {
		t.Error("the devices seen are not remembered", err)
	}
}

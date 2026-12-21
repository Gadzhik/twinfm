package ui

import (
	"bytes"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/gopacket/gopacket"
	"github.com/gopacket/gopacket/layers"
	"github.com/gopacket/gopacket/pcapgo"

	"fyne.io/fyne/v2/widget"

	"twinfm/internal/vfs"
)

// tinyCapture is one HTTP exchange with a Basic password.
func tinyCapture(t *testing.T, path string) {
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	w := pcapgo.NewWriter(f)
	w.WriteFileHeader(65535, layers.LinkTypeEthernet)
	cli, srv := net.IP{10, 0, 0, 5}, net.IP{192, 0, 2, 10}
	seq := map[bool]uint32{true: 100, false: 900}
	now := time.Date(2026, 3, 1, 10, 0, 0, 0, time.UTC)
	pkt := func(fromClient bool, syn bool, data string) {
		s, d, sp, dp := cli, srv, layers.TCPPort(40001), layers.TCPPort(80)
		if !fromClient {
			s, d, sp, dp = srv, cli, 80, 40001
		}
		ip := &layers.IPv4{Version: 4, TTL: 64, Protocol: layers.IPProtocolTCP, SrcIP: s, DstIP: d}
		tc := &layers.TCP{SrcPort: sp, DstPort: dp, Seq: seq[fromClient], Ack: seq[!fromClient], SYN: syn, ACK: !(syn && fromClient), Window: 65535}
		tc.SetNetworkLayerForChecksum(ip)
		buf := gopacket.NewSerializeBuffer()
		gopacket.SerializeLayers(buf, gopacket.SerializeOptions{FixLengths: true, ComputeChecksums: true},
			&layers.Ethernet{SrcMAC: net.HardwareAddr{2, 0, 0, 0, 0, 1}, DstMAC: net.HardwareAddr{2, 0, 0, 0, 0, 2}, EthernetType: layers.EthernetTypeIPv4}, ip, tc, gopacket.Payload(data))
		now = now.Add(time.Millisecond)
		w.WritePacket(gopacket.CaptureInfo{Timestamp: now, CaptureLength: len(buf.Bytes()), Length: len(buf.Bytes())}, buf.Bytes())
		if syn {
			seq[fromClient]++
		}
		seq[fromClient] += uint32(len(data))
	}
	pkt(true, true, "")
	pkt(false, true, "")
	pkt(true, false, "GET /pics/cat.txt HTTP/1.1\r\nHost: files.example.test\r\nAuthorization: Basic dXNlcjpwYXNzd29yZA==\r\n\r\n")
	pkt(false, false, "HTTP/1.1 200 OK\r\nContent-Type: text/plain\r\nContent-Length: 11\r\n\r\nhello world")
}

func TestNetcapView(t *testing.T) {
	dir, out := t.TempDir(), t.TempDir()
	tinyCapture(t, filepath.Join(dir, "web.pcap"))
	app := duApp(t, dir)
	uiDoWait(func() { app.panels[1].navigate(app.local, vfs.FromOS(out), nil, "") })
	cursorOn(t, app.panels[0], "web.pcap")
	uiDoWait(func() { app.runAction("netcap") })
	var v *netcapView
	waitFor(t, func() bool {
		if d := app.panels[1].doc; d != nil {
			v, _ = d.owner.(*netcapView)
		}
		return v != nil
	})
	text := func() string {
		var s []string
		uiDoWait(func() {
			for _, r := range v.rows {
				s = append(s, r.text)
			}
		})
		return strings.Join(s, "\n")
	}
	if got := text(); !strings.Contains(got, "pcap, Ethernet: 4 packets") || !strings.Contains(got, "1 passwords were sent without encryption") {
		t.Errorf("%s", got)
	}
	uiDoWait(func() { v.sec.SetSelectedIndex(ncCreds) })
	if got := text(); !strings.Contains(got, "HTTP Basic") || !strings.Contains(got, "user / password") {
		t.Errorf("%s", got)
	}
	uiDoWait(func() { v.sec.SetSelectedIndex(ncHTTP) })
	if got := text(); !strings.Contains(got, "GET http://files.example.test/pics/cat.txt") {
		t.Errorf("%s", got)
	}
	uiDoWait(func() { v.rows[0].act() })
	if b, err := os.ReadFile(filepath.Join(out, "cat.txt")); err != nil || !bytes.Equal(b, []byte("hello world")) {
		t.Errorf("%v %q", err, b)
	}
	uiDoWait(func() { v.rows[0].act() }) // never over the first
	if _, err := os.Stat(filepath.Join(out, "cat-1.txt")); err != nil {
		t.Error(err)
	}
	uiDoWait(func() { v.sec.SetSelectedIndex(ncConvs); v.rows[0].act() })
	uiDoWait(func() {
		rt, ok := app.panels[0].doc.owner.(*widget.RichText)
		if !ok || len(rt.Segments) != 2 || !strings.HasPrefix(rt.Segments[0].Textual(), "GET /pics/cat.txt") || !strings.HasSuffix(rt.Segments[1].Textual(), "hello world") {
			t.Errorf("stream view %v", ok)
		}
	})
}

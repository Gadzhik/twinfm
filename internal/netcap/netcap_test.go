package netcap

import (
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"crypto/tls"
	"encoding/base64"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gopacket/gopacket"
	"github.com/gopacket/gopacket/layers"
	"github.com/gopacket/gopacket/pcapgo"
)

// chunk is bytes one side sent, in the order they went.
type chunk struct {
	fromClient bool
	data       []byte
}

type recConn struct {
	net.Conn
	mu  *sync.Mutex
	log *[]chunk
}

func (c recConn) Write(p []byte) (int, error) {
	c.mu.Lock()
	*c.log = append(*c.log, chunk{true, append([]byte(nil), p...)})
	c.mu.Unlock()
	return c.Conn.Write(p)
}

func (c recConn) Read(p []byte) (int, error) {
	n, err := c.Conn.Read(p)
	if n > 0 {
		c.mu.Lock()
		*c.log = append(*c.log, chunk{false, append([]byte(nil), p[:n]...)})
		c.mu.Unlock()
	}
	return n, err
}

// builder writes made-up packets around real payloads.
type builder struct {
	t    *testing.T
	pkts [][]byte
	ts   []time.Time
	now  time.Time
}

func (b *builder) add(ls ...gopacket.SerializableLayer) {
	buf := gopacket.NewSerializeBuffer()
	if err := gopacket.SerializeLayers(buf, gopacket.SerializeOptions{FixLengths: true, ComputeChecksums: true}, ls...); err != nil {
		b.t.Fatal(err)
	}
	b.now = b.now.Add(time.Millisecond)
	b.pkts = append(b.pkts, append([]byte(nil), buf.Bytes()...))
	b.ts = append(b.ts, b.now)
}

func eth() *layers.Ethernet {
	return &layers.Ethernet{SrcMAC: net.HardwareAddr{2, 0, 0, 0, 0, 1}, DstMAC: net.HardwareAddr{2, 0, 0, 0, 0, 2}, EthernetType: layers.EthernetTypeIPv4}
}

func ip4(src, dst netip.Addr, p layers.IPProtocol) *layers.IPv4 {
	return &layers.IPv4{Version: 4, TTL: 64, Protocol: p, SrcIP: src.AsSlice(), DstIP: dst.AsSlice()}
}

// tcp writes a whole connection: handshake, the chunks in segments of
// at most 900 bytes, and the closing.
func (b *builder) tcp(cli, srv netip.AddrPort, chunks []chunk) {
	seq := map[bool]uint32{true: 1000, false: 50000}
	pkt := func(fromClient bool, f func(*layers.TCP), payload []byte) {
		s, d := cli, srv
		if !fromClient {
			s, d = srv, cli
		}
		ip := ip4(s.Addr(), d.Addr(), layers.IPProtocolTCP)
		t := &layers.TCP{SrcPort: layers.TCPPort(s.Port()), DstPort: layers.TCPPort(d.Port()), Seq: seq[fromClient], Ack: seq[!fromClient], Window: 65535, ACK: true}
		f(t)
		t.SetNetworkLayerForChecksum(ip)
		b.add(eth(), ip, t, gopacket.Payload(payload))
	}
	pkt(true, func(t *layers.TCP) { t.SYN, t.ACK, t.Ack = true, false, 0 }, nil)
	seq[true]++
	pkt(false, func(t *layers.TCP) { t.SYN = true }, nil)
	seq[false]++
	pkt(true, func(*layers.TCP) {}, nil)
	for _, c := range chunks {
		for d := c.data; len(d) > 0; {
			n := min(len(d), 900)
			pkt(c.fromClient, func(t *layers.TCP) { t.PSH = true }, d[:n])
			seq[c.fromClient] += uint32(n)
			d = d[n:]
		}
	}
	pkt(true, func(t *layers.TCP) { t.FIN = true }, nil)
	seq[true]++
	pkt(false, func(t *layers.TCP) { t.FIN = true }, nil)
	seq[false]++
	pkt(true, func(*layers.TCP) {}, nil)
}

func (b *builder) udp(src, dst netip.AddrPort, payload gopacket.SerializableLayer) {
	ip := ip4(src.Addr(), dst.Addr(), layers.IPProtocolUDP)
	u := &layers.UDP{SrcPort: layers.UDPPort(src.Port()), DstPort: layers.UDPPort(dst.Port())}
	u.SetNetworkLayerForChecksum(ip)
	b.add(eth(), ip, u, payload)
}

func (b *builder) write(path string, ng bool) {
	f, err := os.Create(path)
	if err != nil {
		b.t.Fatal(err)
	}
	defer f.Close()
	var w interface {
		WritePacket(gopacket.CaptureInfo, []byte) error
	}
	if ng {
		nw, err := pcapgo.NewNgWriter(f, layers.LinkTypeEthernet)
		if err != nil {
			b.t.Fatal(err)
		}
		defer nw.Flush()
		w = nw
	} else {
		pw := pcapgo.NewWriter(f)
		pw.WriteFileHeader(65535, layers.LinkTypeEthernet)
		w = pw
	}
	for i, p := range b.pkts {
		if err := w.WritePacket(gopacket.CaptureInfo{Timestamp: b.ts[i], CaptureLength: len(p), Length: len(p)}, p); err != nil {
			b.t.Fatal(err)
		}
	}
}

var (
	client  = netip.MustParseAddr("10.0.0.5")
	web     = netip.MustParseAddrPort("192.0.2.10:80")
	tlsSrv  = netip.MustParseAddrPort("198.51.100.7:443")
	dnsSrv  = netip.MustParseAddrPort("10.0.0.1:53")
	ftpSrv  = netip.MustParseAddrPort("192.0.2.20:21")
	imapSrv = netip.MustParseAddrPort("192.0.2.21:143")
	smtpSrv = netip.MustParseAddrPort("192.0.2.22:587")
)

// fileBody is what the web server sends gzipped and chunked.
func fileBody() []byte {
	var b bytes.Buffer
	for i := 0; b.Len() < 40000; i++ {
		fmt.Fprintf(&b, "line %d of the carried file %x\n", i, sha256.Sum256([]byte{byte(i)}))
	}
	return b.Bytes()
}

// httpChunks runs real HTTP over a real connection and records it.
func httpChunks(t *testing.T) []chunk {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/files/report.txt":
			w.Header().Set("Content-Type", "text/plain")
			w.Header().Set("Content-Encoding", "gzip")
			zw := gzip.NewWriter(w)
			body := fileBody()
			zw.Write(body[:20000])
			zw.Flush()
			w.(http.Flusher).Flush() // the rest goes chunked
			zw.Write(body[20000:])
			zw.Close()
		case "/login":
			r.ParseForm()
			fmt.Fprint(w, "welcome")
		default:
			fmt.Fprint(w, "<html>index</html>")
		}
	}))
	defer srv.Close()
	var mu sync.Mutex
	var log []chunk
	tr := &http.Transport{DisableCompression: true, MaxConnsPerHost: 1, DialContext: func(ctx context.Context, n, a string) (net.Conn, error) {
		c, err := (&net.Dialer{}).DialContext(ctx, n, a)
		if err != nil {
			return nil, err
		}
		return recConn{c, &mu, &log}, nil
	}}
	cl := &http.Client{Transport: tr}
	do := func(req *http.Request) {
		req.Host = "files.example.test"
		resp, err := cl.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		io.Copy(io.Discard, resp.Body)
		resp.Body.Close()
	}
	r1, _ := http.NewRequest("GET", srv.URL+"/", nil)
	r1.SetBasicAuth("alice", "basic-pass-1")
	do(r1)
	r2, _ := http.NewRequest("GET", srv.URL+"/files/report.txt", nil)
	r2.Header.Set("User-Agent", "netcap-test/1")
	do(r2)
	r3, _ := http.NewRequest("POST", srv.URL+"/login", strings.NewReader(url.Values{"username": {"bob"}, "password": {"form-pass-2"}}.Encode()))
	r3.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	do(r3)
	tr.CloseIdleConnections()
	mu.Lock()
	defer mu.Unlock()
	return append([]chunk(nil), log...)
}

// helloChunks is a real TLS handshake's first client flight.
func helloChunks(t *testing.T) []chunk {
	srv := httptest.NewTLSServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	defer srv.Close()
	var mu sync.Mutex
	var log []chunk
	c, err := net.Dial("tcp", srv.Listener.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	tc := tls.Client(recConn{c, &mu, &log}, &tls.Config{ServerName: "secret.example.test", NextProtos: []string{"h2", "http/1.1"}, InsecureSkipVerify: true})
	tc.Handshake() // the name does not match the certificate: no matter
	tc.Close()
	mu.Lock()
	defer mu.Unlock()
	return append([]chunk(nil), log...)
}

func dnsMsg(id uint16, name string, resp bool, rcode layers.DNSResponseCode, ans ...net.IP) *layers.DNS {
	d := &layers.DNS{ID: id, QR: resp, RD: true, RA: resp, ResponseCode: rcode,
		Questions: []layers.DNSQuestion{{Name: []byte(name), Type: layers.DNSTypeA, Class: layers.DNSClassIN}}}
	for _, a := range ans {
		d.Answers = append(d.Answers, layers.DNSResourceRecord{Name: []byte(name), Type: layers.DNSTypeA, Class: layers.DNSClassIN, TTL: 60, IP: a})
	}
	return d
}

func makeCapture(t *testing.T, ng bool) string {
	b := &builder{t: t, now: time.Date(2026, 3, 1, 10, 0, 0, 0, time.UTC)}
	c := func(p uint16) netip.AddrPort { return netip.AddrPortFrom(client, p) }
	b.udp(c(50001), dnsSrv, dnsMsg(0x1234, "files.example.test", false, 0))
	b.udp(dnsSrv, c(50001), dnsMsg(0x1234, "files.example.test", true, 0, web.Addr().AsSlice()))
	b.udp(c(50002), dnsSrv, dnsMsg(0x2222, "nope.example.test", false, 0))
	b.udp(dnsSrv, c(50002), dnsMsg(0x2222, "nope.example.test", true, layers.DNSResponseCodeNXDomain))
	b.tcp(c(40001), web, httpChunks(t))
	b.tcp(c(40002), tlsSrv, helloChunks(t))
	b.tcp(c(40003), ftpSrv, []chunk{{false, []byte("220 ready\r\n")}, {true, []byte("USER ftpuser\r\n")}, {false, []byte("331 pass\r\n")}, {true, []byte("PASS ftp-pass-3\r\n")}, {false, []byte("230 ok\r\n")}})
	b.tcp(c(40004), imapSrv, []chunk{{false, []byte("* OK ready\r\n")}, {true, []byte("a1 LOGIN \"imapuser\" \"imap pass 4\"\r\n")}, {false, []byte("a1 OK\r\n")}})
	plain := base64.StdEncoding.EncodeToString([]byte("\x00smtpuser\x00smtp-pass-5"))
	b.tcp(c(40005), smtpSrv, []chunk{{false, []byte("220 mail\r\n")}, {true, []byte("EHLO me\r\n")}, {false, []byte("250 AUTH PLAIN\r\n")}, {true, []byte("AUTH PLAIN " + plain + "\r\n")}, {false, []byte("235 ok\r\n")}})
	name := "t.pcap"
	if ng {
		name = "t.pcapng"
	}
	p := filepath.Join(t.TempDir(), name)
	b.write(p, ng)
	return p
}

func tshark(t *testing.T, args ...string) []string {
	t.Helper()
	bin, err := exec.LookPath("tshark")
	if err != nil {
		t.Skip("no tshark")
	}
	out, err := exec.Command(bin, args...).Output()
	if err != nil {
		t.Fatalf("tshark %v: %v", args, err)
	}
	var lines []string
	for _, l := range strings.Split(strings.TrimSpace(string(out)), "\n") {
		if l != "" {
			lines = append(lines, l)
		}
	}
	return lines
}

func TestCapture(t *testing.T) {
	for _, ng := range []bool{false, true} {
		path := makeCapture(t, ng)
		c, err := Read(path)
		if err != nil {
			t.Fatal(err)
		}
		if c.Format != map[bool]string{false: "pcap", true: "pcapng"}[ng] || c.LinkType != "Ethernet" {
			t.Errorf("%s %s", c.Format, c.LinkType)
		}
		// packets and conversations, as tshark counts them
		if n := len(tshark(t, "-r", path, "-T", "fields", "-e", "frame.number")); int64(n) != c.Packets {
			t.Errorf("packets %d, tshark %d", c.Packets, n)
		}
		streams := map[string]bool{}
		for _, l := range tshark(t, "-r", path, "-Y", "tcp", "-T", "fields", "-e", "tcp.stream") {
			streams[l] = true
		}
		tcp := 0
		for _, cv := range c.Convs {
			if cv.Proto == "TCP" {
				tcp++
				if !cv.SawSYN || cv.A.Addr() != client || cv.Gap {
					t.Errorf("%v→%v syn %v gap %v", cv.A, cv.B, cv.SawSYN, cv.Gap)
				}
			}
		}
		if tcp != len(streams) || tcp != 5 {
			t.Errorf("tcp %d, tshark %d", tcp, len(streams))
		}
		// DNS
		var q []string
		for _, d := range c.DNS {
			q = append(q, d.Name+" "+d.Rcode+" "+strings.Join(d.Answers, ","))
		}
		if strings.Join(q, "|") != "files.example.test NOERROR 192.0.2.10|nope.example.test NXDOMAIN " {
			t.Errorf("%q", q)
		}
		if got := tshark(t, "-r", path, "-Y", "dns.flags.response==0", "-T", "fields", "-e", "dns.qry.name"); strings.Join(got, "|") != "files.example.test|nope.example.test" {
			t.Errorf("tshark dns %q", got)
		}
		// TLS
		want := tshark(t, "-r", path, "-Y", "tls.handshake.type==1", "-T", "fields", "-e", "tls.handshake.extensions_server_name", "-e", "tls.handshake.extensions_alpn_str")
		if len(c.TLS) != 1 || len(want) != 1 || c.TLS[0].SNI+"\t"+strings.Join(c.TLS[0].ALPN, ",") != want[0] || c.TLS[0].SNI != "secret.example.test" {
			t.Errorf("tls %+v, tshark %q", c.TLS, want)
		}
		// HTTP, against tshark's requests and its exported objects
		var reqs []string
		for _, o := range c.HTTP {
			reqs = append(reqs, o.Host+"\t"+o.URI)
		}
		if got := tshark(t, "-r", path, "-Y", "http.request", "-T", "fields", "-e", "http.host", "-e", "http.request.uri"); strings.Join(got, "|") != strings.Join(reqs, "|") || len(reqs) != 3 {
			t.Errorf("http %q, tshark %q", reqs, got)
		}
		o := c.HTTP[1]
		if o.Status != 200 || o.ContentType != "text/plain" || o.Encoding != "" || !bytes.Equal(o.Body, fileBody()) || o.UserAgent != "netcap-test/1" {
			t.Errorf("object %d %q %q %d", o.Status, o.ContentType, o.Encoding, len(o.Body))
		}
		dir := t.TempDir()
		tshark(t, "-r", path, "-q", "--export-objects", "http,"+dir)
		ex, _ := os.ReadFile(filepath.Join(dir, "report.txt"))
		if !bytes.Equal(ex, o.Body) {
			t.Errorf("tshark's report.txt: %d bytes, ours %d", len(ex), len(o.Body))
		}
		// credentials
		var cr []string
		for _, x := range c.Creds {
			cr = append(cr, x.Proto+" "+x.User+" "+x.Secret)
		}
		sort.Strings(cr)
		if strings.Join(cr, "|") != "FTP ftpuser ftp-pass-3|HTTP Basic alice basic-pass-1|HTTP form bob form-pass-2|IMAP imapuser imap pass 4|SMTP smtpuser smtp-pass-5" {
			t.Errorf("%q", cr)
		}
		// hosts carry the names learned
		for _, h := range c.Hosts {
			switch h.Addr {
			case web.Addr():
				if strings.Join(h.Names, ",") != "files.example.test" {
					t.Errorf("%v", h.Names)
				}
			case tlsSrv.Addr():
				if strings.Join(h.Names, ",") != "secret.example.test" {
					t.Errorf("%v", h.Names)
				}
			case client:
				if !h.Local {
					t.Error("10.0.0.5 not local")
				}
			}
		}
	}
}

// Retransmitted and reordered segments are laid out once, in order; a
// missing one stops the stream.
func TestAssemble(t *testing.T) {
	t0 := time.Unix(0, 0)
	h := half{isn: 0xFFFFFFF0, haveISN: true} // the numbers wrap
	for _, s := range []struct {
		off  uint32
		data string
	}{{10, "klmno"}, {0, "abcde"}, {5, "fghij"}, {5, "fghij"}, {3, "defgh"}, {15, "pq"}} {
		base := uint32(0xFFFFFFF0)
		h.segs = append(h.segs, seg{base + s.off, []byte(s.data), t0})
	}
	if got, _, gap := h.assemble(); string(got) != "abcdefghijklmnopq" || gap {
		t.Errorf("%q %v", got, gap)
	}
	h.segs = append(h.segs, seg{uint32(30 - 16), []byte("zz"), t0})
	if got, _, gap := h.assemble(); string(got) != "abcdefghijklmnopq" || !gap {
		t.Errorf("%q %v", got, gap)
	}
	// without the SYN the earliest number starts the stream
	h2 := half{}
	h2.segs = []seg{{105, []byte("world"), t0}, {100, []byte("hello"), t0}}
	if got, _, _ := h2.assemble(); string(got) != "helloworld" {
		t.Errorf("%q", got)
	}
}

func TestNotCapture(t *testing.T) {
	p := filepath.Join(t.TempDir(), "x.pcap")
	os.WriteFile(p, []byte("just text, no capture"), 0o644)
	if _, err := Read(p); err == nil {
		t.Error("read a text file")
	}
}

func TestInterfaces(t *testing.T) {
	got := parseInterfaces("1. enp3s0\n2. any\n3. \\Device\\NPF_{1234} (Ethernet)\nnot a line\n")
	if len(got) != 3 || got[0].Name != "enp3s0" || got[2].Name != `\Device\NPF_{1234}` || got[2].Description != "Ethernet" {
		t.Errorf("%+v", got)
	}
}

// A real capture of this test's own traffic on the loopback, when
// dumpcap may capture here.
func TestRecord(t *testing.T) {
	bin := Dumpcap()
	if bin == "" {
		t.Skip("no dumpcap")
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { fmt.Fprint(w, "recorded") }))
	defer srv.Close()
	port := srv.Listener.Addr().(*net.TCPAddr).Port
	out := filepath.Join(t.TempDir(), "lo.pcapng")
	ifc := "lo"
	if ifs, err := Interfaces(context.Background(), bin); err == nil {
		found := false
		for _, i := range ifs {
			found = found || i.Name == "lo"
		}
		if !found {
			t.Skipf("no lo in %v", ifs)
		}
	}
	done := make(chan error, 1)
	go func() { done <- Record(context.Background(), bin, ifc, fmt.Sprintf("tcp port %d", port), 3, out) }()
	time.Sleep(1500 * time.Millisecond) // dumpcap starts listening
	resp, err := http.Get(srv.URL + "/seen-by-dumpcap")
	if err != nil {
		t.Fatal(err)
	}
	io.Copy(io.Discard, resp.Body)
	resp.Body.Close()
	if err := <-done; err != nil {
		t.Skipf("dumpcap: %v", err)
	}
	c, err := Read(out)
	if err != nil {
		t.Fatal(err)
	}
	if len(c.HTTP) != 1 || c.HTTP[0].URI != "/seen-by-dumpcap" || string(c.HTTP[0].Body) != "recorded" {
		t.Errorf("%d packets, %+v", c.Packets, c.HTTP)
	}
}

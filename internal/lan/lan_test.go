package lan

import (
	"context"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"net"
	"net/netip"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"twinfm/internal/maldoc"
)

func listen(t *testing.T, banner string) int {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { l.Close() })
	go func() {
		for {
			c, err := l.Accept()
			if err != nil {
				return
			}
			if banner != "" {
				c.Write([]byte(banner))
			}
			time.Sleep(50 * time.Millisecond)
			c.Close()
		}
	}()
	return l.Addr().(*net.TCPAddr).Port
}

func TestScan(t *testing.T) {
	ssh := listen(t, "SSH-2.0-Made_Up_1.0\r\n")
	tel := listen(t, "")
	closed := func() int {
		l, _ := net.Listen("tcp", "127.0.0.1:0")
		p := l.Addr().(*net.TCPAddr).Port
		l.Close()
		return p
	}()
	oui := filepath.Join(t.TempDir(), "oui.txt")
	os.WriteFile(oui, []byte("00-11-22   (hex)\t\tMade Up Maker\n001122     (base 16)\t\tMade Up Maker\n"), 0o644)
	a1, a2, a3 := netip.MustParseAddr("127.0.0.1"), netip.MustParseAddr("192.0.2.77"), netip.MustParseAddr("192.0.2.78")
	n := &Network{Self: netip.MustParseAddr("127.0.0.9"), Gateway: a1}
	known := NewKnown(filepath.Join(t.TempDir(), "lan.json"))
	table := map[netip.Addr]string{a1: "00:11:22:33:44:55", a3: "02:aa:bb:cc:dd:ee"}
	o := Options{
		Hosts: []netip.Addr{a1, a2, a3},
		Ports: []Port{{ssh, "SSH", -1, ""}, {tel, "Telnet", maldoc.Bad, "Telnet sends passwords unencrypted and is how botnets take over cameras and routers"}, {closed, "X", -1, ""}},
		Quick: []int{ssh}, Timeout: 300 * time.Millisecond,
		Neighbors: func() map[netip.Addr]string { return table },
		Names:     func(a netip.Addr) string { return map[netip.Addr]string{a1: "router.lan"}[a] },
		OUI:       oui, Known: known,
	}
	devs, err := Scan(context.Background(), n, o)
	if err != nil {
		t.Fatal(err)
	}
	by := map[netip.Addr]*Device{}
	for _, d := range devs {
		by[d.Addr] = d
	}
	d := by[a1]
	if d == nil || !d.Gateway || d.Vendor != "Made Up Maker" || d.Name != "router.lan" || d.Random || d.New {
		t.Fatalf("%+v", d)
	}
	if len(d.Open) != 2 || d.Banners[ssh] != "SSH-2.0-Made_Up_1.0" {
		t.Errorf("%+v", d)
	}
	if len(d.Findings) != 1 || d.Findings[0].Level != maldoc.Bad || d.Findings[0].Where != "Telnet, port "+strconv.Itoa(tel) {
		t.Errorf("%+v", d.Findings)
	}
	if by[a2] != nil {
		t.Error("an address that did not answer and is not in the table was taken for a device")
	}
	if x := by[a3]; x == nil || !x.Random || len(x.Open) != 0 {
		t.Errorf("a device in the table with no ports: %+v", x)
	}
	if x := by[n.Self]; x == nil || !x.Self {
		t.Error("this computer is not listed")
	}
	// a second overview tells the new device
	table[netip.MustParseAddr("192.0.2.79")] = "00:11:22:00:00:09"
	o.Hosts = append(o.Hosts, netip.MustParseAddr("192.0.2.79"))
	devs, _ = Scan(context.Background(), n, o)
	news := 0
	for _, d := range devs {
		if d.New {
			news++
			if d.MAC != "00:11:22:00:00:09" || d.Findings[0].Text != "new: not seen in an earlier overview" {
				t.Errorf("%+v", d)
			}
		}
	}
	if news != 1 {
		t.Error(news)
	}
}

func TestScanRefusesOthers(t *testing.T) {
	for _, p := range []string{"8.8.8.0/24", "10.0.0.0/16"} {
		n := &Network{Prefix: netip.MustParsePrefix(p)}
		if _, err := Scan(context.Background(), n, Options{Neighbors: func() map[netip.Addr]string { return nil }}); err != ErrNotPrivate {
			t.Error(p, err)
		}
	}
}

func TestHosts(t *testing.T) {
	n := &Network{Prefix: netip.MustParsePrefix("192.168.7.0/24"), Self: netip.MustParseAddr("192.168.7.20")}
	h := n.Hosts()
	if len(h) != 253 || h[0].String() != "192.168.7.1" || h[len(h)-1].String() != "192.168.7.254" {
		t.Error(len(h), h[0], h[len(h)-1])
	}
	n = &Network{Prefix: netip.MustParsePrefix("10.1.2.0/29"), Self: netip.MustParseAddr("10.1.2.1")}
	if h := n.Hosts(); len(h) != 5 {
		t.Error(h)
	}
}

func TestNetFindings(t *testing.T) {
	gw := netip.MustParseAddr("192.168.1.1")
	n := &Network{Gateway: gw, Prefix: netip.MustParsePrefix("10.0.5.0/24"), Whole: netip.MustParsePrefix("10.0.0.0/16")}
	devs := []*Device{{Addr: gw, Gateway: true, MAC: "aa:00:00:00:00:01"}, {Addr: netip.MustParseAddr("192.168.1.66"), MAC: "aa:00:00:00:00:01"}}
	var s []string
	for _, f := range NetFindings(n, devs) {
		s = append(s, f.Text)
	}
	g := strings.Join(s, "\n")
	if !strings.Contains(g, "answers with the router's MAC address") || !strings.Contains(g, "only %s, around this computer") {
		t.Error(g)
	}
	if fs := NetFindings(&Network{Gateway: gw, Prefix: n.Prefix, Whole: n.Prefix}, devs[:1]); len(fs) != 0 {
		t.Error(fs)
	}
}

func TestParseARP(t *testing.T) {
	win := "Interface: 192.168.1.20 --- 0xb\n  Internet Address      Physical Address      Type\n  192.168.1.1           aa-bb-cc-00-11-22     dynamic\n  192.168.1.255         ff-ff-ff-ff-ff-ff     static\n  224.0.0.22            01-00-5e-00-00-16     static\n"
	mac := "? (192.168.1.1) at aa:bb:cc:0:11:22 on en0 ifscope [ethernet]\n? (192.168.1.9) at (incomplete) on en0 ifscope [ethernet]\n"
	for _, s := range []string{win, mac} {
		m := parseARP(s)
		if len(m) != 1 || m[netip.MustParseAddr("192.168.1.1")] != "aa:bb:cc:00:11:22" {
			t.Errorf("%v", m)
		}
	}
	p := filepath.Join(t.TempDir(), "arp")
	os.WriteFile(p, []byte("IP address       HW type     Flags       HW address            Mask     Device\n192.168.1.1      0x1         0x2         AA:BB:CC:00:11:22     *        wlan0\n192.168.1.50     0x1         0x0         00:00:00:00:00:00     *        wlan0\n"), 0o644)
	m, ok := procARP(p)
	if !ok || len(m) != 1 || m[netip.MustParseAddr("192.168.1.1")] != "aa:bb:cc:00:11:22" {
		t.Error(m)
	}
	if !randomMAC("02:00:00:00:00:00") || !randomMAC("da:a1:19:00:00:00") || randomMAC("00:11:22:33:44:55") {
		t.Error("random MAC")
	}
}

func TestBanner(t *testing.T) {
	if b := cleanBanner([]byte("\r\n220 Made Up FTP\x07 ready\r\nmore")); b != "220 Made Up FTP ready" {
		t.Errorf("%q", b)
	}
}

func TestTexts(t *testing.T) {
	in := map[string]bool{}
	for _, s := range Texts {
		in[s] = true
	}
	fs, _ := filepath.Glob("*.go")
	n := 0
	for _, f := range fs {
		if strings.HasSuffix(f, "_test.go") {
			continue
		}
		file, err := parser.ParseFile(token.NewFileSet(), f, nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		ast.Inspect(file, func(x ast.Node) bool {
			cl, ok := x.(*ast.CompositeLit)
			if !ok {
				return true
			}
			for i, e := range cl.Elts {
				var lit *ast.BasicLit
				if kv, ok := e.(*ast.KeyValueExpr); ok {
					if id, ok := kv.Key.(*ast.Ident); ok && id.Name == "Text" {
						lit, _ = kv.Value.(*ast.BasicLit)
					}
				} else if i == 3 && len(cl.Elts) == 4 { // Port{N, Name, Risk, Why}
					lit, _ = e.(*ast.BasicLit)
				}
				if lit != nil && lit.Kind == token.STRING {
					v, _ := strconv.Unquote(lit.Value)
					if v == "" {
						continue
					}
					n++
					if !in[v] {
						t.Errorf("%q is not in Texts", v)
					}
				}
			}
			return true
		})
	}
	if n < 15 {
		t.Error(n)
	}
}

// A port silent in the first try is tried again on a device found, and
// this computer's own ports are looked at.
func TestScanSecondTry(t *testing.T) {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := l.Addr().(*net.TCPAddr).Port
	l.Close() // refused in the first phase
	self, err := net.Listen("tcp", "127.0.0.3:0")
	if err != nil {
		t.Skip("no 127.0.0.3 here:", err)
	}
	defer self.Close()
	sp := self.Addr().(*net.TCPAddr).Port
	a := netip.MustParseAddr("127.0.0.1")
	var again net.Listener
	defer func() {
		if again != nil {
			again.Close()
		}
	}()
	first := true
	o := Options{
		Hosts: []netip.Addr{a},
		Ports: []Port{{port, "A", -1, ""}, {sp, "B", -1, ""}},
		Quick: []int{port}, Timeout: 300 * time.Millisecond,
		Neighbors: func() map[netip.Addr]string { return nil },
		Names:     func(netip.Addr) string { return "" },
		OUI:       filepath.Join(t.TempDir(), "none"),
		Progress: func(done, all int) {
			if first && done == all {
				first = false
				again, _ = net.Listen("tcp", fmt.Sprintf("127.0.0.1:%d", port))
			}
		},
	}
	n := &Network{Self: netip.MustParseAddr("127.0.0.3")}
	devs, err := Scan(context.Background(), n, o)
	if err != nil {
		t.Fatal(err)
	}
	if again == nil {
		t.Skip("the port was taken in between")
	}
	by := map[netip.Addr]*Device{}
	for _, d := range devs {
		by[d.Addr] = d
	}
	if d := by[a]; d == nil || !slices.Contains(d.Open, port) {
		t.Errorf("the quick port was not tried again: %+v", d)
	}
	if d := by[n.Self]; d == nil || !d.Self || !slices.Contains(d.Open, sp) {
		t.Errorf("this computer's port was not seen: %+v", d)
	}
}

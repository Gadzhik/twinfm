// Package lan gives an overview of the user's own local network: which
// devices are on it (from the neighbour table, after trying each address
// once), who makes them, and which of a short list of services they
// offer, with what is risky among those. It only scans private
// addresses of a network this computer is on, never more than 256
// addresses, and it only connects and reads what a service says first:
// it sends nothing, tries no passwords.
package lan

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"os"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"twinfm/internal/maldoc"
)

// Port is a service looked for.
type Port struct {
	N    int
	Name string
	Risk maldoc.Level // -1: nothing to say
	Why  string       // when risky: one of Texts
}

// Ports looked for on each device.
var Ports = []Port{
	{21, "FTP", maldoc.Warn, "FTP sends passwords unencrypted"},
	{22, "SSH", -1, ""},
	{23, "Telnet", maldoc.Bad, "Telnet sends passwords unencrypted and is how botnets take over cameras and routers"},
	{53, "DNS", -1, ""},
	{80, "HTTP", -1, ""},
	{139, "NetBIOS", -1, ""},
	{443, "HTTPS", -1, ""},
	{445, "SMB", maldoc.Info, "shared folders: check who may open them"},
	{554, "RTSP", maldoc.Warn, "camera video: often without a password, or with the maker's"},
	{631, "IPP", -1, ""},
	{1883, "MQTT", maldoc.Warn, "MQTT, often without a password: whoever is on the network may read and send smart-home commands"},
	{2375, "Docker API", maldoc.Bad, "the Docker API without TLS: whoever reaches it runs anything as root on that device"},
	{3306, "MySQL", maldoc.Warn, "a database open to the whole network"},
	{3389, "Remote Desktop", maldoc.Warn, "remote desktop: keep it to the computers that need it, with strong passwords"},
	{5000, "UPnP/NAS", -1, ""},
	{5432, "PostgreSQL", maldoc.Warn, "a database open to the whole network"},
	{5900, "VNC", maldoc.Warn, "VNC: its passwords are short, and often there is none"},
	{6379, "Redis", maldoc.Bad, "Redis is usually without a password: whoever reaches it can read and change its data, often the device too"},
	{8080, "HTTP-alt", -1, ""},
	{8443, "HTTPS-alt", -1, ""},
	{9100, "JetDirect", -1, ""},
	{27017, "MongoDB", maldoc.Bad, "MongoDB without a password is how databases get wiped for ransom"},
	{32400, "Plex", -1, ""},
}

// quick ports are tried on every address; the rest only on devices
// found.
var quick = []int{80, 443, 22, 445}

// Device is one device found.
type Device struct {
	Addr     netip.Addr
	MAC      string
	Vendor   string
	Name     string // its name in DNS, when the router tells it
	Random   bool   // a MAC the device made up (phones do, for privacy)
	Open     []int
	Banners  map[int]string
	Gateway  bool
	Self     bool
	New      bool // not seen in an earlier overview
	Findings []maldoc.Finding
}

// Network is where the overview looks.
type Network struct {
	Iface   string
	Self    netip.Addr
	Prefix  netip.Prefix // the part scanned
	Whole   netip.Prefix // the network as the interface has it
	Gateway netip.Addr
	DNS     []string
}

// ErrNotPrivate: the network is not a private one.
var ErrNotPrivate = errors.New("this computer is on no private network (10.x, 172.16-31.x, 192.168.x): nothing to look at")

// Find picks the network of the interface with the default route.
func Find() (*Network, error) {
	gwIface, gw := defaultRoute()
	ifs, err := net.Interfaces()
	if err != nil {
		return nil, err
	}
	var best *Network
	for _, ifc := range ifs {
		if ifc.Flags&net.FlagUp == 0 || ifc.Flags&net.FlagLoopback != 0 || virtual(ifc.Name) {
			continue
		}
		addrs, _ := ifc.Addrs()
		for _, a := range addrs {
			ipn, ok := a.(*net.IPNet)
			if !ok {
				continue
			}
			ip, ok := netip.AddrFromSlice(ipn.IP.To4())
			if !ok || !ip.Is4() || !ip.IsPrivate() {
				continue
			}
			ones, _ := ipn.Mask.Size()
			n := &Network{Iface: ifc.Name, Self: ip, Whole: netip.PrefixFrom(ip, ones).Masked()}
			n.Prefix = n.Whole
			if ones < 24 {
				n.Prefix = netip.PrefixFrom(ip, 24).Masked()
			}
			if gw.IsValid() && n.Whole.Contains(gw) {
				n.Gateway = gw
			}
			if best == nil || ifc.Name == gwIface {
				best = n
			}
		}
	}
	if best == nil {
		return nil, ErrNotPrivate
	}
	best.DNS = dnsServers()
	return best, nil
}

func virtual(n string) bool {
	for _, p := range []string{"docker", "br-", "veth", "virbr", "vnet", "tun", "tap", "wg", "tailscale", "zt", "lxc", "lxd", "vboxnet", "vmnet", "cni", "flannel", "podman"} {
		if strings.HasPrefix(n, p) {
			return true
		}
	}
	return false
}

func dnsServers() []string {
	f, err := os.Open("/etc/resolv.conf")
	if err != nil {
		return nil
	}
	defer f.Close()
	var out []string
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		if fs := strings.Fields(sc.Text()); len(fs) == 2 && fs[0] == "nameserver" {
			out = append(out, fs[1])
		}
	}
	return out
}

// Hosts are the addresses to try: the scanned part, less its network
// and broadcast addresses and this computer.
func (n *Network) Hosts() []netip.Addr {
	var out []netip.Addr
	first := n.Prefix.Addr()
	last := lastAddr(n.Prefix)
	for a := first.Next(); a.IsValid() && a.Less(last); a = a.Next() {
		if a != n.Self {
			out = append(out, a)
		}
	}
	return out
}

func lastAddr(p netip.Prefix) netip.Addr {
	b := p.Masked().Addr().As4()
	host := 32 - p.Bits()
	v := uint32(b[0])<<24 | uint32(b[1])<<16 | uint32(b[2])<<8 | uint32(b[3])
	v |= (1 << host) - 1
	return netip.AddrFrom4([4]byte{byte(v >> 24), byte(v >> 16), byte(v >> 8), byte(v)})
}

// Options for a scan; tests give their own.
type Options struct {
	Hosts     []netip.Addr // nil: the network's
	Ports     []Port       // nil: Ports
	Quick     []int        // nil: quick
	Timeout   time.Duration
	Parallel  int
	Neighbors func() map[netip.Addr]string // nil: the system's table
	Names     func(netip.Addr) string      // nil: reverse DNS
	OUI       string                       // "": the system's list
	Known     *Known                       // nil: nothing is remembered
	Progress  func(done, all int)
}

// Attempts tells how many connections a scan makes: first, and then at
// most for each device found and for this computer (every port of the
// list, a silent one tried twice).
func Attempts(hosts int) (first, each int) { return hosts * len(quick), 2 * len(Ports) }

// More are the ports tried only on devices found.
func More() []int {
	var out []int
	for _, p := range Ports {
		if !contains(quick, p.N) {
			out = append(out, p.N)
		}
	}
	return out
}

type probe struct {
	open   bool
	alive  bool // it answered, even if only to refuse
	banner string
}

func try(ctx context.Context, a netip.Addr, port int, timeout time.Duration) probe {
	d := net.Dialer{Timeout: timeout}
	c, err := d.DialContext(ctx, "tcp", netip.AddrPortFrom(a, uint16(port)).String())
	if err != nil {
		var oe *net.OpError
		refused := errors.As(err, &oe) && strings.Contains(strings.ToLower(err.Error()), "refused")
		return probe{alive: refused}
	}
	defer c.Close()
	p := probe{open: true, alive: true}
	// what a service says first (SSH, FTP, Telnet…); nothing is sent
	c.SetReadDeadline(time.Now().Add(timeout))
	buf := make([]byte, 256)
	if n, _ := c.Read(buf); n > 0 {
		p.banner = cleanBanner(buf[:n])
	}
	return p
}

func cleanBanner(b []byte) string {
	var s strings.Builder
	for _, r := range string(b) {
		switch {
		case r == '\r' || r == '\n':
			if s.Len() > 0 {
				return strings.TrimSpace(s.String())
			}
		case r >= 32 && r < 127:
			s.WriteRune(r)
		}
	}
	return strings.TrimSpace(s.String())
}

// Scan looks at the network.
func Scan(ctx context.Context, n *Network, o Options) ([]*Device, error) {
	if o.Timeout == 0 {
		o.Timeout = 800 * time.Millisecond
	}
	if o.Parallel == 0 {
		o.Parallel = 64
	}
	hosts := o.Hosts
	if hosts == nil {
		if !n.Prefix.Addr().IsPrivate() || n.Prefix.Bits() < 24 {
			return nil, ErrNotPrivate
		}
		hosts = n.Hosts()
	}
	ports := o.Ports
	if ports == nil {
		ports = Ports
	}
	qk := o.Quick
	if qk == nil {
		qk = quick
	}
	neigh := o.Neighbors
	if neigh == nil {
		neigh = Neighbors
	}
	names := o.Names
	if names == nil {
		names = reverse
	}
	type res struct {
		alive bool
		open  map[int]string
		mu    sync.Mutex
	}
	results := map[netip.Addr]*res{}
	for _, h := range hosts {
		results[h] = &res{open: map[int]string{}}
	}
	if results[n.Self] == nil {
		results[n.Self] = &res{open: map[int]string{}}
	}
	run := func(jobs [][2]int, list []netip.Addr, timeout time.Duration, tries int) {
		sem := make(chan struct{}, o.Parallel)
		var wg sync.WaitGroup
		done := 0
		var dm sync.Mutex
		for _, j := range jobs {
			if ctx.Err() != nil {
				break
			}
			a, port := list[j[0]], j[1]
			sem <- struct{}{}
			wg.Add(1)
			go func() {
				defer func() { <-sem; wg.Done() }()
				// on Wi-Fi a lost packet looks like a closed port: a port
				// that stayed silent (not refused) is tried again
				p := try(ctx, a, port, timeout)
				for i := 1; i < tries && !p.open && !p.alive && ctx.Err() == nil; i++ {
					p = try(ctx, a, port, timeout)
				}
				r := results[a]
				r.mu.Lock()
				if p.alive {
					r.alive = true
				}
				if p.open {
					r.open[port] = p.banner
				}
				r.mu.Unlock()
				dm.Lock()
				done++
				if o.Progress != nil {
					o.Progress(done, len(jobs))
				}
				dm.Unlock()
			}()
		}
		wg.Wait()
	}
	var jobs [][2]int
	for i := range hosts {
		for _, p := range qk {
			jobs = append(jobs, [2]int{i, p})
		}
	}
	run(jobs, hosts, o.Timeout, 1)
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	// the tries made the system ask each address for its MAC: the
	// neighbour table now holds the devices that are there, ports or not
	table := neigh()
	var found []netip.Addr
	for _, h := range hosts {
		if results[h].alive || table[h] != "" {
			found = append(found, h)
		}
	}
	// the devices found and this computer, on every port not seen open:
	// the quick ports again too, with more time, as one try may be lost
	if !slices.Contains(found, n.Self) {
		found = append(found, n.Self)
	}
	jobs = jobs[:0]
	for i, h := range found {
		for _, p := range ports {
			if _, open := results[h].open[p.N]; !open {
				jobs = append(jobs, [2]int{i, p.N})
			}
		}
	}
	run(jobs, found, 2*o.Timeout, 2)
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	oui := loadOUI(o.OUI)
	var devs []*Device
	for _, h := range found {
		r := results[h]
		d := &Device{Addr: h, MAC: table[h], Banners: map[int]string{}, Gateway: h == n.Gateway, Self: h == n.Self}
		for p, b := range r.open {
			d.Open = append(d.Open, p)
			if b != "" {
				d.Banners[p] = b
			}
		}
		sort.Ints(d.Open)
		if d.MAC != "" {
			d.Vendor = oui[ouiKey(d.MAC)]
			d.Random = randomMAC(d.MAC)
		}
		if d.Self {
			d.Name = hostname()
		} else {
			d.Name = names(h)
		}
		devs = append(devs, d)
	}
	sort.Slice(devs, func(i, j int) bool { return devs[i].Addr.Less(devs[j].Addr) })
	if o.Known != nil {
		o.Known.Mark(devs, time.Now())
	}
	judge(devs, ports)
	return devs, nil
}

func hostname() string {
	h, _ := os.Hostname()
	return h
}

func contains(s []int, v int) bool {
	for _, x := range s {
		if x == v {
			return true
		}
	}
	return false
}

func reverse(a netip.Addr) string {
	ctx, cancel := context.WithTimeout(context.Background(), 1500*time.Millisecond)
	defer cancel()
	ns, err := net.DefaultResolver.LookupAddr(ctx, a.String())
	if err != nil || len(ns) == 0 {
		return ""
	}
	return strings.TrimSuffix(ns[0], ".")
}

// randomMAC: the locally administered bit, set by phones and computers
// that make up a MAC for each network.
func randomMAC(mac string) bool {
	var b byte
	if _, err := fmt.Sscanf(mac[:2], "%02x", &b); err != nil {
		return false
	}
	return b&0x02 != 0
}

func ouiKey(mac string) string {
	m := strings.ToUpper(strings.NewReplacer(":", "", "-", "").Replace(mac))
	if len(m) < 6 {
		return ""
	}
	return m[:6]
}

var (
	ouiOnce sync.Once
	ouiMap  map[string]string
)

// loadOUI reads the makers' list (hwdata's oui.txt).
func loadOUI(path string) map[string]string {
	if path != "" {
		return readOUI(path)
	}
	ouiOnce.Do(func() {
		for _, p := range []string{"/usr/share/hwdata/oui.txt", "/usr/share/misc/oui.txt", "/usr/share/ieee-data/oui.txt"} {
			if m := readOUI(p); len(m) > 0 {
				ouiMap = m
				return
			}
		}
		ouiMap = map[string]string{}
	})
	return ouiMap
}

func readOUI(path string) map[string]string {
	f, err := os.Open(path)
	if err != nil {
		return nil
	}
	defer f.Close()
	m := map[string]string{}
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		l := sc.Text()
		// "28-6F-B9   (hex)		Nokia Shanghai Bell Co., Ltd."
		if i := strings.Index(l, "(hex)"); i > 0 {
			k := strings.ReplaceAll(strings.TrimSpace(l[:i]), "-", "")
			if len(k) == 6 {
				m[strings.ToUpper(k)] = strings.TrimSpace(l[i+5:])
			}
		}
	}
	return m
}

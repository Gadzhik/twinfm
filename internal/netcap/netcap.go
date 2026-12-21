// Package netcap reads a network capture (pcap or pcapng, as tcpdump,
// dumpcap and Wireshark write them) and says what was in it: who talked
// to whom, the names asked of DNS, the servers named in TLS handshakes,
// HTTP requests with the files they carried, and passwords sent without
// encryption. TCP streams are put back together in sequence order.
package netcap

import (
	"bufio"
	"bytes"
	"errors"
	"fmt"
	"io"
	"net/netip"
	"os"
	"sort"
	"strings"
	"time"

	"github.com/gopacket/gopacket"
	"github.com/gopacket/gopacket/layers"
	"github.com/gopacket/gopacket/pcapgo"
)

// Limits keep a big capture from filling the memory.
const (
	streamLimit = 64 << 20  // bytes kept of one direction of a stream
	totalLimit  = 512 << 20 // bytes kept of all streams
	bodyLimit   = 64 << 20  // an HTTP body
)

// Conv is one conversation: a TCP connection or a UDP exchange.
type Conv struct {
	Index   int
	Proto   string // TCP, UDP
	A, B    netip.AddrPort
	Packets int64
	Bytes   int64
	First   time.Time
	Last    time.Time
	// what the payload looks like: HTTP, TLS, DNS…
	App string
	// true when A sent the SYN (A is surely the client)
	SawSYN bool
	// the stream could not be put together whole (a packet was not captured)
	Gap       bool
	Truncated bool

	ab, ba half
}

// Host is one address seen.
type Host struct {
	Addr    netip.Addr
	Packets int64
	Bytes   int64
	Names   []string // from DNS answers, TLS and HTTP
	Local   bool     // a private, loopback or link-local address
}

// DNSQuery is a name asked of DNS, with its answers when they were seen.
type DNSQuery struct {
	Time    time.Time
	Client  netip.Addr
	Server  netip.Addr
	Name    string
	Type    string
	Answers []string
	Rcode   string // NOERROR, NXDOMAIN…; "" when no answer was seen
	id      uint16
}

// TLSHello is a TLS client hello: the server it names is readable even
// though what follows is encrypted.
type TLSHello struct {
	Time   time.Time
	Client netip.AddrPort
	Server netip.AddrPort
	SNI    string
	ALPN   []string
	Conv   int
}

// HTTPObject is one HTTP request and its response.
type HTTPObject struct {
	Time        time.Time
	Client      netip.AddrPort
	Server      netip.AddrPort
	Method      string
	Host        string
	URI         string
	UserAgent   string
	Status      int
	ContentType string
	Encoding    string // a content encoding left as it is (br)
	Body        []byte // the response body, decoded
	Conv        int
}

// Credential is a user name and a password (or token) sent in clear.
type Credential struct {
	Time   time.Time
	Proto  string // HTTP Basic, HTTP form, FTP, POP3, IMAP, SMTP
	Client netip.AddrPort
	Server netip.AddrPort
	User   string
	Secret string
	Conv   int
}

// Capture is what a file holds.
type Capture struct {
	Format    string // pcap, pcapng
	LinkType  string
	Packets   int64
	Bytes     int64
	First     time.Time
	Last      time.Time
	Undecoded int64 // packets with no IP layer (ARP, other link protocols)
	Convs     []*Conv
	Hosts     []*Host
	DNS       []*DNSQuery
	TLS       []TLSHello
	HTTP      []*HTTPObject
	Creds     []Credential
	Truncated bool // some stream bytes were not kept (the limits)
}

type convKey struct {
	proto  string
	lo, hi netip.AddrPort
}

// ErrFormat is a file that is no capture.
var ErrFormat = errors.New("not a pcap or pcapng capture")

type packetSource interface {
	ReadPacketData() ([]byte, gopacket.CaptureInfo, error)
}

// Read reads a capture file.
func Read(path string) (*Capture, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return ReadFrom(f)
}

// ReadFrom reads a capture from r.
func ReadFrom(r io.Reader) (*Capture, error) {
	br := bufio.NewReaderSize(r, 1<<20)
	magic, err := br.Peek(4)
	if err != nil {
		return nil, ErrFormat
	}
	c := &Capture{}
	var src packetSource
	var link layers.LinkType
	var ng *pcapgo.NgReader
	switch {
	case bytes.Equal(magic, []byte{0x0A, 0x0D, 0x0D, 0x0A}):
		ng, err = pcapgo.NewNgReader(br, pcapgo.DefaultNgReaderOptions)
		if err != nil {
			return nil, fmt.Errorf("%w: %v", ErrFormat, err)
		}
		src, link, c.Format = ng, ng.LinkType(), "pcapng"
	case isPcapMagic(magic):
		pr, err := pcapgo.NewReader(br)
		if err != nil {
			return nil, fmt.Errorf("%w: %v", ErrFormat, err)
		}
		src, link, c.Format = pr, pr.LinkType(), "pcap"
	default:
		return nil, ErrFormat
	}
	c.LinkType = link.String()
	st := &state{c: c, convs: map[convKey]*Conv{}, hosts: map[netip.Addr]*Host{}, names: map[netip.Addr]map[string]bool{}}
	for {
		data, ci, err := src.ReadPacketData()
		if err == io.EOF {
			break
		}
		if err != nil {
			if c.Packets == 0 {
				return nil, fmt.Errorf("%w: %v", ErrFormat, err)
			}
			break // a capture cut short (dumpcap stopped): keep what was read
		}
		lt := link
		if ng != nil && ci.InterfaceIndex >= 0 {
			if ifc, err := ng.Interface(ci.InterfaceIndex); err == nil {
				lt = ifc.LinkType
			}
		}
		st.packet(data, ci, lt)
	}
	st.finish()
	return c, nil
}

func isPcapMagic(m []byte) bool {
	for _, x := range [][]byte{{0xD4, 0xC3, 0xB2, 0xA1}, {0xA1, 0xB2, 0xC3, 0xD4}, {0x4D, 0x3C, 0xB2, 0xA1}, {0xA1, 0xB2, 0x3C, 0x4D}} {
		if bytes.Equal(m, x) {
			return true
		}
	}
	return false
}

type state struct {
	c     *Capture
	convs map[convKey]*Conv
	order []*Conv
	hosts map[netip.Addr]*Host
	names map[netip.Addr]map[string]bool
	kept  int64
}

func (s *state) host(a netip.Addr, n int) {
	h := s.hosts[a]
	if h == nil {
		h = &Host{Addr: a, Local: a.IsPrivate() || a.IsLoopback() || a.IsLinkLocalUnicast() || a.IsLinkLocalMulticast() || a.IsMulticast() || a.IsUnspecified()}
		s.hosts[a] = h
	}
	h.Packets++
	h.Bytes += int64(n)
}

func (s *state) name(a netip.Addr, n string) {
	n = strings.TrimSuffix(strings.ToLower(n), ".")
	if !a.IsValid() || n == "" {
		return
	}
	if s.names[a] == nil {
		s.names[a] = map[string]bool{}
	}
	s.names[a][n] = true
}

func (s *state) packet(data []byte, ci gopacket.CaptureInfo, lt layers.LinkType) {
	c := s.c
	c.Packets++
	c.Bytes += int64(ci.Length)
	t := ci.Timestamp
	if c.First.IsZero() || t.Before(c.First) {
		c.First = t
	}
	if t.After(c.Last) {
		c.Last = t
	}
	p := gopacket.NewPacket(data, lt, gopacket.DecodeOptions{Lazy: true, NoCopy: true})
	var src, dst netip.Addr
	switch ip := p.NetworkLayer().(type) {
	case *layers.IPv4:
		src, _ = netip.AddrFromSlice(ip.SrcIP.To4())
		dst, _ = netip.AddrFromSlice(ip.DstIP.To4())
		if ip.Flags&layers.IPv4MoreFragments != 0 || ip.FragOffset != 0 {
			s.host(src, ci.Length)
			s.host(dst, ci.Length)
			return // a fragment: counted, not put together
		}
	case *layers.IPv6:
		src, _ = netip.AddrFromSlice(ip.SrcIP)
		dst, _ = netip.AddrFromSlice(ip.DstIP)
	default:
		c.Undecoded++
		return
	}
	s.host(src, ci.Length)
	s.host(dst, ci.Length)
	switch tr := p.TransportLayer().(type) {
	case *layers.TCP:
		a, b := netip.AddrPortFrom(src, uint16(tr.SrcPort)), netip.AddrPortFrom(dst, uint16(tr.DstPort))
		cv, fwd := s.conv("TCP", a, b, t, ci.Length)
		if tr.SYN && !tr.ACK && cv.Packets == 1 {
			cv.SawSYN = true
		}
		h := &cv.ab
		if !fwd {
			h = &cv.ba
		}
		if tr.SYN {
			h.isn, h.haveISN = tr.Seq+1, true
		}
		if pl := tr.Payload; len(pl) > 0 {
			seq := tr.Seq
			if tr.SYN {
				seq++
			}
			if s.kept+int64(len(pl)) > totalLimit || h.size+int64(len(pl)) > streamLimit {
				cv.Truncated, c.Truncated = true, true
			} else {
				h.segs = append(h.segs, seg{seq, append([]byte(nil), pl...), t})
				h.size += int64(len(pl))
				s.kept += int64(len(pl))
			}
		}
	case *layers.UDP:
		a, b := netip.AddrPortFrom(src, uint16(tr.SrcPort)), netip.AddrPortFrom(dst, uint16(tr.DstPort))
		cv, _ := s.conv("UDP", a, b, t, ci.Length)
		if d, ok := p.Layer(layers.LayerTypeDNS).(*layers.DNS); ok {
			cv.App = "DNS"
			s.dns(d, src, dst, t)
		}
	}
}

func (s *state) conv(proto string, a, b netip.AddrPort, t time.Time, n int) (*Conv, bool) {
	k := convKey{proto, a, b}
	if b.Compare(a) < 0 {
		k.lo, k.hi = b, a
	}
	cv := s.convs[k]
	if cv == nil {
		cv = &Conv{Index: len(s.order), Proto: proto, A: a, B: b, First: t}
		s.convs[k] = cv
		s.order = append(s.order, cv)
	}
	cv.Packets++
	cv.Bytes += int64(n)
	cv.Last = t
	return cv, a == cv.A
}

var rcodes = map[layers.DNSResponseCode]string{0: "NOERROR", 1: "FORMERR", 2: "SERVFAIL", 3: "NXDOMAIN", 4: "NOTIMP", 5: "REFUSED"}

func (s *state) dns(d *layers.DNS, src, dst netip.Addr, t time.Time) {
	if len(d.Questions) == 0 {
		return
	}
	q := d.Questions[0]
	name := string(q.Name)
	if !d.QR {
		s.c.DNS = append(s.c.DNS, &DNSQuery{Time: t, Client: src, Server: dst, Name: name, Type: q.Type.String(), id: d.ID})
		return
	}
	var found *DNSQuery
	for i := len(s.c.DNS) - 1; i >= 0; i-- {
		x := s.c.DNS[i]
		if x.id == d.ID && x.Client == dst && strings.EqualFold(x.Name, name) && x.Rcode == "" {
			found = x
			break
		}
	}
	if found == nil {
		found = &DNSQuery{Time: t, Client: dst, Server: src, Name: name, Type: q.Type.String(), id: d.ID}
		s.c.DNS = append(s.c.DNS, found)
	}
	found.Rcode = rcodes[d.ResponseCode]
	if found.Rcode == "" {
		found.Rcode = fmt.Sprint(d.ResponseCode)
	}
	for _, an := range d.Answers {
		switch an.Type {
		case layers.DNSTypeA, layers.DNSTypeAAAA:
			if a, ok := netip.AddrFromSlice(an.IP); ok {
				a = a.Unmap()
				found.Answers = append(found.Answers, a.String())
				s.name(a, string(an.Name))
				s.name(a, name)
			}
		case layers.DNSTypeCNAME:
			found.Answers = append(found.Answers, "CNAME "+string(an.CNAME))
		}
	}
}

// Stream gives the two directions of a TCP conversation put together,
// and where each piece arrived.
type Stream struct {
	Client, Server []byte
	Pieces         []Piece // in time order
	Gap            bool
}

// Piece is a run of bytes in one direction.
type Piece struct {
	FromClient bool
	Off, Len   int64
	Time       time.Time
}

// Stream puts conversation c back together.
func (c *Conv) Stream() Stream {
	a, am, ga := c.ab.assemble()
	b, bm, gb := c.ba.assemble()
	var ps []Piece
	for i, m := range am {
		end := int64(len(a))
		if i+1 < len(am) {
			end = am[i+1].off
		}
		ps = append(ps, Piece{true, m.off, end - m.off, m.t})
	}
	for i, m := range bm {
		end := int64(len(b))
		if i+1 < len(bm) {
			end = bm[i+1].off
		}
		ps = append(ps, Piece{false, m.off, end - m.off, m.t})
	}
	sort.SliceStable(ps, func(i, j int) bool { return ps[i].Time.Before(ps[j].Time) })
	return Stream{Client: a, Server: b, Pieces: ps, Gap: ga || gb}
}

func (s *state) finish() {
	c := s.c
	for _, cv := range s.order {
		if cv.Proto != "TCP" {
			continue
		}
		st := cv.Stream()
		cv.Gap = st.Gap
		cli, srv := st.Client, st.Server
		// without the SYN the first sender may be the server: the one
		// that speaks a client's first words is the client
		if !cv.SawSYN && !clientLike(cli) && clientLike(srv) {
			cv.A, cv.B = cv.B, cv.A
			cv.ab, cv.ba = cv.ba, cv.ab
			st = cv.Stream()
			cli, srv = st.Client, st.Server
		}
		switch {
		case isClientHello(cli):
			cv.App = "TLS"
			if sni, alpn, ok := clientHello(cli); ok {
				c.TLS = append(c.TLS, TLSHello{Time: cv.First, Client: cv.A, Server: cv.B, SNI: sni, ALPN: alpn, Conv: cv.Index})
				s.name(cv.B.Addr(), sni)
			}
		case isHTTPRequest(cli):
			cv.App = "HTTP"
			objs, creds := parseHTTP(cv, cli, srv, cv.ab.marks(), cv.ba.marks())
			c.HTTP = append(c.HTTP, objs...)
			c.Creds = append(c.Creds, creds...)
			for _, o := range objs {
				host := o.Host
				if h, _, ok := strings.Cut(host, ":"); ok {
					host = h
				}
				if _, err := netip.ParseAddr(host); err != nil {
					s.name(cv.B.Addr(), host)
				}
			}
		default:
			if creds, app := lineCreds(cv, cli); app != "" {
				cv.App = app
				c.Creds = append(c.Creds, creds...)
			}
		}
		if cv.App == "" {
			cv.App = service(cv.B.Port())
		}
	}
	for _, cv := range s.order {
		if cv.App == "" {
			cv.App = service(cv.B.Port())
		}
	}
	c.Convs = s.order
	for a, h := range s.hosts {
		for n := range s.names[a] {
			h.Names = append(h.Names, n)
		}
		sort.Strings(h.Names)
		c.Hosts = append(c.Hosts, h)
	}
	sort.Slice(c.Hosts, func(i, j int) bool {
		if c.Hosts[i].Bytes != c.Hosts[j].Bytes {
			return c.Hosts[i].Bytes > c.Hosts[j].Bytes
		}
		return c.Hosts[i].Addr.Less(c.Hosts[j].Addr)
	})
}

func service(port uint16) string {
	switch port {
	case 20, 21:
		return "FTP"
	case 22:
		return "SSH"
	case 23:
		return "Telnet"
	case 25, 587:
		return "SMTP"
	case 465:
		return "SMTPS"
	case 53:
		return "DNS"
	case 67, 68:
		return "DHCP"
	case 80, 8080:
		return "HTTP"
	case 110:
		return "POP3"
	case 123:
		return "NTP"
	case 143:
		return "IMAP"
	case 443, 8443:
		return "HTTPS"
	case 445:
		return "SMB"
	case 993:
		return "IMAPS"
	case 995:
		return "POP3S"
	case 1900:
		return "SSDP"
	case 3389:
		return "RDP"
	case 5353:
		return "mDNS"
	case 5355:
		return "LLMNR"
	}
	return ""
}

func clientLike(b []byte) bool { return isClientHello(b) || isHTTPRequest(b) }

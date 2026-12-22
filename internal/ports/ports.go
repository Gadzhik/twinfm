// Package ports lists the sockets waiting for connections on this
// computer: which program, on which address, and whether other machines
// could reach it (a firewall may still stop them).
package ports

import (
	"context"
	"fmt"
	"net/netip"
	"sort"

	gnet "github.com/shirou/gopsutil/v4/net"
	"github.com/shirou/gopsutil/v4/process"
)

// Reach is who can connect.
type Reach int

const (
	Local    Reach = iota // this computer only (127.0.0.1, ::1)
	Specific              // one address of this computer: its network
	Everyone              // every address (0.0.0.0, ::): every network it is on
)

// Listener is one listening socket.
type Listener struct {
	Proto   string // tcp, udp
	Addr    string
	Port    uint32
	PID     int32 // 0: another user's or the system's, not readable without root
	Program string
	Reach   Reach
	Service string // what usually listens on this port
	Risky   bool   // a service that should not face a network unprotected
}

// known ports: the name and whether it is risky to leave open to a network
var known = map[uint32]struct {
	name  string
	risky bool
}{
	21: {"FTP", true}, 22: {"SSH", false}, 23: {"Telnet", true}, 25: {"SMTP", false}, 53: {"DNS", false},
	80: {"HTTP", false}, 111: {"rpcbind", true}, 139: {"SMB (NetBIOS)", true}, 443: {"HTTPS", false}, 445: {"SMB", true},
	631: {"printing (CUPS / IPP)", false}, 1234: {"LM Studio", true}, 1433: {"SQL Server", true}, 2375: {"Docker API without TLS", true},
	2376: {"Docker API", false}, 3000: {"a development server", false}, 3306: {"MySQL / MariaDB", true}, 3389: {"Remote Desktop", true},
	5353: {"mDNS", false}, 5432: {"PostgreSQL", true}, 5900: {"VNC", true}, 5901: {"VNC", true}, 6379: {"Redis", true},
	8000: {"a development server", false}, 8080: {"a web server or proxy", false}, 9200: {"Elasticsearch", true},
	11211: {"memcached", true}, 11434: {"Ollama", true}, 27017: {"MongoDB", true},
}

func reach(a string) Reach {
	ip, err := netip.ParseAddr(a)
	if err != nil {
		return Specific
	}
	switch {
	case ip.IsUnspecified():
		return Everyone
	case ip.IsLoopback():
		return Local
	}
	return Specific
}

// conns is gopsutil's list; tests replace it.
var conns = func(ctx context.Context) ([]gnet.ConnectionStat, error) {
	return gnet.ConnectionsWithContext(ctx, "inet")
}

// List gives the listening sockets, the ones open to others first.
func List(ctx context.Context) ([]Listener, error) {
	cs, err := conns(ctx)
	if err != nil {
		return nil, err
	}
	names := map[int32]string{}
	var snap map[int32]string // asked once, if a name is closed
	seen := map[string]bool{}
	var out []Listener
	for _, c := range cs {
		udp := c.Type == 2 // SOCK_DGRAM
		if (!udp && c.Status != "LISTEN") || (udp && (c.Raddr.Port != 0 || c.Laddr.Port == 0)) {
			continue
		}
		l := Listener{Proto: "tcp", Addr: c.Laddr.IP, Port: c.Laddr.Port, PID: c.Pid, Reach: reach(c.Laddr.IP)}
		if udp {
			l.Proto = "udp"
		}
		if k, ok := known[l.Port]; ok {
			l.Service, l.Risky = k.name, k.risky
		}
		if l.PID > 0 {
			n, ok := names[l.PID]
			if !ok {
				if p, err := process.NewProcessWithContext(ctx, l.PID); err == nil {
					n, _ = p.NameWithContext(ctx)
				}
				if n == "" {
					if snap == nil {
						snap = snapshotNames()
					}
					n = snap[l.PID]
				}
				names[l.PID] = n
			}
			l.Program = n
		}
		key := fmt.Sprint(l.Proto, "|", l.Addr, "|", l.Port, "|", l.PID)
		if seen[key] {
			continue
		}
		seen[key] = true
		out = append(out, l)
	}
	sort.SliceStable(out, func(i, j int) bool {
		a, b := out[i], out[j]
		if a.Reach != b.Reach {
			return a.Reach > b.Reach
		}
		if a.Risky != b.Risky {
			return a.Risky
		}
		if a.Proto != b.Proto {
			return a.Proto < b.Proto
		}
		return a.Port < b.Port
	})
	return out, nil
}

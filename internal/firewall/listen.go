package firewall

import (
	"context"
	"net/netip"
	"sort"

	"github.com/shirou/gopsutil/v4/net"
	"github.com/shirou/gopsutil/v4/process"
)

// Listening are the ports programs listen on for other computers (not
// those on the loopback address only). Program is empty for another
// user's program, which this user may not name.
func Listening(ctx context.Context) []Listen {
	cs, err := net.ConnectionsWithContext(ctx, "inet")
	if err != nil {
		return nil
	}
	names := map[int32]string{}
	seen := map[Listen]bool{}
	var out []Listen
	for _, c := range cs {
		udp := c.Type == 2 // SOCK_DGRAM
		if (!udp && c.Status != "LISTEN") || (udp && c.Raddr.Port != 0) || c.Laddr.Port == 0 {
			continue
		}
		if a, err := netip.ParseAddr(c.Laddr.IP); err == nil && a.Unmap().IsLoopback() {
			continue
		}
		l := Listen{Proto: "tcp", Port: int(c.Laddr.Port)}
		if udp {
			l.Proto = "udp"
		}
		if c.Pid != 0 {
			n, ok := names[c.Pid]
			if !ok {
				if p, err := process.NewProcessWithContext(ctx, c.Pid); err == nil {
					n, _ = p.NameWithContext(ctx)
				}
				names[c.Pid] = n
			}
			l.Program = n
		}
		if !seen[l] {
			seen[l] = true
			out = append(out, l)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Port < out[j].Port })
	return out
}

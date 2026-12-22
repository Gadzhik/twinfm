package lan

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"time"

	"twinfm/internal/maldoc"
)

func judge(devs []*Device, ports []Port) {
	byN := map[int]Port{}
	for _, p := range ports {
		byN[p.N] = p
	}
	for _, d := range devs {
		if d.New {
			d.Findings = append(d.Findings, maldoc.Finding{Level: maldoc.Info, Text: "new: not seen in an earlier overview"})
		}
		for _, n := range d.Open {
			p := byN[n]
			if p.Risk >= 0 && p.Why != "" {
				d.Findings = append(d.Findings, maldoc.Finding{Level: p.Risk, Text: p.Why, Where: fmt.Sprintf("%s, port %d", p.Name, n), Detail: d.Banners[n]})
			}
		}
		if d.Gateway && contains(d.Open, 80) && !contains(d.Open, 443) {
			d.Findings = append(d.Findings, maldoc.Finding{Level: maldoc.Info, Text: "the router's settings page is over plain HTTP: its password crosses the network unencrypted (on Wi-Fi too)"})
		}
	}
}

// NetFindings are what stands out on the network as a whole.
func NetFindings(n *Network, devs []*Device) []maldoc.Finding {
	var out []maldoc.Finding
	var gw *Device
	for _, d := range devs {
		if d.Gateway {
			gw = d
		}
	}
	if n.Gateway.IsValid() && gw == nil {
		out = append(out, maldoc.Finding{Level: maldoc.Info, Text: "the router (%s) did not answer", Args: []any{n.Gateway.String()}})
	}
	if gw != nil && gw.MAC != "" {
		for _, d := range devs {
			if d != gw && d.MAC == gw.MAC && !d.Self {
				out = append(out, maldoc.Finding{Level: maldoc.Warn, Text: "%s answers with the router's MAC address (%s): either the router has more addresses, or a device pretends to be the router (ARP spoofing) to see the traffic", Args: []any{d.Addr.String(), gw.MAC}})
			}
		}
	}
	if n.Whole != n.Prefix {
		out = append(out, maldoc.Finding{Level: maldoc.Info, Text: "the network is %s: only %s, around this computer, was looked at", Args: []any{n.Whole.String(), n.Prefix.String()}})
	}
	return out
}

// Known remembers the devices seen, by MAC, to tell new ones.
type Known struct {
	path string
	mu   sync.Mutex
}

// NewKnown keeps the list in path.
func NewKnown(path string) *Known { return &Known{path: path} }

// Mark sets New on devices not seen before (none on the first overview)
// and remembers them all.
func (k *Known) Mark(devs []*Device, now time.Time) {
	k.mu.Lock()
	defer k.mu.Unlock()
	seen := map[string]time.Time{}
	b, err := os.ReadFile(k.path)
	first := err != nil
	if err == nil {
		json.Unmarshal(b, &seen)
	}
	for _, d := range devs {
		if d.MAC == "" || d.Self {
			continue
		}
		if _, ok := seen[d.MAC]; !ok {
			d.New = !first
			seen[d.MAC] = now
		}
	}
	if out, err := json.MarshalIndent(seen, "", "  "); err == nil {
		os.MkdirAll(filepath.Dir(k.path), 0o700)
		os.WriteFile(k.path, out, 0o600)
	}
}

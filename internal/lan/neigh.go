package lan

import (
	"bufio"
	"context"
	"net/netip"
	"os"
	"os/exec"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"time"

	"twinfm/internal/platform"
)

// Neighbors is the system's table of addresses and their MACs.
func Neighbors() map[netip.Addr]string {
	if runtime.GOOS == "linux" {
		if m, ok := procARP("/proc/net/arp"); ok {
			return m
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	c := exec.CommandContext(ctx, "arp", "-a")
	platform.HideWindow(c) // a console window would flash from the GUI
	out, err := c.Output()
	if err != nil {
		return map[netip.Addr]string{}
	}
	return parseARP(string(out))
}

func procARP(path string) (map[netip.Addr]string, bool) {
	f, err := os.Open(path)
	if err != nil {
		return nil, false
	}
	defer f.Close()
	m := map[netip.Addr]string{}
	sc := bufio.NewScanner(f)
	sc.Scan() // the header
	for sc.Scan() {
		fs := strings.Fields(sc.Text())
		if len(fs) < 4 {
			continue
		}
		flags, _ := strconv.ParseUint(strings.TrimPrefix(fs[2], "0x"), 16, 32)
		a, err := netip.ParseAddr(fs[0])
		if err != nil || flags&0x2 == 0 || fs[3] == "00:00:00:00:00:00" {
			continue
		}
		m[a] = strings.ToLower(fs[3])
	}
	return m, true
}

var (
	arpIP  = regexp.MustCompile(`\b(\d{1,3}(?:\.\d{1,3}){3})\b`)
	arpMAC = regexp.MustCompile(`\b([0-9A-Fa-f]{1,2}(?:[:-][0-9A-Fa-f]{1,2}){5})\b`)
)

// parseARP reads "arp -a" of Windows and macOS: an address and a MAC on
// each line.
func parseARP(s string) map[netip.Addr]string {
	m := map[netip.Addr]string{}
	for _, l := range strings.Split(s, "\n") {
		ip := arpIP.FindString(l)
		mac := arpMAC.FindString(l)
		a, err := netip.ParseAddr(ip)
		if err != nil || mac == "" {
			continue
		}
		parts := strings.FieldsFunc(mac, func(r rune) bool { return r == ':' || r == '-' })
		for i, p := range parts {
			if len(p) == 1 {
				parts[i] = "0" + p
			}
		}
		mac = strings.ToLower(strings.Join(parts, ":"))
		if mac == "ff:ff:ff:ff:ff:ff" || mac == "00:00:00:00:00:00" || strings.HasPrefix(mac, "01:00:5e") {
			continue
		}
		m[a] = mac
	}
	return m
}

// defaultRoute: the interface and gateway of the default route (Linux).
func defaultRoute() (string, netip.Addr) {
	f, err := os.Open("/proc/net/route")
	if err != nil {
		return "", netip.Addr{}
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		fs := strings.Fields(sc.Text())
		if len(fs) < 3 || fs[1] != "00000000" {
			continue
		}
		v, err := strconv.ParseUint(fs[2], 16, 32)
		if err != nil || v == 0 {
			continue
		}
		// little-endian in the file
		return fs[0], netip.AddrFrom4([4]byte{byte(v), byte(v >> 8), byte(v >> 16), byte(v >> 24)})
	}
	return "", netip.Addr{}
}

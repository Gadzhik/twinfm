package osint

import (
	"runtime"
	"strings"
)

// The network programs of an administrator: they are on most systems
// already, and their arguments differ by program and system.
func netTools(goos string) []Tool {
	win := goos == "windows"
	pick := func(unix, windows []string) []string {
		if win {
			return windows
		}
		return unix
	}
	return []Tool{
		{ID: "ping", Name: "ping", Kinds: []Kind{KindIP, KindDomain}, Bins: []string{"ping"},
			What: "whether the host answers and how long the answer takes (many hosts do not answer ping by design)",
			args: pick([]string{"-c", "4", "%s"}, []string{"-n", "4", "%s"})},
		{ID: "traceroute", Name: "traceroute", Kinds: []Kind{KindIP, KindDomain}, Bins: pick([]string{"traceroute", "tracepath", "mtr"}, []string{"tracert"}),
			What:    "the routers on the way to the host, with their delays: where the path goes and where it breaks",
			Install: map[string]string{"linux": "sudo pacman -S traceroute mtr   (Debian/Ubuntu: sudo apt install traceroute mtr-tiny)", "darwin": "built in (mtr: brew install mtr)"},
			args:    []string{"%s"}, argsFor: func(bin string, k Kind) []string {
				switch bin {
				case "mtr":
					return []string{"-r", "-w", "-c", "3", "%s"} // a report, not the screen that keeps changing
				case "tracert":
					return []string{"-d", "%s"} // no name per router: much faster
				}
				return []string{"%s"}
			}},
		{ID: "dig", Name: "dig", Kinds: []Kind{KindDomain, KindIP}, Bins: []string{"dig"},
			What: "DNS records straight from the resolver: A, AAAA, MX, NS, TXT, SOA, CAA; for an IP its name (PTR)",
			Install: map[string]string{"linux": "sudo pacman -S bind   (Debian/Ubuntu: sudo apt install dnsutils)",
				"windows": "winget install ISC.Bind   (nslookup is built in)", "darwin": "built in"},
			args: []string{"%s"}, argsFor: func(_ string, k Kind) []string {
				if k == KindIP {
					return []string{"+noall", "+answer", "-x", "%s"}
				}
				a := []string{"+noall", "+answer"}
				for _, t := range []string{"A", "AAAA", "MX", "NS", "TXT", "SOA", "CAA"} {
					a = append(a, "%s", t)
				}
				return a
			}},
		{ID: "nslookup", Name: "nslookup", Kinds: []Kind{KindDomain, KindIP}, Bins: []string{"nslookup"},
			What:    "a name's addresses or an address's name, from the resolver (on every system, Windows too)",
			Install: map[string]string{"linux": "sudo pacman -S bind   (Debian/Ubuntu: sudo apt install dnsutils)"},
			args:    []string{"%s"}},
		{ID: "host", Name: "host", Kinds: []Kind{KindDomain, KindIP}, Bins: []string{"host"},
			What: "a short answer: a name's addresses and mail servers, or an address's name",
			Install: map[string]string{"linux": "sudo pacman -S bind   (Debian/Ubuntu: sudo apt install bind9-host)",
				"windows": "winget install ISC.Bind   (nslookup is built in)", "darwin": "built in"},
			args: []string{"%s"}},
		{ID: "whois", Name: "whois", Kinds: []Kind{KindDomain, KindIP}, Bins: []string{"whois"},
			What: "the registry's record as text: registrar, dates, name servers; for an IP the network and its owner",
			Install: map[string]string{"linux": "sudo pacman -S whois   (Debian/Ubuntu: sudo apt install whois)",
				"windows": "winget install Microsoft.Sysinternals.Whois", "darwin": "built in"},
			URL: "https://learn.microsoft.com/en-us/sysinternals/downloads/whois", args: pick([]string{"%s"}, []string{"-v", "-nobanner", "%s"})},
		{ID: "nmap", Name: "Nmap", Kinds: []Kind{KindIP, KindDomain}, Bins: []string{"nmap"},
			What:    "an active scan of the 100 most used ports and the services behind them: only for hosts you own or may test",
			Install: map[string]string{"linux": "sudo pacman -S nmap   (Debian/Ubuntu: sudo apt install nmap)", "windows": "winget install Insecure.Nmap", "darwin": "brew install nmap"},
			URL:     "https://nmap.org", args: []string{"-Pn", "-sV", "--top-ports", "100", "%s"}},
	}
}

// argsOf is t's arguments with the program bin found.
func (t Tool) argsOf(bin, target string) []string {
	if t.argsFor == nil {
		return t.args
	}
	k, _ := Detect(target)
	name := bin[strings.LastIndexAny(bin, `/\`)+1:] // a Windows path read anywhere
	name = strings.TrimSuffix(strings.ToLower(name), ".exe")
	return t.argsFor(name, k)
}

func init() {
	// after the OSINT programs, before the sites
	n := 0
	for n < len(Tools) && Tools[n].Bins != nil {
		n++
	}
	nt := netTools(runtime.GOOS)
	Tools = append(Tools[:n:n], append(nt, Tools[n:]...)...)
}

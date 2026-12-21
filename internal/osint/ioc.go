package osint

import (
	"net/netip"
	"net/url"
	"regexp"
	"sort"
	"strings"
)

// IOC is an indicator of compromise found in a text (a report, a log, an
// e-mail): an address, a domain, a link, a file hash, a CVE, a wallet.
type IOC struct {
	Type    string // URL, Domain, IPv4, IPv6, E-mail, AS, MD5, SHA-1, SHA-256, SHA-512, CVE, Bitcoin, Ethereum
	Value   string
	Count   int
	Line    int  // the first line it is on, from 1
	Private bool // an IP address of a private, local or reserved range
}

// defanged forms: hxxp://, example[.]com, user[at]example.com…
var refangers = []struct {
	re *regexp.Regexp
	to string
}{
	{regexp.MustCompile(`(?i)\bh(?:xx|\*\*|XX)p(s?)(\[?:\]?)//`), "http$1://"},
	{regexp.MustCompile(`(?i)\bfxp(\[?:\]?)//`), "ftp://"},
	{regexp.MustCompile(`\[://\]`), "://"},
	{regexp.MustCompile(`(?i)\s?[\[({]\s*(?:\.|dot)\s*[\])}]\s?`), "."},
	{regexp.MustCompile(`(?i)\s?[\[({]\s*(?:@|at)\s*[\])}]\s?`), "@"},
	{regexp.MustCompile(`\[:\]`), ":"},
}

// Refang undoes the usual defanging, so the indicators can be read.
func Refang(s string) string {
	for _, r := range refangers {
		s = r.re.ReplaceAllString(s, r.to)
	}
	return s
}

var (
	iocHashRe = regexp.MustCompile(`\b[0-9a-fA-F]{32}\b|\b[0-9a-fA-F]{40}\b|\b[0-9a-fA-F]{64}\b|\b[0-9a-fA-F]{128}\b`)
	iocCVERe  = regexp.MustCompile(`(?i)\bCVE-\d{4}-\d{4,7}\b`)
	iocBTCRe  = regexp.MustCompile(`\b(?:[13][1-9A-HJ-NP-Za-km-z]{25,34}|bc1[02-9ac-hj-np-z]{11,71})\b`)
	iocETHRe  = regexp.MustCompile(`\b0[xX][0-9a-fA-F]{40}\b`)
)

var iocOrder = map[string]int{"URL": 0, "Domain": 1, "IPv4": 2, "IPv6": 3, "E-mail": 4, "AS": 5, "SHA-256": 6, "SHA-512": 7, "SHA-1": 8, "MD5": 9, "CVE": 10, "Bitcoin": 11, "Ethereum": 12}

// ExtractIOCs finds the indicators in a text, defanged ones included,
// each once with how often it appears. Grouped by type, in the order
// first seen.
func ExtractIOCs(text string) []IOC {
	text = Refang(text)
	idx := map[string]int{}
	var out []IOC
	add := func(typ, v string, line int, private bool) {
		key := typ + "\x00" + v
		if i, ok := idx[key]; ok {
			out[i].Count++
			return
		}
		idx[key] = len(out)
		out = append(out, IOC{Type: typ, Value: v, Count: 1, Line: line, Private: private})
	}
	for n, line := range strings.Split(text, "\n") {
		ln := n + 1
		taken := make([]bool, len(line)) // bytes inside a finding
		mark := func(s, e int) {
			for i := s; i < e && i < len(taken); i++ {
				taken[i] = true
			}
		}
		free := func(s, e int) bool {
			for i := s; i < e; i++ {
				if taken[i] {
					return false
				}
			}
			return true
		}
		for _, p := range Pivots(line, "") {
			mark(p.Start, p.End)
			switch p.Kind {
			case KindURL:
				add("URL", p.Value, ln, false)
				// its host too: block lists take domains
				if u, err := url.Parse(p.Value); err == nil && u.Hostname() != "" {
					if _, err := netip.ParseAddr(u.Hostname()); err != nil {
						add("Domain", strings.ToLower(u.Hostname()), ln, false)
					}
				}
			case KindDomain:
				add("Domain", strings.ToLower(p.Value), ln, false)
			case KindEmail:
				add("E-mail", strings.ToLower(p.Value), ln, false)
			case KindIP:
				a, err := netip.ParseAddr(p.Value)
				if err != nil {
					continue
				}
				typ := "IPv4"
				if a.Is6() && !a.Is4In6() {
					typ = "IPv6"
				}
				add(typ, a.String(), ln, !a.IsGlobalUnicast() || a.IsPrivate() || reserved(a))
			case KindASN:
				add("AS", strings.ToUpper(p.Value), ln, false)
			}
		}
		for _, m := range iocCVERe.FindAllStringIndex(line, -1) {
			add("CVE", strings.ToUpper(line[m[0]:m[1]]), ln, false)
		}
		for _, m := range iocETHRe.FindAllStringIndex(line, -1) {
			if free(m[0], m[1]) {
				mark(m[0], m[1])
				add("Ethereum", "0x"+line[m[0]+2:m[1]], ln, false)
			}
		}
		for _, m := range iocHashRe.FindAllStringIndex(line, -1) {
			h := line[m[0]:m[1]]
			if !free(m[0], m[1]) || strings.Count(h, h[:1]) == len(h) { // inside a link; 000…0
				continue
			}
			mark(m[0], m[1])
			typ := map[int]string{32: "MD5", 40: "SHA-1", 64: "SHA-256", 128: "SHA-512"}[len(h)]
			add(typ, strings.ToLower(h), ln, false)
		}
		for _, m := range iocBTCRe.FindAllStringIndex(line, -1) {
			a := line[m[0]:m[1]]
			if !free(m[0], m[1]) {
				continue
			}
			if k, v, ok := detectMore(a); ok && k == KindCrypto {
				add("Bitcoin", v, ln, false)
			}
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return iocOrder[out[i].Type] < iocOrder[out[j].Type] })
	return out
}

// reserved: documentation, benchmarking, shared and other ranges that
// are not real hosts on the internet.
var reservedNets = []netip.Prefix{
	netip.MustParsePrefix("0.0.0.0/8"), netip.MustParsePrefix("100.64.0.0/10"), netip.MustParsePrefix("192.0.0.0/24"),
	netip.MustParsePrefix("192.0.2.0/24"), netip.MustParsePrefix("198.18.0.0/15"), netip.MustParsePrefix("198.51.100.0/24"),
	netip.MustParsePrefix("203.0.113.0/24"), netip.MustParsePrefix("240.0.0.0/4"), netip.MustParsePrefix("2001:db8::/32"),
}

func reserved(a netip.Addr) bool {
	a = a.Unmap()
	for _, p := range reservedNets {
		if p.Contains(a) {
			return true
		}
	}
	return false
}

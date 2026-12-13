package osint

import (
	"fmt"
	"strings"
	"testing"
)

func TestPivots(t *testing.T) {
	for line, want := range map[string]string{
		"address: 203.0.113.20":                                   "ip 203.0.113.20",
		"name server: ns1.cheap-dns.net":                          "domain ns1.cheap-dns.net",
		"mail server: mx.shop-example.net (priority 10)":          "domain mx.shop-example.net",
		"AS13335 Cloudflare, Inc., 104.16.0.0/13":                 "asn AS13335|ip 104.16.0.0",
		"abuse: abuse@registrar-example.com":                      "email abuse@registrar-example.com",
		"Step 1: https://bit.ly/abc → 301 → https://example.org/": "url https://bit.ly/abc|domain example.org",
		"2001:db8::1 and 18:05:00":                                "ip 2001:db8::1",
		"README.md, IMG_2231.jpg, TwinFM.exe and /etc/host.conf":  "",
		"version 1.2.3.4.5":                                       "",
		"registrar: Example Registrar LLC":                        "",
		"TXT: v=spf1 include:_spf.google.com ~all":                "domain google.com",
		"subdomain: shop-example.net, admin.shop-example.net":     "domain admin.shop-example.net",
		"www.example.org":                                         "domain example.org",
		"a local name: printer.lan":                               "",
	} {
		var got []string
		for _, p := range Pivots(line, "shop-example.net") {
			got = append(got, fmt.Sprintf("%s %s", p.Kind, p.Value))
			if p.Start < 0 || p.End > len(line) || p.Start >= p.End {
				t.Errorf("%q: bad span %d..%d", line, p.Start, p.End)
			}
		}
		if g := strings.Join(got, "|"); g != want {
			t.Errorf("%q:\n got %q\nwant %q", line, g, want)
		}
	}
}

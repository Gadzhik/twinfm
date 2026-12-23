package osint

import (
	"fmt"
	"slices"
	"strings"
	"testing"
)

func TestRefang(t *testing.T) {
	for in, want := range map[string]string{
		"hxxps://evil[.]example[.]com/a": "https://evil.example.com/a",
		"hXXp[:]//x(.)example.org":       "http://x.example.org",
		"user[at]example(dot)net":        "user@example.net",
		"bad [.] example [.] com":        "bad.example.com",
		"10[.]0[.]0[.]1":                 "10.0.0.1",
		"nothing to change.":             "nothing to change.",
	} {
		if got := Refang(in); got != want {
			t.Errorf("%q: %q, want %q", in, got, want)
		}
	}
}

func TestExtractIOCs(t *testing.T) {
	report := strings.Join([]string{
		"Report on the test campaign, see CVE-2021-44228 and cve-2023-4863.",
		"Payload from hxxps://cdn.evil-example[.]com/x/a.exe?id=d41d8cd98f00b204e9800998ecf8427e (MD5 in the link).",
		"Callback 203.0.113.7:443 and 8.8.8.8, also 2001:db8::5 and 10.1.2.3; version 1.2.3.4.5 is not an address.",
		"Dropper SHA-256 " + strings.Repeat("ab", 32) + ", SHA-1 " + strings.Repeat("c", 39) + "d.",
		"Mail from ops[at]evil-example[.]com; README.md is a file. Seen again at 8.8.8.8.",
		"Wallets 1A1zP1eP5QGefi2DMPTfTL5SLmv7DivfNa and 0x" + strings.Repeat("0a", 20) + ", network AS64500.",
		"Zero hash " + strings.Repeat("0", 64) + " skipped.",
	}, "\n")
	got := map[string]IOC{}
	var all []string
	for _, i := range ExtractIOCs(report) {
		got[i.Type+" "+i.Value] = i
		all = append(all, fmt.Sprintf("%s %s ×%d L%d p=%v", i.Type, i.Value, i.Count, i.Line, i.Private))
	}
	want := map[string]struct {
		count, line int
		private     bool
	}{
		"CVE CVE-2021-44228": {1, 1, false},
		"CVE CVE-2023-4863":  {1, 1, false},
		"URL https://cdn.evil-example.com/x/a.exe?id=d41d8cd98f00b204e9800998ecf8427e": {1, 2, false},
		"Domain cdn.evil-example.com":                {1, 2, false},
		"IPv4 203.0.113.7":                           {1, 3, true},
		"IPv4 8.8.8.8":                               {2, 3, false},
		"IPv6 2001:db8::5":                           {1, 3, true},
		"IPv4 10.1.2.3":                              {1, 3, true},
		"SHA-256 " + strings.Repeat("ab", 32):        {1, 4, false},
		"SHA-1 " + strings.Repeat("c", 39) + "d":     {1, 4, false},
		"E-mail ops@evil-example.com":                {1, 5, false},
		"Bitcoin 1A1zP1eP5QGefi2DMPTfTL5SLmv7DivfNa": {1, 6, false},
		"Ethereum 0x" + strings.Repeat("0a", 20):     {1, 6, false},
		"AS AS64500":                                 {1, 6, false},
	}
	for k, w := range want {
		i, ok := got[k]
		if !ok {
			t.Errorf("missing %s", k)
			continue
		}
		if i.Count != w.count || i.Line != w.line || i.Private != w.private {
			t.Errorf("%s: %+v, want %+v", k, i, w)
		}
	}
	for k := range got {
		if _, ok := want[k]; !ok {
			t.Errorf("extra %s", k)
		}
	}
	if t.Failed() {
		t.Log(strings.Join(all, "\n"))
	}
}

// A program's manifest: its version is no address, its name no host.
func TestIOCsManifest(t *testing.T) {
	manifest := strings.Join([]string{
		`  <assemblyIdentity version="5.1.0.0"`,
		`     processorArchitecture="amd64"`,
		`     name="Microsoft.Windows.Net.ping"`,
		`     type="win32"/>`,
		`FileVersion 10.0.200.1 and Version 6.2.192.0`,
		`but the server is still at 203.0.113.7 and update.example.ping, cdn.Example.com`,
	}, "\n")
	var got []string
	for _, i := range ExtractIOCs(manifest) {
		got = append(got, i.Type+" "+i.Value)
	}
	want := []string{"Domain cdn.example.com", "Domain update.example.ping", "IPv4 203.0.113.7"}
	slices.Sort(got)
	if !slices.Equal(got, want) {
		t.Errorf("%q", got)
	}
}

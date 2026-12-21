package osint

import (
	"context"
	"os"
	"strings"
	"testing"
)

// TestTLSLive visits the sites in TWINFM_TLS_SITES (comma-separated;
// badssl.com keeps sites with each flaw for such tests) and prints the
// TLS and header lines.
func TestTLSLive(t *testing.T) {
	sites := os.Getenv("TWINFM_TLS_SITES")
	if sites == "" {
		t.Skip("TWINFM_TLS_SITES not set")
	}
	for _, s := range strings.Split(sites, ",") {
		sec := websiteSection(context.Background(), s)
		var keep []string
		for _, l := range sec.Lines {
			for _, p := range []string{"TLS", "Chain", "HSTS", "CSP", "Framing", "Cookie", "HTTP:", "Certificate:", "Protective"} {
				if strings.HasPrefix(l, p) {
					keep = append(keep, l)
					break
				}
			}
		}
		t.Logf("== %s (err %q)\n%s", s, sec.Err, strings.Join(keep, "\n"))
	}
}

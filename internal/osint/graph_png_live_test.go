package osint

import (
	"os"
	"testing"
)

// TestGraphPicture writes a sample case's picture to TWINFM_GRAPH_PNG.
func TestGraphPicture(t *testing.T) {
	out := os.Getenv("TWINFM_GRAPH_PNG")
	if out == "" {
		t.Skip("TWINFM_GRAPH_PNG not set")
	}
	g := NewGraph()
	g.AddReport("## DNS\n- A: 203.0.113.10\n- A: 203.0.113.11\n- MX: mail.example.com\n- NS: ns1.example.net\n\n## Subdomains from certificate logs\n- shop.example.com\n- api.example.com\n- dev.example.com\n\n## Hosting\n- 203.0.113.10: AS64500 Example Hosting\n- 203.0.113.11: AS64500 Example Hosting\n", KindDomain, "example.com")
	g.AddReport("## Network (RIPEstat)\n- AS64500 Example Hosting, 203.0.113.0/24\n- abuse: abuse@example.net\n\n## Reverse DNS\n- host-10.example.net\n", KindIP, "203.0.113.10")
	os.WriteFile(out, g.PNG(), 0o644)
}

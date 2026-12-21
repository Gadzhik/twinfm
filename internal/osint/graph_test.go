package osint

import (
	"bytes"
	"encoding/csv"
	"encoding/xml"
	"image/png"
	"strings"
	"testing"
)

func TestGraph(t *testing.T) {
	g := NewGraph()
	g.AddReport("# example.com (domain)\n\n## DNS\n_this computer's DNS resolver_\n\n- A: 203.0.113.10\n- MX: mail.example.com\n\n"+
		"## Hosting\n- 203.0.113.10: AS64500 Example Hosting\n\n## Subdomains from certificate logs\n| Name | First seen |\n|---|---|\n| shop.example.com | 2025-03-14 |\n\n"+
		"## Website\n- CSP: default-src cdn.example.net\n- TwinFM: see example.org\n\n## "+TimelineTitle+"\n- 2025-03-14 shop.example.com\n\n## Where to look\n- [VirusTotal](https://www.virustotal.com/gui/domain/example.com)\n", KindDomain, "example.com")
	// the next lookup, of the IP: its network joins the same node
	g.AddReport("# 203.0.113.10 (ip)\n\n## Reverse DNS\n- host-10.example.net\n\n## Network (RIPEstat)\n- AS64500 Example Hosting, 203.0.113.0/24\n- abuse: abuse@example.net\n", KindIP, "203.0.113.10")
	edges := map[string]bool{}
	ns := g.Nodes()
	for _, e := range g.Edges() {
		edges[ns[e.From].Value+" -> "+ns[e.To].Value+" ("+e.Label+")"] = true
	}
	for _, want := range []string{
		"example.com -> 203.0.113.10 (DNS)",
		"example.com -> mail.example.com (DNS)",
		"203.0.113.10 -> AS64500 (Hosting)",
		"example.com -> shop.example.com (Subdomains from certificate logs)",
		"203.0.113.10 -> host-10.example.net (Reverse DNS)",
		"203.0.113.10 -> AS64500 (Network (RIPEstat))",
		"AS64500 -> 203.0.113.0/24 (Network (RIPEstat))",
		"203.0.113.10 -> abuse@example.net (Network (RIPEstat))",
	} {
		if !edges[want] {
			t.Errorf("no %s in %v", want, edges)
		}
	}
	for e := range edges {
		for _, not := range []string{"cdn.example.net", "example.org", "virustotal", "Timeline"} {
			if strings.Contains(e, not) {
				t.Errorf("%s: not a finding", e)
			}
		}
	}
	n203 := 0
	for _, n := range ns {
		if n.Value == "203.0.113.10" {
			n203++
		}
	}
	if n203 != 1 {
		t.Errorf("the IP is %d nodes", n203)
	}
	// the exports read back
	for name, b := range map[string][]byte{"gexf": g.GEXF(), "graphml": g.GraphML()} {
		d := xml.NewDecoder(bytes.NewReader(b))
		for {
			if _, err := d.Token(); err != nil {
				if err.Error() != "EOF" {
					t.Errorf("%s: %v", name, err)
				}
				break
			}
		}
	}
	rows, err := csv.NewReader(bytes.NewReader(g.MaltegoCSV())).ReadAll()
	if err != nil || len(rows) != len(g.Edges())+1 || rows[1][0] != "maltego.Domain" || rows[1][3] != "maltego.IPv4Address" {
		t.Errorf("CSV: %v %v", err, rows[:2])
	}
	if img, err := png.Decode(bytes.NewReader(g.PNG())); err != nil || img.Bounds().Dx() < 400 {
		t.Errorf("PNG: %v", err)
	}
}

// What others wrote cannot break the exports.
func TestGraphEscapes(t *testing.T) {
	g := NewGraph()
	g.AddReport("## A \"quoted\" <section> & more\n- =cmd|' /C calc'!A0 evil.example.com\n", KindDomain, "example.net")
	if !strings.Contains(string(g.GEXF()), `label="A &#34;quoted&#34; &lt;section&gt; &amp; more"`) {
		t.Errorf("GEXF:\n%s", g.GEXF())
	}
	g2 := NewGraph()
	g2.node(KindDomain, "=evil.example.com")
	g2.link(g2.node(KindDomain, "example.com"), 0, "-x")
	if s := string(g2.MaltegoCSV()); !strings.Contains(s, "'=evil.example.com") || !strings.Contains(s, "'-x") {
		t.Errorf("CSV:\n%s", s)
	}
}

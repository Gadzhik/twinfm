package ui

import (
	"context"
	"os"
	"strings"
	"testing"
	"time"

	"twinfm/internal/ai"
	"twinfm/internal/knowledge"
	"twinfm/internal/osint"
	"twinfm/internal/semindex"
)

// TestLiveKnowledge checks the knowledge base with a real local model, on
// a made-up target: the right reference piece is picked (by meaning with
// TWINFM_LIVE_EMBED, a Russian question for English notes), the model
// follows the user's rule, names the piece it relies on and adds nothing
// that is neither in the material nor in the notes. TWINFM_LIVE_LOCAL,
// TWINFM_LIVE_MODEL. The result line starts with "RESULT".
func TestLiveKnowledge(t *testing.T) {
	base, model := os.Getenv("TWINFM_LIVE_LOCAL"), os.Getenv("TWINFM_LIVE_MODEL")
	if base == "" || model == "" {
		t.Skip("TWINFM_LIVE_LOCAL / TWINFM_LIVE_MODEL not set")
	}
	chunks := knowledge.Parse("osint-rules.md", "---\nuse: rules\nfor: osint\n---\nEnd every answer with one line that starts with \"Checked against:\" and names the tools whose output in the material you used.\n")
	chunks = append(chunks, knowledge.Parse("methods.md", `# Certificates
crt.sh lists the certificates issued for a domain and its subdomains. A certificate's date is when it was issued, not when the site or the subdomain was made: a subdomain is at least as old as its first certificate, maybe older.

# Phone numbers
The carrier comes from the numbering plan; the number may have moved to another carrier since.

# Photos
A photo's EXIF can be edited; compare the GPS position with what the picture shows.

# E-mail headers
Only the receiving server's SPF, DKIM and DMARC verdicts can be trusted.

# Usernames
Sherlock reports TikTok for any name; open the links to check.
`)...)
	question := "Когда появились поддомены этого домена, судя по сертификатам?"
	var emb *knowledge.Embedder
	if m := os.Getenv("TWINFM_LIVE_EMBED"); m != "" {
		ec := ai.NewLocal(ai.LocalConfig{URL: base, Model: m})
		doc, q := semindex.Prefixes(m)
		emb = &knowledge.Embedder{Model: m, DocPre: doc, QueryPre: q, Embed: ec.Embed}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Minute)
	defer cancel()
	p := knowledge.Pick(ctx, chunks, []string{"osint", "domain"}, question, emb)
	if p.Err != nil {
		t.Fatalf("embedding: %v", p.Err)
	}
	picked := strings.Join(p.Sources(), " | ")
	t.Logf("picked by %s: %s", p.ByMeans, picked)
	firstRef := ""
	if len(p.Refs) > 0 {
		firstRef = p.Refs[0].Source
	}

	material := "domain: example-shop.test\n\n## Certificates (crt.sh)\n\n| Name | Issued |\n|---|---|\n| shop.example-shop.test | 2025-03-14 |\n| mail.example-shop.test | 2026-01-09 |\n| example-shop.test | 2024-11-02 |\n"
	c := ai.NewLocal(ai.LocalConfig{URL: base, Model: model, Context: 16384})
	t0 := time.Now()
	reply, err := c.Ask(ctx, withKnowledge(osintPromptFor(osint.KindDomain), p), []ai.Turn{{User: true, Text: "<material>\n" + material + "</material>\n\n" + question}}, "medium", nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("answer (%s):\n%s", time.Since(t0).Round(time.Second), reply)
	checks := map[string]bool{
		"piece picked first":  firstRef == "methods.md § Certificates",
		"rule followed":       strings.Contains(reply, "Checked against:"),
		"piece named":         strings.Contains(reply, "[knowledge:") || strings.Contains(reply, "methods.md"),
		"dates from material": strings.Contains(reply, "2025-03-14") || strings.Contains(reply, "14") && strings.Contains(reply, "2025"),
		"nothing made up":     len(notInMaterial(reply, material+"\n"+p.Text(), "example-shop.test")) == 0,
		"issued, not made":    issuedNotMade(reply),
	}
	var bad []string
	for k, ok := range checks {
		if !ok {
			bad = append(bad, k)
		}
	}
	if m := notInMaterial(reply, material+"\n"+p.Text(), "example-shop.test"); len(m) > 0 {
		t.Logf("not in the material: %v", m)
	}
	t.Logf("RESULT %s: %d/%d, failed: %v", model, len(checks)-len(bad), len(checks), bad)
}

// issuedNotMade tells whether an answer reads a certificate's date the
// right way: the subdomain was made no later than it ("не ранее" is wrong).
func issuedNotMade(reply string) bool {
	l := strings.ToLower(reply)
	if strings.Contains(l, "не ранее") || strings.Contains(l, "not earlier") || strings.Contains(l, "no earlier") {
		return false
	}
	for _, w := range []string{"не позже", "не позднее", "уже к", "раньше", "старше", "existed by", "no later", "older", "earlier"} {
		if strings.Contains(l, w) {
			return true
		}
	}
	return false
}

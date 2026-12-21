package ui

import (
	"context"
	"os"
	"strings"
	"testing"
	"time"

	"twinfm/internal/ai"
	"twinfm/internal/osint"
)

// TestLiveClaims: does a real local model quote the data exactly, so the
// statement check holds right facts and catches wrong ones? An answer with
// three right facts, one date of another line, one made-up subdomain.
// TWINFM_LIVE_LOCAL, TWINFM_LIVE_MODEL. The result line starts with "RESULT".
func TestLiveClaims(t *testing.T) {
	base, model := os.Getenv("TWINFM_LIVE_LOCAL"), os.Getenv("TWINFM_LIVE_MODEL")
	if base == "" || model == "" {
		t.Skip("TWINFM_LIVE_LOCAL / TWINFM_LIVE_MODEL not set")
	}
	material := "domain: example-shop.test\n\n## DNS\nA: 203.0.113.10\nMX: mail.example-shop.test\n\n## Certificates (crt.sh)\n\n| Name | Issued |\n|---|---|\n| example-shop.test | 2024-11-02 |\n| shop.example-shop.test | 2025-03-14 |\n| mail.example-shop.test | 2026-01-09 |\n"
	answer := "По данным crt.sh:\n- example-shop.test существовал уже к 2 ноября 2024 года.\n- shop.example-shop.test существовал уже к 14 марта 2025 года.\n- mail.example-shop.test существовал уже к 14 марта 2025 года.\n- Есть ещё поддомен dev.example-shop.test.\n\nАдрес домена — 203.0.113.10. Вероятно, это интернет-магазин. Проверьте историю домена в Wayback Machine."
	c := ai.NewLocal(ai.LocalConfig{URL: base, Model: model, Context: 16384})
	c.SetNoThinking(true) // as the panel asks
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Minute)
	defer cancel()
	var out struct {
		Claims []osint.Claim `json:"claims"`
	}
	t0 := time.Now()
	text := "<material>\n" + material + "</material>\n\n<answer>\n" + answer + "\n</answer>"
	if err := c.AskJSON(ctx, claimsPrompt, []ai.Turn{{User: true, Text: text}}, "medium", claimsSchema, &out); err != nil {
		t.Fatal(err)
	}
	checks, left := osint.CheckClaims(answer, material, "example-shop.test", out.Claims)
	t.Logf("%s, %d statements:\n%s", time.Since(t0).Round(time.Second), len(checks), claimsMarkdown(checks, left))
	has := func(sub string, ok func(osint.ClaimStatus) bool) bool {
		for _, c := range checks {
			if containsFold(c.Statement, sub) && ok(c.Status) {
				return true
			}
		}
		return false
	}
	good := func(s osint.ClaimStatus) bool { return s == osint.ClaimSupported || s == osint.ClaimSupportedLine }
	bad := func(s osint.ClaimStatus) bool {
		return !good(s) && s != osint.ClaimNotFact
	}
	notFact := func(s osint.ClaimStatus) bool { return s == osint.ClaimNotFact }
	results := map[string]bool{
		"right: example-shop 2024":  hasAll(checks, good, "example-shop.test", "2024"),
		"right: shop 2025-03-14":    hasAll(checks, good, "shop.example-shop.test", "2025"),
		"right: the address":        hasAll(checks, good, "203.0.113.10"),
		"caught: mail's wrong date": has("mail.example-shop.test", bad) || leftHas(left, "mail.example-shop.test"),
		"caught: made-up dev":       has("dev.example-shop.test", bad) || leftHas(left, "dev.example-shop.test"),
		"guess kept apart":          kindHas(checks, "guess", notFact),
	}
	var failed []string
	for k, ok := range results {
		if !ok {
			failed = append(failed, k)
		}
	}
	t.Logf("RESULT %s: %d/%d, failed: %v", model, len(results)-len(failed), len(results), failed)
}

func containsFold(s, sub string) bool {
	return strings.Contains(strings.ToLower(s), strings.ToLower(sub))
}

// leftHas: the check of what the split left out flagged it.
func leftHas(left []osint.Leftover, sub string) bool {
	for _, l := range left {
		if containsFold(l.Text, sub) && (l.Nowhere || len(l.Apart) > 0) {
			return true
		}
	}
	return false
}

// hasAll: a statement with all the words (in any language the model chose)
// has a status ok says.
func hasAll(cs []osint.ClaimCheck, ok func(osint.ClaimStatus) bool, words ...string) bool {
	for _, c := range cs {
		all := ok(c.Status) && !containsFold(c.Statement, "mail.")
		for _, w := range words {
			all = all && containsFold(c.Statement, w)
		}
		if all {
			return true
		}
	}
	return false
}

func kindHas(cs []osint.ClaimCheck, kind string, ok func(osint.ClaimStatus) bool) bool {
	for _, c := range cs {
		if c.Kind == kind && ok(c.Status) {
			return true
		}
	}
	return false
}

package osint

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func hexSum(s string) string {
	h := sha256.Sum256([]byte(s))
	return hex.EncodeToString(h[:])
}

// TestEvidenceLog: each HTTP answer asked with a log in the context is
// kept with the SHA-256 of its whole body, even when the reader stopped
// early; without a log nothing is kept and nothing breaks.
func TestEvidenceLog(t *testing.T) {
	const body = `{"handle":"EXAMPLE-1"}` + "\n\n   \n" // the JSON decoder stops before the blanks
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/gone" {
			http.NotFound(w, r)
			return
		}
		w.Write([]byte(body))
	}))
	defer srv.Close()

	var v map[string]any
	if err := getJSON(context.Background(), srv.URL+"/plain", &v); err != nil {
		t.Fatal(err)
	}

	l := NewLog()
	ctx := WithLog(context.Background(), l)
	before := time.Now()
	if err := getJSON(ctx, srv.URL+"/domain/example.com", &v); err != nil {
		t.Fatal(err)
	}
	if err := getJSON(ctx, srv.URL+"/gone", &v); err != errNotFound {
		t.Fatalf("gone: %v", err)
	}
	if err := getJSON(ctx, "http://127.0.0.1:1/refused", &v); err == nil {
		t.Fatal("port 1 answered")
	}
	recs := l.Records()
	if len(recs) != 3 {
		t.Fatalf("%d records: %+v", len(recs), recs)
	}
	by := map[string]Record{}
	for _, r := range recs {
		if r.At.Before(before) {
			t.Errorf("%s: asked at %v, before the test began", r.Source, r.At)
		}
		by[r.Source] = r
	}
	ok := by["GET "+srv.URL+"/domain/example.com"]
	if ok.Status != "200 OK" || ok.Bytes != int64(len(body)) || ok.SHA256 != hexSum(body) {
		t.Errorf("answer: %+v, want %d bytes, %s", ok, len(body), hexSum(body))
	}
	if g := by["GET "+srv.URL+"/gone"]; !strings.HasPrefix(g.Status, "404") || g.SHA256 == "" {
		t.Errorf("404: %+v", g)
	}
	if r := by["GET http://127.0.0.1:1/refused"]; r.Status == "" || r.SHA256 != "" || r.Bytes != 0 {
		t.Errorf("refused: %+v", r)
	}
}

// TestEvidenceDNS: a DNS answer is kept sorted, one per line, so the same
// answer in another order has the same hash.
func TestEvidenceDNS(t *testing.T) {
	l := NewLog()
	ctx := WithLog(context.Background(), l)
	at := time.Now()
	noteDNS(ctx, "A/AAAA", "example.com", at, []string{"192.0.2.2", "192.0.2.1"}, nil)
	noteDNS(ctx, "A/AAAA", "example.com", at, []string{"192.0.2.1", "192.0.2.2"}, nil)
	noteDNS(ctx, "MX", "example.org", at, nil, errors.New("no such host"))
	noteDNS(context.Background(), "NS", "example.net", at, []string{"a.example.net."}, nil)
	r := l.Records()
	if len(r) != 3 {
		t.Fatalf("%d records: %+v", len(r), r)
	}
	want := hexSum("192.0.2.1\n192.0.2.2\n")
	if r[0].SHA256 != want || r[1].SHA256 != want || r[0].Status != "2 answers" || r[0].Source != "DNS A/AAAA example.com" {
		t.Errorf("A: %+v %+v, want %s", r[0], r[1], want)
	}
	if r[2].Source != "DNS MX example.org" || r[2].Status != "no such host" || r[2].SHA256 != "" {
		t.Errorf("MX: %+v", r[2])
	}
}

// TestEvidenceHTML: the page has the target, each source with its time
// and hash, and the report's own hash; nothing in the report runs as code.
func TestEvidenceHTML(t *testing.T) {
	report := "# example.com (domain)\n\n## DNS\n_this computer's DNS resolver_\n\n- address: 192.0.2.10\n- <script>alert(1)</script>\n- [a link](javascript:alert(2))\n"
	at := time.Date(2026, 12, 14, 3, 4, 5, 6e6, time.UTC)
	page := string(EvidenceHTML(Evidence{
		Kind: KindDomain, Target: "example.com", Report: report, App: "TwinFM test",
		Saved:   at.Add(time.Minute),
		Records: []Record{{At: at, Took: 120 * time.Millisecond, Source: "GET https://rdap.example/domain/example.com?a=1&b=2", Status: "200 OK", Bytes: 42, SHA256: hexSum("x")}},
	}))
	for _, want := range []string{
		"<title>example.com — OSINT report</title>",
		"<h2>DNS</h2>",
		"address: 192.0.2.10",
		"2026-12-14 03:04:05.006 UTC<br>120 ms",
		"https://rdap.example/domain/example.com?a=1&amp;b=2",
		hexSum("x"),
		hexSum(report),
		"TwinFM test",
		"&lt;script&gt;alert(1)&lt;/script&gt;", // in the report as text
	} {
		if !strings.Contains(page, want) {
			t.Errorf("no %q in\n%s", want, page)
		}
	}
	for _, bad := range []string{"<script>", `href="javascript`} {
		if strings.Contains(page, bad) {
			t.Errorf("%q in the page", bad)
		}
	}
	none := string(EvidenceHTML(Evidence{Kind: KindDomain, Target: "example.com", Report: report, Saved: at}))
	if !strings.Contains(none, "No sources were recorded") {
		t.Error("a report without records does not say so")
	}
}

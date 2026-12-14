package osint

import (
	"context"
	"encoding/csv"
	"errors"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"
)

// TestBatchTargets: the first field of each line, domains and IP
// addresses only, each once; a header, comments and files are skipped.
func TestBatchTargets(t *testing.T) {
	list := "\ufefftarget;comment\n" +
		"shop-example.net; the shop\n" +
		"# a comment line\n" +
		"192.0.2.7\t\tseen in the log\n" +
		"\"mail.example.org\",x\n" +
		"https://example.com/login\n" +
		"SHOP-EXAMPLE.NET\n" +
		"report.pdf\n" +
		"+7 916 123-45-67\n" +
		"2001:db8::1 # documentation range\n\n"
	got, skipped := BatchTargets(list)
	want := []string{"shop-example.net", "192.0.2.7", "mail.example.org", "example.com", "2001:db8::1"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("targets %q, want %q", got, want)
	}
	if !reflect.DeepEqual(skipped, []string{"target", "report.pdf", "+7"}) {
		t.Errorf("skipped %q", skipped)
	}
	if !LooksLikeList(list) {
		t.Error("the list is not taken for a list")
	}
	for _, text := range []string{"example.com\n", "Dear team,\nexample.com is down again.\nWhy?\nRegards\n", ""} {
		if LooksLikeList(text) {
			t.Errorf("taken for a list: %q", text)
		}
	}
	if got, _ := BatchTargets(strings.Repeat("203.0.113.5\n", 3)); len(got) != 1 {
		t.Errorf("a repeated target: %q", got)
	}
}

// TestBatch: each target's row from fake services; a new domain is
// marked, a missing one says so, the AS holder is asked once.
func TestBatch(t *testing.T) {
	asked := map[string]int{}
	var mu sync.Mutex // the targets are looked up at once
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		asked[r.URL.Path+"?"+r.URL.Query().Get("resource")]++
		mu.Unlock()
		switch {
		case r.URL.Path == "/domain/shop-example.net":
			w.Write([]byte(`{"events":[{"eventAction":"registration","eventDate":"2026-11-30T10:00:00Z"}],"entities":[{"roles":["registrar"],"vcardArray":["vcard",[["fn",{},"text","Example Registrar LLC"]]]}]}`))
		case r.URL.Path == "/domain/old-example.org":
			w.Write([]byte(`{"events":[{"eventAction":"registration","eventDate":"2001-05-04T00:00:00Z"}]}`))
		case strings.HasPrefix(r.URL.Path, "/ip/"):
			w.Write([]byte(`{"name":"TEST-NET-3","country":"NL"}`))
		case strings.HasSuffix(r.URL.Path, "/network-info/data.json"):
			w.Write([]byte(`{"status":"ok","data":{"asns":["64500"],"prefix":"203.0.113.0/24"}}`))
		case strings.HasSuffix(r.URL.Path, "/as-overview/data.json"):
			w.Write([]byte(`{"status":"ok","data":{"holder":"EXAMPLE-NET"}}`))
		case r.URL.Path == "/203.0.113.10":
			w.Write([]byte(`{"ports":[80,443]}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	oldR, oldI, oldS := RDAPBase, InternetDBBase, RIPEStatBase
	defer func() { RDAPBase, InternetDBBase, RIPEStatBase = oldR, oldI, oldS }()
	RDAPBase, InternetDBBase, RIPEStatBase = srv.URL, srv.URL, srv.URL
	defer LookHostForTests(func(ctx context.Context, name string) ([]string, error) {
		switch name {
		case "shop-example.net":
			return []string{"2001:db8::10", "203.0.113.10"}, nil
		case "old-example.org":
			return []string{"203.0.113.11"}, nil
		}
		return nil, errors.New("no such host")
	})()
	today := time.Date(2026, 12, 14, 0, 0, 0, 0, time.UTC)
	var calls int
	rows := Batch(context.Background(), []string{"shop-example.net", "old-example.org", "gone-example.com", "203.0.113.20"}, today, func(int) { calls++ })
	if calls != 4 || len(rows) != 4 {
		t.Fatalf("%d calls, %d rows", calls, len(rows))
	}
	s := rows[0]
	if s.Address != "203.0.113.10" || s.Registered != "2026-11-30" || s.Registrar != "Example Registrar LLC" || s.AS != "AS64500 EXAMPLE-NET" || s.Ports != "80 443" || !strings.Contains(s.Note, "NEW: registered 14 days ago") {
		t.Errorf("shop: %+v", s)
	}
	if o := rows[1]; o.Registered != "2001-05-04" || strings.Contains(o.Note, "NEW") || o.Ports != "" {
		t.Errorf("old: %+v", o)
	}
	if g := rows[2]; g.Address != "" || !strings.Contains(g.Note, "no address") || !strings.Contains(g.Note, "not registered") {
		t.Errorf("gone: %+v", g)
	}
	if ip := rows[3]; ip.Kind != KindIP || ip.Address != "203.0.113.20" || ip.Registrar != "TEST-NET-3 (NL)" || ip.AS != "AS64500 EXAMPLE-NET" {
		t.Errorf("ip: %+v", ip)
	}
	mu.Lock()
	n := asked["/data/as-overview/data.json?AS64500"]
	mu.Unlock()
	if n != 1 {
		t.Errorf("the AS holder asked %d times", n)
	}

	md := BatchMarkdown("hosts.txt", rows, []string{"report.pdf"})
	for _, want := range []string{
		"# hosts.txt (list, 4 targets)",
		"## The list",
		"| shop-example.net | NEW: registered 14 days ago | 203.0.113.10 | 2026-11-30 | Example Registrar LLC | AS64500 EXAMPLE-NET | 80 443 | — |",
		"- 4 targets; registered in the last 90 days: 1; domains without an address: 1",
		"## Not looked up",
		"- report.pdf",
	} {
		if !strings.Contains(md, want) {
			t.Errorf("no %q in\n%s", want, md)
		}
	}
	c := BatchCSV(rows)
	if !strings.HasPrefix(string(c), "\ufeffTarget,Note,Kind,") {
		t.Errorf("CSV starts %.40q", c)
	}
	recs, err := csv.NewReader(strings.NewReader(strings.TrimPrefix(string(c), "\ufeff"))).ReadAll()
	if err != nil || len(recs) != 5 || recs[1][0] != "shop-example.net" || recs[4][5] != "TEST-NET-3 (NL)" || recs[4][2] != "ip" {
		t.Errorf("CSV %v %q", err, recs)
	}
}

// TestBatchCSVFormula: a name its owner chose is text in a spreadsheet,
// not a formula ("=HYPERLINK(…)" would be a live link in Excel).
func TestBatchCSVFormula(t *testing.T) {
	c := BatchCSV([]BatchRow{{Target: "example.com", Kind: KindDomain, Address: "203.0.113.5",
		Registrar: `=HYPERLINK("https://evil.example","click")`, AS: "+1-2", Reverse: "@SUM(1)", Note: "-3"}})
	recs, err := csv.NewReader(strings.NewReader(strings.TrimPrefix(string(c), "\ufeff"))).ReadAll()
	if err != nil || len(recs) != 2 {
		t.Fatal(err, recs)
	}
	for _, cell := range recs[1] {
		if cell != "" && strings.ContainsRune("=+-@", rune(cell[0])) {
			t.Errorf("a formula: %q", cell)
		}
	}
	if !strings.Contains(string(c), `'=HYPERLINK(""https://evil.example"",""click"")`) || !strings.Contains(string(c), "example.com,") {
		t.Errorf("%s", c)
	}
}

// TestBatchSkippedFromOthers: a list is someone's file: its lines that are
// no target are shown as text, no picture or link.
func TestBatchSkippedFromOthers(t *testing.T) {
	md := BatchMarkdown("list.txt", nil, []string{"![x](https://example.invalid/p.png)", "<img src=https://example.invalid/q.png>"})
	if strings.Contains(md, "](") || strings.Contains(md, "<img") {
		t.Errorf("%s", md)
	}
}

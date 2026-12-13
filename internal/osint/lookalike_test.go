package osint

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestLookAlikes(t *testing.T) {
	las := LookAlikes("shop-example.net")
	names := map[string]string{}
	for _, la := range las {
		if _, dup := names[la.Name]; dup {
			t.Errorf("%s twice", la.Name)
		}
		names[la.Name] = la.How
		if !validLabel(strings.SplitN(la.Name, ".", 2)[0]) {
			t.Errorf("not a name: %s", la.Name)
		}
	}
	for name, how := range map[string]string{
		"shop-exampe.net":     "a letter left out",
		"shop-exxample.net":   "a letter doubled",
		"shop-exmaple.net":    "letters swapped",
		"sh0p-example.net":    "look-alike letters",
		"shop-examp1e.net":    "look-alike letters",
		"shop-exarnple.net":   "look-alike letters",
		"shop-ex-ample.net":   "a hyphen",
		"wwwshop-example.net": `"www" without the dot`,
		"shop-example.com":    "another ending",
		"shop-exanple.net":    "a typo (the next key)",
	} {
		if names[name] != how {
			t.Errorf("%s: %q, want %q", name, names[name], how)
		}
	}
	if _, ok := names["shop-example.net"]; ok {
		t.Error("the domain itself")
	}
	if _, ok := names["shopexample.net"]; !ok {
		t.Error("the hyphen left out is missing")
	}
	// a subdomain and a two-part ending: only the registered label changes
	for _, la := range LookAlikes("mail.bank-example.co.uk") {
		if !strings.HasPrefix(la.Name, "mail.") || la.How != "another ending" && !strings.HasSuffix(la.Name, ".co.uk") {
			t.Errorf("%s (%s)", la.Name, la.How)
		}
	}
	if len(LookAlikes("localhost")) != 0 || len(LookAlikes("co.uk")) != 0 {
		t.Error("varied what is not a domain")
	}
	// the same order each time
	a, b := LookAlikes("shop-example.net"), LookAlikes("shop-example.net")
	for i := range a {
		if a[i] != b[i] {
			t.Fatalf("order differs at %d: %v %v", i, a[i], b[i])
		}
	}
}

func TestLookAlikeSection(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/domain/shop-exampe.net":
			w.Write([]byte(`{"events":[{"eventAction":"registration","eventDate":"2026-11-30T10:00:00Z"}]}`))
		case "/domain/shop-example.com":
			w.Write([]byte(`{"events":[{"eventAction":"registration","eventDate":"2009-05-01T00:00:00Z"}]}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	oldB, oldH := RDAPBase, lookHost
	defer func() { RDAPBase, lookHost = oldB, oldH }()
	RDAPBase = srv.URL
	lookHost = func(ctx context.Context, name string) ([]string, error) {
		switch name {
		case "shop-exampe.net":
			return []string{"203.0.113.66"}, nil
		case "shop-example.com":
			return []string{"198.51.100.1", "198.51.100.2", "198.51.100.3", "198.51.100.4"}, nil
		}
		return nil, errors.New("no such host")
	}
	today := time.Date(2026, 12, 13, 0, 0, 0, 0, time.UTC)
	text := strings.Join(LookAlikeSection(context.Background(), "shop-example.net", today).Lines, "\n")
	for _, w := range []string{
		"shop-exampe.net (a letter left out): registered 2026-11-30 (NEW: 13 days ago), points to 203.0.113.66",
		"shop-example.com (another ending): registered 2009-05-01, points to 198.51.100.1, 198.51.100.2, 198.51.100.3, …",
		"2 of ",
	} {
		if !strings.Contains(text, w) {
			t.Errorf("no %q in\n%s", w, text)
		}
	}
	if strings.Count(text, "NEW") != 1 {
		t.Error("an old one is new")
	}
}

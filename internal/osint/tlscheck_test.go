package osint

import (
	"context"
	"crypto/tls"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestHeaderLines(t *testing.T) {
	h := http.Header{}
	h.Set("Strict-Transport-Security", "max-age=3600; includeSubDomains")
	h.Set("Content-Security-Policy", "default-src 'self'; style-src 'unsafe-inline'")
	h.Add("Set-Cookie", "sid=1; Path=/; Secure; HttpOnly; SameSite=Lax")
	h.Add("Set-Cookie", "track=2; Path=/")
	got := strings.Join(headerLines(h, true), "\n")
	for _, w := range []string{"HSTS: browsers keep to HTTPS for 3600 seconds (includeSubDomains); WEAK: less than six months", "Framing: not forbidden", "Cookie track: without Secure, HttpOnly, SameSite"} {
		if !strings.Contains(got, w) {
			t.Errorf("no %q in\n%s", w, got)
		}
	}
	// 'unsafe-inline' for styles does not let scripts run; a cookie with all its flags is fine
	if strings.Contains(got, "WEAK: style") || strings.Contains(got, "scripts run") || strings.Contains(got, "Cookie sid") {
		t.Errorf("a false weakness:\n%s", got)
	}
	for csp, want := range map[string]string{
		"default-src 'self' 'unsafe-inline'":                  "default-src 'unsafe-inline' lets injected scripts run",
		"script-src 'self' 'unsafe-eval'; default-src 'none'": "script-src 'unsafe-eval' lets injected scripts run",
		"script-src *": "script-src * allows scripts from anywhere",
		"script-src 'nonce-abc' 'unsafe-inline'; frame-ancestors 'none'": "",
	} {
		h := http.Header{}
		h.Set("Content-Security-Policy", csp)
		got := strings.Join(headerLines(h, true), "\n")
		if (want == "" && strings.Contains(got, "WEAK")) || !strings.Contains(got, want) {
			t.Errorf("%s:\n%s", csp, got)
		}
		if strings.Contains(csp, "frame-ancestors") && strings.Contains(got, "Framing") {
			t.Errorf("frame-ancestors not seen:\n%s", got)
		}
	}
	h = http.Header{}
	h.Set("Strict-Transport-Security", "max-age=0")
	h.Set("X-Frame-Options", "DENY")
	if got := strings.Join(headerLines(h, true), "\n"); !strings.Contains(got, "max-age=0 turns HSTS off") || strings.Contains(got, "Framing") {
		t.Errorf("max-age=0:\n%s", got)
	}
}

func TestTLSVersions(t *testing.T) {
	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	srv.TLS = &tls.Config{MinVersion: tls.VersionTLS12, MaxVersion: tls.VersionTLS12}
	srv.StartTLS()
	defer srv.Close()
	c, err := tls.Dial("tcp", srv.Listener.Addr().String(), &tls.Config{InsecureSkipVerify: true})
	if err != nil {
		t.Fatal(err)
	}
	cs := c.ConnectionState()
	c.Close()
	got := strings.Join(tlsLines(context.Background(), &cs, srv.Listener.Addr().String(), "example.com"), "\n")
	for _, w := range []string{"TLS: TLS 1.2,", "TLS versions accepted: TLS 1.2; refused: TLS 1.0, TLS 1.1, TLS 1.3", "Chain 1 (leaf):"} {
		if !strings.Contains(got, w) {
			t.Errorf("no %q in\n%s", w, got)
		}
	}
	if strings.Contains(got, "retired") {
		t.Errorf("old versions said:\n%s", got)
	}
}

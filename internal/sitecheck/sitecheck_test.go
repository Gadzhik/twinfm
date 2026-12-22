package sitecheck

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/rsa"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"go/ast"
	"go/parser"
	"go/token"
	"io"
	"log"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"twinfm/internal/maldoc"
)

type ca struct {
	cert *x509.Certificate
	key  any
}

var serial int64 = 1

func mkcert(t *testing.T, parent *ca, cn string, names []string, ips []net.IP, isCA bool, rsaKey bool, notAfter time.Time) *ca {
	t.Helper()
	var key any
	var pub any
	if rsaKey {
		k, _ := rsa.GenerateKey(rand.Reader, 2048)
		key, pub = k, &k.PublicKey
	} else {
		k, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
		key, pub = k, &k.PublicKey
	}
	serial++
	tpl := &x509.Certificate{SerialNumber: big.NewInt(serial), Subject: pkix.Name{CommonName: cn, Organization: []string{"Made Up"}}, NotBefore: time.Now().Add(-time.Hour), NotAfter: notAfter,
		DNSNames: names, IPAddresses: ips, IsCA: isCA, BasicConstraintsValid: true, KeyUsage: x509.KeyUsageDigitalSignature | x509.KeyUsageKeyEncipherment | x509.KeyUsageCertSign,
		ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}}
	pt, pk := tpl, key
	if parent != nil {
		pt, pk = parent.cert, parent.key
	}
	der, err := x509.CreateCertificate(rand.Reader, tpl, pt, pub, pk)
	if err != nil {
		t.Fatal(err)
	}
	c, _ := x509.ParseCertificate(der)
	return &ca{c, key}
}

func tlsCert(chain ...*ca) tls.Certificate {
	var der [][]byte
	for _, c := range chain {
		der = append(der, c.cert.Raw)
	}
	return tls.Certificate{Certificate: der, PrivateKey: chain[0].key}
}

func server(t *testing.T, h http.Handler, cfg *tls.Config) *url.URL {
	t.Helper()
	s := httptest.NewUnstartedServer(h)
	s.TLS = cfg
	s.Config.ErrorLog = log.New(io.Discard, "", 0)
	s.StartTLS()
	t.Cleanup(s.Close)
	u, _ := url.Parse(s.URL + "/")
	return u
}

func text(rep *Report) string {
	var s []string
	for _, sec := range rep.Sections {
		for _, f := range sec.Findings {
			lv := map[maldoc.Level]string{maldoc.Info: "info", maldoc.Warn: "warn", maldoc.Bad: "bad"}[f.Level]
			msg := f.Text
			if len(f.Args) > 0 {
				msg = sprintf(f.Text, f.Args...)
			}
			s = append(s, sec.Title+": "+lv+" "+msg)
		}
	}
	return strings.Join(s, "\n")
}

func want(t *testing.T, g string, ws ...string) {
	t.Helper()
	for _, w := range ws {
		if !strings.Contains(g, w) {
			t.Errorf("no %q in\n%s", w, g)
		}
	}
}

var lo = []net.IP{net.ParseIP("127.0.0.1")}

func TestGoodSite(t *testing.T) {
	root := mkcert(t, nil, "Made Up Root", nil, nil, true, false, time.Now().Add(3650*24*time.Hour))
	inter := mkcert(t, root, "Made Up Intermediate", nil, nil, true, false, time.Now().Add(3650*24*time.Hour))
	leaf := mkcert(t, inter, "site.test", []string{"site.test"}, lo, false, false, time.Now().Add(80*24*time.Hour))
	h := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/.well-known/security.txt" {
			w.Write([]byte("Contact: mailto:security@site.test\n"))
			return
		}
		if r.URL.Path != "/" {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Strict-Transport-Security", "max-age=31536000; includeSubDomains")
		w.Header().Set("Content-Security-Policy", "default-src 'self'; script-src 'self' 'nonce-abc' 'unsafe-inline'; frame-ancestors 'none'")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Server", "nginx")
		http.SetCookie(w, &http.Cookie{Name: "sid", Value: "x", Secure: true, HttpOnly: true, SameSite: http.SameSiteLaxMode})
		w.Write([]byte("<html>hello</html>"))
	})
	u := server(t, h, &tls.Config{Certificates: []tls.Certificate{tlsCert(leaf, inter)}, MinVersion: tls.VersionTLS12})
	plain := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "https://"+r.Host+r.URL.Path, http.StatusMovedPermanently)
	}))
	defer plain.Close()
	pool := x509.NewCertPool()
	pool.AddCert(root.cert)
	rep, err := Check(context.Background(), u, Options{Roots: pool, HTTPAddr: strings.TrimPrefix(plain.URL, "http://"), Timeout: 5 * time.Second})
	if err != nil {
		t.Fatal(err)
	}
	g := text(rep)
	if strings.Contains(g, "warn ") || strings.Contains(g, "bad ") {
		t.Errorf("a careful site has warnings:\n%s", g)
	}
	want(t, g, "Certificate: info the certificate is valid for 127.0.0.1, from Made Up / Made Up Intermediate",
		"Certificate: info the certificate ends in 79 days",
		"TLS: info TLS versions accepted: TLS 1.2, TLS 1.3",
		"HTTP: info plain HTTP moves to HTTPS (301)",
		"Headers: info HSTS: browsers keep to HTTPS for 365 days",
		"Headers: info a Content-Security-Policy limits where scripts come from",
		"Files open to everyone: info security.txt tells where to report holes",
		"Files open to everyone: info neither a .git folder nor an .env file is served")
}

func TestBadSite(t *testing.T) {
	root := mkcert(t, nil, "Made Up Root", nil, nil, true, true, time.Now().Add(3650*24*time.Hour))
	leaf := mkcert(t, root, "site.test", []string{"site.test"}, lo, false, true, time.Now().Add(10*24*time.Hour))
	h := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/.git/HEAD":
			w.Write([]byte("ref: refs/heads/main\n"))
		case "/.env":
			w.Header().Set("Content-Type", "text/plain")
			w.Write([]byte("DB_HOST=db\nDB_PASSWORD=made-up\nAPI_KEY=made-up\n"))
		case "/server-status":
			w.Write([]byte("<h1>Apache Server Status for site.test</h1><dl><dt>Server Version: Apache/2.4.41</dt></dl>"))
		case "/":
			if o := r.Header.Get("Origin"); o != "" {
				w.Header().Set("Access-Control-Allow-Origin", o)
				w.Header().Set("Access-Control-Allow-Credentials", "true")
			}
			w.Header().Set("Server", "nginx/1.18.0 (Ubuntu)")
			w.Header().Set("X-Powered-By", "PHP/7.4.3")
			w.Header().Add("Set-Cookie", "PHPSESSID=abc; path=/")
			w.Write([]byte("<html>hi</html>"))
		default:
			http.NotFound(w, r)
		}
	})
	u := server(t, h, &tls.Config{Certificates: []tls.Certificate{tlsCert(leaf)}, MinVersion: tls.VersionTLS10, MaxVersion: tls.VersionTLS12,
		CipherSuites: []uint16{tls.TLS_ECDHE_RSA_WITH_AES_128_GCM_SHA256, tls.TLS_RSA_WITH_AES_128_GCM_SHA256, tls.TLS_RSA_WITH_3DES_EDE_CBC_SHA, tls.TLS_ECDHE_RSA_WITH_AES_128_CBC_SHA}})
	plain := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.Write([]byte("plain")) }))
	defer plain.Close()
	pool := x509.NewCertPool()
	pool.AddCert(root.cert)
	rep, err := Check(context.Background(), u, Options{Roots: pool, HTTPAddr: strings.TrimPrefix(plain.URL, "http://"), Timeout: 5 * time.Second})
	if err != nil {
		t.Fatal(err)
	}
	g := text(rep)
	want(t, g,
		"Certificate: warn the certificate ends in 9 days",
		"TLS: warn it still accepts TLS 1.0 or 1.1",
		"TLS: info TLS 1.3 is not offered",
		"TLS: warn it accepts 3DES, open to the Sweet32 attack: TLS_RSA_WITH_3DES_EDE_CBC_SHA",
		"TLS: info it accepts ciphers without forward secrecy (RSA key exchange, TLS_RSA_WITH_AES_128_GCM_SHA256)",
		"HTTP: warn the site is served over plain HTTP too (200), without moving to HTTPS",
		"Headers: warn no HSTS",
		"Headers: info no Content-Security-Policy",
		"Headers: warn other sites may show it in a frame",
		"Headers: info the server tells its software and version (Server: nginx/1.18.0 (Ubuntu))",
		"Headers: info the server tells its software and version (X-Powered-By: PHP/7.4.3)",
		"Headers: warn the cookie PHPSESSID is set without Secure, HttpOnly, SameSite",
		"Headers: bad any site may read its answers with the visitor's cookies",
		"Files open to everyone: bad the site's .git folder is open",
		"Files open to everyone: bad the .env file is open to everyone: it usually holds passwords and keys (3 settings",
		"Files open to everyone: warn the server's status page is open",
		"Files open to everyone: info no security.txt")
	if strings.Contains(g, "made-up") {
		t.Error("a value of .env is shown")
	}
	for _, sec := range rep.Sections {
		for _, f := range sec.Findings {
			if strings.Contains(f.Detail, "made-up") {
				t.Error("a value of .env is in the detail")
			}
		}
	}
}

func TestCertificateFaults(t *testing.T) {
	root := mkcert(t, nil, "Made Up Root", nil, nil, true, false, time.Now().Add(3650*24*time.Hour))
	inter := mkcert(t, root, "Made Up Intermediate", nil, nil, true, false, time.Now().Add(3650*24*time.Hour))
	pool := x509.NewCertPool()
	pool.AddCert(root.cert)
	ok := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {})
	cases := []struct {
		name string
		cert tls.Certificate
		want string
	}{
		{"other name", tlsCert(mkcert(t, inter, "other.test", []string{"other.test"}, nil, false, false, time.Now().Add(90*24*time.Hour)), inter), "bad the certificate is not for 127.0.0.1: it names other.test"},
		{"no intermediate", tlsCert(mkcert(t, inter, "site.test", nil, lo, false, false, time.Now().Add(90*24*time.Hour))), "bad the server sends the certificate without its intermediate (Made Up / Made Up Intermediate)"},
		{"self-signed", tlsCert(mkcert(t, nil, "self", nil, lo, false, false, time.Now().Add(90*24*time.Hour))), "bad the certificate is signed by itself"},
		{"expired", tlsCert(mkcert(t, inter, "site.test", nil, lo, false, false, time.Now().Add(-time.Minute)), inter), "bad the certificate expired on"},
	}
	for _, c := range cases {
		u := server(t, ok, &tls.Config{Certificates: []tls.Certificate{c.cert}})
		rep, err := Check(context.Background(), u, Options{Roots: pool, HTTPAddr: "127.0.0.1:1", Timeout: 3 * time.Second})
		if err != nil {
			t.Fatal(c.name, err)
		}
		if g := text(rep); !strings.Contains(g, c.want) {
			t.Errorf("%s: no %q in\n%s", c.name, c.want, g)
		}
	}
}

func TestSoft404(t *testing.T) {
	// a server that answers every path with its page tells nothing open
	h := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte("<html>A=1\nB=2\n[core] repositoryformatversion ref: refs/ Apache Server Status</html>"))
	})
	root := mkcert(t, nil, "Made Up Root", nil, nil, true, false, time.Now().Add(3650*24*time.Hour))
	leaf := mkcert(t, root, "s", nil, lo, false, false, time.Now().Add(90*24*time.Hour))
	pool := x509.NewCertPool()
	pool.AddCert(root.cert)
	u := server(t, h, &tls.Config{Certificates: []tls.Certificate{tlsCert(leaf)}})
	rep, err := Check(context.Background(), u, Options{Roots: pool, HTTPAddr: "127.0.0.1:1", Timeout: 3 * time.Second})
	if err != nil {
		t.Fatal(err)
	}
	g := text(rep)
	if strings.Contains(g, ".git folder is open") || strings.Contains(g, ".env file is open") {
		t.Error(g)
	}
	want(t, g, "HTTP: info nothing answers over plain HTTP")
}

func TestTarget(t *testing.T) {
	for in, w := range map[string]string{"site.test": "https://site.test/", "http://site.test/a?b=1": "https://site.test/a", "https://site.test:8443": "https://site.test:8443/"} {
		u, err := Target(in)
		if err != nil || u.String() != w {
			t.Errorf("%s: %v %v", in, u, err)
		}
	}
	for _, bad := range []string{"", "ftp://x", "https://"} {
		if _, err := Target(bad); err == nil {
			t.Error(bad)
		}
	}
	u, _ := Target("site.test")
	rq := Requests(u, Options{}, func(s string) string { return s })
	if len(rq) != 4+len(Paths) || !strings.Contains(rq[2], "http://site.test:80/") {
		t.Error(rq)
	}
}

func TestTexts(t *testing.T) {
	in := map[string]bool{}
	for _, s := range Texts {
		in[s] = true
	}
	fs, _ := filepath.Glob("*.go")
	n := 0
	for _, f := range fs {
		if strings.HasSuffix(f, "_test.go") {
			continue
		}
		file, err := parser.ParseFile(token.NewFileSet(), f, nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		ast.Inspect(file, func(x ast.Node) bool {
			c, ok := x.(*ast.CallExpr)
			if !ok {
				return true
			}
			sel, ok := c.Fun.(*ast.SelectorExpr)
			if !ok {
				return true
			}
			i := map[string]int{"add": 2, "section": 0}[sel.Sel.Name]
			if (sel.Sel.Name != "add" && sel.Sel.Name != "section") || len(c.Args) <= i {
				return true
			}
			lit, ok := c.Args[i].(*ast.BasicLit)
			if !ok {
				t.Errorf("%s: a text that is not written out", f)
				return true
			}
			v, _ := strconv.Unquote(lit.Value)
			n++
			if !in[v] {
				t.Errorf("%q is not in Texts", v)
			}
			return true
		})
	}
	if n < 55 {
		t.Error(n)
	}
}

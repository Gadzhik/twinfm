package osint

import (
	"context"
	"crypto/ecdsa"
	"crypto/ed25519"
	"crypto/rsa"
	"crypto/tls"
	"crypto/x509"
	"fmt"
	"net"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"
)

// The site's TLS and protective headers in more detail than "sent" or
// "missing": the versions the server accepts, its chain's weak links, and
// what the headers say. Part of the website visit, which the user asks
// for.

var tlsVersions = []struct {
	v    uint16
	name string
	old  bool
}{
	{tls.VersionTLS10, "TLS 1.0", true},
	{tls.VersionTLS11, "TLS 1.1", true},
	{tls.VersionTLS12, "TLS 1.2", false},
	{tls.VersionTLS13, "TLS 1.3", false},
}

// tlsProbeTimeout is how long each version is tried.
var tlsProbeTimeout = 8 * time.Second

// tlsLines: the connection's version and cipher, the versions the server
// accepts (one handshake each, nothing sent after it) and the chain.
func tlsLines(ctx context.Context, cs *tls.ConnectionState, addr, host string) []string {
	var out []string
	out = append(out, fmt.Sprintf("TLS: %s, %s", tls.VersionName(cs.Version), tls.CipherSuiteName(cs.CipherSuite)))
	var yes, no, old []string
	for _, v := range tlsVersions {
		d := tls.Dialer{NetDialer: &net.Dialer{Timeout: tlsProbeTimeout}, Config: &tls.Config{
			ServerName: host, MinVersion: v.v, MaxVersion: v.v, InsecureSkipVerify: true, // the chain is checked below
		}}
		c, cancel := context.WithTimeout(ctx, tlsProbeTimeout)
		conn, err := d.DialContext(c, "tcp", addr)
		cancel()
		if err != nil {
			if ctx.Err() != nil {
				return out
			}
			no = append(no, v.name)
			continue
		}
		conn.Close()
		yes = append(yes, v.name)
		if v.old {
			old = append(old, v.name)
		}
	}
	if len(yes) > 0 {
		out = append(out, "TLS versions accepted: "+strings.Join(yes, ", ")+"; refused: "+orNone(no))
	}
	if len(yes) > 0 && len(old) == len(yes) {
		out = append(out, "TLS: only retired versions: browsers refuse to open the site over HTTPS")
	}
	if len(old) > 0 {
		out = append(out, "TLS: still accepts "+strings.Join(old, " and ")+", retired in 2021 (RFC 8996): browsers no longer use them, old clients may be attacked on them")
	}
	out = append(out, chainLines(cs.PeerCertificates)...)
	return out
}

func orNone(s []string) string {
	if len(s) == 0 {
		return "none"
	}
	return strings.Join(s, ", ")
}

// chainLines lists the certificates the server sent, leaf first, with
// what is weak in each.
func chainLines(chain []*x509.Certificate) []string {
	var out []string
	now := time.Now()
	for i, c := range chain {
		role := "leaf"
		if i > 0 {
			role = "intermediate"
			if c.Subject.String() == c.Issuer.String() {
				role = "root (servers need not send it)"
			}
		}
		var weak []string
		switch k := c.PublicKey.(type) {
		case *rsa.PublicKey:
			if k.N.BitLen() < 2048 {
				weak = append(weak, fmt.Sprintf("RSA key of %d bits (2048 at least is required since 2014)", k.N.BitLen()))
			}
		case *ecdsa.PublicKey, ed25519.PublicKey:
		}
		switch c.SignatureAlgorithm {
		case x509.SHA1WithRSA, x509.ECDSAWithSHA1, x509.DSAWithSHA1, x509.MD5WithRSA, x509.MD2WithRSA:
			if role != "root (servers need not send it)" { // a root's own signature is not checked
				weak = append(weak, "signed with "+c.SignatureAlgorithm.String()+" (browsers refuse it)")
			}
		}
		if left := c.NotAfter.Sub(now); left > 0 && left < 14*24*time.Hour {
			weak = append(weak, fmt.Sprintf("expires in %d days", int(left.Hours()/24)+1))
		} else if left <= 0 {
			weak = append(weak, "expired on "+c.NotAfter.Format("2006-01-02"))
		}
		s := fmt.Sprintf("Chain %d (%s): %s, by %s, %s, until %s", i+1, role, certName(c.Subject.CommonName, c.Subject.Organization), certName(c.Issuer.CommonName, c.Issuer.Organization), keyName(c), c.NotAfter.Format("2006-01-02"))
		if len(weak) > 0 {
			s += "; WEAK: " + strings.Join(weak, "; ")
		}
		out = append(out, s)
	}
	return out
}

func certName(cn string, org []string) string {
	switch {
	case cn != "":
		return cn
	case len(org) > 0:
		return org[0]
	}
	return "(no name)"
}

func keyName(c *x509.Certificate) string {
	switch k := c.PublicKey.(type) {
	case *rsa.PublicKey:
		return fmt.Sprintf("RSA %d", k.N.BitLen())
	case *ecdsa.PublicKey:
		return "ECDSA " + k.Curve.Params().Name
	case ed25519.PublicKey:
		return "Ed25519"
	}
	return c.PublicKeyAlgorithm.String()
}

// headerLines says what the protective headers and cookies of an answer
// over HTTPS set, and what is weak in them.
func headerLines(h http.Header, https bool) []string {
	var out []string
	if v := h.Get("Strict-Transport-Security"); v != "" && https {
		age := -1
		var flags []string
		for _, p := range strings.Split(v, ";") {
			p = strings.TrimSpace(p)
			if a, ok := strings.CutPrefix(strings.ToLower(p), "max-age="); ok {
				age, _ = strconv.Atoi(strings.Trim(a, `"`))
			} else if p != "" {
				flags = append(flags, p)
			}
		}
		s := "HSTS: browsers keep to HTTPS for " + ageName(age)
		if len(flags) > 0 {
			s += " (" + strings.Join(flags, ", ") + ")"
		}
		switch {
		case age == 0:
			s += "; WEAK: max-age=0 turns HSTS off"
		case age > 0 && age < 180*24*3600:
			s += "; WEAK: less than six months"
		}
		out = append(out, s)
	}
	if v := h.Get("Content-Security-Policy"); v != "" {
		var weak []string
		dirs := map[string][]string{}
		for _, d := range strings.Split(strings.ToLower(v), ";") {
			if f := strings.Fields(d); len(f) > 0 {
				dirs[f[0]] = f[1:]
			}
		}
		// scripts follow script-src, or default-src without it
		name, src := "script-src", dirs["script-src"]
		if _, ok := dirs["script-src"]; !ok {
			name, src = "default-src", dirs["default-src"]
		}
		for _, w := range []string{"'unsafe-inline'", "'unsafe-eval'"} {
			// a nonce or a hash makes browsers ignore 'unsafe-inline'
			if slices.Contains(src, w) && !(w == "'unsafe-inline'" && slices.ContainsFunc(src, func(s string) bool {
				return strings.HasPrefix(s, "'nonce-") || strings.HasPrefix(s, "'sha256-") || strings.HasPrefix(s, "'sha384-") || strings.HasPrefix(s, "'sha512-") || s == "'strict-dynamic'"
			})) {
				weak = append(weak, name+" "+w+" lets injected scripts run")
			}
		}
		if slices.Contains(src, "*") {
			weak = append(weak, name+" * allows scripts from anywhere")
		}
		s := "CSP: " + trimTo(v, 200)
		if len(weak) > 0 {
			s += "; WEAK: " + strings.Join(weak, "; ")
		}
		out = append(out, s)
	} else if v := h.Get("Content-Security-Policy-Report-Only"); v != "" {
		out = append(out, "CSP: only reports, enforces nothing (Content-Security-Policy-Report-Only)")
	}
	frames := h.Get("X-Frame-Options") != "" || strings.Contains(strings.ToLower(h.Get("Content-Security-Policy")), "frame-ancestors")
	if !frames {
		out = append(out, "Framing: not forbidden (no X-Frame-Options, no CSP frame-ancestors): other sites can show it in a frame, which clickjacking needs")
	}
	for _, c := range h.Values("Set-Cookie") {
		name, rest, _ := strings.Cut(c, "=")
		low := strings.ToLower(rest)
		var miss []string
		if https && !strings.Contains(low, "secure") {
			miss = append(miss, "Secure")
		}
		if !strings.Contains(low, "httponly") {
			miss = append(miss, "HttpOnly")
		}
		if !strings.Contains(low, "samesite") {
			miss = append(miss, "SameSite")
		}
		if len(miss) > 0 {
			out = append(out, fmt.Sprintf("Cookie %s: without %s", trimTo(strings.TrimSpace(name), 40), strings.Join(miss, ", ")))
		}
	}
	return out
}

func ageName(s int) string {
	switch {
	case s < 0:
		return "an unreadable time"
	case s >= 365*24*3600:
		return fmt.Sprintf("%.1f years", float64(s)/(365*24*3600))
	case s >= 24*3600:
		return fmt.Sprintf("%d days", s/(24*3600))
	}
	return fmt.Sprintf("%d seconds", s)
}

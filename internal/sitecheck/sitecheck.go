// Package sitecheck checks a website its owner runs: the certificate,
// the TLS versions and ciphers it accepts, the move from HTTP to HTTPS,
// the protective headers, cookies and CORS, and files that should never
// be served (a .git folder, an .env file, the server's status page).
// Every request it makes is listed in Requests, to be shown before it
// runs; it reads, it never sends data or tries passwords.
package sitecheck

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"

	"twinfm/internal/maldoc"
)

// Section of a report.
type Section struct {
	Title    string // one of Texts
	Findings []maldoc.Finding
}

// Report of a site.
type Report struct {
	URL      string
	Host     string
	Sections []*Section
}

func (r *Report) section(title string) *Section {
	for _, s := range r.Sections {
		if s.Title == title {
			return s
		}
	}
	s := &Section{Title: title}
	r.Sections = append(r.Sections, s)
	return s
}

func (s *Section) add(l maldoc.Level, detail, text string, args ...any) {
	s.Findings = append(s.Findings, maldoc.Finding{Level: l, Text: text, Args: args, Detail: detail})
}

// Options for tests: other roots, the plain HTTP address.
type Options struct {
	Roots    *x509.CertPool // nil: the system's
	HTTPAddr string         // "": the host on port 80
	Timeout  time.Duration
}

// Paths asked for besides the start page; each is told only when its
// answer shows what it is, not for any page a server gives for all.
var Paths = []string{"/.git/HEAD", "/.git/config", "/.env", "/server-status", "/.well-known/security.txt"}

// Target reads what the user typed: a host or an https address.
func Target(s string) (*url.URL, error) {
	s = strings.TrimSpace(s)
	if s == "" {
		return nil, errors.New("no site given")
	}
	if !strings.Contains(s, "://") {
		s = "https://" + s
	}
	u, err := url.Parse(s)
	if err != nil || u.Hostname() == "" {
		return nil, fmt.Errorf("not a site address: %s", s)
	}
	if u.Scheme == "http" {
		u.Scheme = "https"
	}
	if u.Scheme != "https" {
		return nil, fmt.Errorf("not a site address: %s", s)
	}
	if u.Path == "" {
		u.Path = "/"
	}
	u.RawQuery, u.Fragment = "", ""
	return u, nil
}

// Requests lists what Check will do, for asking first; tr translates
// its words.
func Requests(u *url.URL, o Options, tr func(string) string) []string {
	httpAddr := o.HTTPAddr
	if httpAddr == "" {
		httpAddr = u.Hostname() + ":80"
	}
	out := []string{
		fmt.Sprintf(tr("TLS handshakes with %s, one for each TLS version and group of old ciphers: %d"), hostPort(u), len(versions)+len(weakSuites)+1),
		"GET " + u.String(),
		"GET http://" + httpAddr + u.Path + "  " + tr("(does it move to HTTPS?)"),
		"GET " + u.String() + "  Origin: " + probeOrigin + "  " + tr("(CORS)"),
	}
	for _, p := range Paths {
		out = append(out, "GET "+u.Scheme+"://"+u.Host+p)
	}
	return out
}

func hostPort(u *url.URL) string {
	if u.Port() != "" {
		return u.Host
	}
	return net.JoinHostPort(u.Hostname(), "443")
}

// Check runs the checks.
func Check(ctx context.Context, u *url.URL, o Options) (*Report, error) {
	if o.Timeout == 0 {
		o.Timeout = 10 * time.Second
	}
	r := &Report{URL: u.String(), Host: u.Hostname()}
	addr := hostPort(u)
	if _, err := r.certificate(ctx, addr, u.Hostname(), o); err != nil {
		return nil, err
	}
	r.tlsVersions(ctx, addr, u.Hostname(), o)
	client := &http.Client{
		Timeout: o.Timeout,
		Transport: &http.Transport{
			TLSClientConfig: &tls.Config{RootCAs: o.Roots, ServerName: u.Hostname()},
			Proxy:           nil,
		},
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	resp, _, err := get(ctx, client, u.String(), nil)
	if err != nil {
		// the certificate does not hold: the rest is read without trusting it
		client.Transport.(*http.Transport).TLSClientConfig.InsecureSkipVerify = true
		resp, _, err = get(ctx, client, u.String(), nil)
		if err != nil {
			r.section("HTTPS").add(maldoc.Bad, err.Error(), "the page could not be read over HTTPS")
			return r, nil
		}
	}
	r.headers(resp)
	r.plainHTTP(ctx, u, o)
	r.cors(ctx, client, u)
	r.files(ctx, client, u)
	return r, nil
}

func get(ctx context.Context, c *http.Client, u string, hdr map[string]string) (*http.Response, []byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return nil, nil, err
	}
	req.Header.Set("User-Agent", "TwinFM site check")
	for k, v := range hdr {
		req.Header.Set(k, v)
	}
	resp, err := c.Do(req)
	if err != nil {
		return nil, nil, err
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(io.LimitReader(resp.Body, 256<<10))
	return resp, b, nil
}

package osint

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"html"
	"io"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"syscall"
	"time"
)

// More public services without a key, replaced by tests.
var (
	RIPEStatBase = "https://stat.ripe.net"
	WaybackBase  = "https://web.archive.org"
	// siteURL is where a domain's site is asked (tests point it at a
	// local server)
	siteURL = func(domain, scheme string) string { return scheme + "://" + domain }
	// siteClient visits sites: a certificate that does not check out is
	// still read and reported, not refused
	siteClient = &http.Client{
		Timeout: 20 * time.Second,
		Transport: logTransport{&http.Transport{
			// a site that speaks only old TLS is still read (and said to)
			TLSClientConfig: &tls.Config{InsecureSkipVerify: true, MinVersion: tls.VersionTLS10},
			Proxy:           http.ProxyFromEnvironment,
		}},
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
)

func ripe(ctx context.Context, call, resource string, v any) error {
	u := fmt.Sprintf("%s/data/%s/data.json?resource=%s&sourceapp=twinfm", RIPEStatBase, call, url.QueryEscape(resource))
	var env struct {
		Status string `json:"status"`
		Data   any    `json:"data"`
	}
	env.Data = v
	if err := getJSON(ctx, u, &env); err != nil {
		return err
	}
	if env.Status != "ok" {
		return fmt.Errorf("RIPEstat: %s", env.Status)
	}
	return nil
}

// networkSection is an IP's network: its AS and holder, prefix, abuse
// contact and the country (and city) of the geolocation database.
func networkSection(ctx context.Context, ip string) Section {
	sec := Section{Title: "Network (RIPEstat)", Source: "stat.ripe.net: routing data of the regional registries, MaxMind GeoLite for the place"}
	var ni struct {
		ASNs   []string `json:"asns"`
		Prefix string   `json:"prefix"`
	}
	if err := ripe(ctx, "network-info", ip, &ni); err != nil {
		sec.Err = err.Error()
		return sec
	}
	add := func(f string, a ...any) { sec.Lines = append(sec.Lines, fmt.Sprintf(f, a...)) }
	if ni.Prefix == "" && len(ni.ASNs) == 0 {
		add("not announced on the internet (a private, reserved or unused address)")
		return sec
	}
	add("Prefix: %s", ni.Prefix)
	for _, as := range ni.ASNs {
		var ov struct {
			Holder string `json:"holder"`
		}
		if ripe(ctx, "as-overview", "AS"+as, &ov) == nil && ov.Holder != "" {
			add("AS%s: %s", as, ov.Holder)
		} else {
			add("AS%s", as)
		}
	}
	var ab struct {
		Contacts []string `json:"abuse_contacts"`
		RIR      string   `json:"authoritative_rir"`
	}
	if ripe(ctx, "abuse-contact-finder", ip, &ab) == nil {
		if len(ab.Contacts) > 0 {
			add("Abuse contact (for reports of attacks, spam): %s", strings.Join(ab.Contacts, ", "))
		}
		if ab.RIR != "" {
			add("Registry: %s", strings.ToUpper(ab.RIR))
		}
	}
	var geo struct {
		Located []struct {
			Locations []struct {
				Country string  `json:"country"`
				City    string  `json:"city"`
				Covered float64 `json:"covered_percentage"`
			} `json:"locations"`
		} `json:"located_resources"`
	}
	if ripe(ctx, "maxmind-geo-lite", ip, &geo) == nil {
		for _, r := range geo.Located {
			for _, l := range r.Locations {
				if l.Country == "" || l.Country == "?" {
					add("Place: not in the geolocation database (often an anycast address, served from many places)")
					continue
				}
				place := regionName(l.Country)
				if l.City != "" {
					place = l.City + ", " + place
				}
				add("Place by the geolocation database: %s (a database guess: often the company's seat, not where the server or the person is)", place)
			}
		}
	}
	return sec
}

// hostingSection is the network of a domain's first address: where the
// site is hosted.
func hostingSection(ctx context.Context, d string) Section {
	at := time.Now()
	ips, err := resolver.LookupIPAddr(ctx, d)
	noteDNS(ctx, "A/AAAA", d, at, ipStrings(ips), err)
	if err != nil || len(ips) == 0 {
		return Section{Title: HostingTitle, Err: "the domain has no address"}
	}
	ip := FirstAddress(ipStrings(ips))
	sec := networkSection(ctx, ip)
	sec.Title = HostingPrefix + ip
	return sec
}

// HostingTitle is a domain's hosting section, HostingPrefix and the
// address it is about its title when the domain has one.
const (
	HostingTitle  = "Hosting"
	HostingPrefix = HostingTitle + " of "
)

// FirstAddress is the address of a domain to look into: an IPv4 one first
// (the services know them best), the lowest of them. Not the first the
// resolver gives: that one changes from one look-up to the next for a
// domain with several, and the report with it.
func FirstAddress(ips []string) string {
	best, bestIP := "", net.IP(nil)
	for _, s := range ips {
		ip := net.ParseIP(s)
		if ip == nil {
			continue
		}
		if bestIP == nil || less(ip, bestIP) {
			best, bestIP = s, ip
		}
	}
	return best
}

func less(a, b net.IP) bool {
	a4, b4 := a.To4(), b.To4()
	if (a4 == nil) != (b4 == nil) {
		return a4 != nil
	}
	if a4 != nil {
		return bytes.Compare(a4, b4) < 0
	}
	return bytes.Compare(a.To16(), b.To16()) < 0
}

// waybackSection is when the Internet Archive first and last saved the
// site.
func waybackSection(ctx context.Context, d string) Section {
	sec := Section{Title: "Internet Archive", Source: "web.archive.org (Wayback Machine)"}
	get := func(limit string) (string, error) {
		var rows [][]string
		u := fmt.Sprintf("%s/cdx/search/cdx?url=%s&output=json&limit=%s&fl=timestamp,statuscode", WaybackBase, url.QueryEscape(d), limit)
		if err := getJSON(ctx, u, &rows); err != nil {
			return "", err
		}
		if len(rows) < 2 || len(rows[1]) == 0 {
			return "", nil
		}
		t, err := time.Parse("20060102150405", rows[1][0])
		if err != nil {
			return "", err
		}
		return t.Format("2006-01-02"), nil
	}
	first, err := get("1")
	if err != nil {
		sec.Err = err.Error()
		return sec
	}
	if first == "" {
		sec.Lines = []string{"never saved"}
		return sec
	}
	sec.Lines = append(sec.Lines, "First saved: "+first)
	if last, err := get("-1"); err == nil && last != "" {
		sec.Lines = append(sec.Lines, "Last saved: "+last)
	}
	return sec
}

var (
	titleRe     = regexp.MustCompile(`(?is)<title[^>]*>(.*?)</title>`)
	generatorRe = regexp.MustCompile(`(?is)<meta[^>]+name=["']generator["'][^>]+content=["']([^"']+)`)
)

// securityHeaders are the headers a site sends to protect its visitors.
var securityHeaders = []string{"Strict-Transport-Security", "Content-Security-Policy", "X-Frame-Options", "X-Content-Type-Options", "Referrer-Policy", "Permissions-Policy"}

// connDropped tells a connection reset or closed by the other side.
func connDropped(err error) bool {
	const wsaConnReset = syscall.Errno(10054) // Windows' own number for it
	return errors.Is(err, syscall.ECONNRESET) || errors.Is(err, wsaConnReset) ||
		errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF)
}

// websiteSection visits the site as a browser does: where it redirects,
// what answers, its title and software, the protective headers, the
// certificate, robots.txt and security.txt. Unlike the other lookups it
// connects to the site itself.
func websiteSection(ctx context.Context, d string) Section {
	sec := Section{Title: "Website", Source: "visited directly, as a browser would (the site sees this computer's address)"}
	add := func(f string, a ...any) { sec.Lines = append(sec.Lines, fmt.Sprintf(f, a...)) }
	get := func(u string) (*http.Response, []byte, error) {
		req, err := http.NewRequestWithContext(ctx, "GET", u, nil)
		if err != nil {
			return nil, nil, err
		}
		req.Header.Set("User-Agent", UserAgent)
		resp, err := siteClient.Do(req)
		if err != nil && connDropped(err) && ctx.Err() == nil {
			// a connection dropped once (a busy server, a flaky network):
			// tried again before the report says the site cannot be reached
			time.Sleep(time.Second)
			if req, err = http.NewRequestWithContext(ctx, "GET", u, nil); err != nil {
				return nil, nil, err
			}
			req.Header.Set("User-Agent", UserAgent)
			resp, err = siteClient.Do(req)
		}
		if err != nil {
			return nil, nil, err
		}
		defer resp.Body.Close()
		b, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
		return resp, b, nil
	}
	start := siteURL(d, "https")
	u := start
	var resp *http.Response
	var body []byte
	var chain []string
	for i := 0; i < 10; i++ {
		r, b, err := get(u)
		if err != nil {
			if i == 0 && u == start { // no HTTPS: try HTTP
				u = siteURL(d, "http")
				chain = append(chain, "HTTPS: "+shortErr(err))
				continue
			}
			sec.Err = shortErr(err)
			sec.Lines = chain
			return sec
		}
		resp, body = r, b
		if r.StatusCode < 300 || r.StatusCode >= 400 || r.Header.Get("Location") == "" {
			break
		}
		next, err := url.Parse(r.Header.Get("Location"))
		if err != nil {
			break
		}
		from := u
		u = r.Request.URL.ResolveReference(next).String()
		chain = append(chain, fmt.Sprintf("%s → %d → %s", from, r.StatusCode, u))
	}
	if resp == nil {
		sec.Err = "no answer"
		return sec
	}
	for _, c := range chain {
		add("Redirect: %s", c)
	}
	add("Answer: %s from %s", resp.Status, u)
	if m := titleRe.FindSubmatch(body); m != nil {
		if t := strings.Join(strings.Fields(html.UnescapeString(string(m[1]))), " "); t != "" {
			add("Title: %s", trimTo(t, 150))
		}
	}
	for _, h := range []string{"Server", "X-Powered-By", "X-Generator", "Via"} {
		if v := resp.Header.Get(h); v != "" {
			add("%s: %s", h, trimTo(v, 120))
		}
	}
	if m := generatorRe.FindSubmatch(body); m != nil {
		add("Made with (meta generator): %s", trimTo(string(m[1]), 120))
	}
	if ids := TrackingIDs(body); len(ids) > 0 {
		var ps []string
		for _, id := range ids {
			ps = append(ps, fmt.Sprintf("[%s](%s)", EscapeMarkdown(id), TrackingSearch(id)))
		}
		add("Tracking ids: %s", strings.Join(ids, ", "))
		sec.Markup = append(sec.Markup, "Tracking ids on PublicWWW (other sites with the same): "+strings.Join(ps, ", "))
	}
	var have, miss []string
	for _, h := range securityHeaders {
		if resp.Header.Get(h) != "" {
			have = append(have, h)
		} else {
			miss = append(miss, h)
		}
	}
	if len(have) > 0 {
		add("Protective headers sent: %s", strings.Join(have, ", "))
	}
	if len(miss) > 0 {
		add("Protective headers missing: %s", strings.Join(miss, ", "))
	}
	sec.Lines = append(sec.Lines, headerLines(resp.Header, resp.TLS != nil)...)
	if resp.TLS != nil && len(resp.TLS.PeerCertificates) > 0 {
		sec.Lines = append(sec.Lines, certLines(resp.TLS.PeerCertificates[0], resp.TLS.PeerCertificates, hostOf(u))...)
		if pu, err := url.Parse(u); err == nil {
			port := pu.Port()
			if port == "" {
				port = "443"
			}
			sec.Lines = append(sec.Lines, tlsLines(ctx, resp.TLS, net.JoinHostPort(pu.Hostname(), port), pu.Hostname())...)
		}
		// plain HTTP: does it send the visitor to HTTPS?
		if r, _, err := get(siteURL(d, "http")); err == nil {
			if loc := r.Header.Get("Location"); r.StatusCode >= 300 && r.StatusCode < 400 && strings.HasPrefix(strings.ToLower(loc), "https://") {
				add("HTTP: sends visitors to HTTPS (%d)", r.StatusCode)
			} else {
				add("HTTP: answers %s without sending the visitor to HTTPS", r.Status)
			}
		}
	}
	if pageURL, err := url.Parse(u); err == nil {
		fu := FaviconURL(body, pageURL)
		if r, b, err := get(fu); err == nil && r.StatusCode == 200 && len(b) > 0 && !strings.Contains(strings.ToLower(r.Header.Get("Content-Type")), "html") {
			add("Favicon: %s", fu)
			sec.Markup = append(sec.Markup, "Favicon: "+FaviconSearches(b))
		}
	}
	base, _ := url.Parse(u)
	base.Path, base.RawQuery, base.Fragment = "", "", ""
	if r, b, err := get(base.String() + "/robots.txt"); err == nil && r.StatusCode == 200 && !strings.Contains(strings.ToLower(r.Header.Get("Content-Type")), "html") {
		var dis []string
		for _, l := range strings.Split(string(b), "\n") {
			if p, ok := strings.CutPrefix(strings.TrimSpace(l), "Disallow:"); ok && strings.TrimSpace(p) != "" {
				dis = append(dis, strings.TrimSpace(p))
			}
		}
		line := fmt.Sprintf("robots.txt: %d closed paths", len(dis))
		if len(dis) > 0 {
			if len(dis) > 15 {
				dis = append(dis[:15], "…")
			}
			line += ": " + strings.Join(dis, " ")
		}
		add("%s", line)
	} else {
		add("robots.txt: none")
	}
	if r, b, err := get(base.String() + "/.well-known/security.txt"); err == nil && r.StatusCode == 200 && !strings.Contains(strings.ToLower(r.Header.Get("Content-Type")), "html") {
		var contacts []string
		for _, l := range strings.Split(string(b), "\n") {
			if c, ok := strings.CutPrefix(strings.TrimSpace(l), "Contact:"); ok {
				contacts = append(contacts, strings.TrimSpace(c))
			}
		}
		add("security.txt (where to report a vulnerability): %s", strings.Join(contacts, ", "))
	} else {
		add("security.txt: none")
	}
	return sec
}

func certLines(c *x509.Certificate, chain []*x509.Certificate, host string) []string {
	var out []string
	issuer := c.Issuer.CommonName
	if len(c.Issuer.Organization) > 0 {
		issuer = c.Issuer.Organization[0] + " (" + c.Issuer.CommonName + ")"
	}
	out = append(out, fmt.Sprintf("Certificate: for %s, issued by %s, valid %s to %s", c.Subject.CommonName, issuer, c.NotBefore.Format("2006-01-02"), c.NotAfter.Format("2006-01-02")))
	if time.Now().After(c.NotAfter) {
		out = append(out, "Certificate: EXPIRED")
	}
	inter := x509.NewCertPool()
	for _, x := range chain[1:] {
		inter.AddCert(x)
	}
	if _, err := c.Verify(x509.VerifyOptions{DNSName: host, Intermediates: inter}); err != nil {
		out = append(out, "Certificate: does NOT check out for "+host+" ("+shortErr(err)+")")
	}
	if n := len(c.DNSNames); n > 1 {
		names := c.DNSNames
		if n > 12 {
			names = append(names[:12:12], fmt.Sprintf("… %d in all", n))
		}
		out = append(out, "Certificate names: "+strings.Join(names, ", "))
	}
	return out
}

func hostOf(u string) string {
	if p, err := url.Parse(u); err == nil {
		return p.Hostname()
	}
	return ""
}

// Website visits a domain's site (see websiteSection): only when the
// user asks, as the site sees who visits.
func Website(ctx context.Context, d string) Section { return websiteSection(ctx, d) }

func shortErr(err error) string {
	s := err.Error()
	if i := strings.LastIndex(s, ": "); i >= 0 && len(s) > 120 {
		s = s[i+2:]
	}
	return trimTo(s, 160)
}

func trimTo(s string, n int) string {
	if r := []rune(s); len(r) > n {
		return string(r[:n]) + "…"
	}
	return s
}

// SiteForTests points visits at a test server; the returned function
// puts it back.
func SiteForTests(f func(domain, scheme string) string) func() {
	old := siteURL
	siteURL = f
	return func() { siteURL = old }
}

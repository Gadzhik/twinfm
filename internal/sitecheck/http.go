package sitecheck

import (
	"context"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"twinfm/internal/maldoc"
)

func (r *Report) headers(resp *http.Response) {
	s := r.section("Headers")
	h := resp.Header
	if v := h.Get("Strict-Transport-Security"); v == "" {
		s.add(maldoc.Warn, "", "no HSTS (Strict-Transport-Security): a first visit typed without https:// can be turned aside on the way; add max-age=31536000")
	} else {
		age := -1
		for _, p := range strings.Split(v, ";") {
			if a, ok := strings.CutPrefix(strings.ToLower(strings.TrimSpace(p)), "max-age="); ok {
				age, _ = strconv.Atoi(strings.Trim(a, `"`))
			}
		}
		switch {
		case age == 0:
			s.add(maldoc.Warn, v, "HSTS is turned off (max-age=0)")
		case age > 0 && age < 180*24*3600:
			s.add(maldoc.Warn, v, "HSTS holds for less than six months (%d days): a year is usual", age/86400)
		case age < 0:
			s.add(maldoc.Warn, v, "HSTS has no readable max-age: %s", v)
		default:
			s.add(maldoc.Info, v, "HSTS: browsers keep to HTTPS for %d days", age/86400)
		}
	}
	csp := h.Get("Content-Security-Policy")
	switch {
	case csp != "":
		dirs := map[string][]string{}
		for _, d := range strings.Split(strings.ToLower(csp), ";") {
			if f := strings.Fields(d); len(f) > 0 {
				dirs[f[0]] = f[1:]
			}
		}
		name, src := "script-src", dirs["script-src"]
		if _, ok := dirs["script-src"]; !ok {
			name, src = "default-src", dirs["default-src"]
		}
		strict := slices.ContainsFunc(src, func(x string) bool {
			return strings.HasPrefix(x, "'nonce-") || strings.HasPrefix(x, "'sha256-") || strings.HasPrefix(x, "'sha384-") || strings.HasPrefix(x, "'sha512-") || x == "'strict-dynamic'"
		})
		weak := false
		if slices.Contains(src, "'unsafe-inline'") && !strict {
			s.add(maldoc.Warn, csp, "the CSP lets scripts written into the page run (%s 'unsafe-inline'), which is what injected scripts are", name)
			weak = true
		}
		if slices.Contains(src, "'unsafe-eval'") {
			s.add(maldoc.Info, csp, "the CSP allows eval (%s 'unsafe-eval')", name)
		}
		if slices.Contains(src, "*") || slices.Contains(src, "https:") || slices.Contains(src, "http:") {
			s.add(maldoc.Warn, csp, "the CSP lets scripts come from any site (%s)", name)
			weak = true
		}
		if src == nil {
			s.add(maldoc.Info, csp, "the CSP does not limit scripts (no script-src or default-src)")
		} else if !weak {
			s.add(maldoc.Info, csp, "a Content-Security-Policy limits where scripts come from")
		}
	case h.Get("Content-Security-Policy-Report-Only") != "":
		s.add(maldoc.Info, h.Get("Content-Security-Policy-Report-Only"), "the CSP only reports and enforces nothing (Report-Only)")
	default:
		s.add(maldoc.Info, "", "no Content-Security-Policy: a script injected into a page runs as the site's own")
	}
	if h.Get("X-Frame-Options") == "" && !strings.Contains(strings.ToLower(csp), "frame-ancestors") {
		s.add(maldoc.Warn, "", "other sites may show it in a frame (no X-Frame-Options, no CSP frame-ancestors), which clickjacking needs")
	}
	if !strings.EqualFold(strings.TrimSpace(h.Get("X-Content-Type-Options")), "nosniff") {
		s.add(maldoc.Info, "", "no X-Content-Type-Options: nosniff — browsers may guess a file's type and run an upload as a script")
	}
	ver := regexp.MustCompile(`\d+\.\d+`)
	for _, k := range []string{"Server", "X-Powered-By", "X-AspNet-Version", "X-AspNetMvc-Version"} {
		if v := h.Get(k); v != "" && (k != "Server" || ver.MatchString(v)) {
			s.add(maldoc.Info, k+": "+v, "the server tells its software and version (%s: %s): it helps to pick known holes", k, v)
		}
	}
	for _, c := range resp.Cookies() {
		var miss []string
		if !c.Secure {
			miss = append(miss, "Secure")
		}
		if !c.HttpOnly {
			miss = append(miss, "HttpOnly")
		}
		if c.SameSite == 0 || c.SameSite == http.SameSiteDefaultMode { // 0: not given
			miss = append(miss, "SameSite")
		}
		if len(miss) == 0 {
			continue
		}
		l := maldoc.Info
		if !c.Secure {
			l = maldoc.Warn
		}
		s.add(l, "", "the cookie %s is set without %s", c.Name, strings.Join(miss, ", "))
	}
}

func (r *Report) plainHTTP(ctx context.Context, u *url.URL, o Options) {
	s := r.section("HTTP")
	addr := o.HTTPAddr
	if addr == "" {
		addr = u.Hostname() + ":80"
	}
	c := &http.Client{Timeout: o.Timeout, Transport: &http.Transport{Proxy: nil}, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://"+addr+u.Path, nil)
	if err != nil {
		return
	}
	req.Host = u.Hostname()
	req.Header.Set("User-Agent", "TwinFM site check")
	resp, err := c.Do(req)
	if err != nil {
		s.add(maldoc.Info, err.Error(), "nothing answers over plain HTTP (port 80): a visitor who types the name without https:// gets no page")
		return
	}
	resp.Body.Close()
	loc := resp.Header.Get("Location")
	switch {
	case resp.StatusCode >= 300 && resp.StatusCode < 400 && strings.HasPrefix(strings.ToLower(loc), "https://"):
		if resp.StatusCode == 301 || resp.StatusCode == 308 {
			s.add(maldoc.Info, loc, "plain HTTP moves to HTTPS (%d)", resp.StatusCode)
		} else {
			s.add(maldoc.Info, loc, "plain HTTP moves to HTTPS, but as a temporary move (%d): 301 lets browsers remember it", resp.StatusCode)
		}
	case resp.StatusCode >= 300 && resp.StatusCode < 400:
		s.add(maldoc.Warn, loc, "plain HTTP moves to %s, not to HTTPS", loc)
	default:
		s.add(maldoc.Warn, "", "the site is served over plain HTTP too (%d), without moving to HTTPS", resp.StatusCode)
	}
}

const probeOrigin = "https://example.invalid"

func (r *Report) cors(ctx context.Context, c *http.Client, u *url.URL) {
	s := r.section("Headers")
	resp, _, err := get(ctx, c, u.String(), map[string]string{"Origin": probeOrigin})
	if err != nil {
		return
	}
	ao := resp.Header.Get("Access-Control-Allow-Origin")
	cred := strings.EqualFold(resp.Header.Get("Access-Control-Allow-Credentials"), "true")
	switch {
	case ao == probeOrigin && cred:
		s.add(maldoc.Bad, "Access-Control-Allow-Origin: "+ao+"\nAccess-Control-Allow-Credentials: true", "any site may read its answers with the visitor's cookies: it repeats any Origin it is sent and allows credentials")
	case ao == probeOrigin:
		s.add(maldoc.Warn, "Access-Control-Allow-Origin: "+ao, "any site may read its answers: it repeats any Origin it is sent")
	case ao == "*":
		s.add(maldoc.Info, "Access-Control-Allow-Origin: *", "any site may read its answers (Access-Control-Allow-Origin: *): fine for public data, not for anything behind a login")
	}
}

var (
	gitHead = regexp.MustCompile(`^(ref: refs/|[0-9a-f]{40}\s*$)`)
	envLine = regexp.MustCompile(`(?m)^([A-Z][A-Z0-9_]*)=`)
)

func (r *Report) files(ctx context.Context, c *http.Client, u *url.URL) {
	s := r.section("Files open to everyone")
	base := u.Scheme + "://" + u.Host
	got := func(p string) (*http.Response, string, bool) {
		resp, b, err := get(ctx, c, base+p, nil)
		if err != nil || resp.StatusCode != 200 {
			return nil, "", false
		}
		// a page, as servers give for any path, is not the file
		if strings.Contains(strings.ToLower(resp.Header.Get("Content-Type")), "html") || strings.HasPrefix(strings.TrimSpace(strings.ToLower(string(b))), "<") {
			return nil, "", false
		}
		return resp, string(b), true
	}
	gitOpen := false
	if _, b, ok := got("/.git/HEAD"); ok && gitHead.MatchString(b) {
		gitOpen = true
	}
	if _, b, ok := got("/.git/config"); ok && strings.Contains(b, "[core]") && strings.Contains(b, "repositoryformatversion") {
		gitOpen = true
	}
	if gitOpen {
		s.add(maldoc.Bad, base+"/.git/", "the site's .git folder is open: its whole history (the sources, and any password ever written in them) can be downloaded; forbid /.git in the server")
	}
	if _, b, ok := got("/.env"); ok {
		if ns := envLine.FindAllStringSubmatch(b, 50); len(ns) >= 2 {
			var names []string
			for _, n := range ns {
				names = append(names, n[1])
			}
			s.add(maldoc.Bad, strings.Join(names, ", "), "the .env file is open to everyone: it usually holds passwords and keys (%d settings; their values are not shown here). Change them, and forbid the file in the server", len(ns))
		}
	}
	if b, ok := status(ctx, c, base); ok {
		_ = b
		s.add(maldoc.Warn, base+"/server-status", "the server's status page is open: it shows who asks for what, right now")
	}
	if _, b, ok := got("/.well-known/security.txt"); ok && strings.Contains(strings.ToLower(b), "contact:") {
		s.add(maldoc.Info, "", "security.txt tells where to report holes")
	} else {
		s.add(maldoc.Info, "", "no security.txt (RFC 9116): someone who finds a hole does not know whom to tell")
	}
	if !gitOpen && !strings.Contains(fmtFindings(s), ".env") {
		s.add(maldoc.Info, "", "neither a .git folder nor an .env file is served")
	}
}

// status: Apache's status page is HTML, so it is read apart.
func status(ctx context.Context, c *http.Client, base string) (string, bool) {
	resp, b, err := get(ctx, c, base+"/server-status", nil)
	if err != nil || resp.StatusCode != 200 {
		return "", false
	}
	s := string(b)
	return s, strings.Contains(s, "Apache Server Status") && strings.Contains(s, "Server Version:")
}

func fmtFindings(s *Section) string {
	var b strings.Builder
	for _, f := range s.Findings {
		b.WriteString(f.Text)
	}
	return b.String()
}

package osint

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/netip"
	"net/url"
	"regexp"
	"strings"
	"time"
	"unicode"

	"golang.org/x/net/idna"
	"golang.org/x/net/publicsuffix"
)

// KindURL is a link with a path, a query or a link shortener's host: what
// it points at, not only its domain.
const KindURL Kind = "url"

// shorteners are link shorteners: the link says nothing of where it goes.
var shorteners = map[string]bool{"bit.ly": true, "t.co": true, "tinyurl.com": true, "goo.gl": true, "ow.ly": true, "is.gd": true,
	"cutt.ly": true, "clck.ru": true, "rebrand.ly": true, "s.id": true, "tiny.cc": true, "rb.gy": true, "shorturl.at": true,
	"vk.cc": true, "buff.ly": true, "lnkd.in": true, "t.ly": true, "bitly.com": true, "qr.ae": true, "surl.li": true}

// detectURL takes "https://host/path?query" (or a shortener's link) as a
// URL; a bare "https://host/" stays a domain.
func detectURL(s string) (string, bool) {
	if !strings.HasPrefix(strings.ToLower(s), "http://") && !strings.HasPrefix(strings.ToLower(s), "https://") {
		return "", false
	}
	u, err := url.Parse(s)
	if err != nil || u.Host == "" {
		return "", false
	}
	host := strings.ToLower(u.Hostname())
	if (u.Path == "" || u.Path == "/") && u.RawQuery == "" && u.User == nil && !shorteners[strings.TrimPrefix(host, "www.")] {
		return "", false
	}
	return s, true
}

var redirectRefreshRe = regexp.MustCompile(`(?i)<meta[^>]+http-equiv=["']?refresh["']?[^>]+content=["']?\s*\d+\s*;\s*url=([^"'>\s]+)`)

// urlSection reads a link here, without opening it: the tricks a
// phishing link uses show in the link itself.
func urlSection(raw string) (Section, string) {
	sec := Section{Title: "The link", Source: "read on this computer; the link has not been opened"}
	add := func(f string, a ...any) { sec.Lines = append(sec.Lines, fmt.Sprintf(f, a...)) }
	u, err := url.Parse(raw)
	if err != nil {
		sec.Err = err.Error()
		return sec, ""
	}
	host := strings.ToLower(u.Hostname())
	add("Host: %s", host)
	if u.User != nil {
		add("WARNING: the text before \"@\" (%s) is not the site: the link goes to %s", u.User.String(), host)
	}
	if u.Scheme == "http" {
		add("not encrypted (http): what is sent can be read and changed on the way")
	}
	if p := u.Port(); p != "" && p != "80" && p != "443" {
		add("unusual port: %s", p)
	}
	if a, err := netip.ParseAddr(host); err == nil {
		add("WARNING: the host is a bare address (%s), not a name: sites people know use names", a)
		return sec, ""
	}
	if uni, err := idna.ToUnicode(host); err == nil && uni != host {
		add("WARNING: an internationalised name: it reads %s", uni)
		if s := scriptsOf(uni); len(s) > 1 {
			add("WARNING: it mixes alphabets (%s): letters that look alike can imitate another site", strings.Join(s, ", "))
		}
	}
	reg, err := publicsuffix.EffectiveTLDPlusOne(host)
	if err != nil {
		reg = host
	}
	add("Registered domain: %s", reg)
	if shorteners[strings.TrimPrefix(host, "www.")] {
		add("a link shortener: the link does not show where it leads; Follow the link shows it")
	}
	if sub := strings.TrimSuffix(strings.TrimSuffix(host, reg), "."); sub != "" && strings.Count(sub, ".") >= 2 {
		add("note: a long chain of subdomains (%s): the site is %s, whatever the first names say", sub, reg)
	} else if sub != "" && strings.Contains(sub, ".") {
		add("note: the subdomain %s belongs to %s", sub, reg)
	}
	if n := strings.Count(raw, "%"); n > 5 {
		add("note: %d encoded characters: the readable part may hide something", n)
	}
	for _, k := range []string{"url", "redirect", "next", "continue", "return", "goto", "dest", "destination", "u", "target"} {
		if v := u.Query().Get(k); strings.HasPrefix(v, "http") {
			add("note: it passes on another link (%s=%s): it may be a redirect to there", k, v)
			break
		}
	}
	return sec, reg
}

// scriptsOf names the alphabets of a name's letters.
func scriptsOf(s string) []string {
	seen := map[string]bool{}
	var out []string
	for _, r := range s {
		if !unicode.IsLetter(r) {
			continue
		}
		name := "other"
		for n, t := range map[string]*unicode.RangeTable{"Latin": unicode.Latin, "Cyrillic": unicode.Cyrillic, "Greek": unicode.Greek, "Arabic": unicode.Arabic, "Han": unicode.Han, "Armenian": unicode.Armenian, "Georgian": unicode.Georgian} {
			if unicode.Is(t, r) {
				name = n
				break
			}
		}
		if !seen[name] {
			seen[name] = true
			out = append(out, name)
		}
	}
	return out
}

// domainAge says how long ago a domain was registered, from RDAP.
func domainAge(ctx context.Context, reg string) Section {
	s := rdapDomain(ctx, reg)
	for _, l := range s.Lines {
		if d, ok := strings.CutPrefix(l, "registration: "); ok {
			if t, err := time.Parse("2006-01-02", d); err == nil {
				days := int(time.Since(t).Hours() / 24)
				if days < 90 {
					s.Lines = append([]string{fmt.Sprintf("WARNING: registered %d days ago: phishing sites are mostly new", days)}, s.Lines...)
				} else {
					s.Lines = append([]string{fmt.Sprintf("registered %d years ago", days/365)}, s.Lines...)
				}
			}
			break
		}
	}
	s.Title = "Registration of " + reg + " (RDAP)"
	return s
}

// FollowURL opens the link as a browser would, but follows each redirect
// itself and reads at most 256 KB of each page: where it leads, through
// what, and the last page's title. JavaScript is not run, so a page that
// moves on by a script stops the chain there. The sites see this
// computer's address.
func FollowURL(ctx context.Context, raw string) Section {
	sec := Section{Title: "Where the link leads", Source: "opened from this computer, redirects followed one by one (JavaScript not run)"}
	add := func(f string, a ...any) { sec.Lines = append(sec.Lines, fmt.Sprintf(f, a...)) }
	cur := raw
	seen := map[string]bool{}
	for i := 0; i < 15; i++ {
		if seen[cur] {
			add("WARNING: the redirects go round in a circle")
			return sec
		}
		seen[cur] = true
		req, err := http.NewRequestWithContext(ctx, "GET", cur, nil)
		if err != nil {
			sec.Err = err.Error()
			return sec
		}
		req.Header.Set("User-Agent", UserAgent)
		resp, err := siteClient.Do(req)
		if err != nil {
			add("Step %d: %s: %s", i+1, cur, shortErr(err))
			return sec
		}
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 256<<10))
		resp.Body.Close()
		next := ""
		if loc := resp.Header.Get("Location"); resp.StatusCode >= 300 && resp.StatusCode < 400 && loc != "" {
			next = loc
		} else if m := redirectRefreshRe.FindSubmatch(body); m != nil {
			next = string(m[1])
		}
		if next == "" {
			line := fmt.Sprintf("Step %d: %s: %s", i+1, cur, resp.Status)
			if m := titleRe.FindSubmatch(body); m != nil {
				if t := strings.Join(strings.Fields(string(m[1])), " "); t != "" {
					line += ", title: " + trimTo(t, 120)
				}
			}
			add("%s", line)
			fu, _ := url.Parse(cur)
			su, _ := url.Parse(raw)
			if fu != nil && su != nil && !strings.EqualFold(regOf(fu.Hostname()), regOf(su.Hostname())) {
				add("It ends at %s, another site than the link's %s", regOf(fu.Hostname()), regOf(su.Hostname()))
			}
			return sec
		}
		nu, err := resp.Request.URL.Parse(next)
		if err != nil {
			add("Step %d: %s: %s, to a broken address", i+1, cur, resp.Status)
			return sec
		}
		add("Step %d: %s: %s →", i+1, cur, resp.Status)
		cur = nu.String()
	}
	add("stopped after 15 redirects")
	return sec
}

func regOf(host string) string {
	if r, err := publicsuffix.EffectiveTLDPlusOne(strings.ToLower(host)); err == nil {
		return r
	}
	return strings.ToLower(host)
}

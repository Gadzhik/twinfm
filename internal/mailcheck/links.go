package mailcheck

import (
	"net"
	"net/url"
	"regexp"
	"strings"

	"golang.org/x/net/html"

	"twinfm/internal/maldoc"
)

var (
	urlRe   = regexp.MustCompile(`(?i)\bhttps?://[^\s<>"'()\[\]]+`)
	shownRe = regexp.MustCompile(`(?i)^(https?://)?(www\.)?(([a-z0-9-]+\.)+[a-z]{2,})(:\d+)?([/?#]\S*)?$`)
)

// htmlText is the text of an HTML document, without tags, scripts and styles.
func htmlText(s string) string {
	z := html.NewTokenizer(strings.NewReader(s))
	var b strings.Builder
	skip := 0
	for {
		switch z.Next() {
		case html.ErrorToken:
			return strings.TrimSpace(collapse(b.String()))
		case html.StartTagToken:
			n, _ := z.TagName()
			switch string(n) {
			case "script", "style", "head":
				skip++
			case "br", "p", "div", "tr", "li", "h1", "h2", "h3":
				b.WriteString("\n")
			}
		case html.EndTagToken:
			n, _ := z.TagName()
			switch string(n) {
			case "script", "style", "head":
				if skip > 0 {
					skip--
				}
			case "p", "div", "tr", "li":
				b.WriteString("\n")
			}
		case html.TextToken:
			if skip == 0 {
				b.Write(z.Text())
			}
		}
	}
}

var spacesRe = regexp.MustCompile(`[ \t\r\f\v]+`)
var linesRe = regexp.MustCompile(`\n\s*\n\s*\n+`)

func collapse(s string) string {
	return linesRe.ReplaceAllString(spacesRe.ReplaceAllString(s, " "), "\n\n")
}

func (r *Report) addLink(text, href string) {
	for _, l := range r.Links {
		if l.Href == href && l.Text == text {
			return
		}
	}
	if len(r.Links) < 2000 {
		r.Links = append(r.Links, Link{Text: text, Href: href})
	}
}

func (r *Report) textLinks(s string) {
	for _, u := range urlRe.FindAllString(s, 2000) {
		r.addLink("", strings.TrimRight(u, ".,;:!?"))
	}
}

// links reads the links and forms of the HTML parts and judges every link.
func (r *Report) links() {
	for _, s := range r.html {
		z := html.NewTokenizer(strings.NewReader(s))
		var href string
		var text strings.Builder
		in := false
	loop:
		for {
			tt := z.Next()
			switch tt {
			case html.ErrorToken:
				break loop
			case html.StartTagToken, html.SelfClosingTagToken:
				n, attr := z.TagName()
				attrs := map[string]string{}
				for attr {
					var k, v []byte
					k, v, attr = z.TagAttr()
					attrs[string(k)] = string(v)
				}
				switch string(n) {
				case "a", "area":
					if h, ok := attrs["href"]; ok {
						href, in = strings.TrimSpace(h), tt == html.StartTagToken
						text.Reset()
						if !in {
							r.addLink("", href)
						}
					}
				case "form":
					r.add(maldoc.Warn, "", attrs["action"], "a form in the mail: what is typed into it is sent to %s", hostOr(attrs["action"]))
				case "script":
					r.add(maldoc.Warn, "", "", "scripts in the mail (mail programs do not run them, a browser would)")
				case "iframe", "object", "embed":
					r.add(maldoc.Warn, "", attrs["src"]+attrs["data"], "the mail loads another page inside itself (%s)", string(n))
				case "meta":
					if strings.EqualFold(attrs["http-equiv"], "refresh") {
						r.add(maldoc.Warn, "", attrs["content"], "the mail sends the browser on to another address when opened")
					}
				}
			case html.TextToken:
				if in {
					text.Write(z.Text())
				}
			case html.EndTagToken:
				n, _ := z.TagName()
				if string(n) == "a" && in {
					r.addLink(strings.TrimSpace(collapse(text.String())), href)
					in = false
				}
			}
		}
		r.textLinks(htmlText(s))
	}
	for _, l := range r.Links {
		r.judge(l)
	}
}

func hostOr(s string) string {
	if u, err := url.Parse(strings.TrimSpace(s)); err == nil && u.Host != "" {
		return u.Hostname()
	}
	if s == "" {
		return "this same page"
	}
	return s
}

// judge looks at one link.
func (r *Report) judge(l Link) {
	href := l.Href
	low := strings.ToLower(href)
	switch {
	case strings.HasPrefix(low, "javascript:") || strings.HasPrefix(low, "vbscript:"):
		r.add(maldoc.Bad, "", href, "a link runs code instead of opening a page")
		return
	case strings.HasPrefix(low, "data:"):
		r.add(maldoc.Warn, "", maldocClip(href), "a link carries a whole page or file in itself (data:), a way past filters")
		return
	case strings.HasPrefix(low, "file:") || strings.HasPrefix(href, `\\`) || strings.HasPrefix(low, "search-ms:") || strings.HasPrefix(low, "ms-"):
		r.add(maldoc.Bad, "", href, "a link opens a file, a network share or a Windows handler: it can run a program")
		return
	}
	u, err := url.Parse(href)
	if err != nil || u.Host == "" || (u.Scheme != "http" && u.Scheme != "https") {
		return
	}
	host := strings.ToLower(u.Hostname())
	if u.User != nil {
		r.add(maldoc.Bad, "", href, "a link hides where it goes: what is before the @ (%s) is not the address, %s is", u.User.Username(), host)
	}
	if net.ParseIP(host) != nil {
		r.add(maldoc.Warn, "", href, "a link goes to a bare IP address (%s), not to a named site", host)
	}
	if strings.Contains(host, "xn--") {
		r.add(maldoc.Warn, "", href, "a link's domain is written with letters of other alphabets (%s): it may imitate another", host)
	}
	if m := shownRe.FindStringSubmatch(strings.TrimSpace(l.Text)); m != nil {
		shown := strings.ToLower(m[3])
		if org(shown) != org(host) {
			lvl := maldoc.Warn
			if net.ParseIP(host) != nil || u.User != nil {
				lvl = maldoc.Bad
			}
			r.add(lvl, "", href, "a link shows %s but leads to %s (newsletters do this through their counting service; a bank or a sign-in page should not)", shown, host)
		}
	}
}

func maldocClip(s string) string {
	if len(s) > 200 {
		return s[:200] + "…"
	}
	return s
}

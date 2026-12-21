package osint

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"
)

// The services, replaced by tests. They are public and need no key:
// rdap.org sends a query on to the registry that answers it.
var (
	RDAPBase       = "https://rdap.org"
	CrtShBase      = "https://crt.sh"
	InternetDBBase = "https://internetdb.shodan.io"
	client         = &http.Client{Timeout: 25 * time.Second, Transport: logTransport{http.DefaultTransport}}
	resolver       = net.DefaultResolver
	UserAgent      = "TwinFM (file manager; OSINT lookups)"
	maxSubdomains  = 300
	errNotFound    = fmt.Errorf("not found")
)

// Section is one lookup's result.
type Section struct {
	Title string
	// Lines are plain text, much of it from others (a DNS record, a page's
	// title, a mail header): shown as it is, never read as Markdown
	Lines []string
	// Markup are lines made here that are Markdown (links to searches),
	// shown after the others; what they hold from others is escaped
	Markup []string
	Err    string // why it failed, when it did
	// Source names where it comes from, for the model and the user
	Source string
}

// Report is what the lookups found about a target.
type Report struct {
	Kind     Kind
	Target   string
	Sections []Section
}

// Markdown is the report for the screen and for a model.
func (r *Report) Markdown() string {
	var b strings.Builder
	fmt.Fprintf(&b, "# %s (%s)\n", EscapeMarkdown(r.Target), r.Kind)
	for _, s := range r.Sections {
		fmt.Fprintf(&b, "\n## %s\n", s.Title)
		if s.Source != "" {
			fmt.Fprintf(&b, "_%s_\n\n", s.Source)
		}
		if s.Err != "" {
			fmt.Fprintf(&b, "- (no answer: %s)\n", EscapeMarkdown(s.Err))
			continue
		}
		if len(s.Lines)+len(s.Markup) == 0 {
			b.WriteString("- (nothing)\n")
		}
		for _, l := range s.Lines {
			b.WriteString("- " + EscapeMarkdown(l) + "\n")
		}
		for _, l := range s.Markup {
			b.WriteString("- " + l + "\n")
		}
	}
	return b.String()
}

// zwsp, a zero-width space, breaks a piece of Markdown syntax without
// showing: a backslash would (the panel's Markdown shows it as it is).
const zwsp = "\u200b"

// mdBreaker breaks what in text from others would be more than text:
// "](" (a link, a picture: "![x](https://…)" in a site's title would be
// fetched from that site as soon as the panel shows it, telling it the
// investigator's address) and "<" (HTML, "<https://…>" links). Emphasis
// is left: it only changes how a word looks.
var mdBreaker = strings.NewReplacer("](", "]"+zwsp+"(", "<", "<"+zwsp)

// EscapeMarkdown makes text from others plain in a Markdown report: no
// link, picture, HTML or heading comes of it, and it reads as it came.
func EscapeMarkdown(s string) string {
	s = mdBreaker.Replace(s)
	if strings.HasPrefix(s, "#") || strings.HasPrefix(s, "|") {
		s = zwsp + s // a heading, a table row
	}
	return s
}

func getJSON(ctx context.Context, u string, v any) error {
	req, err := http.NewRequestWithContext(ctx, "GET", u, nil)
	if err != nil {
		return err
	}
	req.Header.Set("User-Agent", UserAgent)
	req.Header.Set("Accept", "application/json, application/rdap+json")
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode == 404 {
		return errNotFound
	}
	if resp.StatusCode != 200 {
		return fmt.Errorf("%s: %s", u, resp.Status)
	}
	return json.NewDecoder(io.LimitReader(resp.Body, 16<<20)).Decode(v)
}

// Lookup runs the lookups for a domain, an e-mail's domain or an IP
// address, at the same time; each that fails says so in its section.
func Lookup(ctx context.Context, kind Kind, target string) *Report {
	return LookupEach(ctx, kind, target, nil)
}

// LookupEach is Lookup that calls each, when it is not nil, with the
// report so far every time a section is done: a slow service (crt.sh can
// take its whole timeout) does not hold back the others. The sections
// keep their order; the last call has them all.
func LookupEach(ctx context.Context, kind Kind, target string, each func(*Report)) *Report {
	r := &Report{Kind: kind, Target: target}
	var jobs []func() Section
	switch kind {
	case KindDomain:
		jobs = []func() Section{
			func() Section { return dnsSection(ctx, target) },
			func() Section { return rdapDomain(ctx, target) },
			func() Section { return mailSection(ctx, target) },
			func() Section { return crtSection(ctx, target) },
			func() Section { return hostingSection(ctx, target) },
			func() Section { return waybackSection(ctx, target) },
		}
	case KindUsername:
		jobs = []func() Section{func() Section { return accountsSection(ctx, target) }}
	case KindASN:
		jobs = []func() Section{func() Section { return asnSection(ctx, target) }}
	case KindOrg:
		jobs = []func() Section{func() Section { return orgSection(target) }}
	case KindPlace:
		jobs = []func() Section{func() Section { return placeSection(target) }}
	case KindURL:
		sec, reg := urlSection(target)
		jobs = []func() Section{func() Section { return sec }}
		if reg != "" {
			jobs = append(jobs, func() Section { return domainAge(ctx, reg) })
		}
	case KindEmail:
		d := target[strings.LastIndex(target, "@")+1:]
		jobs = []func() Section{
			func() Section { return mailSection(ctx, d) },
			func() Section { return rdapDomain(ctx, d) },
			func() Section { return emailProfilesSection(ctx, target) },
		}
	case KindPhone:
		jobs = []func() Section{func() Section { return phoneSection(target) }}
	case KindCrypto:
		jobs = []func() Section{func() Section { return cryptoSection(target) }}
		if IsBitcoin(target) {
			jobs = append(jobs, func() Section { return bitcoinSection(ctx, target) })
		}
	case KindMAC:
		jobs = []func() Section{func() Section { return macSection(target) }}
	case KindHash:
		jobs = []func() Section{func() Section {
			return Section{Title: "The hash", Source: "typed", Lines: []string{fmt.Sprintf("%s, %d hex digits: %s", map[int]string{32: "MD5", 40: "SHA-1", 64: "SHA-256"}[len(target)], len(target), target)}}
		}}
	case KindIP:
		jobs = []func() Section{
			func() Section { return ptrSection(ctx, target) },
			func() Section { return rdapIP(ctx, target) },
			func() Section { return internetDB(ctx, target) },
			func() Section { return networkSection(ctx, target) },
		}
	}
	r.Sections = make([]Section, len(jobs))
	done := make([]bool, len(jobs))
	var mu sync.Mutex
	var wg sync.WaitGroup
	for i, j := range jobs {
		wg.Add(1)
		go func() {
			defer wg.Done()
			s := j()
			mu.Lock()
			defer mu.Unlock()
			r.Sections[i], done[i] = s, true
			if each != nil {
				part := &Report{Kind: kind, Target: target}
				for k, d := range done {
					if d {
						part.Sections = append(part.Sections, r.Sections[k])
					}
				}
				each(part)
			}
		}()
	}
	wg.Wait()
	return r
}

func dnsSection(ctx context.Context, d string) Section {
	s := Section{Title: "DNS", Source: "this computer's DNS resolver"}
	at := time.Now()
	ips, err := resolver.LookupIPAddr(ctx, d)
	noteDNS(ctx, "A/AAAA", d, at, ipStrings(ips), err)
	if err == nil {
		for _, ip := range ips {
			s.Lines = append(s.Lines, "address: "+ip.IP.String())
		}
	}
	at = time.Now()
	c, err := resolver.LookupCNAME(ctx, d)
	noteDNS(ctx, "CNAME", d, at, nonEmpty(c), err)
	if err == nil && strings.TrimSuffix(c, ".") != d {
		s.Lines = append(s.Lines, "alias of: "+strings.TrimSuffix(c, "."))
	}
	at = time.Now()
	ns, err := resolver.LookupNS(ctx, d)
	noteDNS(ctx, "NS", d, at, nsHosts(ns), err)
	if err == nil {
		for _, n := range ns {
			s.Lines = append(s.Lines, "name server: "+strings.TrimSuffix(n.Host, "."))
		}
	}
	at = time.Now()
	txt, err := resolver.LookupTXT(ctx, d)
	noteDNS(ctx, "TXT", d, at, txt, err)
	if err == nil {
		for _, t := range txt {
			if len(t) > 200 {
				t = t[:200] + "…"
			}
			s.Lines = append(s.Lines, "TXT: "+t)
		}
	}
	if len(s.Lines) == 0 {
		s.Err = "no records (the name may not exist)"
	}
	return s
}

// mailSection: MX, SPF and DMARC: whether mail from the domain can be
// forged.
func mailSection(ctx context.Context, d string) Section {
	s := Section{Title: "Mail", Source: "DNS: MX, SPF, DMARC"}
	at := time.Now()
	mx, err := resolver.LookupMX(ctx, d)
	noteDNS(ctx, "MX", d, at, mxHosts(mx), err)
	if err == nil {
		for _, m := range mx {
			h := strings.TrimSuffix(m.Host, ".")
			if h == "" { // RFC 7505
				s.Lines = append(s.Lines, "null MX: the domain receives no mail")
				continue
			}
			s.Lines = append(s.Lines, fmt.Sprintf("mail server: %s (priority %d)", h, m.Pref))
		}
		var provs []string
		own := false
		for _, m := range mx {
			if h := strings.TrimSuffix(m.Host, "."); h != "" {
				if p := MailProvider(h); p == "" {
					own = true
				} else if !slices.Contains(provs, p) {
					provs = append(provs, p)
				}
			}
		}
		if len(provs) > 0 {
			s.Lines = append(s.Lines, "mail provider, by the mail servers' names: "+strings.Join(provs, "; "))
		} else if own {
			s.Lines = append(s.Lines, "mail provider: none of the big ones TwinFM knows by the mail servers' names (the domain's own server, or a host's)")
		}
	}
	if len(s.Lines) == 0 {
		s.Lines = append(s.Lines, "no mail servers (MX)")
	}
	spf := ""
	at = time.Now()
	txt, err := resolver.LookupTXT(ctx, d)
	noteDNS(ctx, "TXT", d, at, txt, err)
	if err == nil {
		for _, t := range txt {
			if strings.HasPrefix(strings.ToLower(t), "v=spf1") {
				spf = t
			}
		}
	}
	if spf == "" {
		s.Lines = append(s.Lines, "SPF: none (anyone can send mail as this domain)")
	} else {
		s.Lines = append(s.Lines, "SPF: "+spf)
	}
	dmarc := ""
	at = time.Now()
	txt, err = resolver.LookupTXT(ctx, "_dmarc."+d)
	noteDNS(ctx, "TXT", "_dmarc."+d, at, txt, err)
	if err == nil {
		for _, t := range txt {
			if strings.HasPrefix(strings.ToLower(t), "v=dmarc1") {
				dmarc = t
			}
		}
	}
	if dmarc == "" {
		s.Lines = append(s.Lines, "DMARC: none")
	} else {
		s.Lines = append(s.Lines, "DMARC: "+dmarc)
	}
	return s
}

func ptrSection(ctx context.Context, ip string) Section {
	s := Section{Title: "Reverse DNS", Source: "this computer's DNS resolver"}
	at := time.Now()
	names, err := resolver.LookupAddr(ctx, ip)
	noteDNS(ctx, "PTR", ip, at, names, err)
	if err != nil {
		s.Err = "no name for the address"
		return s
	}
	for _, n := range names {
		s.Lines = append(s.Lines, strings.TrimSuffix(n, "."))
	}
	return s
}

// rdap is the part of an RDAP answer that is read.
type rdap struct {
	Handle   string `json:"handle"`
	Name     string `json:"name"`
	LDHName  string `json:"ldhName"`
	Country  string `json:"country"`
	StartAdr string `json:"startAddress"`
	EndAdr   string `json:"endAddress"`
	Status   []string
	Events   []struct {
		Action string `json:"eventAction"`
		Date   string `json:"eventDate"`
	} `json:"events"`
	Entities []struct {
		Roles  []string `json:"roles"`
		VCard  []any    `json:"vcardArray"`
		Handle string   `json:"handle"`
	} `json:"entities"`
	Nameservers []struct {
		LDHName string `json:"ldhName"`
	} `json:"nameservers"`
}

// vcardName takes "fn" (or "org") out of a jCard.
func vcardName(v []any) string {
	if len(v) < 2 {
		return ""
	}
	props, _ := v[1].([]any)
	var org string
	for _, p := range props {
		f, _ := p.([]any)
		if len(f) < 4 {
			continue
		}
		k, _ := f[0].(string)
		val, _ := f[3].(string)
		switch k {
		case "fn":
			if val != "" {
				return val
			}
		case "org":
			org = val
		}
	}
	return org
}

func (r *rdap) lines() []string {
	var ls []string
	if r.Name != "" && r.LDHName == "" {
		ls = append(ls, "network name: "+r.Name)
	}
	if r.StartAdr != "" {
		ls = append(ls, "range: "+r.StartAdr+" – "+r.EndAdr)
	}
	if r.Country != "" {
		ls = append(ls, "country: "+r.Country)
	}
	for _, e := range r.Events {
		if len(e.Date) >= 10 && e.Action != "last update of RDAP database" {
			ls = append(ls, e.Action+": "+e.Date[:10])
		}
	}
	for _, e := range r.Entities {
		if n := vcardName(e.VCard); n != "" {
			ls = append(ls, strings.Join(e.Roles, ", ")+": "+n)
		}
	}
	if len(r.Status) > 0 {
		ls = append(ls, "status: "+strings.Join(r.Status, ", "))
	}
	return ls
}

func rdapDomain(ctx context.Context, d string) Section {
	s := Section{Title: "Registration (RDAP)", Source: "rdap.org → the registry"}
	var r rdap
	if err := getJSON(ctx, RDAPBase+"/domain/"+url.PathEscape(d), &r); err != nil {
		s.Err = err.Error()
		return s
	}
	s.Lines = r.lines()
	return s
}

func rdapIP(ctx context.Context, ip string) Section {
	s := Section{Title: "Network owner (RDAP)", Source: "rdap.org → the regional registry"}
	var r rdap
	if err := getJSON(ctx, RDAPBase+"/ip/"+url.PathEscape(ip), &r); err != nil {
		s.Err = err.Error()
		return s
	}
	s.Lines = r.lines()
	return s
}

// crtSection lists the names in certificates issued for the domain: its
// subdomains, as far as they ever had a public certificate.
func crtSection(ctx context.Context, d string) Section {
	s := Section{Title: "Subdomains from certificate logs", Source: "crt.sh"}
	var certs []struct {
		NameValue string `json:"name_value"`
	}
	if err := getJSON(ctx, CrtShBase+"/?output=json&q="+url.QueryEscape("%."+d), &certs); err != nil {
		s.Err = err.Error()
		return s
	}
	seen := map[string]bool{}
	for _, c := range certs {
		for _, n := range strings.Split(c.NameValue, "\n") {
			n = strings.ToLower(strings.TrimPrefix(strings.TrimSpace(n), "*."))
			if n != "" && (n == d || strings.HasSuffix(n, "."+d)) && !seen[n] {
				seen[n] = true
			}
		}
	}
	for n := range seen {
		s.Lines = append(s.Lines, n)
	}
	sort.Strings(s.Lines)
	if len(s.Lines) > maxSubdomains {
		s.Lines = append(s.Lines[:maxSubdomains], fmt.Sprintf("… and %d more", len(s.Lines)-maxSubdomains))
	}
	return s
}

// internetDB is Shodan's free summary of an address: open ports, known
// vulnerabilities, names, what runs there.
func internetDB(ctx context.Context, ip string) Section {
	s := Section{Title: PortsTitle, Source: "Shodan InternetDB (as last scanned, may be old)"}
	var r struct {
		Ports     []int    `json:"ports"`
		Hostnames []string `json:"hostnames"`
		CPEs      []string `json:"cpes"`
		Tags      []string `json:"tags"`
		Vulns     []string `json:"vulns"`
	}
	err := getJSON(ctx, InternetDBBase+"/"+url.PathEscape(ip), &r)
	if err == errNotFound {
		s.Lines = []string{"nothing known: Shodan has not seen open ports there"}
		return s
	}
	if err != nil {
		s.Err = err.Error()
		return s
	}
	if len(r.Ports) > 0 {
		ps := make([]string, len(r.Ports))
		for i, p := range r.Ports {
			ps[i] = fmt.Sprint(p)
		}
		s.Lines = append(s.Lines, "open ports: "+strings.Join(ps, ", "))
	}
	add := func(k string, v []string) {
		if len(v) > 0 {
			if len(v) > 30 {
				v = append(v[:30:30], fmt.Sprintf("… %d in all", len(v)))
			}
			s.Lines = append(s.Lines, k+": "+strings.Join(v, ", "))
		}
	}
	add("names", r.Hostnames)
	add("software", r.CPEs)
	add("tags", r.Tags)
	add("known vulnerabilities", r.Vulns)
	return s
}

// PortsTitle heads InternetDB's section.
const PortsTitle = "Open ports and vulnerabilities"

package osint

import (
	"bufio"
	"fmt"
	"mime"
	"net/mail"
	"net/netip"
	"regexp"
	"strings"
	"time"
)

// KindHeaders is an e-mail's headers (pasted, or an .eml file).
const KindHeaders Kind = "headers"

// LooksLikeHeaders tells whether s is the header block of an e-mail.
func LooksLikeHeaders(s string) bool {
	n := 0
	for _, h := range []string{"\nReceived:", "\nFrom:", "\nMessage-ID:", "\nDate:", "\nSubject:", "\nAuthentication-Results:", "\nReturn-Path:"} {
		if strings.Contains(strings.ToLower("\n"+s), strings.ToLower(h)) {
			n++
		}
	}
	return n >= 3
}

var (
	displayAddrRe = regexp.MustCompile(`[^\s<>"@]+@[^\s<>"@]+\.[A-Za-z]{2,}`)
	receivedIPRe  = regexp.MustCompile(`\[(?:IPv6:)?([0-9A-Fa-f:.]+)\]`)
	receivedFrom  = regexp.MustCompile(`(?i)^from\s+(\S+)`)
	receivedBy    = regexp.MustCompile(`(?i)\bby\s+(\S+)`)
	authResultRe  = regexp.MustCompile(`(?i)\b(spf|dkim|dmarc|arc)=([a-z]+)`)
	dkimDomainRe  = regexp.MustCompile(`(?i)(?:^|;)\s*d=([^;\s]+)`)
	dkimSelRe     = regexp.MustCompile(`(?i)(?:^|;)\s*s=([^;\s]+)`)
)

// hop is one Received header: who passed the mail to whom, and when.
type hop struct {
	from, by, ip string
	at           time.Time
}

// HeadersReport reads an e-mail's headers here, without the internet: who
// it claims to be from and where replies go, the servers it passed
// through (oldest first) with the delays, the sending server's address,
// and the SPF, DKIM and DMARC verdicts the receiving server wrote down.
// What does not match is said plainly; what it means is for the reader.
func HeadersReport(raw string) (*Report, error) {
	raw = strings.ReplaceAll(raw, "\r\n", "\n")
	if i := strings.Index(raw, "\n\n"); i >= 0 {
		raw = raw[:i] // the body is not needed
	}
	msg, err := mail.ReadMessage(bufio.NewReader(strings.NewReader(strings.TrimLeft(raw, "\n") + "\n\n")))
	if err != nil {
		return nil, fmt.Errorf("not e-mail headers: %v", err)
	}
	h := msg.Header
	dec := new(mimeDecoder)
	r := &Report{Kind: KindHeaders}

	// who
	who := Section{Title: "Sender and replies", Source: "the message's own headers: anyone can write them, the checks below say what was verified"}
	add := func(s *Section, f string, a ...any) { s.Lines = append(s.Lines, fmt.Sprintf(f, a...)) }
	from := dec.text(h.Get("From"))
	var fromAddr string
	if a, err := mail.ParseAddress(from); err == nil {
		fromAddr = strings.ToLower(a.Address)
		add(&who, "From: %s", from)
		if shown := displayAddrRe.FindString(a.Name); shown != "" && !sameOrg(domainOf(strings.ToLower(shown)), domainOf(fromAddr)) {
			add(&who, "WARNING: the name shown is the address %s, but the mail is from %s, another domain", shown, fromAddr)
		}
	} else if from != "" {
		add(&who, "From: %s", from)
	}
	r.Target = fromAddr
	if r.Target == "" {
		r.Target = "e-mail headers"
	}
	fromDomain := domainOf(fromAddr)
	if s := dec.text(h.Get("Subject")); s != "" {
		add(&who, "Subject: %s", s)
	}
	if d := h.Get("Date"); d != "" {
		add(&who, "Date: %s", d)
	}
	for _, k := range []string{"Reply-To", "Return-Path", "Sender"} {
		v := dec.text(h.Get(k))
		if v == "" {
			continue
		}
		add(&who, "%s: %s", k, v)
		if a, err := mail.ParseAddress(strings.Trim(v, " ")); err == nil && fromDomain != "" {
			if d := domainOf(strings.ToLower(a.Address)); d != "" && !sameOrg(d, fromDomain) {
				switch k {
				case "Reply-To":
					add(&who, "WARNING: replies go to another domain (%s) than the sender's (%s)", d, fromDomain)
				case "Return-Path":
					add(&who, "note: bounces go to %s, not %s (normal for mailing services, suspicious otherwise)", d, fromDomain)
				}
			}
		}
	}
	if id := h.Get("Message-ID"); id != "" {
		add(&who, "Message-ID: %s", id)
		if d := domainOf(strings.Trim(id, "<> ")); d != "" && fromDomain != "" && !sameOrg(d, fromDomain) {
			add(&who, "note: the Message-ID was made at %s, not at the sender's domain", d)
		}
	}
	for _, k := range []string{"X-Mailer", "User-Agent", "X-Originating-IP"} {
		if v := h.Get(k); v != "" {
			add(&who, "%s: %s", k, v)
		}
	}
	r.Sections = append(r.Sections, who)

	// the checks
	chk := Section{Title: "Checks by the receiving server", Source: "Authentication-Results, Received-SPF and DKIM-Signature headers"}
	verdicts := map[string]string{}
	for _, ar := range h["Authentication-Results"] {
		for _, m := range authResultRe.FindAllStringSubmatch(ar, -1) {
			k := strings.ToLower(m[1])
			if _, ok := verdicts[k]; !ok {
				verdicts[k] = strings.ToLower(m[2])
			}
		}
	}
	if spf := h.Get("Received-SPF"); spf != "" && verdicts["spf"] == "" {
		verdicts["spf"] = strings.ToLower(strings.Fields(spf)[0])
	}
	for _, k := range []string{"spf", "dkim", "dmarc"} {
		v, ok := verdicts[k]
		switch {
		case !ok && k == "dmarc" && len(h["Authentication-Results"]) > 0:
			add(&chk, "DMARC: no verdict from the receiving server: the sender's domain has no DMARC policy, or one it cannot use (two records at once make it void); dig TXT _dmarc.%s shows it", orDash(fromDomain))
		case !ok:
			add(&chk, "%s: not in the headers", strings.ToUpper(k))
		case v == "pass":
			add(&chk, "%s: pass", strings.ToUpper(k))
		default:
			add(&chk, "%s: %s — WARNING: did not pass", strings.ToUpper(k), v)
		}
	}
	for _, sig := range h["Dkim-Signature"] {
		sig = strings.Join(strings.Fields(sig), " ")
		d, s := "", ""
		if m := dkimDomainRe.FindStringSubmatch(sig); m != nil {
			d = m[1]
		}
		if m := dkimSelRe.FindStringSubmatch(sig); m != nil {
			s = m[1]
		}
		line := fmt.Sprintf("signed by %s (selector %s)", d, s)
		if fromDomain != "" && d != "" && !sameOrg(strings.ToLower(d), fromDomain) {
			line += fmt.Sprintf(" — not the sender's domain %s", fromDomain)
			if strings.HasSuffix(strings.ToLower(d), ".gappssmtp.com") {
				line += ": Google Workspace's own key, used when the domain has not set up its DKIM; it proves the mail went through Google, not that it is the domain's"
			}
		}
		add(&chk, "%s", line)
	}
	if len(h["Authentication-Results"]) == 0 && h.Get("Received-SPF") == "" {
		add(&chk, "no verdicts in the headers: they were copied before the receiving server checked them, or it does not write them")
	}
	r.Sections = append(r.Sections, chk)

	// the route, oldest first
	var hops []hop
	rec := h["Received"]
	for i := len(rec) - 1; i >= 0; i-- {
		v := strings.Join(strings.Fields(rec[i]), " ")
		var hp hop
		if m := receivedFrom.FindStringSubmatch(v); m != nil {
			hp.from = m[1]
		}
		if m := receivedBy.FindStringSubmatch(v); m != nil {
			hp.by = m[1]
		}
		if m := receivedIPRe.FindStringSubmatch(v); m != nil {
			if a, err := netip.ParseAddr(m[1]); err == nil {
				hp.ip = a.String()
			}
		}
		if j := strings.LastIndex(v, ";"); j >= 0 {
			if t, err := mail.ParseDate(strings.TrimSpace(v[j+1:])); err == nil {
				hp.at = t
			}
		}
		hops = append(hops, hp)
	}
	route := Section{Title: "Route (oldest first)", Source: "Received headers: each server adds one on top; the lower ones can be forged by the sender"}
	var origin string
	for i, hp := range hops {
		from := orDash(hp.from)
		if hp.from == "" && hp.ip == "" && i > 0 {
			from = "(within the receiving service)"
		}
		line := fmt.Sprintf("Hop %d: %s", i+1, from)
		if hp.ip != "" {
			line += " [" + hp.ip + "]"
		}
		line += " → " + orDash(hp.by)
		if !hp.at.IsZero() {
			line += ", " + hp.at.UTC().Format("2006-01-02 15:04:05 UTC")
			if i > 0 && !hops[i-1].at.IsZero() {
				if d := hp.at.Sub(hops[i-1].at); d >= 0 {
					line += fmt.Sprintf(" (+%s)", d.Round(time.Second))
				} else {
					line += fmt.Sprintf(" (%s earlier than the hop before: a clock is wrong or the header is forged)", (-d).Round(time.Second))
				}
			}
		}
		add(&route, "%s", line)
		if origin == "" && hp.ip != "" {
			if a, _ := netip.ParseAddr(hp.ip); a.IsGlobalUnicast() && !a.IsPrivate() {
				origin = hp.ip
			}
		}
	}
	if len(hops) == 0 {
		add(&route, "no Received headers")
	}
	if origin != "" {
		add(&route, "The first public address on the route: %s — look it up (type it above) to see whose network sent the mail", origin)
	}
	r.Sections = append(r.Sections, route)
	return r, nil
}

func orDash(s string) string {
	if s == "" {
		return "?"
	}
	return s
}

func domainOf(addr string) string {
	if i := strings.LastIndex(addr, "@"); i >= 0 {
		return strings.ToLower(strings.Trim(addr[i+1:], "<> ."))
	}
	return ""
}

// sameOrg tells whether two domains are one or one is under the other
// (mail.example.com and example.com).
func sameOrg(a, b string) bool {
	a, b = strings.ToLower(a), strings.ToLower(b)
	return a == b || strings.HasSuffix(a, "."+b) || strings.HasSuffix(b, "."+a)
}

// mimeDecoder reads the encoded words of a header (=?UTF-8?B?…?=).
type mimeDecoder struct{ d mime.WordDecoder }

func (m *mimeDecoder) text(s string) string {
	if out, err := m.d.DecodeHeader(s); err == nil {
		return out
	}
	return s
}

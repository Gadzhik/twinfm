// Package mailcheck reads an e-mail (.eml or Outlook .msg) for the signs
// of a forged or harmful message: who really sent it, the servers it
// passed, what the receiving server said about its signatures, links that
// show one address and lead to another, and dangerous attachments. Nothing
// in the mail is opened or run; the network is used only by Online, which
// asks DNS and must be confirmed first.
package mailcheck

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"mime"
	"net"
	"net/mail"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"

	"golang.org/x/net/publicsuffix"
	"golang.org/x/text/encoding/htmlindex"

	"twinfm/internal/maldoc"
)

// MaxSize is the largest mail read.
const MaxSize = 100 << 20

// Hop is one Received header: a server that passed the mail on.
type Hop struct {
	From, IP, By, With string
	Time               time.Time
	Raw                string
}

// Attachment is a file attached to the mail, with what maldoc found in it.
type Attachment struct {
	Name, Type string
	Data       []byte
	Report     *maldoc.Report
}

// Link is an address the mail points to.
type Link struct {
	Text, Href string
}

// Report is what was found in one mail.
type Report struct {
	Path                                         string
	Kind                                         string // "E-mail (.eml)", "Outlook message (.msg)"
	Subject, From, ReplyTo, ReturnPath, To, Date string
	MessageID                                    string
	FromAddr                                     string
	Hops                                         []Hop // the oldest first
	Links                                        []Link
	Attachments                                  []Attachment
	Text                                         string // the plain text, or the HTML's text
	Findings                                     []maldoc.Finding

	raw     []byte // the whole message as it came (.eml), for DKIM
	headers mail.Header
	dkimSel []string // "selector._domainkey.domain"
	html    []string
}

// Worst is the worst level found, attachments included.
func (r *Report) Worst() maldoc.Level {
	w := maldoc.Level(-1)
	for _, f := range r.Findings {
		w = max(w, f.Level)
	}
	for _, a := range r.Attachments {
		if a.Report != nil && len(a.Report.Findings) > 0 {
			w = max(w, a.Report.Worst())
		}
	}
	return w
}

func (r *Report) add(l maldoc.Level, where, detail, text string, args ...any) {
	key := fmt.Sprint(append([]any{where, text}, args...)...)
	for _, f := range r.Findings {
		if fmt.Sprint(append([]any{f.Where, f.Text}, f.Args...)...) == key {
			return
		}
	}
	r.Findings = append(r.Findings, maldoc.Finding{Level: l, Text: text, Args: args, Detail: detail, Where: where})
}

func (r *Report) sort() {
	sort.SliceStable(r.Findings, func(i, j int) bool { return r.Findings[i].Level > r.Findings[j].Level })
}

// IsMail tells whether a file name is of a mail Read takes.
func IsMail(name string) bool {
	switch strings.ToLower(filepath.Ext(name)) {
	case ".eml", ".msg":
		return true
	}
	return false
}

// Read reads one mail file.
func Read(path string) (*Report, error) {
	fi, err := os.Stat(path)
	if err != nil {
		return nil, err
	}
	if fi.Size() > MaxSize {
		return nil, fmt.Errorf("bigger than %d MB", MaxSize>>20)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	r, err := Parse(filepath.Base(path), data)
	if r != nil {
		r.Path = path
	}
	return r, err
}

// Parse reads a mail held in data; name gives its kind (.msg or not).
func Parse(name string, data []byte) (*Report, error) {
	r := &Report{Path: name}
	if bytes.HasPrefix(data, []byte{0xD0, 0xCF, 0x11, 0xE0}) {
		m, err := maldoc.ReadMsg(data)
		if err != nil {
			return nil, err
		}
		r.Kind = "Outlook message (.msg)"
		r.fromMsg(m)
	} else {
		msg, err := mail.ReadMessage(bytes.NewReader(data))
		if err != nil {
			return nil, fmt.Errorf("not an e-mail: %w", err)
		}
		r.Kind = "E-mail (.eml)"
		r.raw = data
		r.headers = msg.Header
		body, _ := io.ReadAll(io.LimitReader(msg.Body, MaxSize))
		r.walk(textprotoHeader(msg.Header), body, "", 0)
	}
	r.analyze()
	r.sort()
	return r, nil
}

func (r *Report) fromMsg(m *maldoc.Msg) {
	if m.Headers != "" {
		if msg, err := mail.ReadMessage(strings.NewReader(strings.TrimRight(m.Headers, "\r\n") + "\r\n\r\n")); err == nil {
			r.headers = msg.Header
		}
	}
	if r.headers == nil {
		r.headers = mail.Header{}
		r.add(maldoc.Info, "", "", "the message has no transport headers (it was written, not received): the servers and checks cannot be shown")
	}
	if r.headers.Get("Subject") == "" && m.Subject != "" {
		r.headers["Subject"] = []string{m.Subject}
	}
	if r.headers.Get("From") == "" && m.FromAddr != "" && strings.Contains(m.FromAddr, "@") {
		r.headers["From"] = []string{(&mail.Address{Name: m.From, Address: m.FromAddr}).String()}
	}
	r.Text = m.Body
	if len(m.HTML) > 0 {
		r.html = append(r.html, string(m.HTML))
		if r.Text == "" {
			r.Text = htmlText(string(m.HTML))
		}
	}
	for _, a := range m.Attachments {
		if a.Embedded {
			r.add(maldoc.Info, a.Name, "", "a message attached as an Outlook item: not read here")
			continue
		}
		r.attach(a.Name, a.MIME, a.Data, "")
	}
}

func (r *Report) attach(name, typ string, data []byte, where string) {
	if name == "" {
		name = "attachment"
	}
	w := name
	if where != "" {
		w = where + " › " + name
	}
	r.Attachments = append(r.Attachments, Attachment{Name: w, Type: typ, Data: data, Report: maldoc.ScanData(name, data, w)})
}

var dec = &mime.WordDecoder{CharsetReader: charsetReader}

func charsetReader(charset string, in io.Reader) (io.Reader, error) {
	e, err := htmlindex.Get(charset)
	if err != nil {
		return nil, err
	}
	return e.NewDecoder().Reader(in), nil
}

func decodeHeader(s string) string {
	if d, err := dec.DecodeHeader(s); err == nil {
		return d
	}
	return s
}

// decodeText turns text in charset into UTF-8.
func decodeText(b []byte, charset string) string {
	if charset == "" || strings.EqualFold(charset, "utf-8") || strings.EqualFold(charset, "us-ascii") {
		return string(b)
	}
	e, err := htmlindex.Get(charset)
	if err != nil {
		return string(b)
	}
	out, err := e.NewDecoder().Bytes(b)
	if err != nil {
		return string(b)
	}
	return string(out)
}

var addrParser = &mail.AddressParser{WordDecoder: dec}

var angleRe = regexp.MustCompile(`<([^<>\s]+@[^<>\s]+)>`)

// address reads the first address of a header: its shown name and the
// address itself.
func address(s string) (name, addr string) {
	if s == "" {
		return "", ""
	}
	if a, err := addrParser.Parse(s); err == nil {
		return a.Name, strings.ToLower(a.Address)
	}
	if l, err := addrParser.ParseList(s); err == nil && len(l) > 0 {
		return l[0].Name, strings.ToLower(l[0].Address)
	}
	if m := angleRe.FindStringSubmatch(s); m != nil {
		return strings.TrimSpace(decodeHeader(strings.Trim(s[:strings.Index(s, "<")], ` "`))), strings.ToLower(m[1])
	}
	return "", strings.ToLower(strings.Trim(strings.TrimSpace(s), "<>"))
}

func domainOf(addr string) string {
	if i := strings.LastIndex(addr, "@"); i >= 0 {
		return strings.ToLower(strings.TrimRight(addr[i+1:], ".>"))
	}
	return ""
}

// org is a domain's registered part: mail.bank.example.co.uk → example.co.uk.
func org(domain string) string {
	domain = strings.ToLower(strings.TrimSuffix(domain, "."))
	if d, err := publicsuffix.EffectiveTLDPlusOne(domain); err == nil {
		return d
	}
	return domain
}

var mailRe = regexp.MustCompile(`[\w.+-]+@([\w-]+\.)+[\w-]{2,}`)

// analyze reads the headers; the body, links and attachments are read.
func (r *Report) analyze() {
	h := r.headers
	r.Subject = decodeHeader(h.Get("Subject"))
	r.From = decodeHeader(h.Get("From"))
	r.ReplyTo = decodeHeader(h.Get("Reply-To"))
	r.ReturnPath = h.Get("Return-Path")
	r.To = decodeHeader(h.Get("To"))
	r.Date = h.Get("Date")
	r.MessageID = h.Get("Message-Id")
	for _, v := range h["Dkim-Signature"] {
		tags := dkimTags(v)
		if tags["d"] != "" && tags["s"] != "" {
			r.dkimSel = append(r.dkimSel, tags["s"]+"._domainkey."+tags["d"])
		}
	}
	name, addr := address(h.Get("From"))
	r.FromAddr = addr
	fd := domainOf(addr)
	switch {
	case addr == "":
		r.add(maldoc.Warn, "", "", "no sender (From)")
	case len(h["From"]) > 1:
		r.add(maldoc.Bad, "", "", "two From headers: mail programs may show one and checks use the other")
	}
	if m := mailRe.FindString(name); m != "" && fd != "" && org(domainOf(m)) != org(fd) {
		r.add(maldoc.Bad, "", r.From, "the shown name holds another address (%s); the real sender is %s", m, addr)
	}
	if fd != "" && (strings.Contains(fd, "xn--") || !ascii(fd)) {
		r.add(maldoc.Warn, "", "", "the sender's domain is written with letters of other alphabets (%s): it may imitate another", fd)
	}
	if r.ReplyTo != "" {
		if l, err := addrParser.ParseList(h.Get("Reply-To")); err == nil {
			for _, a := range l {
				if d := domainOf(a.Address); d != "" && fd != "" && org(d) != org(fd) {
					r.add(maldoc.Warn, "", "", "replies go to another domain: %s", strings.ToLower(a.Address))
				}
			}
		}
	}
	if _, rp := address(r.ReturnPath); rp != "" && fd != "" && org(domainOf(rp)) != org(fd) {
		r.add(maldoc.Info, "", "", "the envelope sender (Return-Path) is another domain: %s. Usual for mailing services, and for forgeries too", rp)
	}
	if _, s := address(h.Get("Sender")); s != "" && fd != "" && org(domainOf(s)) != org(fd) {
		r.add(maldoc.Info, "", "", "sent on behalf of the sender by %s (Sender)", s)
	}
	r.hops()
	r.authResults()
	r.links()
	r.dates()
}

func ascii(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] >= 0x80 {
			return false
		}
	}
	return true
}

func dkimTags(v string) map[string]string {
	t := map[string]string{}
	for _, p := range strings.Split(v, ";") {
		k, val, ok := strings.Cut(p, "=")
		if ok {
			t[strings.TrimSpace(k)] = strings.Join(strings.Fields(val), "")
		}
	}
	return t
}

var (
	unfoldRe = regexp.MustCompile(`\r?\n[ \t]+`)
	fromRe   = regexp.MustCompile(`(?i)^from\s+(\S+)`)
	byRe     = regexp.MustCompile(`(?i)(?:^|\s)by\s+([^\s;()]+)`)
	withRe   = regexp.MustCompile(`(?i)\swith\s+([^\s;()]+)`)
	ipRe     = regexp.MustCompile(`\[(?:IPv6:)?([0-9A-Fa-f:.]+)\]|\(([0-9]{1,3}(?:\.[0-9]{1,3}){3})\)`)
)

// hops reads the Received headers, newest first in the mail.
func (r *Report) hops() {
	rec := r.headers["Received"]
	for i := len(rec) - 1; i >= 0; i-- {
		s := strings.TrimSpace(unfoldRe.ReplaceAllString(rec[i], " "))
		hop := Hop{Raw: s}
		body := s
		if j := strings.LastIndex(s, ";"); j >= 0 {
			if t, err := mail.ParseDate(strings.TrimSpace(s[j+1:])); err == nil {
				hop.Time = t
			}
			body = s[:j]
		}
		fromPart := ""
		if m := fromRe.FindStringSubmatch(body); m != nil {
			hop.From = strings.Trim(m[1], "[]")
			fromPart = body
			if k := byRe.FindStringIndex(body); k != nil {
				fromPart = body[:k[0]]
			}
		}
		if m := byRe.FindStringSubmatch(body); m != nil {
			hop.By = m[1]
		}
		if m := withRe.FindStringSubmatch(body); m != nil {
			hop.With = m[1]
		}
		for _, m := range ipRe.FindAllStringSubmatch(fromPart, -1) {
			ip := m[1] + m[2]
			if net.ParseIP(ip) != nil {
				hop.IP = ip
				break
			}
		}
		if hop.IP == "" && net.ParseIP(hop.From) != nil {
			hop.IP = hop.From
		}
		r.Hops = append(r.Hops, hop)
	}
}

// public tells an address on the internet from a local one.
func public(ip net.IP) bool {
	return ip != nil && !ip.IsPrivate() && !ip.IsLoopback() && !ip.IsLinkLocalUnicast() && !ip.IsUnspecified() &&
		!(ip.To4() != nil && ip.To4()[0] == 100 && ip.To4()[1]&0xC0 == 64) // 100.64/10
}

// Entry is the hop where the mail came into the receiving service: the
// newest Received with an internet address in its "from" part. That
// address is the one SPF judges.
func (r *Report) Entry() (Hop, bool) {
	for i := len(r.Hops) - 1; i >= 0; i-- {
		if public(net.ParseIP(r.Hops[i].IP)) {
			return r.Hops[i], true
		}
	}
	return Hop{}, false
}

func (r *Report) dates() {
	d, err := mail.ParseDate(r.Date)
	if r.Date == "" {
		return
	}
	if err != nil {
		r.add(maldoc.Info, "", r.Date, "the date cannot be read: mail programs that write it properly do not do this")
		return
	}
	var newest time.Time
	for _, h := range r.Hops {
		if !h.Time.IsZero() && h.Time.After(newest) {
			newest = h.Time
		}
	}
	if !newest.IsZero() && d.Sub(newest) > time.Hour {
		r.add(maldoc.Warn, "", r.Date, "the date written in the mail is %s later than its arrival: it was set by hand or by a wrong clock", strings.TrimSuffix(d.Sub(newest).Round(time.Minute).String(), "0s"))
	}
}

// ErrNoMail is returned for a file that is not a mail.
var ErrNoMail = errors.New("not an e-mail")

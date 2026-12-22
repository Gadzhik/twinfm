package mailcheck

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"fmt"
	"net"
	"os"
	"strings"
	"testing"

	"github.com/emersion/go-msgauth/dkim"

	"twinfm/internal/maldoc"
)

// Every name and address here is invented or reserved for examples.

func lines(r *Report) string {
	var b strings.Builder
	for _, f := range r.Findings {
		fmt.Fprintf(&b, "%d %s | %s\n", f.Level, fmt.Sprintf(f.Text, f.Args...), f.Where)
	}
	for _, a := range r.Attachments {
		for _, f := range a.Report.Findings {
			fmt.Fprintf(&b, "  att %d %s | %s\n", f.Level, fmt.Sprintf(f.Text, f.Args...), f.Where)
		}
	}
	return b.String()
}

func expect(t *testing.T, r *Report, want ...string) {
	t.Helper()
	all := lines(r)
	for _, w := range want {
		if !strings.Contains(all, w) {
			t.Errorf("no %q in\n%s", w, all)
		}
	}
}

func crlf(s string) string {
	return strings.ReplaceAll(strings.ReplaceAll(s, "\r\n", "\n"), "\n", "\r\n")
}

const plainMail = `Received: from mx.example.org (mx.example.org [192.0.2.25])
	by inbound.example.com with ESMTPS id 7f3a; Tue, 1 Dec 2026 10:00:05 +0000
Received: from laptop.example.org (laptop.example.org [10.0.0.5])
	by mx.example.org with ESMTPSA id 11ab; Tue, 1 Dec 2026 10:00:02 +0000
Return-Path: <anna@example.org>
From: =?utf-8?B?0JDQvdC90LAg0J/QtdGC0YDQvtCy0LA=?= <anna@example.org>
To: someone@example.com
Subject: =?koi8-r?B?79TexdQ=?=
Date: Tue, 1 Dec 2026 09:59:58 +0000
Message-ID: <1@example.org>
MIME-Version: 1.0
Content-Type: multipart/mixed; boundary="b1"

--b1
Content-Type: multipart/alternative; boundary="b2"

--b2
Content-Type: text/plain; charset=koi8-r
Content-Transfer-Encoding: quoted-printable

=F0=D2=C9=D7=C5=D4, =CF=D4=DE=C5=D4 =D7=CF =D7=CC=CF=D6=C5=CE=C9=C9: https://docs.example.org/report
--b2
Content-Type: text/html; charset=utf-8

<html><body><p>See <a href="https://docs.example.org/report">docs.example.org/report</a></p></body></html>
--b2--
--b1
Content-Type: text/plain; name="notes.txt"
Content-Disposition: attachment; filename="notes.txt"
Content-Transfer-Encoding: base64

` + "aGVsbG8K" + `
--b1--
`

func TestPlain(t *testing.T) {
	r, err := Parse("a.eml", []byte(crlf(plainMail)))
	if err != nil {
		t.Fatal(err)
	}
	if r.Subject != "Отчет" || r.From != "Анна Петрова <anna@example.org>" || r.FromAddr != "anna@example.org" || r.Kind != "E-mail (.eml)" {
		t.Errorf("%q %q %q", r.Subject, r.From, r.FromAddr)
	}
	if !strings.HasPrefix(r.Text, "Привет, отчет во вложении") {
		t.Errorf("text %q", r.Text)
	}
	if len(r.Hops) != 2 || r.Hops[0].IP != "10.0.0.5" || r.Hops[0].By != "mx.example.org" || r.Hops[1].IP != "192.0.2.25" || r.Hops[1].With != "ESMTPS" || r.Hops[1].Time.IsZero() {
		t.Errorf("%+v", r.Hops)
	}
	if e, ok := r.Entry(); !ok || e.IP != "192.0.2.25" {
		t.Error(e)
	}
	if len(r.Attachments) != 1 || r.Attachments[0].Name != "notes.txt" || string(r.Attachments[0].Data) != "hello\n" {
		t.Errorf("%+v", r.Attachments)
	}
	if r.Worst() > maldoc.Info {
		t.Error(lines(r))
	}
	if len(r.Links) != 2 {
		t.Errorf("%+v", r.Links)
	}
}

const badMail = `Received: from relay.example.net (relay.example.net [192.0.2.80])
	by inbound.example.com with ESMTP id 1; Tue, 1 Dec 2026 10:00:05 +0000
Authentication-Results: inbound.example.com; spf=softfail smtp.mailfrom=example.org; dkim=fail header.d=example.org; dmarc=fail header.from=example.org
Authentication-Results: inbound.example.com; spf=pass smtp.mailfrom=example.org; dkim=pass header.d=example.org; dmarc=pass header.from=example.org
From: "Support <help@bank.example.net>" <help@xn--bnk-sna.example>
From: <other@example.org>
Reply-To: <collect@example.info>
Return-Path: <bounce@mailer.example.com>
To: someone@example.com
Subject: Account locked
Date: Tue, 3 Dec 2026 10:00:00 +0000
MIME-Version: 1.0
Content-Type: multipart/mixed; boundary="b1"

--b1
Content-Type: text/html; charset=utf-8

<html><body>
<a href="http://203.0.113.9/login">https://bank.example.net/login</a>
<a href="https://bank.example.net@198.51.100.3/x">sign in</a>
<a href="javascript:alert(1)">open</a>
<a href="https://click.example.com/r/1">www.shop.example</a>
<a href="file://198.51.100.3/share/run.exe">document</a>
<form action="https://collect.example.info/p"><input type="password"></form>
</body></html>
--b1
Content-Type: application/octet-stream; name="=?utf-8?Q?scan.pdf.exe?="
Content-Transfer-Encoding: base64

TVqQAAMAAAAEAAAA//8AALgAAAAAAAAAQAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAgAAAAA==
--b1
Content-Type: message/rfc822

Subject: inner
From: x@example.org
Content-Type: multipart/mixed; boundary="c"

--c
Content-Type: application/octet-stream
Content-Disposition: attachment; filename="run.hta"

<html><script>new ActiveXObject('WScript.Shell').Run('calc')</script></html>
--c--
--b1--
`

func TestBad(t *testing.T) {
	r, err := Parse("b.eml", []byte(crlf(badMail)))
	if err != nil {
		t.Fatal(err)
	}
	expect(t, r,
		"2 two From headers",
		"2 the shown name holds another address (help@bank.example.net); the real sender is help@xn--bnk-sna.example",
		"1 the sender's domain is written with letters of other alphabets (xn--bnk-sna.example)",
		"1 replies go to another domain: collect@example.info",
		"0 the envelope sender (Return-Path) is another domain: bounce@mailer.example.com",
		"0 more verdicts lower down (1)",
		"1 the receiving server inbound.example.com: SPF gave softfail (example.org)",
		"2 the receiving server inbound.example.com: DKIM failed (example.org)",
		"2 the receiving server inbound.example.com: DMARC failed (example.org)",
		"2 a link shows bank.example.net but leads to 203.0.113.9",
		"1 a link goes to a bare IP address (203.0.113.9)",
		"2 a link hides where it goes: what is before the @ (bank.example.net) is not the address, 198.51.100.3 is",
		"2 a link runs code instead of opening a page",
		"1 a link shows shop.example but leads to click.example.com",
		"2 a link opens a file, a network share or a Windows handler",
		"1 a form in the mail: what is typed into it is sent to collect.example.info",
		"1 the date written in the mail is 48h0m later than its arrival",
		"0 a message attached to this one: its attachments are read too | inner",
		"att 2 a double ending: it looks like .pdf but is .exe | scan.pdf.exe",
		"att 2 an HTML application: Windows runs it with full rights, outside the browser | inner › run.hta",
	)
	if strings.Contains(lines(r), "DKIM passed") {
		t.Error("a lower verdict was trusted")
	}
	if r.Worst() != maldoc.Bad {
		t.Error(r.Worst())
	}
}

func TestMsg(t *testing.T) {
	r, err := Read("../maldoc/testdata/made-up.msg")
	if err != nil {
		t.Fatal(err)
	}
	if r.Kind != "Outlook message (.msg)" || r.Subject != "Your account is locked" || len(r.Hops) != 2 || len(r.Attachments) != 2 {
		t.Errorf("%q %q %d %d", r.Kind, r.Subject, len(r.Hops), len(r.Attachments))
	}
	expect(t, r, "2 the shown name holds another address (support@bank.example.net); the real sender is help@example.org",
		"1 replies go to another domain: collect@example.info",
		"2 the receiving server inbound.example.com: SPF failed (bank.example.net)",
		"0 the receiving server inbound.example.com: no DKIM",
		"2 a link shows bank.example.net but leads to 203.0.113.9",
		"att 2 a double ending: it looks like .pdf but is .exe | invoice.pdf.exe")
	if q := r.Queries(); strings.Join(q, ",") != "_dmarc.example.org,example.org (SPF)" {
		t.Error(q)
	}
	fs := r.Online(context.Background(), fakeDNS{"example.org": {"v=spf1 ip4:192.0.2.25 -all"}})
	if len(fs) == 0 {
		t.Fatal("no online findings")
	}
	expect(t, r, "0 DKIM cannot be checked on an Outlook .msg", "today's SPF record of example.org allows 192.0.2.25", "1 example.org has no DMARC record")
}

type fakeDNS map[string][]string

func (f fakeDNS) LookupTXT(_ context.Context, name string) ([]string, error) {
	if v, ok := f[strings.TrimSuffix(strings.ToLower(name), ".")]; ok {
		return v, nil
	}
	return nil, &net.DNSError{Err: "no such host", Name: name, IsNotFound: true}
}
func (f fakeDNS) LookupMX(_ context.Context, name string) ([]*net.MX, error) {
	return nil, &net.DNSError{Err: "no such host", Name: name, IsNotFound: true}
}
func (f fakeDNS) LookupIPAddr(_ context.Context, name string) ([]net.IPAddr, error) {
	return nil, &net.DNSError{Err: "no such host", Name: name, IsNotFound: true}
}
func (f fakeDNS) LookupAddr(_ context.Context, addr string) ([]string, error) {
	return nil, &net.DNSError{Err: "no such host", Name: addr, IsNotFound: true}
}

func TestOnline(t *testing.T) {
	pub, key, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	var signed bytes.Buffer
	if err := dkim.Sign(&signed, strings.NewReader(crlf(plainMail)), &dkim.SignOptions{Domain: "example.org", Selector: "s1", Signer: key}); err != nil {
		t.Fatal(err)
	}
	dns := fakeDNS{
		"s1._domainkey.example.org": {"v=DKIM1; k=ed25519; p=" + base64.StdEncoding.EncodeToString(pub)},
		"example.org":               {"v=spf1 ip4:192.0.2.25 -all"},
		"_dmarc.example.org":        {"v=DMARC1; p=reject"},
	}
	r, err := Parse("a.eml", signed.Bytes())
	if err != nil {
		t.Fatal(err)
	}
	if q := strings.Join(r.Queries(), ","); q != "_dmarc.example.org,example.org (SPF),s1._domainkey.example.org" {
		t.Error(q)
	}
	r.Online(context.Background(), dns)
	expect(t, r, "0 a valid DKIM signature of example.org, the sender's domain", "0 today's SPF record of example.org allows 192.0.2.25 to send its mail", "0 DMARC passes: example.org")
	if r.Worst() > maldoc.Info {
		t.Error(lines(r))
	}
	// the text changed after signing, and sent from a server not allowed
	forged := bytes.Replace(signed.Bytes(), []byte("=CF=D4=DE=C5=D4"), []byte("=D3=DE=C5=D4"), 1)
	forged = bytes.Replace(forged, []byte("[192.0.2.25]"), []byte("[198.51.100.66]"), 1)
	r, _ = Parse("f.eml", forged)
	r.Online(context.Background(), dns)
	expect(t, r, "2 the DKIM signature of example.org does not match", "2 today's SPF record of example.org does not allow 198.51.100.66", "2 DMARC fails: neither a valid signature nor an allowed server of example.org, and the domain asks to reject such mail")
	// p=none
	dns["_dmarc.example.org"] = []string{"v=DMARC1; p=none"}
	r, _ = Parse("f.eml", forged)
	r.Online(context.Background(), dns)
	expect(t, r, "1 DMARC fails: neither a valid signature nor an allowed server of example.org; the domain only asks to watch (p=none)")
	// no signature at all
	r, _ = Parse("a.eml", []byte(crlf(plainMail)))
	r.Online(context.Background(), dns)
	expect(t, r, "1 no DKIM signature")
	// no envelope sender kept
	r, _ = Parse("a.eml", []byte(crlf(strings.Replace(plainMail, "Return-Path: <anna@example.org>\n", "", 1))))
	if q := strings.Join(r.Queries(), ","); q != "_dmarc.example.org" {
		t.Error(q)
	}
	r.Online(context.Background(), dns)
	expect(t, r, "0 SPF cannot be checked: the mail does not keep its envelope sender (Return-Path)")
}

func TestNotMail(t *testing.T) {
	if _, err := Parse("x.eml", []byte("\x00\x01 not a mail")); err == nil {
		t.Error("garbage read as mail")
	}
	b, _ := os.ReadFile("../maldoc/testdata/t.doc")
	if _, err := Parse("t.msg", b); err == nil {
		t.Error(".doc read as .msg")
	}
}

func TestTexts(t *testing.T) {
	known := map[string]bool{}
	for _, s := range Texts {
		known[s] = true
	}
	var reps []*Report
	for _, m := range []string{plainMail, badMail} {
		r, _ := Parse("x.eml", []byte(crlf(m)))
		r.Online(context.Background(), fakeDNS{})
		reps = append(reps, r)
	}
	r, _ := Read("../maldoc/testdata/made-up.msg")
	r.Online(context.Background(), fakeDNS{})
	reps = append(reps, r)
	for _, r := range reps {
		if !known[r.Kind] {
			t.Errorf("kind %q", r.Kind)
		}
		for _, f := range r.Findings {
			if !known[f.Text] {
				t.Errorf("%q not in Texts", f.Text)
			}
		}
	}
}

package osint

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// What the owner of an e-mail address published about it themself: a
// Gravatar profile, an OpenPGP key whose address they confirmed. Nothing
// here is found about them by others.

var (
	GravatarBase = "https://api.gravatar.com"
	OpenPGPBase  = "https://keys.openpgp.org"
)

// emailProfilesSection asks Gravatar (by the address's SHA-256, as its
// API wants) and keys.openpgp.org (by the address: it answers only for
// addresses their owners confirmed).
func emailProfilesSection(ctx context.Context, email string) Section {
	sec := Section{Title: "Profiles the address's owner published", Source: "Gravatar's API (asked by the address's SHA-256) and keys.openpgp.org (asked by the address): what the owner wrote and confirmed, not found about them by others"}
	email = strings.ToLower(strings.TrimSpace(email))
	sec.Lines = append(sec.Lines, gravatarLines(ctx, email)...)
	sec.Lines = append(sec.Lines, openPGPLines(ctx, email)...)
	return sec
}

func gravatarLines(ctx context.Context, email string) []string {
	h := sha256.Sum256([]byte(email))
	var p struct {
		DisplayName string `json:"display_name"`
		ProfileURL  string `json:"profile_url"`
		Location    string `json:"location"`
		Description string `json:"description"`
		JobTitle    string `json:"job_title"`
		Company     string `json:"company"`
		Verified    []struct {
			Label string `json:"service_label"`
			URL   string `json:"url"`
		} `json:"verified_accounts"`
	}
	err := getJSON(ctx, GravatarBase+"/v3/profiles/"+hex.EncodeToString(h[:]), &p)
	switch {
	case err == errNotFound:
		return []string{"Gravatar: no public profile for this address"}
	case err != nil:
		return []string{"Gravatar: not checked (" + shortErr(err) + ")"}
	}
	var parts []string
	for _, f := range []struct{ name, v string }{{"name", p.DisplayName}, {"place", p.Location}, {"job", p.JobTitle}, {"company", p.Company}} {
		if v := strings.TrimSpace(f.v); v != "" {
			parts = append(parts, f.name+" "+trimTo(v, 80))
		}
	}
	out := []string{"Gravatar: a public profile, written by the owner: " + orNone(parts) + "; " + p.ProfileURL}
	if d := strings.Join(strings.Fields(p.Description), " "); d != "" {
		out = append(out, "Gravatar, about: "+trimTo(d, 200))
	}
	var acc []string
	for _, a := range p.Verified {
		if len(acc) < 10 {
			acc = append(acc, a.Label+" "+a.URL)
		}
	}
	if len(acc) > 0 {
		out = append(out, "Gravatar, accounts the owner linked and Gravatar verified: "+strings.Join(acc, ", "))
	}
	return out
}

func openPGPLines(ctx context.Context, email string) []string {
	req, err := http.NewRequestWithContext(ctx, "GET", OpenPGPBase+"/vks/v1/by-email/"+url.PathEscape(email), nil)
	if err != nil {
		return nil
	}
	req.Header.Set("User-Agent", UserAgent)
	resp, err := client.Do(req)
	if err != nil {
		return []string{"keys.openpgp.org: not checked (" + shortErr(err) + ")"}
	}
	defer resp.Body.Close()
	switch resp.StatusCode {
	case 404:
		return []string{"keys.openpgp.org: no key with this address confirmed by its owner"}
	case 200:
	default:
		return []string{"keys.openpgp.org: not checked (" + resp.Status + ")"}
	}
	b, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	k := readArmoredKey(b)
	s := "keys.openpgp.org: an OpenPGP key whose owner confirmed this address by e-mail"
	if k.fingerprint != "" {
		s += "; fingerprint " + k.fingerprint
	}
	if !k.created.IsZero() {
		s += "; key made " + k.created.UTC().Format("2006-01-02")
	}
	if len(k.uids) > 0 {
		s += "; names in it: " + strings.Join(k.uids, "; ")
	}
	return []string{s}
}

type pgpKey struct {
	fingerprint string
	created     time.Time
	uids        []string
}

// readArmoredKey reads an ASCII-armored public key: the fingerprint
// keys.openpgp.org writes in its first Comment, the primary key's
// creation time and the user ids (RFC 4880: packet tags 6 and 13).
func readArmoredKey(b []byte) pgpKey {
	var k pgpKey
	var body strings.Builder
	in := false
	sc := bufio.NewScanner(bytes.NewReader(b))
	for sc.Scan() {
		l := strings.TrimSpace(sc.Text())
		switch {
		case strings.HasPrefix(l, "-----BEGIN PGP PUBLIC KEY BLOCK"):
			in = true
		case strings.HasPrefix(l, "-----END"):
			in = false
		case !in:
		case strings.HasPrefix(l, "Comment:"):
			if c := strings.TrimSpace(strings.TrimPrefix(l, "Comment:")); k.fingerprint == "" && len(strings.ReplaceAll(c, " ", "")) == 40 {
				k.fingerprint = c
			}
		case strings.Contains(l, ":"), l == "", strings.HasPrefix(l, "="):
		default:
			body.WriteString(l)
		}
	}
	data, err := base64.StdEncoding.DecodeString(body.String())
	if err != nil {
		return k
	}
	for p := 0; p < len(data) && len(k.uids) < 5; {
		h := data[p]
		if h&0x80 == 0 {
			break
		}
		var tag, n, hl int
		if h&0x40 != 0 { // new format
			tag = int(h & 0x3F)
			if p+1 >= len(data) {
				break
			}
			switch l := int(data[p+1]); {
			case l < 192:
				n, hl = l, 2
			case l < 224 && p+2 < len(data):
				n, hl = (l-192)<<8+int(data[p+2])+192, 3
			case l == 255 && p+5 < len(data):
				n, hl = int(binary.BigEndian.Uint32(data[p+2:])), 6
			default:
				return k // partial lengths: not in a key
			}
		} else { // old format
			tag = int(h>>2) & 0x0F
			switch h & 3 {
			case 0:
				if p+1 < len(data) {
					n, hl = int(data[p+1]), 2
				}
			case 1:
				if p+2 < len(data) {
					n, hl = int(binary.BigEndian.Uint16(data[p+1:])), 3
				}
			case 2:
				if p+4 < len(data) {
					n, hl = int(binary.BigEndian.Uint32(data[p+1:])), 5
				}
			}
			if hl == 0 {
				return k
			}
		}
		body := p + hl
		if n < 0 || body+n > len(data) {
			break
		}
		pk := data[body : body+n]
		switch tag {
		case 6:
			if len(pk) >= 5 && (pk[0] == 4 || pk[0] == 5 || pk[0] == 6) && k.created.IsZero() {
				k.created = time.Unix(int64(binary.BigEndian.Uint32(pk[1:5])), 0)
			}
		case 13:
			if u := strings.TrimSpace(string(pk)); u != "" && isPrintable(u) {
				k.uids = append(k.uids, trimTo(u, 100))
			}
		}
		p = body + n
	}
	return k
}

func isPrintable(s string) bool {
	for _, r := range s {
		if r < 0x20 || r == 0xFFFD {
			return false
		}
	}
	return true
}

// mailProviders: what a domain's MX names, the host's ending first.
var mailProviders = []struct{ suffix, name string }{
	{".google.com", "Google (Gmail or Google Workspace)"},
	{".googlemail.com", "Google (Gmail or Google Workspace)"},
	{".mail.protection.outlook.com", "Microsoft (Exchange Online, Microsoft 365)"},
	{".olc.protection.outlook.com", "Microsoft (Outlook.com)"},
	{".yandex.net", "Yandex (Yandex Mail or Yandex 360)"},
	{".yandex.ru", "Yandex (Yandex Mail or Yandex 360)"},
	{".mail.ru", "VK (Mail.ru or VK WorkSpace)"},
	{".zoho.com", "Zoho Mail"},
	{".zoho.eu", "Zoho Mail"},
	{".protonmail.ch", "Proton Mail"},
	{".messagingengine.com", "Fastmail"},
	{".mail.icloud.com", "Apple (iCloud Mail)"},
	{".yahoodns.net", "Yahoo"},
	{".pphosted.com", "Proofpoint, a filter in front of the real mail server"},
	{".mimecast.com", "Mimecast, a filter in front of the real mail server"},
	{".secureserver.net", "GoDaddy"},
	{".mx.ovh.net", "OVHcloud"},
	{".amazonaws.com", "Amazon (SES or WorkMail)"},
	{".mailgun.org", "Mailgun"},
	{".gmx.net", "GMX"},
	{".web.de", "WEB.DE"},
	{".beget.com", "Beget"},
	{".timeweb.ru", "Timeweb"},
	{".reg.ru", "REG.RU"},
}

// MailProvider names who receives a domain's mail by its MX host; ""
// when the host is no provider TwinFM knows (the domain's own server, or
// a host's).
func MailProvider(mx string) string {
	h := "." + strings.ToLower(strings.TrimSuffix(mx, "."))
	for _, p := range mailProviders {
		if strings.HasSuffix(h, p.suffix) {
			return p.name
		}
	}
	return ""
}

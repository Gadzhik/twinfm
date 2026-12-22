package mailcheck

import (
	"bytes"
	"context"
	"errors"
	"net"
	"sort"
	"strings"

	"blitiri.com.ar/go/spf"
	"github.com/emersion/go-msgauth/dkim"
	"github.com/emersion/go-msgauth/dmarc"

	"twinfm/internal/maldoc"
)

// Resolver asks DNS; *net.Resolver is one.
type Resolver = spf.DNSResolver

// Queries are the DNS names Online asks about (to show before asking):
// the DKIM keys, the SPF record of the envelope sender's domain and the
// DMARC record of the sender's domain.
func (r *Report) Queries() []string {
	var q []string
	if r.raw != nil {
		q = append(q, r.dkimSel...)
	}
	if d := r.spfDomain(); d != "" {
		if _, ok := r.Entry(); ok {
			q = append(q, d+" (SPF)")
		}
	}
	if d := domainOf(r.FromAddr); d != "" {
		q = append(q, "_dmarc."+d)
		if o := org(d); o != d {
			q = append(q, "_dmarc."+o)
		}
	}
	sort.Strings(q)
	return q
}

// spfDomain is the domain SPF judges: the envelope sender's (Return-Path),
// or for a bounce (Return-Path: <>) the name the server gave (HELO).
func (r *Report) spfDomain() string {
	if _, rp := address(r.ReturnPath); domainOf(rp) != "" {
		return domainOf(rp)
	}
	if strings.TrimSpace(r.ReturnPath) == "<>" {
		if e, ok := r.Entry(); ok && strings.Contains(e.From, ".") && net.ParseIP(e.From) == nil {
			return strings.ToLower(e.From)
		}
	}
	return ""
}

// Online checks the signatures with DNS: the DKIM signatures against the
// keys published now, SPF for the server that handed the mail to the
// receiving service, and DMARC of the sender's domain. Its findings are
// added to the report and returned.
func (r *Report) Online(ctx context.Context, res Resolver) []maldoc.Finding {
	before := len(r.Findings)
	txt := func(name string) ([]string, error) { return res.LookupTXT(ctx, name) }
	fromDom := domainOf(r.FromAddr)
	fromOrg := org(fromDom)
	var signed []string // domains with a valid signature
	spfPass := ""       // the envelope domain, when SPF passed
	dom := r.spfDomain()
	switch {
	case r.raw == nil:
		r.add(maldoc.Info, "", "", "DKIM cannot be checked on an Outlook .msg: it does not keep the mail as it came")
	default:
		vs, err := dkim.VerifyWithOptions(bytes.NewReader(r.raw), &dkim.VerifyOptions{LookupTXT: txt, MaxVerifications: 8})
		if err != nil && !errors.Is(err, dkim.ErrTooManySignatures) {
			r.add(maldoc.Warn, "", err.Error(), "the DKIM signatures cannot be read")
		}
		if len(vs) == 0 && err == nil {
			r.add(maldoc.Warn, "", "", "no DKIM signature: nothing shows which domain sent the mail")
		}
		for _, v := range vs {
			switch {
			case v.Err == nil:
				signed = append(signed, strings.ToLower(v.Domain))
				if org(v.Domain) == fromOrg {
					r.add(maldoc.Info, "", strings.Join(v.HeaderKeys, ", "), "a valid DKIM signature of %s, the sender's domain", v.Domain)
				} else {
					r.add(maldoc.Info, "", strings.Join(v.HeaderKeys, ", "), "a valid DKIM signature of %s, which is not the sender's domain", v.Domain)
				}
			case dkim.IsTempFail(v.Err):
				r.add(maldoc.Warn, "", v.Err.Error(), "the DKIM signature of %s cannot be checked now", v.Domain)
			default:
				r.add(maldoc.Bad, "", v.Err.Error(), "the DKIM signature of %s does not match: the mail was changed on the way, forged, or its key was replaced since", v.Domain)
			}
		}
	}
	e, entry := r.Entry()
	switch {
	case !entry:
		r.add(maldoc.Info, "", "", "SPF cannot be checked: no server with an internet address in the Received headers")
	case dom == "":
		r.add(maldoc.Info, "", "", "SPF cannot be checked: the mail does not keep its envelope sender (Return-Path)")
	default:
		sender := "postmaster@" + dom
		if _, rp := address(r.ReturnPath); rp != "" {
			sender = rp
		}
		ip := net.ParseIP(e.IP)
		res, err := spf.CheckHostWithSender(ip, e.From, sender, spf.WithResolver(res), spf.WithContext(ctx))
		switch res {
		case spf.Pass:
			spfPass = dom
			r.add(maldoc.Info, "", e.Raw, "today's SPF record of %s allows %s to send its mail", dom, e.IP)
		case spf.Fail:
			r.add(maldoc.Bad, "", e.Raw, "today's SPF record of %s does not allow %s to send its mail", dom, e.IP)
		case spf.SoftFail:
			r.add(maldoc.Warn, "", e.Raw, "today's SPF record of %s doubts %s (softfail)", dom, e.IP)
		case spf.None:
			r.add(maldoc.Info, "", "", "%s has no SPF record", dom)
		default:
			d := ""
			if err != nil {
				d = err.Error()
			}
			r.add(maldoc.Warn, "", d, "the SPF check of %s gave %s", dom, string(res))
		}
	}
	if d := fromDom; d != "" {
		rec, err := dmarc.LookupWithOptions(d, &dmarc.LookupOptions{LookupTXT: txt})
		atOrg := false
		if errors.Is(err, dmarc.ErrNoPolicy) && org(d) != d {
			rec, err = dmarc.LookupWithOptions(org(d), &dmarc.LookupOptions{LookupTXT: txt})
			atOrg = true
		}
		pass := false
		if err == nil {
			// aligned: the same domain (strict) or the same registered domain (relaxed)
			al := func(dom string, mode dmarc.AlignmentMode) bool {
				if mode == dmarc.AlignmentStrict {
					return dom == d
				}
				return org(dom) == fromOrg
			}
			for _, s := range signed {
				pass = pass || al(s, rec.DKIMAlignment)
			}
			pass = pass || spfPass != "" && al(spfPass, rec.SPFAlignment)
			if atOrg && rec.SubdomainPolicy != "" {
				rec.Policy = rec.SubdomainPolicy
			}
		}
		switch {
		case errors.Is(err, dmarc.ErrNoPolicy):
			r.add(maldoc.Warn, "", "", "%s has no DMARC record: receivers are not told what to do with forged mail in its name", d)
		case err != nil:
			r.add(maldoc.Warn, "", err.Error(), "the DMARC record of %s cannot be read", d)
		case pass:
			r.add(maldoc.Info, "", "", "DMARC passes: %s signed or sent the mail itself", fromOrg)
		case rec.Policy == dmarc.PolicyNone:
			r.add(maldoc.Warn, "", "", "DMARC fails: neither a valid signature nor an allowed server of %s; the domain only asks to watch (p=none)", fromOrg)
		default:
			r.add(maldoc.Bad, "", "", "DMARC fails: neither a valid signature nor an allowed server of %s, and the domain asks to %s such mail", fromOrg, string(rec.Policy))
		}
	}
	out := append([]maldoc.Finding(nil), r.Findings[before:]...)
	r.sort()
	return out
}

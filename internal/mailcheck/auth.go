package mailcheck

import (
	"strings"

	"github.com/emersion/go-msgauth/authres"

	"twinfm/internal/maldoc"
)

// authResults reads what the receiving server wrote about SPF, DKIM and
// DMARC. Only the topmost header counts: the ones below were written
// before, by servers on the way or by the sender, and can be forged.
func (r *Report) authResults() {
	ar := r.headers["Authentication-Results"]
	if len(ar) == 0 {
		if r.raw != nil || len(r.Hops) > 0 {
			r.add(maldoc.Info, "", "", "the receiving server wrote no verdict on the signatures (Authentication-Results); they can be checked online")
		}
		return
	}
	v := strings.TrimSpace(unfoldRe.ReplaceAllString(ar[0], " "))
	id, results, err := authres.Parse(v)
	if err != nil {
		r.add(maldoc.Info, "", v, "the receiving server's verdict on the signatures cannot be read")
		return
	}
	if len(ar) > 1 {
		r.add(maldoc.Info, "", "", "more verdicts lower down (%d): written before the mail arrived and not to be trusted", len(ar)-1)
	}
	for _, res := range results {
		var method, value, about string
		switch x := res.(type) {
		case *authres.SPFResult:
			method, value, about = "SPF", string(x.Value), x.From
		case *authres.DKIMResult:
			method, value, about = "DKIM", string(x.Value), x.Domain
			if about == "" {
				about = strings.TrimPrefix(x.Identifier, "@")
			}
		case *authres.DMARCResult:
			method, value, about = "DMARC", string(x.Value), x.From
		default:
			continue
		}
		if about == "" && method == "DMARC" {
			about = domainOf(r.FromAddr)
		}
		if value == "none" {
			if about == "" {
				r.add(maldoc.Info, "", v, "the receiving server %s: no %s", id, method)
			} else {
				r.add(maldoc.Info, "", v, "the receiving server %s: no %s (%s)", id, method, about)
			}
			continue
		}
		if about == "" {
			about = "?"
		}
		switch value {
		case "pass":
			r.add(maldoc.Info, "", v, "the receiving server %s: %s passed (%s)", id, method, about)
		case "fail", "hardfail":
			r.add(maldoc.Bad, "", v, "the receiving server %s: %s failed (%s)", id, method, about)
		default:
			r.add(maldoc.Warn, "", v, "the receiving server %s: %s gave %s (%s)", id, method, value, about)
		}
	}
}

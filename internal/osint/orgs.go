package osint

import (
	"context"
	"fmt"
	"math/big"
	"regexp"
	"strings"
)

// KindASN is an autonomous system: a network on the internet's routing
// map (AS13335).
const KindASN Kind = "asn"

// KindOrg is a Russian company by its tax number (ИНН, 10 digits) or its
// state registration number (ОГРН, 13 digits). The numbers of persons and
// sole traders (12 and 15 digits) are not taken: they name a person.
const KindOrg Kind = "org"

var (
	asnRe = regexp.MustCompile(`^(?i)AS\s?(\d{1,10})$`)
	orgRe = regexp.MustCompile(`^(?i)(ИНН|INN|ОГРН|OGRN)[\s:№]*(\d+)$`)
)

// detectOrg reads "AS13335", "ИНН 7707083893" and "ОГРН 1027700132195".
func detectOrg(s string) (Kind, string, bool) {
	if m := asnRe.FindStringSubmatch(s); m != nil {
		return KindASN, "AS" + m[1], true
	}
	if m := orgRe.FindStringSubmatch(s); m != nil {
		return KindOrg, strings.ToUpper(strings.NewReplacer("ИНН", "INN", "ОГРН", "OGRN", "инн", "INN", "огрн", "OGRN").Replace(m[1])) + " " + m[2], true
	}
	return "", "", false
}

// asnSection is an AS's holder and the address blocks it announces.
func asnSection(ctx context.Context, as string) Section {
	sec := Section{Title: "Autonomous system (RIPEstat)", Source: "stat.ripe.net: the registries' records and the routing tables"}
	add := func(f string, a ...any) { sec.Lines = append(sec.Lines, fmt.Sprintf(f, a...)) }
	var ov struct {
		Holder    string `json:"holder"`
		Announced bool   `json:"announced"`
	}
	if err := ripe(ctx, "as-overview", as, &ov); err != nil {
		sec.Err = err.Error()
		return sec
	}
	if ov.Holder == "" {
		add("no holder in the registries: an unassigned or private number")
		return sec
	}
	add("Holder: %s", ov.Holder)
	if !ov.Announced {
		add("announces no addresses now")
		return sec
	}
	var ap struct {
		Prefixes []struct {
			Prefix string `json:"prefix"`
		} `json:"prefixes"`
	}
	if err := ripe(ctx, "announced-prefixes", as, &ap); err != nil {
		add("its prefixes: no answer (%s)", shortErr(err))
		return sec
	}
	var v4, v6 []string
	for _, p := range ap.Prefixes {
		if strings.Contains(p.Prefix, ":") {
			v6 = append(v6, p.Prefix)
		} else {
			v4 = append(v4, p.Prefix)
		}
	}
	show := func(ps []string) string {
		if len(ps) > 12 {
			return strings.Join(ps[:12], ", ") + fmt.Sprintf(" … %d in all", len(ps))
		}
		return strings.Join(ps, ", ")
	}
	add("Announces %d IPv4 and %d IPv6 blocks (the last two weeks)", len(v4), len(v6))
	if len(v4) > 0 {
		add("IPv4: %s", show(v4))
	}
	if len(v6) > 0 {
		add("IPv6: %s", show(v6))
	}
	return sec
}

// orgSection checks a company number's check digit and reads what the
// number itself says, offline.
func orgSection(target string) Section {
	sec := Section{Title: "The number", Source: "read on this computer from the number's own structure; the registry has not been asked"}
	add := func(f string, a ...any) { sec.Lines = append(sec.Lines, fmt.Sprintf(f, a...)) }
	kind, n, _ := strings.Cut(target, " ")
	switch {
	case kind == "INN" && len(n) == 10:
		if !innOK(n) {
			add("WARNING: the check digit is wrong: no company has this ИНН (a typo?)")
			return sec
		}
		add("ИНН of a company (10 digits), check digit right")
		add("Tax office that registered it: %s (region code %s)", n[:4], n[:2])
	case kind == "OGRN" && len(n) == 13:
		if !ogrnOK(n) {
			add("WARNING: the check digit is wrong: no company has this ОГРН (a typo?)")
			return sec
		}
		add("ОГРН of a company (13 digits), check digit right")
		switch n[0] {
		case '1', '5':
			add("Registration record: the company's own (sign %c)", n[0])
		default:
			add("sign %c: another kind of record", n[0])
		}
		add("Year the record was made: 20%s; region code %s", n[1:3], n[3:5]) // ОГРН exist since 2002
	case len(n) == 12 || len(n) == 15:
		add("A number of %d digits belongs to a person or a sole trader: TwinFM looks up companies only", len(n))
	default:
		add("WARNING: a company's ИНН has 10 digits and its ОГРН 13: this has %d", len(n))
	}
	return sec
}

// innOK checks a 10-digit ИНН's last digit.
func innOK(n string) bool {
	w := []int{2, 4, 10, 3, 5, 9, 4, 6, 8}
	s := 0
	for i, k := range w {
		s += k * int(n[i]-'0')
	}
	return s%11%10 == int(n[9]-'0')
}

// ogrnOK checks a 13-digit ОГРН's last digit: the first 12 digits mod 11,
// mod 10.
func ogrnOK(n string) bool {
	x, ok := new(big.Int).SetString(n[:12], 10)
	if !ok {
		return false
	}
	return new(big.Int).Mod(x, big.NewInt(11)).Int64()%10 == int64(n[12]-'0')
}

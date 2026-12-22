package firewall

import (
	"encoding/json"
	"net/netip"
	"sort"
	"strconv"
	"strings"
)

// Packet is the first packet of a connection, or of a reply.
type Packet struct {
	V6    bool
	Proto string // tcp or udp
	Port  int    // its destination port on this computer
	State string // new, or established for a reply to this computer's own connection
}

// Phrase is a piece of an explanation: a text (one of Texts) and its
// values.
type Phrase struct {
	Text string
	Args []any
}

// Assumption is a condition the rules could not settle from the packet
// alone, and which way a path took it.
type Assumption struct {
	Key   string
	Holds bool
	What  Phrase // the condition when it holds
}

// Path is one way the rules can decide.
type Path struct {
	Accept  bool
	Unknown bool    // a verdict TwinFM cannot follow
	By      *Rule   // the rule that decided; nil: the chain's policy
	Chain   *Chain  // with a policy: its chain
	Why     *Phrase // with Unknown
	Assumed []Assumption
}

// Outcome of a packet.
type Outcome int

const (
	Allowed Outcome = iota
	Blocked
	Depends
	NotHere // the rules of this family are not in what was read
)

// Result is what happens to a packet.
type Result struct {
	Outcome Outcome
	Paths   []Path
}

// Hooks a packet coming to this computer goes through, in order.
var inHooks = map[string]int{"prerouting": 0, "input": 1}

// InChains are the filter base chains a packet to this computer passes.
func (rs *Ruleset) InChains(v6 bool) []*Chain {
	var out []*Chain
	for _, c := range rs.Chains {
		if _, ok := inHooks[c.Hook]; !ok || c.Type != "filter" || !familyOf(c.Family, v6) {
			continue
		}
		out = append(out, c)
	}
	sort.SliceStable(out, func(i, j int) bool {
		if inHooks[out[i].Hook] != inHooks[out[j].Hook] {
			return inHooks[out[i].Hook] < inHooks[out[j].Hook]
		}
		return out[i].Prio < out[j].Prio
	})
	return out
}

func familyOf(f string, v6 bool) bool {
	switch f {
	case "inet":
		return true
	case "ip":
		return !v6
	case "ip6":
		return v6
	}
	return false
}

// Evaluate follows the packet through the rules.
func (rs *Ruleset) Evaluate(p Packet) Result {
	e := &ev{rs: rs, p: p, budget: 400000}
	e.base(rs.InChains(p.V6), 0, nil, nil)
	r := Result{Paths: e.paths}
	acc, drop := 0, 0
	for _, x := range e.paths {
		switch {
		case x.Unknown:
		case x.Accept:
			acc++
		default:
			drop++
		}
	}
	switch {
	case acc == len(e.paths):
		r.Outcome = Allowed
	case drop == len(e.paths):
		r.Outcome = Blocked
	default:
		r.Outcome = Depends
	}
	return r
}

type tri int

const (
	no tri = iota
	yes
	maybe
)

type vkind int

const (
	vAccept vkind = iota
	vDrop
	vReturn
	vUnknown
)

type verdict struct {
	kind   vkind
	by     *Rule
	chain  *Chain
	policy bool
	why    *Phrase
}

type ev struct {
	rs     *Ruleset
	p      Packet
	paths  []Path
	budget int
}

func with(as []Assumption, a Assumption) []Assumption {
	out := make([]Assumption, len(as), len(as)+1)
	copy(out, as)
	return append(out, a)
}

func lookup(as []Assumption, key string) (bool, bool) {
	for _, a := range as {
		if a.Key == key {
			return a.Holds, true
		}
	}
	return false, false
}

func (e *ev) base(chains []*Chain, i int, as []Assumption, last *Rule) {
	if i == len(chains) {
		e.paths = append(e.paths, Path{Accept: true, By: last, Assumed: as})
		return
	}
	c := chains[i]
	e.chainFrom(c, 0, as, 0, func(as []Assumption, v verdict) {
		switch v.kind {
		case vAccept:
			by := last
			if v.by != nil {
				by = v.by
			}
			e.base(chains, i+1, as, by)
		case vDrop:
			e.paths = append(e.paths, Path{By: v.by, Chain: v.chain, Assumed: as})
		case vUnknown:
			e.paths = append(e.paths, Path{Unknown: true, By: v.by, Why: v.why, Assumed: as})
		}
	})
}

var tooComplex = Phrase{Text: "the rules are too many or too tangled to follow every way"}

func (e *ev) chainFrom(c *Chain, idx int, as []Assumption, depth int, k func([]Assumption, verdict)) {
	e.budget--
	if e.budget <= 0 || depth > 32 {
		k(as, verdict{kind: vUnknown, why: &tooComplex})
		return
	}
	if idx >= len(c.Rules) {
		if c.Base() {
			if c.Policy == "drop" {
				k(as, verdict{kind: vDrop, chain: c, policy: true})
			} else {
				k(as, verdict{kind: vAccept, chain: c, policy: true})
			}
			return
		}
		k(as, verdict{kind: vReturn})
		return
	}
	r := c.Rules[idx]
	if e.cannotMatch(r, as) {
		e.chainFrom(c, idx+1, as, depth, k)
		return
	}
	e.exprs(r, 0, as, depth, func(as []Assumption, v *verdict) {
		if v == nil {
			e.chainFrom(c, idx+1, as, depth, k)
			return
		}
		if v.kind == vReturn && c.Base() {
			e.chainFrom(c, len(c.Rules), as, depth, k) // the policy decides
			return
		}
		k(as, *v)
	})
}

// cannotMatch tells that one of a rule's checks surely fails, so the
// rule is passed by without taking up its other, open, checks: those
// would only add conditions that do not matter.
func (e *ev) cannotMatch(r *Rule, as []Assumption) bool {
	nth := map[string]int{}
	for _, x := range r.Expr {
		name, val := one(x)
		m, _ := val.(map[string]any)
		var t tri
		var key string
		pos := true
		switch name {
		case "match":
			var dep bool
			t, _, key, dep = e.match(r, m["left"], m["right"])
			if dep {
				return true
			}
			op, _ := m["op"].(string)
			if op == "!=" {
				pos = false
			} else if op != "==" && op != "in" && op != "" {
				t, _, key = e.compare(m)
			}
		case "xt":
			if m["type"] != "match" {
				continue
			}
			xn, _ := m["name"].(string)
			t, _, key, pos = e.xtMatch(r, xn, nth[xn])
			nth[xn]++
		default:
			continue
		}
		if t == maybe {
			if h, ok := lookup(as, key); ok && h != pos {
				return true
			}
			continue
		}
		if (t == yes) != pos {
			return true
		}
	}
	return false
}

// exprs runs a rule from its i-th expression; k gets nil when the rule
// does not decide (it did not match, or matched without a verdict).
func (e *ev) exprs(r *Rule, i int, as []Assumption, depth int, k func([]Assumption, *verdict)) {
	if i == len(r.Expr) {
		k(as, nil)
		return
	}
	next := func(as []Assumption) { e.exprs(r, i+1, as, depth, k) }
	name, val := one(r.Expr[i])
	fork := func(t tri, key string, what Phrase, holdsIsMatch bool) {
		switch t {
		case yes:
			next(as)
		case no:
			k(as, nil)
		default:
			if h, ok := lookup(as, key); ok {
				if h == holdsIsMatch {
					next(as)
				} else {
					k(as, nil)
				}
				return
			}
			next(with(as, Assumption{Key: key, Holds: holdsIsMatch, What: what}))
			k(with(as, Assumption{Key: key, Holds: !holdsIsMatch, What: what}), nil)
		}
	}
	switch name {
	case "match":
		m, _ := val.(map[string]any)
		t, what, key, dep := e.match(r, m["left"], m["right"])
		if dep {
			k(as, nil)
			return
		}
		pos := true
		if op, _ := m["op"].(string); op == "!=" {
			pos = false
			switch t {
			case yes:
				t = no
			case no:
				t = yes
			}
		} else if op != "==" && op != "in" && op != "" {
			t, what, key = e.compare(m)
		}
		fork(t, key, what, pos)
	case "xt":
		m, _ := val.(map[string]any)
		xname, _ := m["name"].(string)
		nth := 0
		for _, x := range r.Expr[:i] {
			if n, v := one(x); n == "xt" {
				if mm, _ := v.(map[string]any); mm["name"] == xname && mm["type"] == m["type"] {
					nth++
				}
			}
		}
		if m["type"] == "target" {
			v := e.xtTarget(r, xname)
			if v == nil {
				next(as)
			} else {
				k(as, v)
			}
			return
		}
		t, what, key, pos := e.xtMatch(r, xname, nth)
		if !pos && t != maybe {
			t = yes + no - t
		}
		fork(t, key, what, pos)
	case "accept", "dnat", "snat", "masquerade", "redirect":
		k(as, &verdict{kind: vAccept, by: r})
	case "drop", "reject":
		k(as, &verdict{kind: vDrop, by: r})
	case "return":
		k(as, &verdict{kind: vReturn, by: r})
	case "continue":
		k(as, nil)
	case "jump", "goto":
		m, _ := val.(map[string]any)
		t, _ := m["target"].(string)
		c := e.rs.Chain(r.Chain.Family, r.Chain.Table, t)
		if c == nil {
			k(as, &verdict{kind: vUnknown, by: r, why: &Phrase{Text: "it goes to the chain %s, which is not in the rules", Args: []any{t}}})
			return
		}
		e.chainFrom(c, 0, as, depth+1, func(as []Assumption, v verdict) {
			if v.kind == vReturn {
				if name == "goto" {
					k(as, &verdict{kind: vReturn, by: r})
				} else {
					k(as, nil)
				}
				return
			}
			k(as, &v)
		})
	case "vmap":
		e.vmap(r, val, as, depth, k, next)
	case "limit":
		m, _ := val.(map[string]any)
		fork(maybe, "limit:"+r.Where(), Phrase{Text: "while under the rate limit %s", Args: []any{show([]any{m["rate"]}) + "/" + show([]any{m["per"]})}}, true)
	case "quota":
		fork(maybe, "quota:"+r.Where(), Phrase{Text: "a data quota is not used up"}, true)
	case "counter", "log", "mangle", "meta", "ct", "notrack", "set", "map", "flow", "dup", "fwd", "secmark", "last":
		// statements: they count, log or set values; checks come as "match"
		next(as)
	case "queue":
		k(as, &verdict{kind: vUnknown, by: r, why: &Phrase{Text: "it is handed to a program (queue), which decides"}})
	default:
		fork(maybe, "x:"+r.Where()+":"+strconv.Itoa(i), Phrase{Text: "a check TwinFM does not read (%s)", Args: []any{name}}, true)
	}
}

func (e *ev) vmap(r *Rule, val any, as []Assumption, depth int, k func([]Assumption, *verdict), next func([]Assumption)) {
	m, _ := val.(map[string]any)
	var entries [][2]any
	switch d := m["data"].(type) {
	case map[string]any:
		for _, x := range anyList(d["set"]) {
			if p, ok := x.([]any); ok && len(p) == 2 {
				entries = append(entries, [2]any{p[0], p[1]})
			}
		}
	case string:
		if s := e.rs.Sets[key(r.Chain.Family, r.Chain.Table, strings.TrimPrefix(d, "@"))]; s != nil {
			for _, x := range s.Elem {
				if p, ok := x.([]any); ok && len(p) == 2 {
					entries = append(entries, [2]any{p[0], p[1]})
				}
			}
		}
	}
	var try func(j int, as []Assumption)
	try = func(j int, as []Assumption) {
		if j == len(entries) {
			k(as, nil)
			return
		}
		t, what, key, dep := e.match(r, m["key"], entries[j][0])
		apply := func(as []Assumption) {
			vo, _ := entries[j][1].(map[string]any)
			e.exprsOf(r, vo, as, depth, k)
		}
		if dep {
			k(as, nil)
			return
		}
		if h, ok := lookup(as, key); ok && t == maybe {
			t = no
			if h {
				t = yes
			}
		}
		switch t {
		case yes:
			apply(as)
		case no:
			try(j+1, as)
		default:
			apply(with(as, Assumption{Key: key, Holds: true, What: what}))
			try(j+1, with(as, Assumption{Key: key, Holds: false, What: what}))
		}
	}
	try(0, as)
}

// exprsOf runs one verdict object of a map as if it were a rule's end.
func (e *ev) exprsOf(r *Rule, vo map[string]any, as []Assumption, depth int, k func([]Assumption, *verdict)) {
	tmp := &Rule{Chain: r.Chain, Handle: r.Handle, Expr: []map[string]any{vo}, Comment: r.Comment}
	e.exprs(tmp, 0, as, depth, func(as []Assumption, v *verdict) {
		if v != nil && v.by == tmp {
			v.by = r
		}
		k(as, v)
	})
}

func canon(v any) string {
	b, _ := json.Marshal(v)
	return string(b)
}

// values flattens the right side of a check; ok is false when a named
// set cannot be read (it is filled while running, or missing).
func (e *ev) values(r *Rule, v any) ([]any, bool) {
	switch x := v.(type) {
	case map[string]any:
		if s, ok := x["set"]; ok {
			var out []any
			okAll := true
			for _, y := range anyList(s) {
				vs, ok := e.values(r, y)
				out = append(out, vs...)
				okAll = okAll && ok
			}
			return out, okAll
		}
		if el, ok := x["elem"].(map[string]any); ok {
			return e.values(r, el["val"])
		}
		return []any{x}, true
	case string:
		if strings.HasPrefix(x, "@") {
			s := e.rs.Sets[key(r.Chain.Family, r.Chain.Table, x[1:])]
			if s == nil || s.Dynamic {
				return nil, false
			}
			return e.values(r, map[string]any{"set": s.Elem})
		}
	case []any:
		var out []any
		for _, y := range x {
			vs, _ := e.values(r, y)
			out = append(out, vs...)
		}
		return out, true
	}
	return []any{v}, true
}

// show writes values for an explanation.
func show(vs []any) string {
	var s []string
	for _, v := range vs {
		switch x := v.(type) {
		case float64:
			s = append(s, strconv.Itoa(int(x)))
		case string:
			s = append(s, x)
		case map[string]any:
			if rg, ok := x["range"].([]any); ok && len(rg) == 2 {
				s = append(s, show(rg[:1])+"-"+show(rg[1:]))
			} else if p, ok := x["prefix"].(map[string]any); ok {
				s = append(s, show([]any{p["addr"]})+"/"+show([]any{p["len"]}))
			} else {
				s = append(s, canon(x))
			}
		default:
			s = append(s, canon(x))
		}
	}
	return strings.Join(s, ", ")
}

var protoNum = map[string]int{"icmp": 1, "igmp": 2, "tcp": 6, "udp": 17, "ipv6-icmp": 58, "icmpv6": 58, "sctp": 132, "udplite": 136, "gre": 47, "esp": 50, "ah": 51}

func protoOf(v any) (int, bool) {
	switch x := v.(type) {
	case float64:
		return int(x), true
	case string:
		if n, err := strconv.Atoi(x); err == nil {
			return n, true
		}
		n, ok := protoNum[x]
		return n, ok
	}
	return 0, false
}

var services = map[string]int{"ftp": 21, "ssh": 22, "telnet": 23, "smtp": 25, "domain": 53, "dns": 53, "http": 80, "pop3": 110, "sunrpc": 111, "imap": 143, "https": 443, "microsoft-ds": 445, "submission": 587, "imaps": 993, "pop3s": 995, "mysql": 3306, "postgresql": 5432, "ms-wbt-server": 3389, "bootps": 67, "bootpc": 68, "ntp": 123, "mdns": 5353, "netbios-ns": 137, "netbios-dgm": 138, "netbios-ssn": 139, "snmp": 161, "ldap": 389, "x11": 6000, "redis": 6379, "nfs": 2049, "kerberos": 88, "ipp": 631, "rsync": 873, "openvpn": 1194, "wireguard": 51820}

func portOf(v any) (int, bool) {
	switch x := v.(type) {
	case float64:
		return int(x), true
	case string:
		if n, err := strconv.Atoi(x); err == nil {
			return n, true
		}
		n, ok := services[x]
		return n, ok
	}
	return 0, false
}

// portIn checks a port against values.
func portIn(p int, vs []any, ok bool) tri {
	unknown := !ok
	for _, v := range vs {
		if m, isMap := v.(map[string]any); isMap {
			if rg, ok := m["range"].([]any); ok && len(rg) == 2 {
				a, ok1 := portOf(rg[0])
				b, ok2 := portOf(rg[1])
				if ok1 && ok2 {
					if p >= a && p <= b {
						return yes
					}
					continue
				}
			}
			unknown = true
			continue
		}
		n, ok := portOf(v)
		if !ok {
			unknown = true
			continue
		}
		if n == p {
			return yes
		}
	}
	if unknown {
		return maybe
	}
	return no
}

func addrs(vs []any) []netip.Prefix {
	var out []netip.Prefix
	for _, v := range vs {
		switch x := v.(type) {
		case string:
			if a, err := netip.ParseAddr(x); err == nil {
				out = append(out, netip.PrefixFrom(a, a.BitLen()))
			} else {
				return nil
			}
		case map[string]any:
			if p, ok := x["prefix"].(map[string]any); ok {
				a, err := netip.ParseAddr(show([]any{p["addr"]}))
				if err != nil {
					return nil
				}
				out = append(out, netip.PrefixFrom(a, int(num(p["len"]))))
			} else if rg, ok := x["range"].([]any); ok && len(rg) == 2 {
				a, err1 := netip.ParseAddr(show(rg[:1]))
				b, err2 := netip.ParseAddr(show(rg[1:]))
				if err1 != nil || err2 != nil {
					return nil
				}
				out = append(out, netip.PrefixFrom(a, a.BitLen()), netip.PrefixFrom(b, b.BitLen()))
			} else {
				return nil
			}
		default:
			return nil
		}
	}
	return out
}

var (
	loop4 = netip.MustParsePrefix("127.0.0.0/8")
	loop6 = netip.MustParsePrefix("::1/128")
	mc4   = netip.MustParsePrefix("224.0.0.0/4")
	mc6   = netip.MustParsePrefix("ff00::/8")
	bc4   = netip.MustParsePrefix("255.255.255.255/32")
)

func allIn(ps []netip.Prefix, in ...netip.Prefix) bool {
	if len(ps) == 0 {
		return false
	}
	for _, p := range ps {
		hit := false
		for _, q := range in {
			if q.Bits() <= p.Bits() && q.Contains(p.Addr()) {
				hit = true
			}
		}
		if !hit {
			return false
		}
	}
	return true
}

func strs(vs []any) []string {
	var out []string
	for _, v := range vs {
		if s, ok := v.(string); ok {
			out = append(out, s)
		}
	}
	return out
}

func has(ss []string, s string) bool {
	for _, x := range ss {
		if x == s {
			return true
		}
	}
	return false
}

func (e *ev) protoNum() int { return protoNum[e.p.Proto] }

// match checks the positive (==) form; dep tells that the check cannot
// apply to the packet at all (an IPv4 field on IPv6, a TCP field on UDP),
// so the rule does not match whatever its operator.
func (e *ev) match(r *Rule, left, right any) (t tri, what Phrase, key string, dep bool) {
	key = canon(left) + "|" + canon(right)
	vs, ok := e.values(r, right)
	sv := show(vs)
	if !ok {
		sv = show([]any{right})
	}
	lm, _ := left.(map[string]any)
	lname, lv := one(lm)
	l, _ := lv.(map[string]any)
	unknown := Phrase{Text: "%s is %s", Args: []any{lname + " " + show([]any{firstNonNil(l["key"], l["field"])}), sv}}
	switch lname {
	case "meta":
		switch l["key"] {
		case "l4proto":
			return e.protoIn(vs, ok), Phrase{Text: "its protocol is %s", Args: []any{sv}}, key, false
		case "nfproto":
			want := "ipv4"
			if e.p.V6 {
				want = "ipv6"
			}
			return triOf(has(strs(vs), want)), Phrase{}, key, false
		case "iif", "iifname":
			ss := strs(vs)
			if ok && len(ss) == len(vs) && len(ss) > 0 && allEq(ss, "lo") {
				return no, Phrase{}, key, false
			}
			return maybe, Phrase{Text: "it comes in through %s", Args: []any{sv}}, key, false
		case "oif", "oifname":
			return no, Phrase{}, key, false // a packet to this computer goes out nowhere
		case "pkttype":
			if !ok {
				return maybe, unknown, key, false
			}
			return triOf(has(strs(vs), "host") || has(strs(vs), "unicast")), Phrase{}, key, false
		}
	case "payload":
		proto, _ := l["protocol"].(string)
		field, _ := l["field"].(string)
		switch proto {
		case "ip", "ip6":
			if (proto == "ip6") != e.p.V6 {
				return no, Phrase{}, key, true
			}
			switch field {
			case "protocol", "nexthdr":
				return e.protoIn(vs, ok), Phrase{Text: "its protocol is %s", Args: []any{sv}}, key, false
			case "saddr":
				if ps := addrs(vs); ok && allIn(ps, loop4, loop6) {
					return no, Phrase{}, key, false
				}
				return maybe, Phrase{Text: "it comes from %s", Args: []any{sv}}, key, false
			case "daddr":
				if ps := addrs(vs); ok && allIn(ps, mc4, mc6, bc4) {
					return no, Phrase{}, key, false
				}
				return maybe, Phrase{Text: "it is sent to %s", Args: []any{sv}}, key, false
			}
		case "tcp", "udp", "th", "udplite", "sctp", "dccp":
			if proto != "th" && proto != e.p.Proto {
				return no, Phrase{}, key, true
			}
			switch field {
			case "dport":
				return portIn(e.p.Port, vs, ok), Phrase{Text: "it goes to port %s", Args: []any{sv}}, key, false
			case "sport":
				return maybe, Phrase{Text: "it comes from port %s", Args: []any{sv}}, key, false
			}
		case "icmp", "icmpv6", "igmp", "arp", "ether", "vlan":
			if proto == "ether" || proto == "vlan" {
				break
			}
			return no, Phrase{}, key, true
		}
	case "ct":
		if l["key"] == "state" {
			if !ok {
				return maybe, unknown, key, false
			}
			return triOf(has(strs(vs), e.p.State)), Phrase{}, key, false
		}
	case "fib":
		if l["result"] == "type" && (canon(l["flags"]) == canon([]any{"daddr"}) || canon(l["flags"]) == `"daddr"`) {
			if ok {
				return triOf(has(strs(vs), "local")), Phrase{}, key, false
			}
		}
	}
	return maybe, unknown, key, false
}

func firstNonNil(a ...any) any {
	for _, x := range a {
		if x != nil {
			return x
		}
	}
	return ""
}

func allEq(ss []string, s string) bool {
	for _, x := range ss {
		if x != s {
			return false
		}
	}
	return true
}

func triOf(b bool) tri {
	if b {
		return yes
	}
	return no
}

func (e *ev) protoIn(vs []any, ok bool) tri {
	unknown := !ok
	for _, v := range vs {
		n, ok := protoOf(v)
		if !ok {
			unknown = true
			continue
		}
		if n == e.protoNum() {
			return yes
		}
	}
	if unknown {
		return maybe
	}
	return no
}

// compare handles <, >, <=, >= on ports; anything else stays open.
func (e *ev) compare(m map[string]any) (tri, Phrase, string) {
	key := canon(m)
	op, _ := m["op"].(string)
	l, _ := m["left"].(map[string]any)
	if pl, ok := l["payload"].(map[string]any); ok && pl["field"] == "dport" {
		if n, ok := portOf(m["right"]); ok {
			p := e.p.Port
			r := map[string]bool{"<": p < n, ">": p > n, "<=": p <= n, ">=": p >= n, "lt": p < n, "gt": p > n, "le": p <= n, "ge": p >= n}
			if v, ok := r[op]; ok {
				return triOf(v), Phrase{}, key
			}
		}
	}
	return maybe, Phrase{Text: "a check TwinFM does not read (%s)", Args: []any{op}}, key
}

func (e *ev) xtTarget(r *Rule, name string) *verdict {
	switch name {
	case "REJECT", "DROP":
		return &verdict{kind: vDrop, by: r}
	case "ACCEPT", "DNAT", "SNAT", "MASQUERADE", "REDIRECT":
		return &verdict{kind: vAccept, by: r}
	case "RETURN":
		return &verdict{kind: vReturn, by: r}
	case "LOG", "NFLOG", "ULOG", "MARK", "CONNMARK", "TCPMSS", "CHECKSUM", "CT", "TRACE", "AUDIT", "CLASSIFY", "DSCP", "TOS", "TTL", "HL", "SECMARK", "CONNSECMARK":
		return nil
	}
	return &verdict{kind: vUnknown, by: r, why: &Phrase{Text: "its iptables action %s is one TwinFM does not follow", Args: []any{name}}}
}

// xtMatch reads an iptables check from the rule's iptables-save options.
// pos is false when the check was negated ("!").
func (e *ev) xtMatch(r *Rule, name string, nth int) (tri, Phrase, string, bool) {
	key := "xt:" + r.Where() + ":" + name + ":" + strconv.Itoa(nth)
	args, found := r.xtArgs("match", name, nth)
	hidden := Phrase{Text: "an iptables check (%s) whose options only iptables-save shows", Args: []any{name}}
	if name == "comment" {
		return yes, Phrase{}, key, true
	}
	if !found {
		return maybe, hidden, key, true
	}
	opt := func(names ...string) (string, bool, bool) { // value, negated, found
		for i, a := range args {
			for _, n := range names {
				if a == n && i+1 < len(args) {
					return args[i+1], i > 0 && args[i-1] == "!", true
				}
			}
		}
		return "", false, false
	}
	state := func(v string) tri {
		return triOf(has(strings.Split(strings.ToLower(v), ","), e.p.State))
	}
	switch name {
	case "conntrack", "state":
		if v, neg, ok := opt("--ctstate", "--state"); ok && len(args) == 2+boolInt(neg) {
			return state(v), Phrase{}, key + v, !neg
		}
	case "multiport":
		if v, neg, ok := opt("--dports", "--destination-ports"); ok {
			var vs []any
			for _, p := range strings.Split(v, ",") {
				if a, b, isRange := strings.Cut(p, ":"); isRange {
					vs = append(vs, map[string]any{"range": []any{a, b}})
				} else {
					vs = append(vs, p)
				}
			}
			return portIn(e.p.Port, vs, true), Phrase{Text: "it goes to port %s", Args: []any{v}}, key, !neg
		}
		if v, _, ok := opt("--sports", "--source-ports", "--ports"); ok {
			return maybe, Phrase{Text: "it comes from port %s", Args: []any{v}}, key, true
		}
	case "addrtype":
		t := yes
		if v, neg, ok := opt("--dst-type"); ok {
			local := has(strings.Split(v, ","), "LOCAL")
			if local == neg {
				t = no
			}
		}
		if v, _, ok := opt("--src-type"); ok {
			if t == yes {
				return maybe, Phrase{Text: "its sender's address is of the type %s", Args: []any{v}}, key, true
			}
		}
		return t, Phrase{}, key, true
	case "pkttype":
		if v, neg, ok := opt("--pkt-type"); ok {
			return triOf(v == "host" || v == "unicast"), Phrase{}, key, !neg
		}
	case "limit", "hashlimit":
		return maybe, Phrase{Text: "while under the rate limit %s", Args: []any{firstArg(args, "--limit", "--hashlimit-upto", "--hashlimit")}}, key, true
	case "recent":
		return maybe, Phrase{Text: "depending on its sender's recent connections"}, key, true
	case "connlimit":
		return maybe, Phrase{Text: "its sender has few connections open"}, key, true
	case "tcp", "udp":
		if v, neg, ok := opt("--dport", "--destination-port"); ok && len(args) == 2+boolInt(neg) {
			return portIn(e.p.Port, []any{v}, true), Phrase{Text: "it goes to port %s", Args: []any{v}}, key, !neg
		}
		return maybe, Phrase{Text: "its TCP flags are %s", Args: []any{strings.Join(args, " ")}}, key, true
	case "icmp", "icmp6", "icmpv6":
		return no, Phrase{}, key, true
	case "set":
		return maybe, Phrase{Text: "its address is in the ipset %s", Args: []any{firstArg(args, "--match-set")}}, key, true
	}
	return maybe, Phrase{Text: "an iptables check: %s", Args: []any{strings.TrimSpace(name + " " + strings.Join(args, " "))}}, key, true
}

func boolInt(b bool) int {
	if b {
		return 1
	}
	return 0
}

func firstArg(args []string, names ...string) string {
	for i, a := range args {
		for _, n := range names {
			if a == n && i+1 < len(args) {
				return args[i+1]
			}
		}
	}
	return "?"
}

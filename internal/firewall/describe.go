package firewall

import (
	"strings"
)

// Not wraps a phrase that does not hold.
func Not(p Phrase) Phrase { return Phrase{Text: "not: %s", Args: []any{p}} }

// Describe tells in plain words what a rule checks and does.
func (rs *Ruleset) Describe(r *Rule) (conds, actions []Phrase) {
	e := &ev{rs: rs}
	nth := map[string]int{}
	for _, x := range r.Expr {
		name, val := one(x)
		m, _ := val.(map[string]any)
		switch name {
		case "match":
			p := e.describeMatch(r, m["left"], m["right"])
			if op, _ := m["op"].(string); op == "!=" {
				p = Not(p)
			} else if op != "==" && op != "in" && op != "" {
				p = Phrase{Text: "%s is %s %s", Args: []any{renderLeft(m["left"]), op, show([]any{m["right"]})}}
			}
			conds = append(conds, p)
		case "xt":
			xn, _ := m["name"].(string)
			if m["type"] == "target" {
				actions = append(actions, xtAction(r, xn))
				continue
			}
			i := nth[xn]
			nth[xn]++
			if p, ok := xtDescribe(r, xn, i); ok {
				conds = append(conds, p)
			}
		case "limit":
			conds = append(conds, Phrase{Text: "while under the rate limit %s", Args: []any{show([]any{m["rate"]}) + "/" + show([]any{m["per"]})}})
		case "accept":
			actions = append(actions, Phrase{Text: "let it through"})
		case "drop":
			actions = append(actions, Phrase{Text: "drop it without an answer"})
		case "reject":
			actions = append(actions, Phrase{Text: "refuse it (the sender learns it is refused)"})
		case "return":
			actions = append(actions, Phrase{Text: "go back to the chain that sent it here"})
		case "jump":
			actions = append(actions, Phrase{Text: "check it with the chain %s, then go on here", Args: []any{m["target"]}})
		case "goto":
			actions = append(actions, Phrase{Text: "go on in the chain %s, not coming back", Args: []any{m["target"]}})
		case "log":
			actions = append(actions, Phrase{Text: "write it to the system log"})
		case "dnat", "redirect":
			actions = append(actions, Phrase{Text: "pass it on to %s", Args: []any{natTo(m)}})
		case "snat":
			actions = append(actions, Phrase{Text: "send it out as %s", Args: []any{natTo(m)}})
		case "masquerade":
			actions = append(actions, Phrase{Text: "send it out with this computer's address"})
		case "vmap":
			actions = append(actions, Phrase{Text: "decide by %s: %s", Args: []any{renderLeft(m["key"]), renderVmap(m["data"])}})
		case "queue":
			actions = append(actions, Phrase{Text: "hand it to a program, which decides"})
		case "counter", "comment":
		case "quota":
			conds = append(conds, Phrase{Text: "a data quota is not used up"})
		case "mangle", "meta", "ct":
			actions = append(actions, Phrase{Text: "set a value on it: %s", Args: []any{canon(val)}})
		case "set", "map":
			actions = append(actions, Phrase{Text: "add it to the set %s", Args: []any{show([]any{m["set"]})}})
		case "notrack":
			actions = append(actions, Phrase{Text: "leave it out of connection tracking"})
		default:
			conds = append(conds, Phrase{Text: "a check TwinFM does not read (%s)", Args: []any{name}})
		}
	}
	return conds, actions
}

func natTo(m map[string]any) string {
	s := show([]any{m["addr"]})
	if m["addr"] == nil {
		s = ""
	}
	if m["port"] != nil {
		s += ":" + show([]any{m["port"]})
	}
	if s == "" {
		s = canon(m)
	}
	return s
}

func renderVmap(d any) string {
	m, ok := d.(map[string]any)
	if !ok {
		return show([]any{d})
	}
	var s []string
	for _, x := range anyList(m["set"]) {
		if p, ok := x.([]any); ok && len(p) == 2 {
			vn, vv := one(asMap(p[1]))
			if t, ok := asMap(vv)["target"]; ok {
				vn += " " + show([]any{t})
			}
			s = append(s, show(p[:1])+" → "+vn)
		}
	}
	return strings.Join(s, ", ")
}

func asMap(v any) map[string]any {
	m, _ := v.(map[string]any)
	return m
}

func (e *ev) describeMatch(r *Rule, left, right any) Phrase {
	vs, ok := e.values(r, right)
	sv := show(vs)
	if !ok {
		sv = show([]any{right})
	}
	lname, lv := one(asMap(left))
	l := asMap(lv)
	switch lname {
	case "meta":
		switch l["key"] {
		case "l4proto":
			return Phrase{Text: "its protocol is %s", Args: []any{sv}}
		case "nfproto":
			return Phrase{Text: "it is %s", Args: []any{sv}}
		case "iif", "iifname":
			return Phrase{Text: "it comes in through %s", Args: []any{sv}}
		case "oif", "oifname":
			return Phrase{Text: "it goes out through %s", Args: []any{sv}}
		case "pkttype":
			return Phrase{Text: "it is a %s packet", Args: []any{sv}}
		}
	case "payload":
		switch l["field"] {
		case "protocol", "nexthdr":
			return Phrase{Text: "its protocol is %s", Args: []any{sv}}
		case "saddr":
			return Phrase{Text: "it comes from %s", Args: []any{sv}}
		case "daddr":
			return Phrase{Text: "it is sent to %s", Args: []any{sv}}
		case "dport":
			return Phrase{Text: "it goes to port %s", Args: []any{sv}}
		case "sport":
			return Phrase{Text: "it comes from port %s", Args: []any{sv}}
		}
	case "ct":
		if l["key"] == "state" {
			return Phrase{Text: "the connection is %s", Args: []any{sv}}
		}
	case "fib":
		if l["result"] == "type" {
			return Phrase{Text: "the address it is sent to is of the type %s", Args: []any{sv}}
		}
	}
	return Phrase{Text: "%s is %s", Args: []any{renderLeft(left), sv}}
}

func xtDescribe(r *Rule, name string, nth int) (Phrase, bool) {
	if name == "comment" {
		return Phrase{}, false
	}
	args, found := r.xtArgs("match", name, nth)
	if !found {
		return Phrase{Text: "an iptables check (%s) whose options only iptables-save shows", Args: []any{name}}, true
	}
	val := func(n ...string) (string, bool) {
		for i, a := range args {
			for _, x := range n {
				if a == x && i+1 < len(args) {
					return args[i+1], i > 0 && args[i-1] == "!"
				}
			}
		}
		return "", false
	}
	neg := func(p Phrase, n bool) Phrase {
		if n {
			return Not(p)
		}
		return p
	}
	switch name {
	case "conntrack", "state":
		if v, n := val("--ctstate", "--state"); v != "" {
			return neg(Phrase{Text: "the connection is %s", Args: []any{strings.ToLower(v)}}, n), true
		}
	case "multiport":
		if v, n := val("--dports", "--destination-ports"); v != "" {
			return neg(Phrase{Text: "it goes to port %s", Args: []any{strings.ReplaceAll(v, ":", "-")}}, n), true
		}
	case "addrtype":
		if v, n := val("--dst-type"); v != "" {
			return neg(Phrase{Text: "the address it is sent to is of the type %s", Args: []any{strings.ToLower(v)}}, n), true
		}
		if v, n := val("--src-type"); v != "" {
			return neg(Phrase{Text: "its sender's address is of the type %s", Args: []any{v}}, n), true
		}
	case "limit", "hashlimit":
		return Phrase{Text: "while under the rate limit %s", Args: []any{firstArg(args, "--limit", "--hashlimit-upto", "--hashlimit")}}, true
	case "recent":
		return Phrase{Text: "depending on its sender's recent connections"}, true
	case "pkttype":
		if v, n := val("--pkt-type"); v != "" {
			return neg(Phrase{Text: "it is a %s packet", Args: []any{v}}, n), true
		}
	}
	return Phrase{Text: "an iptables check: %s", Args: []any{strings.TrimSpace(name + " " + strings.Join(args, " "))}}, true
}

func xtAction(r *Rule, name string) Phrase {
	args, _ := r.xtArgs("target", name, 0)
	switch name {
	case "REJECT":
		return Phrase{Text: "refuse it (the sender learns it is refused)"}
	case "LOG", "NFLOG":
		return Phrase{Text: "write it to the system log"}
	case "DNAT":
		return Phrase{Text: "pass it on to %s", Args: []any{firstArg(args, "--to-destination")}}
	case "SNAT":
		return Phrase{Text: "send it out as %s", Args: []any{firstArg(args, "--to-source")}}
	case "MASQUERADE":
		return Phrase{Text: "send it out with this computer's address"}
	}
	return Phrase{Text: "the iptables action %s", Args: []any{strings.TrimSpace(name + " " + strings.Join(args, " "))}}
}

func renderLeft(v any) string {
	n, x := one(asMap(v))
	m := asMap(x)
	switch n {
	case "meta":
		return "meta " + show([]any{m["key"]})
	case "payload":
		if m["protocol"] != nil {
			return show([]any{m["protocol"]}) + " " + show([]any{m["field"]})
		}
	case "ct":
		return "ct " + show([]any{m["key"]})
	case "fib":
		return "fib " + show(anyList(m["flags"])) + " " + show([]any{m["result"]})
	}
	return canon(v)
}

// Text writes a rule roughly as nft lists it (the iptables line for
// rules iptables made).
func (r *Rule) Text() string {
	if r.IptLine != "" {
		return r.IptLine
	}
	var s []string
	for _, x := range r.Expr {
		name, val := one(x)
		m := asMap(val)
		switch name {
		case "match":
			op, _ := m["op"].(string)
			rv := show([]any{m["right"]})
			if set, ok := asMap(m["right"])["set"]; ok {
				rv = "{ " + show(anyList(set)) + " }"
			}
			if op == "==" || op == "in" {
				op = ""
			} else {
				op += " "
			}
			s = append(s, renderLeft(m["left"])+" "+op+rv)
		case "accept", "drop", "return", "continue", "masquerade", "notrack":
			s = append(s, name)
		case "reject":
			s = append(s, "reject")
		case "jump", "goto":
			s = append(s, name+" "+show([]any{m["target"]}))
		case "counter":
			s = append(s, "counter")
		case "log":
			s = append(s, "log")
		case "limit":
			s = append(s, "limit rate "+show([]any{m["rate"]})+"/"+show([]any{m["per"]}))
		case "xt":
			s = append(s, "xt "+show([]any{m["type"]})+" "+show([]any{m["name"]}))
		case "vmap":
			s = append(s, renderLeft(m["key"])+" vmap { "+renderVmap(m["data"])+" }")
		case "dnat", "snat", "redirect":
			s = append(s, name+" to "+natTo(m))
		default:
			s = append(s, canon(x))
		}
	}
	if r.Comment != "" {
		s = append(s, `comment "`+r.Comment+`"`)
	}
	return strings.Join(s, " ")
}

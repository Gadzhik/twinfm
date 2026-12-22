// Package firewall explains Linux firewall rules (nftables, and iptables
// through its nftables form): what each rule does in plain words, and what
// happens to a new connection from the network on each port.
//
// It reads the ruleset as "nft -j list ruleset" gives it. A rule file is
// loaded first into a private, empty network namespace of this user, so
// the computer's own rules are never touched. For rules made by iptables
// (ufw and Docker make them) the options nftables keeps hidden are taken
// from iptables-save.
package firewall

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
)

// Chain is a chain with its rules in order.
type Chain struct {
	Family, Table, Name string
	Type, Hook          string // "" for a chain only called by rules
	Prio                int
	Policy              string // accept or drop, for a base chain
	Rules               []*Rule
}

// Base tells whether packets enter the chain from the kernel.
func (c *Chain) Base() bool { return c.Hook != "" }

// Rule is one rule.
type Rule struct {
	Chain   *Chain
	Handle  int
	Comment string
	Expr    []map[string]any
	Ipt     []string // its iptables-save options, when known
	IptLine string
}

// Where names the rule for people.
func (r *Rule) Where() string {
	return fmt.Sprintf("%s %s / %s #%d", r.Chain.Family, r.Chain.Table, r.Chain.Name, r.index()+1)
}

func (r *Rule) index() int {
	for i, x := range r.Chain.Rules {
		if x == r {
			return i
		}
	}
	return -1
}

// Set is a named set or map.
type Set struct {
	Family, Table, Name string
	Map                 bool
	Elem                []any
	Dynamic             bool // filled by rules while running
}

// Ruleset is all of it.
type Ruleset struct {
	Chains []*Chain
	Sets   map[string]*Set
	Tables [][2]string // family, name in order
	// Only is "ip" or "ip6" when the rules came from a file of one
	// family only (iptables-save or ip6tables-save): the other family's
	// rules are not in it, so nothing is said of them.
	Only string
}

func key(f, t, n string) string { return f + "\x00" + t + "\x00" + n }

// Chain finds a chain of a table.
func (rs *Ruleset) Chain(family, table, name string) *Chain {
	for _, c := range rs.Chains {
		if c.Family == family && c.Table == table && c.Name == name {
			return c
		}
	}
	return nil
}

// ParseJSON reads "nft -j list ruleset".
func ParseJSON(b []byte) (*Ruleset, error) {
	var top struct {
		Nftables []map[string]json.RawMessage `json:"nftables"`
	}
	if err := json.Unmarshal(b, &top); err != nil {
		return nil, fmt.Errorf("not the JSON of nft -j list ruleset: %w", err)
	}
	if top.Nftables == nil {
		return nil, errors.New("not the JSON of nft -j list ruleset: no \"nftables\" list")
	}
	rs := &Ruleset{Sets: map[string]*Set{}}
	type rawRule struct {
		Family, Table, Chain string
		Handle               int
		Comment              string
		Expr                 []map[string]any
	}
	var rules []rawRule
	for _, o := range top.Nftables {
		for k, v := range o {
			switch k {
			case "table":
				var t struct{ Family, Name string }
				json.Unmarshal(v, &t)
				rs.Tables = append(rs.Tables, [2]string{t.Family, t.Name})
			case "chain":
				var c struct {
					Family, Table, Name, Type, Hook, Policy string
					Prio                                    any
				}
				json.Unmarshal(v, &c)
				ch := &Chain{Family: c.Family, Table: c.Table, Name: c.Name, Type: c.Type, Hook: c.Hook, Policy: c.Policy}
				ch.Prio = prio(c.Prio)
				if ch.Hook != "" && ch.Policy == "" {
					ch.Policy = "accept"
				}
				rs.Chains = append(rs.Chains, ch)
			case "set", "map":
				var s struct {
					Family, Table, Name string
					Elem                []any
					Flags               any
				}
				json.Unmarshal(v, &s)
				st := &Set{Family: s.Family, Table: s.Table, Name: s.Name, Map: k == "map", Elem: s.Elem}
				for _, fl := range anyList(s.Flags) {
					if fl == "dynamic" || fl == "timeout" {
						st.Dynamic = true
					}
				}
				rs.Sets[key(s.Family, s.Table, s.Name)] = st
			case "rule":
				var r rawRule
				if err := json.Unmarshal(v, &r); err != nil {
					return nil, err
				}
				rules = append(rules, r)
			}
		}
	}
	for _, r := range rules {
		c := rs.Chain(r.Family, r.Table, r.Chain)
		if c == nil {
			continue
		}
		c.Rules = append(c.Rules, &Rule{Chain: c, Handle: r.Handle, Comment: r.Comment, Expr: r.Expr})
	}
	return rs, nil
}

// prio: a number, or a name as older nft versions write it.
func prio(v any) int {
	switch p := v.(type) {
	case float64:
		return int(p)
	case string:
		return map[string]int{"raw": -300, "mangle": -150, "dstnat": -100, "filter": 0, "security": 50, "srcnat": 100}[p]
	case map[string]any: // {"base": "filter", "offset": 10}? kept simple
		if b, ok := p["base"].(string); ok {
			return prio(b) + int(num(p["offset"]))
		}
	}
	return 0
}

func num(v any) float64 {
	f, _ := v.(float64)
	return f
}

func anyList(v any) []any {
	switch x := v.(type) {
	case []any:
		return x
	case nil:
		return nil
	}
	return []any{v}
}

// one returns the only key of an expression object and its value.
func one(m map[string]any) (string, any) {
	for k, v := range m {
		return k, v
	}
	return "", nil
}

// FromIptables marks the tables iptables made (ip and ip6 family
// filter, nat, mangle, raw, security tables with upper-case base chains).
func (c *Chain) fromIptables() bool {
	if c.Family != "ip" && c.Family != "ip6" {
		return false
	}
	switch c.Table {
	case "filter", "nat", "mangle", "raw", "security":
	default:
		return false
	}
	return true
}

// AttachIptables gives the rules of iptables-made tables their
// iptables-save options; save is the output of iptables-save (family
// "ip") or ip6tables-save ("ip6"). A chain is matched only when it has as
// many rules on both sides.
func (rs *Ruleset) AttachIptables(family, save string) int {
	n := 0
	for table, chains := range ParseSave(save) {
		for name, lines := range chains {
			c := rs.Chain(family, table, name)
			if c == nil || len(c.Rules) != len(lines) || !c.fromIptables() {
				continue
			}
			for i, l := range lines {
				c.Rules[i].IptLine = l
				c.Rules[i].Ipt = Tokens(l)
				n++
			}
		}
	}
	return n
}

// ParseSave reads iptables-save text: table → chain → its -A lines.
func ParseSave(s string) map[string]map[string][]string {
	out := map[string]map[string][]string{}
	table := ""
	for _, l := range strings.Split(s, "\n") {
		l = strings.TrimSpace(l)
		switch {
		case strings.HasPrefix(l, "*"):
			table = l[1:]
			out[table] = map[string][]string{}
		case strings.HasPrefix(l, "-A ") && table != "":
			f := strings.Fields(l)
			if len(f) >= 2 {
				out[table][f[1]] = append(out[table][f[1]], l)
			}
		}
	}
	return out
}

// Tokens splits an iptables-save line, keeping quoted words whole.
func Tokens(l string) []string {
	var out []string
	var b strings.Builder
	in, esc, had := false, false, false
	for _, r := range l {
		switch {
		case esc:
			b.WriteRune(r)
			esc = false
		case r == '\\' && in:
			esc = true
		case r == '"':
			in = !in
			had = true
		case r == ' ' && !in:
			if b.Len() > 0 || had {
				out = append(out, b.String())
			}
			b.Reset()
			had = false
		default:
			b.WriteRune(r)
		}
	}
	if b.Len() > 0 || had {
		out = append(out, b.String())
	}
	return out
}

// xtArgs finds the options of the n-th "-m name" of a rule's iptables
// line (and whether it was negated before an option); for a target, name
// is the -j target.
func (r *Rule) xtArgs(kind, name string, nth int) ([]string, bool) {
	if r.Ipt == nil {
		return nil, false
	}
	t := r.Ipt
	seen := 0
	for i := 0; i < len(t); i++ {
		var hit bool
		if kind == "match" && t[i] == "-m" && i+1 < len(t) && t[i+1] == name {
			hit = seen == nth
			seen++
		}
		if kind == "target" && (t[i] == "-j" || t[i] == "-g") && i+1 < len(t) && t[i+1] == name {
			hit = true
		}
		if !hit {
			continue
		}
		short := func(s string) bool { return len(s) > 1 && s[0] == '-' && s[1] != '-' }
		var args []string
		for j := i + 2; j < len(t); j++ {
			if short(t[j]) || t[j] == "!" && j+1 < len(t) && short(t[j+1]) {
				break
			}
			args = append(args, t[j])
		}
		return args, true
	}
	return nil, false
}

package firewall

import (
	"fmt"
	"sort"
	"strconv"
	"strings"

	"twinfm/internal/maldoc"
)

// Listen is a port a program listens on, from outside this computer.
type Listen struct {
	Proto   string
	Port    int
	Program string
}

// PortRow is what happens to new connections to one port.
type PortRow struct {
	Proto    string
	Port     int
	V4, V6   Result
	Listened bool   // a program listens on it for other computers
	Listens  string // the programs listening, as far as this user may see
	Risky    string // what usually runs there, when it is a port kept off networks
	Mentions bool   // a rule names it
}

// RuleDesc is a rule explained.
type RuleDesc struct {
	R         *Rule
	Conds     []Phrase
	Actions   []Phrase
	Unreached bool
}

// ChainDesc is a chain explained.
type ChainDesc struct {
	C     *Chain
	Rules []RuleDesc
}

// Report is the explanation of a ruleset.
type Report struct {
	Findings []maldoc.Finding // Args may hold Phrases
	Ports    []PortRow
	Chains   []ChainDesc
	Default  [2]Result // IPv4, IPv6: a new TCP connection to a port no rule names
}

// Risky ports: services usually kept on a local network.
var Risky = map[int]string{21: "FTP", 23: "Telnet", 111: "rpcbind", 135: "Windows RPC", 137: "NetBIOS", 139: "SMB", 445: "SMB", 2049: "NFS", 2375: "Docker API", 2376: "Docker API", 3306: "MySQL", 3389: "Remote Desktop", 5432: "PostgreSQL", 5900: "VNC", 5901: "VNC", 6000: "X11", 6379: "Redis", 9200: "Elasticsearch", 11211: "memcached", 27017: "MongoDB", 5984: "CouchDB", 8086: "InfluxDB", 9042: "Cassandra", 1433: "SQL Server", 1521: "Oracle"}

func family(v6 bool) string {
	if v6 {
		return "IPv6"
	}
	return "IPv4"
}

// Explain explains a ruleset; listen are the ports programs listen on
// (nil when not known, as for a rule file).
func (rs *Ruleset) Explain(listen []Listen) *Report {
	rep := &Report{}
	add := func(l maldoc.Level, text string, detail, where string, args ...any) {
		rep.Findings = append(rep.Findings, maldoc.Finding{Level: l, Text: text, Args: args, Detail: detail, Where: where})
	}
	if len(rs.InChains(false))+len(rs.InChains(true)) == 0 {
		add(maldoc.Bad, "No rules filter what comes to this computer: whatever listens on the network can be reached", "", "")
	}
	ports := rs.mentioned()
	free := 1
	for _, p := range []int{47213, 39917, 61733, 2741, 1} {
		if !ports.covers(p) {
			free = p
			break
		}
	}
	reply := 0
	for _, p := range []int{45311, 51877, 33989, 60013} {
		if !ports.covers(p) {
			reply = p
			break
		}
	}
	if rs.Only != "" {
		add(maldoc.Info, "These rules are for %s only: what happens to %s is not in them", "", "", family(rs.Only == "ip6"), family(rs.Only != "ip6"))
	}
	for i, v6 := range []bool{false, true} {
		if rs.Only != "" && (rs.Only == "ip6") != v6 {
			rep.Default[i] = Result{Outcome: NotHere}
			continue
		}
		res := rs.Evaluate(Packet{V6: v6, Proto: "tcp", Port: free, State: "new"})
		rep.Default[i] = res
		switch res.Outcome {
		case Allowed:
			add(maldoc.Bad, "%s: a new connection to a port no rule names comes in", PathsText(res), "", family(v6))
		case Blocked:
			add(maldoc.Info, "%s: new connections are kept out unless a rule lets them in", PathsText(res), "", family(v6))
		default:
			add(maldoc.Warn, "%s: whether a new connection to a port no rule names comes in depends on the rules' conditions", PathsText(res), "", family(v6))
		}
		if res.Outcome != Allowed && reply != 0 {
			back := rs.Evaluate(Packet{V6: v6, Proto: "tcp", Port: reply, State: "established"})
			if back.Outcome == Blocked {
				add(maldoc.Warn, "%s: replies to this computer's own connections are dropped, so what it starts gets no answer (a rule like ct state established,related accept is missing)", PathsText(back), "", family(v6))
			}
		}
	}
	// rules after one that decides for every packet
	for _, c := range rs.Chains {
		cd := ChainDesc{C: c}
		var decider *Rule
		for _, r := range c.Rules {
			conds, acts := rs.Describe(r)
			rd := RuleDesc{R: r, Conds: conds, Actions: acts, Unreached: decider != nil}
			cd.Rules = append(cd.Rules, rd)
			if decider == nil && always(r) {
				decider = r
			} else if decider != nil && rd.Unreached && r == firstAfter(c, decider) {
				n := len(c.Rules) - 1 - decider.index()
				add(maldoc.Warn, "Rules never reached in %s: %d — the rule before them decides for every packet", decider.Text(), decider.Where(), c.Family+" "+c.Table+" / "+c.Name, n)
			}
		}
		rep.Chains = append(rep.Chains, cd)
	}
	// ports passed on before the input rules
	for _, c := range rs.Chains {
		for _, r := range c.Rules {
			to := dnatTo(r)
			if to == "" || !natTable(rs, c) {
				continue
			}
			port := strings.Join(rulePorts(r), ", ")
			if port == "" {
				port = "?"
			}
			detail := r.Text()
			if strings.Contains(strings.ToUpper(c.Name), "DOCKER") {
				detail += "\n\nDocker made this rule for a published port. To keep the port off the network, publish it on 127.0.0.1 only (-p 127.0.0.1:PORT:PORT), or add rules to the DOCKER-USER chain."
			}
			add(maldoc.Warn, "Port %s is passed on to %s before the input rules see it: rules for incoming connections (ufw's too) do not apply to it", detail, r.Where(), port, to)
		}
	}
	// ports
	type pk struct {
		proto string
		port  int
	}
	seen := map[pk]*PortRow{}
	var order []pk
	addPort := func(proto string, port int) *PortRow {
		k := pk{proto, port}
		if r := seen[k]; r != nil {
			return r
		}
		r := &PortRow{Proto: proto, Port: port, Risky: Risky[port]}
		seen[k] = r
		order = append(order, k)
		return r
	}
	for _, m := range ports.list {
		addPort(m.proto, m.port).Mentions = true
	}
	for _, l := range listen {
		r := addPort(l.Proto, l.Port)
		r.Listened = true
		if l.Program != "" && !strings.Contains(r.Listens, l.Program) {
			if r.Listens != "" {
				r.Listens += ", "
			}
			r.Listens += l.Program
		}
	}
	sort.Slice(order, func(i, j int) bool {
		if order[i].port != order[j].port {
			return order[i].port < order[j].port
		}
		return order[i].proto < order[j].proto
	})
	for i, k := range order {
		if i == 300 {
			break
		}
		r := seen[k]
		r.V4, r.V6 = Result{Outcome: NotHere}, Result{Outcome: NotHere}
		if rs.Only != "ip6" {
			r.V4 = rs.Evaluate(Packet{Proto: k.proto, Port: k.port, State: "new"})
		}
		if rs.Only != "ip" {
			r.V6 = rs.Evaluate(Packet{V6: true, Proto: k.proto, Port: k.port, State: "new"})
		}
		rep.Ports = append(rep.Ports, *r)
		open := r.V4.Outcome == Allowed || r.V6.Outcome == Allowed
		if open && r.Risky != "" && r.Listened {
			var who any = r.Listens
			if r.Listens == "" {
				who = Phrase{Text: "a program of another user"}
			}
			add(maldoc.Warn, "%s port %d (%s) is open to the network and %s listens on it: such services are usually kept on the local network", "", "", strings.ToUpper(k.proto), k.port, r.Risky, who)
		} else if open && r.Risky != "" && listen == nil {
			add(maldoc.Warn, "%s port %d (%s) is let in from the network: such services are usually kept on the local network", "", "", strings.ToUpper(k.proto), k.port, r.Risky)
		}
	}
	return rep
}

// Outcome words.
func OutcomeText(o Outcome) string {
	switch o {
	case Allowed:
		return "let in"
	case Blocked:
		return "kept out"
	case NotHere:
		return "not in these rules"
	}
	return "depends"
}

// PathsText tells the ways a packet went, in English; the view writes
// its own, translated, from the paths.
func PathsText(r Result) string {
	return strings.Join(PathLines(r, func(p Phrase) string { return Render(p, func(s string) string { return s }) }), "\n")
}

// PathLines tells the ways, one line for each way of deciding (the same
// rule or policy); when several ways end alike, one is shown as an
// example, the one with the fewest conditions.
func PathLines(r Result, say func(Phrase) string) []string {
	type gk struct {
		acc, unk bool
		by       *Rule
		ch       *Chain
	}
	var order []gk
	best := map[gk]Path{}
	count := map[gk]int{}
	for _, p := range r.Paths {
		k := gk{p.Accept, p.Unknown, p.By, p.Chain}
		if _, ok := best[k]; !ok {
			order = append(order, k)
			best[k] = p
		} else if len(p.Assumed) < len(best[k].Assumed) {
			best[k] = p
		}
		count[k]++
	}
	var s []string
	for i, k := range order {
		if i == 12 {
			s = append(s, "…")
			break
		}
		s = append(s, PathLine(best[k], count[k] > 1, say))
	}
	return s
}

// PathLine is one path in words; tr translates a text.
func PathLine(p Path, example bool, say func(Phrase) string) string {
	var s string
	switch {
	case p.Unknown:
		why := ""
		if p.Why != nil {
			why = say(*p.Why)
		}
		s = say(Phrase{Text: "not known: %s", Args: []any{why}})
	case p.By != nil && p.Accept:
		s = say(Phrase{Text: "let in by %s: %s", Args: []any{p.By.Where(), p.By.Text()}})
	case p.By != nil:
		s = say(Phrase{Text: "kept out by %s: %s", Args: []any{p.By.Where(), p.By.Text()}})
	case p.Accept && p.Chain == nil:
		s = say(Phrase{Text: "let in: no chain stopped it"})
	case p.Accept:
		s = say(Phrase{Text: "let in by the policy of %s", Args: []any{p.Chain.Family + " " + p.Chain.Table + " / " + p.Chain.Name}})
	default:
		s = say(Phrase{Text: "kept out by the policy of %s", Args: []any{p.Chain.Family + " " + p.Chain.Table + " / " + p.Chain.Name}})
	}
	if len(p.Assumed) > 0 {
		var w []string
		for _, a := range p.Assumed {
			if a.Holds {
				w = append(w, say(a.What))
			} else {
				w = append(w, say(Not(a.What)))
			}
		}
		if example {
			s += "  " + say(Phrase{Text: "(for example, when %s)", Args: []any{strings.Join(w, "; ")}})
		} else {
			s += "  " + say(Phrase{Text: "(when %s)", Args: []any{strings.Join(w, "; ")}})
		}
	}
	return s
}

// Render writes a phrase; tr translates each text, nested ones too.
func Render(p Phrase, tr func(string) string) string {
	args := make([]any, len(p.Args))
	for i, a := range p.Args {
		if q, ok := a.(Phrase); ok {
			args[i] = Render(q, tr)
		} else {
			args[i] = a
		}
	}
	if len(args) == 0 {
		return tr(p.Text)
	}
	return fmt.Sprintf(tr(p.Text), args...)
}

// always tells that a rule decides for every packet: no checks, and a
// verdict that ends the chain.
func always(r *Rule) bool {
	for _, x := range r.Expr {
		name, val := one(x)
		switch name {
		case "counter", "log":
		case "accept", "drop", "reject", "goto", "return":
			return true
		case "xt":
			m := asMap(val)
			if m["type"] == "target" && (m["name"] == "REJECT" || m["name"] == "DROP" || m["name"] == "ACCEPT") {
				return true
			}
			if m["type"] == "target" && (m["name"] == "LOG" || m["name"] == "NFLOG") || m["name"] == "comment" {
				continue
			}
			return false
		default:
			return false
		}
	}
	return false
}

func firstAfter(c *Chain, r *Rule) *Rule {
	i := r.index()
	if i+1 < len(c.Rules) {
		return c.Rules[i+1]
	}
	return nil
}

func natTable(rs *Ruleset, c *Chain) bool {
	for _, x := range rs.Chains {
		if x.Family == c.Family && x.Table == c.Table && x.Type == "nat" && x.Hook == "prerouting" {
			return true
		}
	}
	return false
}

func dnatTo(r *Rule) string {
	for _, x := range r.Expr {
		name, val := one(x)
		m := asMap(val)
		switch {
		case name == "dnat":
			return natTo(m)
		case name == "xt" && m["type"] == "target" && m["name"] == "DNAT":
			args, _ := r.xtArgs("target", "DNAT", 0)
			return firstArg(args, "--to-destination")
		}
	}
	return ""
}

// rulePorts are the destination ports a rule names.
func rulePorts(r *Rule) []string {
	var out []string
	for _, x := range r.Expr {
		name, val := one(x)
		m := asMap(val)
		if name == "match" {
			if pl := asMap(asMap(m["left"])["payload"]); pl["field"] == "dport" {
				out = append(out, show([]any{m["right"]}))
			}
		}
	}
	for i, t := range r.Ipt {
		if (t == "--dport" || t == "--dports" || t == "--destination-port") && i+1 < len(r.Ipt) && len(out) == 0 {
			out = append(out, r.Ipt[i+1])
		}
	}
	return out
}

type portRef struct {
	proto string
	port  int
}

type portSet struct {
	list   []portRef
	ranges [][2]int
}

func (s *portSet) covers(p int) bool {
	for _, x := range s.list {
		if x.port == p {
			return true
		}
	}
	for _, r := range s.ranges {
		if p >= r[0] && p <= r[1] {
			return true
		}
	}
	return false
}

// mentioned collects the destination ports the rules name, with their
// protocol (both when a rule does not say).
func (rs *Ruleset) mentioned() *portSet {
	s := &portSet{}
	seen := map[portRef]bool{}
	e := &ev{rs: rs}
	addOne := func(protos []string, p int) {
		for _, pr := range protos {
			k := portRef{pr, p}
			if !seen[k] {
				seen[k] = true
				s.list = append(s.list, k)
			}
		}
	}
	addVals := func(protos []string, vs []any) {
		for _, v := range vs {
			if rg, ok := asMap(v)["range"].([]any); ok && len(rg) == 2 {
				a, ok1 := portOf(rg[0])
				b, ok2 := portOf(rg[1])
				if ok1 && ok2 {
					s.ranges = append(s.ranges, [2]int{a, b})
					addOne(protos, a)
				}
				continue
			}
			if n, ok := portOf(v); ok {
				addOne(protos, n)
			}
		}
	}
	for _, c := range rs.Chains {
		for _, r := range c.Rules {
			protos := []string{"tcp", "udp"}
			for _, x := range r.Expr {
				name, val := one(x)
				m := asMap(val)
				if name != "match" {
					continue
				}
				l := asMap(m["left"])
				if pl := asMap(l["payload"]); pl["field"] == "dport" {
					if p, _ := pl["protocol"].(string); p == "tcp" || p == "udp" {
						protos = []string{p}
					}
				}
				if mt := asMap(l["meta"]); mt["key"] == "l4proto" {
					vs, _ := e.values(r, m["right"])
					var ps []string
					for _, v := range vs {
						if n, ok := protoOf(v); ok && (n == 6 || n == 17) {
							ps = append(ps, map[int]string{6: "tcp", 17: "udp"}[n])
						}
					}
					if len(ps) > 0 {
						protos = ps
					}
				}
				if pl := asMap(l["payload"]); pl["field"] == "protocol" || pl["field"] == "nexthdr" {
					if n, ok := protoOf(m["right"]); ok && (n == 6 || n == 17) {
						protos = []string{map[int]string{6: "tcp", 17: "udp"}[n]}
					}
				}
			}
			for i, t := range r.Ipt {
				if t == "-p" && i+1 < len(r.Ipt) && (r.Ipt[i+1] == "tcp" || r.Ipt[i+1] == "udp") {
					protos = []string{r.Ipt[i+1]}
				}
			}
			for _, x := range r.Expr {
				name, val := one(x)
				m := asMap(val)
				if name == "match" {
					if pl := asMap(asMap(m["left"])["payload"]); pl["field"] == "dport" {
						vs, _ := e.values(r, m["right"])
						addVals(protos, vs)
					}
				}
				if name == "vmap" {
					if pl := asMap(asMap(m["key"])["payload"]); pl["field"] == "dport" {
						protos := protos
						if p, _ := pl["protocol"].(string); p == "tcp" || p == "udp" {
							protos = []string{p}
						}
						for _, en := range anyList(asMap(m["data"])["set"]) {
							if p, ok := en.([]any); ok && len(p) == 2 {
								addVals(protos, []any{p[0]})
							}
						}
					}
				}
			}
			for i, t := range r.Ipt {
				if (t == "--dports" || t == "--destination-ports" || t == "--dport" || t == "--destination-port") && i+1 < len(r.Ipt) {
					for _, p := range strings.Split(r.Ipt[i+1], ",") {
						a, b, isRange := strings.Cut(p, ":")
						x, err1 := strconv.Atoi(a)
						if err1 != nil {
							continue
						}
						if isRange {
							if y, err := strconv.Atoi(b); err == nil {
								s.ranges = append(s.ranges, [2]int{x, y})
							}
						}
						addOne(protos, x)
					}
				}
			}
		}
	}
	return s
}

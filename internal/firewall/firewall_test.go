package firewall

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"testing"

	"twinfm/internal/maldoc"
)

func load(t *testing.T, name string) *Loaded {
	t.Helper()
	if runtime.GOOS != "linux" {
		t.Skip("rule files are loaded in a Linux namespace")
	}
	tool := "nft"
	if strings.HasSuffix(name, ".rules") {
		tool = "iptables-restore"
	}
	if _, err := exec.LookPath(tool); err != nil {
		t.Skip(tool, "is not installed")
	}
	l, err := File(context.Background(), filepath.Join("testdata", name))
	if err != nil {
		if strings.Contains(err.Error(), "namespace") {
			t.Skip(err)
		}
		t.Fatal(err)
	}
	return l
}

func outcome(t *testing.T, rs *Ruleset, v6 bool, proto string, port int, want Outcome) Result {
	t.Helper()
	r := rs.Evaluate(Packet{V6: v6, Proto: proto, Port: port, State: "new"})
	if r.Outcome != want {
		t.Errorf("%s %s %d: %s, want %s\n%s", family(v6), proto, port, OutcomeText(r.Outcome), OutcomeText(want), PathsText(r))
	}
	return r
}

func texts(rep *Report) string {
	var s []string
	for _, f := range rep.Findings {
		s = append(s, map[maldoc.Level]string{maldoc.Info: "info", maldoc.Warn: "warn", maldoc.Bad: "bad"}[f.Level]+" "+Render(Phrase{Text: f.Text, Args: f.Args}, func(s string) string { return s }))
	}
	return strings.Join(s, "\n")
}

func TestArch(t *testing.T) {
	l := load(t, "arch.nft")
	rs := l.Rules
	for _, v6 := range []bool{false, true} {
		r := outcome(t, rs, v6, "tcp", 22, Allowed)
		if len(r.Paths) != 1 || r.Paths[0].By == nil || r.Paths[0].By.Comment != "allow sshd" {
			t.Errorf("%+v", r.Paths)
		}
		// the rate limit decides only between reject and the policy: kept out both ways
		outcome(t, rs, v6, "tcp", 80, Blocked)
		outcome(t, rs, v6, "udp", 53, Blocked)
		if r := rs.Evaluate(Packet{V6: v6, Proto: "tcp", Port: 50000, State: "established"}); r.Outcome != Allowed {
			t.Error("replies dropped")
		}
	}
	rep := rs.Explain(nil)
	got := texts(rep)
	for _, w := range []string{"info IPv4: new connections are kept out unless a rule lets them in", "info IPv6: new connections are kept out"} {
		if !strings.Contains(got, w) {
			t.Errorf("no %q in\n%s", w, got)
		}
	}
	if strings.Contains(got, "bad ") || strings.Contains(got, "warn ") {
		t.Error(got)
	}
	// the rules in words
	var words []string
	for _, c := range rep.Chains {
		for _, r := range c.Rules {
			var cs, as []string
			for _, p := range r.Conds {
				cs = append(cs, Render(p, func(s string) string { return s }))
			}
			for _, p := range r.Actions {
				as = append(as, Render(p, func(s string) string { return s }))
			}
			words = append(words, strings.Join(cs, " and ")+" → "+strings.Join(as, ", "))
		}
	}
	w := strings.Join(words, "\n")
	for _, s := range []string{"the connection is invalid → drop it without an answer", "the connection is established, related → let it through", "it comes in through lo → let it through", "its protocol is icmp, ipv6-icmp → let it through", "it goes to port 22 → let it through", "it is a host packet and while under the rate limit 5/second → refuse it"} {
		if !strings.Contains(w, s) {
			t.Errorf("no %q in\n%s", s, w)
		}
	}
	if len(rep.Ports) != 1 || rep.Ports[0].Port != 22 || rep.Ports[0].Proto != "tcp" {
		t.Errorf("%+v", rep.Ports)
	}
}

func TestVmap(t *testing.T) {
	rs := load(t, "vmap.nft").Rules
	outcome(t, rs, false, "tcp", 22, Allowed)
	r := outcome(t, rs, false, "tcp", 80, Depends)
	if !strings.Contains(PathsText(r), "it comes from 10.0.0.0/8") {
		t.Error(PathsText(r))
	}
	outcome(t, rs, true, "tcp", 80, Blocked) // an IPv4 check never matches IPv6
	outcome(t, rs, false, "udp", 5353, Blocked)
	outcome(t, rs, false, "tcp", 81, Blocked)
	for _, p := range rs.Explain(nil).Ports {
		if p.Proto == "udp" && (p.Port == 22 || p.Port == 80) {
			t.Error("udp from a tcp map:", p.Port)
		}
	}
	rep := rs.Explain([]Listen{{Proto: "tcp", Port: 6379, Program: "redis-server"}})
	got := texts(rep)
	if !strings.Contains(got, "warn TCP port 6379 (Redis) is open to the network and redis-server listens on it") {
		t.Error(got)
	}
	if strings.Contains(got, "3306") { // let in, but nothing listens
		t.Error(got)
	}
}

func TestV4Only(t *testing.T) {
	rs := load(t, "v4only.nft").Rules
	outcome(t, rs, false, "tcp", 22, Allowed) // "counter accept" decides before the drop
	outcome(t, rs, true, "tcp", 22, Allowed)  // nothing filters IPv6
	got := texts(rs.Explain(nil))
	for _, w := range []string{"bad IPv4: a new connection to a port no rule names comes in", "bad IPv6: a new connection", "warn Rules never reached in ip filter / input: 1 — the rule before them decides for every packet"} {
		if !strings.Contains(got, w) {
			t.Errorf("no %q in\n%s", w, got)
		}
	}
}

func TestNoReply(t *testing.T) {
	got := texts(load(t, "noreply.nft").Rules.Explain(nil))
	if !strings.Contains(got, "warn IPv4: replies to this computer's own connections are dropped") {
		t.Error(got)
	}
}

func TestIptables(t *testing.T) {
	l := load(t, "ufw-like.rules")
	if l.Kind != KindIptables {
		t.Fatal(l.Kind)
	}
	rs := l.Rules
	n := 0
	for _, c := range rs.Chains {
		for _, r := range c.Rules {
			if r.IptLine != "" {
				n++
			}
		}
	}
	if n != 13 {
		t.Errorf("%d rules got their iptables options", n)
	}
	outcome(t, rs, false, "tcp", 80, Allowed)
	outcome(t, rs, false, "tcp", 443, Allowed)
	outcome(t, rs, false, "tcp", 22, Blocked) // only logged, then refused
	outcome(t, rs, false, "tcp", 8050, Depends)
	outcome(t, rs, false, "udp", 5353, Blocked) // only multicast is let in
	outcome(t, rs, false, "tcp", 9999, Blocked)
	if r := rs.Evaluate(Packet{Proto: "tcp", Port: 50000, State: "established"}); r.Outcome != Allowed {
		t.Error(PathsText(r))
	}
	got := texts(rs.Explain(nil))
	for _, w := range []string{
		"warn Port 8080 is passed on to 172.17.0.2:80 before the input rules see it",
		"warn TCP port 3389 (Remote Desktop) is let in from the network",
		"info IPv4: new connections are kept out unless a rule lets them in",
		"info These rules are for IPv4 only: what happens to IPv6 is not in them",
	} {
		if !strings.Contains(got, w) {
			t.Errorf("no %q in\n%s", w, got)
		}
	}
	if strings.Contains(got, "IPv6:") {
		t.Error("IPv6 judged from a file of IPv4 rules:", got)
	}
	// the iptables options are read: the conntrack check is not "hidden"
	for _, c := range rs.Explain(nil).Chains {
		for _, r := range c.Rules {
			for _, p := range r.Conds {
				if strings.Contains(p.Text, "only iptables-save shows") {
					t.Error(r.R.IptLine)
				}
			}
		}
	}
}

func TestJSONWithoutIptables(t *testing.T) {
	// the same rules as nft lists them without iptables-save: the hidden
	// checks make the answer "depends", never a guess
	l := load(t, "ufw-like.rules")
	for _, c := range l.Rules.Chains {
		for _, r := range c.Rules {
			r.Ipt, r.IptLine = nil, ""
		}
	}
	r := l.Rules.Evaluate(Packet{Proto: "tcp", Port: 80, State: "new"})
	if r.Outcome != Depends || !strings.Contains(PathsText(r), "only iptables-save shows") {
		t.Error(PathsText(r))
	}
}

func TestParseJSONErrors(t *testing.T) {
	if _, err := ParseJSON([]byte(`{"x": 1}`)); err == nil {
		t.Error("no error")
	}
	dir := t.TempDir()
	p := filepath.Join(dir, "r.json")
	os.WriteFile(p, []byte(`{"nftables": [{"metainfo": {"version": "1"}}]}`), 0o644)
	l, err := File(context.Background(), p)
	if err != nil || l.Kind != KindJSON {
		t.Fatal(err)
	}
	if got := texts(l.Rules.Explain(nil)); !strings.Contains(got, "bad No rules filter what comes to this computer") {
		t.Error(got)
	}
}

func TestLive(t *testing.T) {
	l := load(t, "ufw-like.rules")
	_ = l
	js, err := os.ReadFile(filepath.Join("testdata", "ufw-like.rules"))
	if err != nil {
		t.Fatal(err)
	}
	// what root's commands would print: JSON, iptables-save, ip6tables-save, iptables -V
	ns, err := private(context.Background(), filepath.Join("testdata", "ufw-like.rules"), true, false)
	if err != nil {
		t.Skip(err)
	}
	out := string(ns) + "\n" + sep + "\n" + string(js) + "\n" + sep + "\n\n" + sep + "\niptables v1.8.13 (nf_tables)\n"
	got, err := Live(context.Background(), func(_ context.Context, script string) ([]byte, error) {
		if script != LiveScript {
			t.Error(script)
		}
		return []byte(out), nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if r := got.Rules.Evaluate(Packet{Proto: "tcp", Port: 80, State: "new"}); r.Outcome != Allowed {
		t.Error(PathsText(r))
	}
	if len(got.Notes) != 0 {
		t.Error(got.Notes)
	}
}

func TestTokens(t *testing.T) {
	got := Tokens(`-A x -p tcp -m comment --comment "a b \"c\"" -j LOG --log-prefix "[UFW] "`)
	want := []string{"-A", "x", "-p", "tcp", "-m", "comment", "--comment", `a b "c"`, "-j", "LOG", "--log-prefix", "[UFW] "}
	if strings.Join(got, "|") != strings.Join(want, "|") {
		t.Errorf("%q", got)
	}
	r := &Rule{Ipt: Tokens("-A x -m conntrack ! --ctstate INVALID -p tcp -m multiport --dports 1,2:5 -j ACCEPT")}
	if a, _ := r.xtArgs("match", "conntrack", 0); strings.Join(a, " ") != "! --ctstate INVALID" {
		t.Errorf("%q", a)
	}
	if a, _ := r.xtArgs("match", "multiport", 0); strings.Join(a, " ") != "--dports 1,2:5" {
		t.Errorf("%q", a)
	}
}

// Every text the package makes is in Texts, for the translations.
func TestTexts(t *testing.T) {
	in := map[string]bool{}
	for _, s := range Texts {
		in[s] = true
	}
	re := regexp.MustCompile(`(?:Text: |add\(maldoc\.\w+, )"((?:[^"\\]|\\.)*)"`)
	fs, _ := filepath.Glob("*.go")
	for _, f := range fs {
		if strings.HasSuffix(f, "_test.go") {
			continue
		}
		b, _ := os.ReadFile(f)
		for _, m := range re.FindAllStringSubmatch(string(b), -1) {
			if !in[m[1]] {
				t.Errorf("%s: %q is not in Texts", f, m[1])
			}
		}
	}
}

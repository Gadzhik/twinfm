package osint

import (
	"context"
	"fmt"
	"net/url"
	"sort"
	"strings"
	"sync"
	"time"

	"golang.org/x/net/publicsuffix"
)

// maxLookAlikes is how many look-alike names are checked at most.
const maxLookAlikes = 400

// keyboard are the neighbours of each key on a QWERTY keyboard: the
// typos a finger makes.
var keyboard = map[byte]string{
	'q': "12wa", 'w': "23qeas", 'e': "34wrsd", 'r': "45etdf", 't': "56ryfg", 'y': "67tugh", 'u': "78yihj", 'i': "89uojk", 'o': "90ipkl", 'p': "0ol",
	'a': "qwsz", 's': "weadzx", 'd': "erfsxc", 'f': "rtgdcv", 'g': "tyhfvb", 'h': "yujgbn", 'j': "uikhnm", 'k': "iojlm", 'l': "opk",
	'z': "asx", 'x': "zsdc", 'c': "xdfv", 'v': "cfgb", 'b': "vghn", 'n': "bhjm", 'm': "njk",
	'1': "2q", '2': "13qw", '3': "24we", '4': "35er", '5': "46rt", '6': "57ty", '7': "68yu", '8': "79ui", '9': "80io", '0': "9op",
}

// homoglyphs are letters (or pairs) that look like others in an address
// bar, ASCII only (an IDN look-alike is shown as xn--… by browsers).
var homoglyphs = map[string][]string{
	"o": {"0"}, "0": {"o"}, "l": {"1", "i"}, "i": {"1", "l"}, "1": {"l", "i"},
	"m": {"rn", "nn"}, "rn": {"m"}, "w": {"vv"}, "vv": {"w"}, "d": {"cl"}, "cl": {"d"}, "g": {"q"}, "q": {"g"},
}

// otherTLDs are the endings a squatter tries first.
var otherTLDs = []string{"com", "net", "org", "ru", "info", "biz", "co", "io", "online", "site", "shop", "app", "xyz", "su", "store", "top"}

// LookAlike is a name made from a domain the way squatters and phishers
// make them.
type LookAlike struct {
	Name string
	How  string // "typo", "swapped letters", "look-alike letters", …
}

// LookAlikes are the names that can be mistaken for a domain: a letter
// left out, doubled, swapped with the next, a key's neighbour, letters
// that look alike, a hyphen, "www" stuck on, and the same name under
// other endings. The registered part only is changed ("shop" in
// shop.example.co.uk is kept).
func LookAlikes(domain string) []LookAlike {
	domain = strings.ToLower(strings.TrimSuffix(domain, "."))
	reg, err := publicsuffix.EffectiveTLDPlusOne(domain)
	if err != nil {
		return nil
	}
	suffix, _ := publicsuffix.PublicSuffix(reg)
	label := strings.TrimSuffix(reg, "."+suffix)
	sub := strings.TrimSuffix(strings.TrimSuffix(domain, reg), ".")
	if sub != "" {
		sub += "."
	}
	seen := map[string]bool{domain: true, reg: true}
	var out []LookAlike
	add := func(l, sfx, how string) {
		if !validLabel(l) {
			return
		}
		n := sub + l + "." + sfx
		if !seen[n] && len(out) < maxLookAlikes {
			seen[n] = true
			out = append(out, LookAlike{n, how})
		}
	}
	for i := range label {
		add(label[:i]+label[i+1:], suffix, "a letter left out")
	}
	for i := range label {
		add(label[:i+1]+label[i:], suffix, "a letter doubled")
	}
	for i := 0; i+1 < len(label); i++ {
		add(label[:i]+label[i+1:i+2]+label[i:i+1]+label[i+2:], suffix, "letters swapped")
	}
	for from, tos := range homoglyphs {
		for i := 0; i+len(from) <= len(label); i++ {
			if label[i:i+len(from)] == from {
				for _, to := range tos {
					add(label[:i]+to+label[i+len(from):], suffix, "look-alike letters")
				}
			}
		}
	}
	for i := 1; i < len(label); i++ {
		if label[i-1] != '-' && label[i] != '-' {
			add(label[:i]+"-"+label[i:], suffix, "a hyphen")
		}
	}
	if sub == "" {
		add("www"+label, suffix, `"www" without the dot`)
	}
	for _, t := range otherTLDs {
		if t != suffix {
			add(label, t, "another ending")
		}
	}
	for i := range label {
		for _, k := range keyboard[label[i]] {
			add(label[:i]+string(k)+label[i+1:], suffix, "a typo (the next key)")
		}
	}
	// in the order made (the kinds), by name within a kind
	rank := map[string]int{}
	for _, la := range out {
		if _, ok := rank[la.How]; !ok {
			rank[la.How] = len(rank)
		}
	}
	sort.SliceStable(out, func(i, j int) bool {
		if ri, rj := rank[out[i].How], rank[out[j].How]; ri != rj {
			return ri < rj
		}
		return out[i].Name < out[j].Name
	})
	return out
}

func validLabel(l string) bool {
	if l == "" || len(l) > 63 || l[0] == '-' || l[len(l)-1] == '-' {
		return false
	}
	for i := 0; i < len(l); i++ {
		c := l[i]
		if !(c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || c == '-') {
			return false
		}
	}
	return true
}

// lookHost resolves a name (tests replace it).
var lookHost = func(ctx context.Context, name string) ([]string, error) {
	return resolver.LookupHost(ctx, name)
}

// LookAlikeSection checks which look-alikes of a domain exist: their
// addresses from this computer's resolver, then the registration date
// from RDAP for those that resolve (a new one stands out).
func LookAlikeSection(ctx context.Context, domain string, today time.Time) Section {
	sec := Section{Title: "Look-alike domains", Source: "names made from the domain as squatters do, asked of this computer's resolver; RDAP for those that exist"}
	las := LookAlikes(domain)
	if len(las) == 0 {
		sec.Err = "not a domain that can be varied"
		return sec
	}
	type found struct {
		LookAlike
		addrs []string
		reg   string
	}
	var mu sync.Mutex
	var hits []found
	asked := time.Now()
	jobs := make(chan LookAlike)
	var wg sync.WaitGroup
	for w := 0; w < 16; w++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for la := range jobs {
				c, cancel := context.WithTimeout(ctx, 4*time.Second)
				addrs, err := lookHost(c, la.Name)
				cancel()
				if err == nil && len(addrs) > 0 {
					mu.Lock()
					hits = append(hits, found{LookAlike: la, addrs: addrs})
					mu.Unlock()
				}
			}
		}()
	}
	for _, la := range las {
		if ctx.Err() != nil {
			break
		}
		jobs <- la
	}
	close(jobs)
	wg.Wait()
	if ctx.Err() != nil {
		sec.Err = ctx.Err().Error()
		return sec
	}
	sort.Slice(hits, func(i, j int) bool { return hits[i].Name < hits[j].Name })
	// one record for all the names: "name addr addr" for each that exists
	answers := make([]string, len(hits))
	for i, h := range hits {
		answers[i] = h.Name + " " + strings.Join(h.addrs, " ")
	}
	noteDNS(ctx, "A/AAAA", fmt.Sprintf("%d look-alikes of %s", len(las), domain), asked, answers, nil)
	// RDAP for the first ones found, a few at a time
	sem := make(chan struct{}, 4)
	for i := range hits {
		if i >= 40 {
			break
		}
		wg.Add(1)
		go func(h *found) {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()
			var r rdap
			if getJSON(ctx, RDAPBase+"/domain/"+url.PathEscape(registered(h.Name)), &r) == nil {
				for _, e := range r.Events {
					if e.Action == "registration" && len(e.Date) >= 10 {
						h.reg = e.Date[:10]
					}
				}
			}
		}(&hits[i])
	}
	wg.Wait()
	for _, h := range hits {
		line := fmt.Sprintf("%s (%s): ", h.Name, h.How)
		if h.reg != "" {
			line += "registered " + h.reg
			if t, err := time.Parse("2006-01-02", h.reg); err == nil && today.Sub(t) < 90*24*time.Hour {
				line += fmt.Sprintf(" (NEW: %d days ago)", int(today.Sub(t).Hours()/24))
			}
			line += ", "
		}
		as := h.addrs
		if len(as) > 3 {
			as = append(as[:3:3], "…")
		}
		line += "points to " + strings.Join(as, ", ")
		sec.Lines = append(sec.Lines, line)
	}
	sec.Lines = append(sec.Lines, fmt.Sprintf("%d of %d look-alike names exist in DNS; the others are free (anyone can register them)", len(hits), len(las)))
	return sec
}

// registered is a name's registered domain (RDAP knows only those).
func registered(name string) string {
	if r, err := publicsuffix.EffectiveTLDPlusOne(name); err == nil {
		return r
	}
	return name
}

// LookHostForTests answers the look-alike names' lookups; the returned
// function puts the resolver back.
func LookHostForTests(f func(ctx context.Context, name string) ([]string, error)) func() {
	old := lookHost
	lookHost = f
	return func() { lookHost = old }
}

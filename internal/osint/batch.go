package osint

import (
	"bytes"
	"context"
	"encoding/csv"
	"fmt"
	"net/url"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"
)

// KindList is a file with a list of domains and IP addresses: each is
// looked up and the panel shows one table.
const KindList Kind = "list"

// MaxBatch is how many targets one list may have: each asks five
// services, and rdap.org limits how often it is asked.
const MaxBatch = 500

// BatchTitle is the table's section in the report.
const BatchTitle = "The list"

// BatchRow is one target of a list, looked up.
type BatchRow struct {
	Target     string
	Kind       Kind   // KindDomain or KindIP
	Address    string // the domain's first address, or the IP itself
	Reverse    string // the address's name in reverse DNS
	Registered string // the domain's registration date (RDAP), YYYY-MM-DD
	Registrar  string // the domain's registrar, or the network's name for an IP
	AS         string // "AS15169 GOOGLE" of the address
	Ports      string // open ports Shodan saw, "80 443"
	Note       string // NEW, no address, what failed
}

// BatchTargets reads a list: one target per line, the first field of a
// CSV or a table counts (a header line too, which is not a target and is
// skipped); "#" starts a comment. Only domains and IP addresses are kept,
// each once, at most MaxBatch; the other lines are returned as skipped
// (up to 20).
func BatchTargets(text string) (targets, skipped []string) {
	seen := map[string]bool{}
	skips := 0
	for _, line := range strings.Split(text, "\n") {
		line = strings.TrimSpace(strings.TrimPrefix(line, "\ufeff"))
		if i := strings.Index(line, "#"); i >= 0 {
			line = strings.TrimSpace(line[:i])
		}
		if line == "" {
			continue
		}
		f := strings.FieldsFunc(line, func(r rune) bool {
			return r == ',' || r == ';' || r == '\t' || r == ' ' || r == '|'
		})
		if len(f) == 0 {
			continue
		}
		cand := strings.Trim(f[0], `"'`)
		k, t := Detect(cand)
		if k == KindURL { // a home-page link names its host
			if u, err := url.Parse(cand); err == nil {
				k, t = Detect(u.Hostname())
			}
		}
		if (k != KindDomain && k != KindIP) || fileExtOf(t) {
			skips++
			if len(skipped) < 20 {
				skipped = append(skipped, cand)
			}
			continue
		}
		if seen[t] {
			continue
		}
		seen[t] = true
		if len(targets) < MaxBatch {
			targets = append(targets, t)
		}
	}
	if skips > len(skipped) {
		skipped = append(skipped, fmt.Sprintf("… %d in all", skips))
	}
	return targets, skipped
}

func fileExtOf(name string) bool {
	if i := strings.LastIndex(name, "."); i >= 0 {
		return fileExts[strings.ToLower(name[i+1:])]
	}
	return false
}

// LooksLikeList tells a text file that is a list of targets: two or
// more, and at least half of its lines.
func LooksLikeList(text string) bool {
	targets, _ := BatchTargets(text)
	lines := 0
	for _, l := range strings.Split(text, "\n") {
		if l = strings.TrimSpace(l); l != "" && !strings.HasPrefix(l, "#") {
			lines++
		}
	}
	return len(targets) >= 2 && len(targets)*2 >= lines
}

// Batch looks each target up, four at a time, calling each (when not
// nil) with how many are done. The rows keep the list's order.
func Batch(ctx context.Context, targets []string, today time.Time, each func(done int)) []BatchRow {
	rows := make([]BatchRow, len(targets))
	type asName struct {
		once sync.Once
		name string
	}
	var asMu sync.Mutex
	asNames := map[string]*asName{} // AS holders, each asked once
	holder := func(as string) string {
		asMu.Lock()
		e := asNames[as]
		if e == nil {
			e = &asName{}
			asNames[as] = e
		}
		asMu.Unlock()
		e.once.Do(func() {
			var ov struct {
				Holder string `json:"holder"`
			}
			if ripe(ctx, "as-overview", "AS"+as, &ov) == nil {
				e.name = ov.Holder
			}
		})
		return e.name
	}
	jobs := make(chan int)
	var wg sync.WaitGroup
	var mu sync.Mutex
	done := 0
	for w := 0; w < 4; w++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := range jobs {
				rows[i] = batchRow(ctx, targets[i], today, holder)
				// each is called one at a time, the count going up: a
				// caller needs no lock of its own
				mu.Lock()
				done++
				if each != nil {
					each(done)
				}
				mu.Unlock()
			}
		}()
	}
	for i := range targets {
		if ctx.Err() != nil {
			break
		}
		jobs <- i
	}
	close(jobs)
	wg.Wait()
	return rows
}

func batchRow(ctx context.Context, target string, today time.Time, holder func(string) string) BatchRow {
	k, t := Detect(target)
	r := BatchRow{Target: t, Kind: k}
	var notes []string
	if ctx.Err() != nil {
		r.Note = ctx.Err().Error()
		return r
	}
	if k == KindDomain {
		at := time.Now()
		ips, err := lookHost(ctx, t)
		noteDNS(ctx, "A/AAAA", t, at, ips, err)
		if err == nil && len(ips) > 0 {
			// an IPv4 address first: the services know them best
			sort.SliceStable(ips, func(i, j int) bool { return !strings.Contains(ips[i], ":") && strings.Contains(ips[j], ":") })
			r.Address = ips[0]
		} else {
			notes = append(notes, "no address")
		}
		var rd rdap
		if err := getJSON(ctx, RDAPBase+"/domain/"+url.PathEscape(t), &rd); err == nil {
			for _, e := range rd.Events {
				if e.Action == "registration" && len(e.Date) >= 10 {
					r.Registered = e.Date[:10]
				}
			}
			for _, e := range rd.Entities {
				if slices.Contains(e.Roles, "registrar") {
					r.Registrar = vcardName(e.VCard)
				}
			}
			if reg, err := time.Parse("2006-01-02", r.Registered); err == nil && today.Sub(reg) < 90*24*time.Hour && !reg.After(today) {
				notes = append(notes, fmt.Sprintf("NEW: registered %d days ago", int(today.Sub(reg).Hours()/24)))
			}
		} else if err == errNotFound {
			notes = append(notes, "not registered")
		} else {
			notes = append(notes, "RDAP: "+batchErr(err))
		}
	} else {
		r.Address = t
		var rd rdap
		if err := getJSON(ctx, RDAPBase+"/ip/"+url.PathEscape(t), &rd); err == nil {
			r.Registrar = rd.Name
			if rd.Country != "" {
				r.Registrar += " (" + rd.Country + ")"
			}
		} else {
			notes = append(notes, "RDAP: "+batchErr(err))
		}
	}
	if r.Address != "" {
		at := time.Now()
		names, err := resolver.LookupAddr(ctx, r.Address)
		noteDNS(ctx, "PTR", r.Address, at, names, err)
		if len(names) > 0 {
			r.Reverse = strings.TrimSuffix(names[0], ".")
		}
		var ni struct {
			ASNs []string `json:"asns"`
		}
		if err := ripe(ctx, "network-info", r.Address, &ni); err == nil {
			if len(ni.ASNs) == 0 {
				notes = append(notes, "not announced (private or reserved address)")
			}
			for _, as := range ni.ASNs {
				s := "AS" + as
				if h := holder(as); h != "" {
					s += " " + h
				}
				r.AS = s // the last one: there is seldom more than one
			}
		} else {
			notes = append(notes, "RIPEstat: "+batchErr(err))
		}
		var db struct {
			Ports []int `json:"ports"`
		}
		if err := getJSON(ctx, InternetDBBase+"/"+url.PathEscape(r.Address), &db); err == nil {
			ps := make([]string, len(db.Ports))
			for i, p := range db.Ports {
				ps[i] = fmt.Sprint(p)
			}
			r.Ports = strings.Join(ps, " ")
		} else if err != errNotFound {
			notes = append(notes, "InternetDB: "+batchErr(err))
		}
	}
	r.Note = strings.Join(notes, "; ")
	return r
}

// batchErr is an error without the address it was asked at.
func batchErr(err error) string {
	s := err.Error()
	if i := strings.LastIndex(s, ": "); i >= 0 && strings.Contains(s[:i], "://") {
		s = s[i+2:]
	}
	if len(s) > 60 {
		s = s[:60] + "…"
	}
	return s
}

// the columns: the note second, so a narrow panel shows it; the table on
// the screen leaves the kind out (a domain and an address look different)
var batchHeader = []string{"Target", "Note", "Kind", "Address", "Registered", "Registrar or network", "AS", "Open ports", "Reverse name"}

func (r BatchRow) cells() []string {
	return []string{r.Target, r.Note, string(r.Kind), r.Address, r.Registered, r.Registrar, r.AS, r.Ports, r.Reverse}
}

func without(a []string, i int) []string { return append(append([]string(nil), a[:i]...), a[i+1:]...) }

// BatchCSV is the rows as CSV, UTF-8 with a byte order mark so that
// Excel reads it right, the header first.
func BatchCSV(rows []BatchRow) []byte {
	var b bytes.Buffer
	b.WriteString("\ufeff")
	w := csv.NewWriter(&b)
	w.Write(batchHeader)
	for _, r := range rows {
		c := r.cells()
		for i := range c {
			c[i] = noFormula(c[i])
		}
		w.Write(c)
	}
	w.Flush()
	return b.Bytes()
}

// noFormula keeps a cell a spreadsheet would run as a formula as text: an
// AS holder's or a registrar's name is theirs to choose, and
// "=HYPERLINK(…)" would be a live link in Excel (OWASP's CSV injection).
func noFormula(s string) string {
	if s != "" && strings.ContainsRune("=+-@\t\r", rune(s[0])) {
		return "'" + s
	}
	return s
}

// BatchMarkdown is the report of a list: the table, and the lines that
// were not targets.
func BatchMarkdown(name string, rows []BatchRow, skipped []string) string {
	var b strings.Builder
	fmt.Fprintf(&b, "# %s (%s, %d targets)\n\n## %s\n_DNS here; rdap.org, RIPEstat, Shodan InternetDB_\n\n", EscapeMarkdown(name), KindList, len(rows), BatchTitle)
	cell := func(s string) string {
		s = EscapeMarkdown(strings.NewReplacer("|", "\\|", "\n", " ").Replace(s))
		if s == "" {
			return "—"
		}
		return s
	}
	head := without(batchHeader, 2)
	b.WriteString("| " + strings.Join(head, " | ") + " |\n|" + strings.Repeat(" --- |", len(head)) + "\n")
	for _, r := range rows {
		c := without(r.cells(), 2)
		for i := range c {
			c[i] = cell(c[i])
		}
		b.WriteString("| " + strings.Join(c, " | ") + " |\n")
	}
	var news, none int
	for _, r := range rows {
		if strings.Contains(r.Note, "NEW") {
			news++
		}
		if r.Kind == KindDomain && r.Address == "" {
			none++
		}
	}
	fmt.Fprintf(&b, "\n- %d targets; registered in the last 90 days: %d; domains without an address: %d\n", len(rows), news, none)
	if len(skipped) > 0 {
		b.WriteString("\n## Not looked up\n_lines that are not a domain or an IP address_\n\n")
		for _, s := range skipped { // the list is someone's file
			b.WriteString("- " + EscapeMarkdown(s) + "\n")
		}
	}
	return b.String()
}

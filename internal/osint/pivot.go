package osint

import (
	"net/netip"
	"regexp"
	"sort"
	"strings"

	"golang.org/x/net/publicsuffix"
)

// Pivot is a finding in a report's text that can be looked up in turn: a
// domain, an IP address, an e-mail address, an AS number or a link. Start
// and End are its bytes in the text.
type Pivot struct {
	Start, End int
	Kind       Kind
	Value      string // as Detect gives it: what the panel looks up
}

var (
	pivotURLRe    = regexp.MustCompile(`https?://[^\s<>"'` + "`" + `\])]+`)
	pivotEmailRe  = regexp.MustCompile(`[A-Za-z0-9._%+-]+@(?:[A-Za-z0-9](?:[A-Za-z0-9-]{0,61}[A-Za-z0-9])?\.)+[A-Za-z]{2,63}\b`)
	pivotASRe     = regexp.MustCompile(`\bAS\d{1,10}\b`)
	pivotIPv4Re   = regexp.MustCompile(`\b(?:\d{1,3}\.){3}\d{1,3}\b`)
	pivotIPv6Re   = regexp.MustCompile(`(?i)(?:^|[^0-9a-z:])((?:[0-9a-f]{0,4}:){2,7}[0-9a-f]{0,4})`)
	pivotDomainRe = regexp.MustCompile(`(?i)\b(?:[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?\.)+[a-z]{2,63}\b`)
)

// fileExts are endings of file names that are also top-level domains or
// read like them: "README.md" and "photo.zip" are files, not sites.
var fileExts = map[string]bool{
	"md": true, "txt": true, "json": true, "jpg": true, "jpeg": true, "png": true, "gif": true, "heic": true, "svg": true,
	"exe": true, "dll": true, "go": true, "js": true, "ts": true, "py": true, "sh": true, "ps1": true, "bat": true, "cmd": true,
	"html": true, "htm": true, "xml": true, "css": true, "pdf": true, "doc": true, "docx": true, "dotm": true, "dotx": true,
	"xls": true, "xlsx": true, "ppt": true, "pptx": true, "zip": true, "rar": true, "gz": true, "tar": true, "mov": true,
	"mp4": true, "mp3": true, "csv": true, "log": true, "ini": true, "yaml": true, "yml": true, "toml": true, "eml": true, "msg": true,
}

// Pivots finds what in a line of a report can be looked up next, in the
// order of the text, leaving out the report's own target (self, as Detect
// gives it). A link is one finding, not its host as well; a domain must
// end in a real top-level domain, and a file name is not one.
func Pivots(text, self string) []Pivot {
	type cand struct {
		start, end int
		kind       Kind
	}
	var cs []cand
	add := func(re *regexp.Regexp, k Kind, group int) {
		for _, m := range re.FindAllStringSubmatchIndex(text, -1) {
			s, e := m[2*group], m[2*group+1]
			if s >= 0 {
				cs = append(cs, cand{s, e, k})
			}
		}
	}
	add(pivotURLRe, KindURL, 0)
	add(pivotEmailRe, KindEmail, 0)
	add(pivotASRe, KindASN, 0)
	add(pivotIPv4Re, KindIP, 0)
	add(pivotIPv6Re, KindIP, 1)
	add(pivotDomainRe, KindDomain, 0)
	// the earliest first, the longest of those: a link over its host, an
	// e-mail address over its domain
	sort.SliceStable(cs, func(i, j int) bool {
		if cs[i].start != cs[j].start {
			return cs[i].start < cs[j].start
		}
		return cs[i].end-cs[i].start > cs[j].end-cs[j].start
	})
	var out []Pivot
	end := 0
	for _, c := range cs {
		if c.start < end {
			continue
		}
		raw := text[c.start:c.end]
		if c.kind == KindURL {
			raw = strings.TrimRight(raw, ".,;:!?")
			c.end = c.start + len(raw)
		}
		v, ok := pivotValue(c.kind, raw, text, c.start, c.end)
		if !ok {
			continue
		}
		end = c.end
		if v == self {
			continue
		}
		k, _ := Detect(v)
		out = append(out, Pivot{c.start, c.end, k, v})
	}
	return out
}

// pivotValue checks a candidate and gives its value as the panel looks it
// up; false for what only reads like one.
func pivotValue(k Kind, raw, text string, start, end int) (string, bool) {
	switch k {
	case KindIP:
		a, err := netip.ParseAddr(raw)
		if err != nil {
			return "", false
		}
		if a.Is6() && strings.Count(raw, ":") < 2 {
			return "", false
		}
		// part of a version or a longer dotted number: "1.2.3.4.5"
		if end < len(text) && (text[end] == '.' && end+1 < len(text) && isDigit(text[end+1])) {
			return "", false
		}
		// a version written out: version="5.1.0.0" in a program's manifest
		before := strings.ToLower(text[max(0, start-9):start])
		for _, v := range []string{`version="`, `version='`, "version=", "version "} {
			if strings.HasSuffix(before, v) {
				return "", false
			}
		}
		return a.String(), true
	case KindDomain:
		// part of a name with an underscore ("_dmarc.x.com" is fine, the
		// "x.com" after "_spf." too), a path ("/etc/x.conf") or a user
		// name ("@name.dev")
		if start > 0 && strings.ContainsRune("/@\\", rune(text[start-1])) {
			return "", false
		}
		if namespace(raw) {
			return "", false
		}
		h := strings.ToLower(raw)
		if fileExts[h[strings.LastIndex(h, ".")+1:]] {
			return "", false
		}
		if suf, icann := publicsuffix.PublicSuffix(h); !icann || suf == h {
			return "", false
		}
	}
	got, v := Detect(raw)
	if got != k && !(k == KindURL && (got == KindDomain || got == KindIP)) { // a link to a site's home is the site
		return "", false
	}
	return v, true
}

// namespace tells a program's dotted name from a host: three parts or more,
// two of them capitalised words, as Microsoft.Windows.Net.ping in a
// manifest or System.Net.Http in .NET. Host names are written in lower case.
func namespace(raw string) bool {
	parts := strings.Split(raw, ".")
	if len(parts) < 3 {
		return false
	}
	caps := 0
	for _, p := range parts {
		if len(p) > 1 && p[0] >= 'A' && p[0] <= 'Z' && strings.ToUpper(p) != p {
			caps++
		}
	}
	return caps >= 2
}

func isDigit(b byte) bool { return b >= '0' && b <= '9' }

package osint

import (
	"fmt"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode"
)

// Checking an AI answer statement by statement. The model splits the
// answer and names, for each statement, the words of the material it rests
// on; nothing of that is trusted, as a 9B model was seen to correct a wrong
// date while splitting, call facts guesses and leave a made-up subdomain
// out. So TwinFM checks:
//   - a statement's values are the answer's (else the model changed it);
//   - a quote is in the material word for word and holds the values;
//   - values are somewhere in the material, and a date, an IP or an e-mail
//     address stands in one line of it with a domain the statement names
//     (a subdomain given another one's date);
//   - every value of the answer is in some statement (what the split left
//     out is checked the same way, sentence by sentence).

// Claim is one statement of an answer as the model split it.
type Claim struct {
	Statement string `json:"statement"`
	Kind      string `json:"kind"`  // fact, guess or advice
	Quote     string `json:"quote"` // the material's words it rests on; "" none
}

// ClaimStatus is what the check found; the order is how much to look at it.
type ClaimStatus int

const (
	ClaimRewritten     ClaimStatus = iota // a value of the statement is not in the answer: the model changed it
	ClaimQuoteMissing                     // the quote is not in the material
	ClaimValuesNowhere                    // a value of the statement is nowhere in the material
	ClaimValuesApart                      // a date, IP or e-mail is in no line with the domain it is said of
	ClaimValuesDiffer                     // the quote is there, a value of the statement is not in it
	ClaimNoQuote                          // a fact with nothing quoted, its values in the material
	ClaimSupported                        // a fact whose quote holds it
	ClaimSupportedLine                    // its quote was miscopied, a line of the data holds all its values (shown as Quote)
	ClaimNotFact                          // a guess or advice, nothing wrong found
)

// ClaimCheck is a claim with what its check found.
type ClaimCheck struct {
	Claim
	Status  ClaimStatus
	Missing []string // the values that failed
}

// Leftover is a value of the answer that no statement has, or a sentence
// of it whose values stand apart in the material.
type Leftover struct {
	Text    string // the value, or the sentence
	Nowhere bool   // the value is nowhere in the material
	Apart   []string
}

type claimValue struct {
	text string
	kind byte // d date, i IP, e e-mail, h domain, n number
	key  string
	at   int // where in the text it first is
}

var knowledgeRefRe = regexp.MustCompile(`\[knowledge:[^\]]*\]`)

var (
	claimIPRe     = regexp.MustCompile(`\b(?:\d{1,3}\.){3}\d{1,3}\b`)
	claimEmailRe  = regexp.MustCompile(`[\w.+-]+@[\w-]+(?:\.[\w-]+)+`)
	claimDomainRe = regexp.MustCompile(`\b(?:[a-z0-9](?:[a-z0-9-]*[a-z0-9])?\.)+[a-z]{2,}\b`)
	claimNumRe    = regexp.MustCompile(`\b\d[\d ]{2,}\d\b|\b\d{3,}\b`)
)

// valuesOf lists a text's dates, e-mail and IP addresses, domains and
// numbers of three digits or more (references to the knowledge base left
// out).
func valuesOf(text string) []claimValue {
	var out []claimValue
	seen := map[string]bool{}
	lowText := strings.ToLower(text)
	add := func(t string, k byte, key string) {
		if !seen[string(k)+key] {
			seen[string(k)+key] = true
			out = append(out, claimValue{t, k, key, strings.Index(lowText, strings.ToLower(t))})
		}
	}
	st := knowledgeRefRe.ReplaceAllString(text, " ")
	for _, d := range datesIn(st) {
		add(d.text, 'd', d.iso)
		st = strings.Replace(st, d.text, " ", 1)
	}
	low := strings.ToLower(st)
	for _, e := range claimEmailRe.FindAllString(low, -1) {
		add(e, 'e', e)
		low = strings.Replace(low, e, " ", 1)
	}
	for _, ip := range claimIPRe.FindAllString(low, -1) {
		add(ip, 'i', ip)
		low = strings.Replace(low, ip, " ", 1)
	}
	for _, h := range claimDomainRe.FindAllString(low, -1) {
		if !fileExt[h[strings.LastIndex(h, ".")+1:]] {
			add(h, 'h', strings.TrimPrefix(h, "www."))
		}
		low = strings.Replace(low, h, " ", 1)
	}
	for _, n := range claimNumRe.FindAllString(low, -1) {
		add(n, 'n', strings.ReplaceAll(n, " ", ""))
	}
	return out
}

// fileExt are endings that make a name a file's, not a domain's.
var fileExt = map[string]bool{}

func init() {
	for _, e := range strings.Fields("jpg jpeg png gif heic heif avif webp tif tiff bmp raw dng pdf doc docx xls xlsx ppt pptx odt ods txt md csv tsv json xml html htm log mp4 mov avi mkv webm mp3 wav zip rar 7z gz tar exe dll apk iso") {
		fileExt[e] = true
	}
}

// textIndex answers whether a value is in a text.
type textIndex struct {
	raw    string
	norm   string
	digits string // norm with the spaces between digits taken out
	dates  map[string]bool
}

func indexText(s string) textIndex {
	ix := textIndex{raw: s, norm: normQuote(s), dates: map[string]bool{}}
	for _, d := range Dates(s) {
		ix.dates[d] = true
	}
	var b strings.Builder
	n := ix.norm
	for i := 0; i < len(n); i++ {
		if n[i] == ' ' && i > 0 && i+1 < len(n) && isDigit(n[i-1]) && isDigit(n[i+1]) {
			continue
		}
		b.WriteByte(n[i])
	}
	ix.digits = b.String()
	return ix
}

func (ix textIndex) has(v claimValue) bool {
	switch v.kind {
	case 'd':
		return ix.dates[v.key]
	case 'i':
		return containsToken(ix.norm, v.key)
	case 'n':
		return containsNumber(ix.digits, v.key)
	}
	return strings.Contains(ix.norm, v.key)
}

// CheckClaims checks each claim of an answer about target against the
// material (the knowledge base's text may be part of it), and lists what
// of the answer no claim has.
func CheckClaims(answer, material, target string, claims []Claim) ([]ClaimCheck, []Leftover) {
	mat := indexText(material)
	ans := indexText(answer)
	lines := materialLines(material)
	target = strings.ToLower(strings.TrimPrefix(strings.TrimSpace(target), "@"))
	out := make([]ClaimCheck, 0, len(claims))
	covered := map[string]bool{}
	for _, c := range claims {
		r := ClaimCheck{Claim: c}
		vals := valuesOf(c.Statement)
		fact := c.Kind != "guess" && c.Kind != "advice"
		q := strings.TrimSpace(c.Quote)
		for _, v := range vals {
			covered[string(v.kind)+v.key] = true
			if !ans.has(v) && !(v.kind == 'h' && hasWord(ans.norm, strings.SplitN(v.key, ".", 2)[0])) {
				r.Missing = append(r.Missing, v.text) // "shop" in the answer may be shop.example.com in the statement
			}
		}
		if len(r.Missing) > 0 {
			r.Status = ClaimRewritten
			out = append(out, r)
			continue
		}
		switch {
		case q != "" && !quoteIn(mat.norm, q):
			r.Status = ClaimQuoteMissing
			if l, ok := lineWithAll(vals, lines); ok && fact {
				r.Status, r.Quote = ClaimSupportedLine, strings.TrimSpace(l) // a 9B model wrote 203.0-113.10 for 203.0.113.10
			}
		case c.Kind == "advice" && q == "":
			r.Status = ClaimNotFact // a site or a command to try: its names need not be in the data
		default:
			if r.Missing = nowhere(vals, mat); len(r.Missing) > 0 {
				r.Status = ClaimValuesNowhere
			} else if r.Missing = apart(vals, lines, target, true); len(r.Missing) > 0 {
				r.Status = ClaimValuesApart
			} else if q != "" {
				qi := indexText(q)
				for _, v := range vals {
					if v.kind != 'h' && !qi.has(v) {
						r.Missing = append(r.Missing, v.text) // a domain may be the source's name, not in the line
					}
				}
				switch {
				case len(r.Missing) > 0:
					r.Status = ClaimValuesDiffer
				case fact:
					r.Status = ClaimSupported
				default:
					r.Status = ClaimNotFact
				}
			} else if fact {
				r.Status = ClaimNoQuote
			} else {
				r.Status = ClaimNotFact
			}
		}
		out = append(out, r)
	}
	var left []Leftover
	for _, v := range valuesOf(answer) {
		if covered[string(v.kind)+v.key] || v.kind == 'h' && v.key == target || mat.has(v) {
			continue // in the data: a source's name, or said again; nothing to show
		}
		left = append(left, Leftover{Text: v.text, Nowhere: true})
	}
	flagged := map[string]bool{}
	for _, c := range out {
		if c.Status == ClaimValuesApart {
			for _, m := range c.Missing {
				flagged[m] = true
			}
		}
	}
	for _, l := range ApartSentences(answer, material, target) {
		all := true
		for _, a := range l.Apart {
			all = all && flagged[a]
		}
		if !all {
			left = append(left, l) // not said already by a statement
		}
	}
	return out, left
}

// ApartSentences lists the answer's sentences that give a domain a date, an
// IP or an e-mail address standing in no line of the material with it.
// It needs no model: a check of every answer.
func ApartSentences(answer, material, target string) []Leftover {
	lines := materialLines(material)
	target = strings.ToLower(strings.TrimPrefix(strings.TrimSpace(target), "@"))
	var out []Leftover
	for _, s := range sentences(answer) {
		if a := apart(valuesOf(s), lines, target, false); len(a) > 0 {
			out = append(out, Leftover{Text: listMark.ReplaceAllString(strings.TrimSpace(s), ""), Apart: a})
		}
	}
	return out
}

var listMark = regexp.MustCompile(`^(?:[-*•]|\d+[.)])\s+`)

func materialLines(material string) []textIndex {
	var out []textIndex
	for _, l := range strings.Split(material, "\n") {
		if strings.TrimSpace(l) != "" {
			out = append(out, indexText(l))
		}
	}
	return out
}

// sentences cuts text at line ends and at ". ", "; " after a letter, a
// digit or a bracket (an IP or a date is not cut: no space in it).
var sentenceEnd = regexp.MustCompile(`([\p{L}\p{N})\]»"])[.;!?]\s+`)

func sentences(text string) []string {
	var out []string
	for _, l := range strings.Split(text, "\n") {
		l = sentenceEnd.ReplaceAllString(l, "$1\x00")
		for _, s := range strings.Split(l, "\x00") {
			if strings.TrimSpace(s) != "" {
				out = append(out, s)
			}
		}
	}
	return out
}

// nowhere lists the values the material does not have.
func nowhere(vals []claimValue, mat textIndex) []string {
	var out []string
	for _, v := range vals {
		if !mat.has(v) {
			out = append(out, v.text)
		}
	}
	return out
}

// apart lists the dates, IP and e-mail addresses that stand in no line of
// the material with a domain named before them (the target left out); in
// a statement, where the model put one subject, with one named after them
// too. A value with no such domain is not checked.
func apart(vals []claimValue, lines []textIndex, target string, after bool) []string {
	var out []string
	for _, v := range vals {
		if v.kind != 'd' && v.kind != 'i' && v.kind != 'e' {
			continue
		}
		var doms []claimValue
		for _, d := range vals {
			if d.kind == 'h' && d.key != target && (after || d.at < v.at) && subject(d, lines) {
				doms = append(doms, d)
			}
		}
		if len(doms) == 0 {
			continue
		}
		found := false
		for _, l := range lines {
			if !l.has(v) {
				continue
			}
			for _, d := range doms {
				if l.has(d) {
					found = true
					break
				}
			}
			if found {
				break
			}
		}
		if !found {
			out = append(out, v.text)
		}
	}
	return out
}

// subject tells a domain that the material gives dates, addresses or
// e-mails of: one that stands in a line with one. A source named in the
// material ("_crt.sh_") or the answer ("по данным CRT.sh") is not one, so
// a date next to it belongs to no other domain.
func subject(d claimValue, lines []textIndex) bool {
	for _, l := range lines {
		if !l.has(d) {
			continue
		}
		for _, v := range valuesOf(l.raw) {
			if v.kind == 'd' || v.kind == 'i' || v.kind == 'e' {
				return true
			}
		}
	}
	return false
}

// lineWithAll finds a line of the material with all the values, one of
// them at least not a domain (a domain alone is in too many lines).
func lineWithAll(vals []claimValue, lines []textIndex) (string, bool) {
	other := false
	for _, v := range vals {
		other = other || v.kind != 'h'
	}
	if !other {
		return "", false
	}
	for _, l := range lines {
		all := true
		for _, v := range vals {
			if all = l.has(v); !all {
				break
			}
		}
		if all {
			return l.raw, true
		}
	}
	return "", false
}

// hasWord: w is in s as a whole word (s normalized).
func hasWord(s, w string) bool {
	for i := 0; w != ""; {
		j := strings.Index(s[i:], w)
		if j < 0 {
			return false
		}
		a, b := i+j, i+j+len(w)
		if (a == 0 || !wordByte(s[a-1])) && (b == len(s) || !wordByte(s[b])) {
			return true
		}
		i = a + 1
	}
	return false
}

func wordByte(c byte) bool { return c == '-' || c == '.' || isDigit(c) || c >= 'a' && c <= 'z' }

// normQuote makes text comparable: lower case, Markdown marks and table
// bars as spaces, quotes and dashes alike, runs of spaces as one.
func normQuote(s string) string {
	var b strings.Builder
	space := true
	for _, r := range strings.ToLower(s) {
		switch r {
		case '*', '_', '|', '`', '#', '>':
			r = ' '
		case '«', '»', '“', '”', '„', '‘', '’':
			r = '"'
		case '–', '—', '−':
			r = '-'
		case 'ё':
			r = 'е'
		}
		if unicode.IsSpace(r) {
			if !space {
				b.WriteByte(' ')
			}
			space = true
			continue
		}
		b.WriteRune(r)
		space = false
	}
	return strings.TrimSpace(b.String())
}

// quoteIn tells whether a quote is in the normalized material, word for
// word; a quote cut with "…" must have each of its parts there, in order.
// A part shorter than four characters proves nothing and does not count.
func quoteIn(normMaterial, quote string) bool {
	quote = strings.ReplaceAll(quote, "...", "…")
	from := 0
	parts := 0
	for _, p := range strings.Split(quote, "…") {
		p = strings.Trim(normQuote(p), ` "'.,;:`)
		if len([]rune(p)) < 4 {
			continue
		}
		i := strings.Index(normMaterial[from:], p)
		if i < 0 {
			return false
		}
		from += i + len(p)
		parts++
	}
	return parts > 0
}

// containsToken: v is in s, not as a part of a longer number or address.
func containsToken(s, v string) bool {
	for i := 0; ; {
		j := strings.Index(s[i:], v)
		if j < 0 {
			return false
		}
		a, b := i+j, i+j+len(v)
		before := a == 0 || !isDigitOrDot(s[a-1])
		after := b == len(s) || !isDigitOrDot(s[b]) || (s[b] == '.' && (b+1 == len(s) || !isDigit(s[b+1])))
		if before && after {
			return true
		}
		i = a + 1
	}
}

// containsNumber: the digits of n are in s, not as a part of a longer number.
func containsNumber(s, n string) bool {
	for i := 0; ; {
		j := strings.Index(s[i:], n)
		if j < 0 {
			return false
		}
		a, b := i+j, i+j+len(n)
		if (a == 0 || !isDigit(s[a-1])) && (b == len(s) || !isDigit(s[b])) {
			return true
		}
		i = a + 1
	}
}

func isDigitOrDot(c byte) bool { return isDigit(c) || c == '.' }

type dateHit struct {
	text, iso string
	at        int
}

var (
	claimISODateRe = regexp.MustCompile(`\b(\d{4})[-:](\d{2})[-:](\d{2})\b`)
	claimDotDateRe = regexp.MustCompile(`\b(\d{1,2})[./](\d{1,2})[./](\d{4})\b`)
	claimDMYRe     = regexp.MustCompile(`(?i)\b(\d{1,2})\s+([а-яёa-z]+)\.?,?\s+(\d{4})`)
	claimMDYRe     = regexp.MustCompile(`(?i)\b([a-z]+)\.?\s+(\d{1,2})(?:st|nd|rd|th)?,?\s+(\d{4})\b`)
)

// months by the first three letters of their names, Russian (any case)
// and English.
var monthPrefix = map[string]int{
	"янв": 1, "фев": 2, "мар": 3, "апр": 4, "мая": 5, "май": 5, "июн": 6, "июл": 7, "авг": 8, "сен": 9, "окт": 10, "ноя": 11, "дек": 12,
	"jan": 1, "feb": 2, "mar": 3, "apr": 4, "may": 5, "jun": 6, "jul": 7, "aug": 8, "sep": 9, "oct": 10, "nov": 11, "dec": 12,
}

func monthOf(name string) int {
	r := []rune(strings.ToLower(name))
	if len(r) < 3 {
		return 0
	}
	return monthPrefix[string(r[:3])]
}

func isoDate(y, m, d int) (string, bool) {
	t := time.Date(y, time.Month(m), d, 0, 0, 0, 0, time.UTC)
	if y < 1900 || y > 2200 || t.Month() != time.Month(m) || t.Day() != d {
		return "", false
	}
	return fmt.Sprintf("%04d-%02d-%02d", y, m, d), true
}

// datesIn finds the full dates of a text: 2025-03-14, 14.03.2025 (day
// first), 14 марта 2025, 14 March 2025, March 14, 2025.
func datesIn(s string) []dateHit {
	var out []dateHit
	taken := make([]bool, len(s))
	add := func(loc []int, iso string, ok bool) {
		if !ok {
			return
		}
		for i := loc[0]; i < loc[1]; i++ {
			if taken[i] {
				return
			}
		}
		for i := loc[0]; i < loc[1]; i++ {
			taken[i] = true
		}
		out = append(out, dateHit{s[loc[0]:loc[1]], iso, loc[0]})
	}
	atoi := func(x string) int { n, _ := strconv.Atoi(x); return n }
	for _, m := range claimISODateRe.FindAllStringSubmatchIndex(s, -1) {
		iso, ok := isoDate(atoi(s[m[2]:m[3]]), atoi(s[m[4]:m[5]]), atoi(s[m[6]:m[7]]))
		add(m[:2], iso, ok)
	}
	for _, m := range claimDotDateRe.FindAllStringSubmatchIndex(s, -1) {
		iso, ok := isoDate(atoi(s[m[6]:m[7]]), atoi(s[m[4]:m[5]]), atoi(s[m[2]:m[3]]))
		add(m[:2], iso, ok)
	}
	for _, m := range claimDMYRe.FindAllStringSubmatchIndex(s, -1) {
		if mo := monthOf(s[m[4]:m[5]]); mo > 0 {
			iso, ok := isoDate(atoi(s[m[6]:m[7]]), mo, atoi(s[m[2]:m[3]]))
			add(m[:2], iso, ok)
		}
	}
	for _, m := range claimMDYRe.FindAllStringSubmatchIndex(s, -1) {
		if mo := monthOf(s[m[2]:m[3]]); mo > 0 {
			iso, ok := isoDate(atoi(s[m[6]:m[7]]), mo, atoi(s[m[4]:m[5]]))
			add(m[:2], iso, ok)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].at < out[j].at })
	return out
}

// Dates are the full dates of a text as YYYY-MM-DD.
func Dates(s string) []string {
	var out []string
	for _, d := range datesIn(s) {
		out = append(out, d.iso)
	}
	return out
}

// DatesNotIn lists the dates of an answer (as written there) that the
// material does not have in any form.
func DatesNotIn(answer, material string) []string {
	have := map[string]bool{}
	for _, d := range Dates(material) {
		have[d] = true
	}
	var out []string
	seen := map[string]bool{}
	for _, d := range datesIn(answer) {
		if !have[d.iso] && !seen[d.iso] {
			seen[d.iso] = true
			out = append(out, d.text)
		}
	}
	return out
}

package guide

import (
	"cmp"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

// Protected is a text whose code, addresses and markup the model must not
// touch: each such part is a token ⟦n⟧, put back after the translation.
type Protected struct {
	Text  string
	Parts []string
}

var (
	tokenRe     = regexp.MustCompile(`⟦(\d+)⟧`)
	linkTarget  = regexp.MustCompile(`\]\(\s*<?[^)\s>]+>?(?:\s+["'(][^)]*["')])?\s*\)`)
	autoLink    = regexp.MustCompile(`<(?:https?|ftp|mailto):[^>\s]+>`)
	htmlTag     = regexp.MustCompile(`</?[A-Za-z][A-Za-z0-9-]*(?:\s[^<>]*)?/?>|<!--[\s\S]*?-->`)
	htmlComment = regexp.MustCompile(`<!--[\s\S]*?-->`)
	mathBlock   = regexp.MustCompile(`\$\$[\s\S]+?\$\$`)
	footRef     = regexp.MustCompile(`\[\^[^\]]+\]`)
	identifier  = regexp.MustCompile(`\b(?:[A-Za-z_]\w+(?:\.[A-Za-z_]\w+)+(?:\(\))?|[A-Za-z][A-Za-z0-9]*[A-Z][a-z][A-Za-z0-9]*|[a-z][a-z0-9]*_[a-z0-9_]*[a-z0-9])\b`)
)

// Protect replaces what must stay as it is with tokens: code blocks (whole),
// inline code, link and picture addresses, bare addresses, HTML tags,
// formulas and reference definitions.
func Protect(md string) Protected {
	p := &Protected{}
	add := func(s string) string {
		p.Parts = append(p.Parts, s)
		return "⟦" + strconv.Itoa(len(p.Parts)) + "⟧"
	}
	var out []string
	lines := strings.Split(strings.ReplaceAll(md, "\r\n", "\n"), "\n")
	for i := 0; i < len(lines); i++ {
		l := lines[i]
		if m := fenceLine.FindStringSubmatch(l); m != nil {
			fence := strings.TrimSpace(l)
			ch := fence[:3]
			n := len(fence) - len(strings.TrimLeft(fence, ch[:1]))
			j := i + 1
			for ; j < len(lines); j++ {
				t := strings.TrimSpace(lines[j])
				if strings.HasPrefix(t, strings.Repeat(ch[:1], n)) && strings.Trim(t, ch[:1]) == "" {
					break
				}
			}
			end := min(j, len(lines)-1)
			indent := l[:len(l)-len(strings.TrimLeft(l, " \t>"))]
			out = append(out, indent+add(strings.Join(lines[i:end+1], "\n")[len(indent):]))
			i = end
			continue
		}
		if refDef.MatchString(l) {
			out = append(out, add(l))
			continue
		}
		// mkdocstrings and similar directives ("::: httpx.Client" and
		// their indented options) are instructions for the site, not text
		if strings.HasPrefix(l, ":::") {
			j := i + 1
			for j < len(lines) && strings.TrimSpace(lines[j]) != "" && (strings.HasPrefix(lines[j], " ") || strings.HasPrefix(lines[j], "\t")) {
				j++
			}
			out = append(out, add(strings.Join(lines[i:j], "\n")))
			i = j - 1
			continue
		}
		out = append(out, l)
	}
	s := strings.Join(out, "\n")
	// comments first: a backtick in one (lazygit's "GENERATED with `go
	// generate ./..., DO NOT UPDATE") is not the start of code
	s = htmlComment.ReplaceAllStringFunc(s, add)
	s = mathBlock.ReplaceAllStringFunc(s, add)
	s = inlineCode.ReplaceAllStringFunc(s, add)
	s = linkTarget.ReplaceAllStringFunc(s, func(m string) string { return "](" + add(m[2:len(m)-1]) + ")" })
	s = autoLink.ReplaceAllStringFunc(s, add)
	s = htmlTag.ReplaceAllStringFunc(s, add)
	s = footRef.ReplaceAllStringFunc(s, add)
	s = replaceBareURLs(s, add)
	// names from code written as plain text: TransportError, readTimeout,
	// httpx.Client, max_connections. Models translate them ("Ошибка
	// транспорта"), so they are hidden like code.
	s = identifier.ReplaceAllStringFunc(s, add)
	p.Text = s
	return *p
}

func replaceBareURLs(s string, add func(string) string) string {
	var sb strings.Builder
	last := 0
	for _, m := range bareURL.FindAllStringSubmatchIndex(s, -1) {
		sb.WriteString(s[last:m[2]])
		sb.WriteString(add(s[m[2]:m[3]]))
		last = m[3]
	}
	sb.WriteString(s[last:])
	return sb.String()
}

// Restore puts the protected parts back into a (translated) text. Tokens
// the model lost are reported.
func (p Protected) Restore(text string) (string, []int) {
	used := map[int]bool{}
	res := text
	// parts may hold tokens of earlier parts (a link inside inline code is
	// taken first): restore until nothing changes
	for range 4 {
		next := tokenRe.ReplaceAllStringFunc(res, func(t string) string {
			n, _ := strconv.Atoi(t[len("⟦") : len(t)-len("⟧")])
			if n < 1 || n > len(p.Parts) {
				return t
			}
			used[n] = true
			return p.Parts[n-1]
		})
		if next == res {
			break
		}
		res = next
	}
	var lost []int
	for i := range p.Parts {
		if !used[i+1] {
			lost = append(lost, i+1)
		}
	}
	return res, lost
}

// pieceTokens is the most ⟦n⟧ tokens a piece holds. A token is a few
// characters for a whole code block or address, so a page of option
// tables (lazygit's Config.md) made one "1663 characters" piece of 165
// tokens: ministral-3:14b dropped six of them on each of four tries, 18
// minutes for the piece. With 40 at most a model keeps them all.
const pieceTokens = 40

// Pieces cuts a text into pieces of at most max characters and
// pieceTokens tokens on empty lines, so a piece holds whole paragraphs,
// lists and tables; a longer paragraph is cut after sentences.
func Pieces(text string, max int) []string {
	blocks := strings.Split(text, "\n\n")
	var out []string
	var cur strings.Builder
	flush := func() {
		if strings.TrimSpace(cur.String()) != "" {
			out = append(out, cur.String())
		}
		cur.Reset()
	}
	toks := func(s string) int { return strings.Count(s, "⟦") }
	for _, b := range blocks {
		if utf8.RuneCountInString(b) > max || toks(b) > pieceTokens {
			flush()
			out = append(out, splitLong(b, max)...)
			continue
		}
		if cur.Len() > 0 && (utf8.RuneCountInString(cur.String())+2+utf8.RuneCountInString(b) > max || toks(cur.String())+toks(b) > pieceTokens) {
			flush()
		}
		if cur.Len() > 0 {
			cur.WriteString("\n\n")
		}
		cur.WriteString(b)
	}
	flush()
	return out
}

// splitLong cuts one long block on line ends, else after sentences.
func splitLong(b string, max int) []string {
	sep := "\n"
	parts := strings.SplitAfter(b, sep)
	if len(parts) == 1 {
		parts = sentences(b)
		sep = ""
	}
	var out []string
	var cur strings.Builder
	for _, p := range parts {
		if cur.Len() > 0 && (utf8.RuneCountInString(cur.String())+utf8.RuneCountInString(p) > max ||
			strings.Count(cur.String(), "⟦")+strings.Count(p, "⟦") > pieceTokens) {
			out = append(out, strings.TrimRight(cur.String(), "\n"))
			cur.Reset()
		}
		cur.WriteString(p)
	}
	if cur.Len() > 0 {
		out = append(out, strings.TrimRight(cur.String(), "\n"))
	}
	_ = sep
	return out
}

func sentences(s string) []string {
	var out []string
	start := 0
	rs := []rune(s)
	for i := 0; i < len(rs)-1; i++ {
		if (rs[i] == '.' || rs[i] == '!' || rs[i] == '?') && rs[i+1] == ' ' {
			out = append(out, string(rs[start:i+2]))
			start = i + 2
		}
	}
	if start < len(rs) {
		out = append(out, string(rs[start:]))
	}
	return out
}

// Lang tells the language of a text by its letters: "ru" for Cyrillic,
// "en" for Latin letters, "" when it cannot tell.
func Lang(text string) string {
	text = tokenRe.ReplaceAllString(text, " ")
	text = inlineCode.ReplaceAllString(text, " ")
	latin, cyr, other := 0, 0, 0
	for _, r := range text {
		switch {
		case r < 128 && unicode.IsLetter(r):
			latin++
		case r >= 0x0400 && r <= 0x04FF:
			cyr++
		case unicode.IsLetter(r):
			other++
		}
	}
	total := latin + cyr + other
	switch {
	case total == 0:
		return ""
	case cyr*10 >= total*3: // Russian texts keep Latin names and commands
		return "ru"
	case other*10 >= total*3:
		return ""
	}
	return "en"
}

// LangName is a language's English name, for prompts and headers.
func LangName(code string) string {
	switch code {
	case "ru":
		return "Russian"
	case "en":
		return "English"
	}
	return "the original language"
}

var (
	headingLine = regexp.MustCompile(`(?m)^\s{0,3}(?:>\s*)*#{1,6}\s`)
	listLine    = regexp.MustCompile(`(?m)^\s*(?:>\s*)*(?:[-*+]|\d+[.)])\s+\S`)
	tableLine   = regexp.MustCompile(`(?m)^\s*(?:>\s*)*\|`)
	numberRe    = regexp.MustCompile(`\d+`)
)

// Check compares a translated piece with its source and lists what does
// not match: tokens, headings, list items, table rows, numbers, length and
// language. An empty list means the piece looks whole.
func Check(src, dst, to string) []string {
	var probs []string
	if strings.TrimSpace(dst) == "" {
		return []string{"empty translation"}
	}
	if a, b := tokens(src), tokens(dst); a != b {
		probs = append(probs, fmt.Sprintf("protected parts (code, links) changed: %s → %s", a, b))
	}
	for _, c := range []struct {
		name string
		re   *regexp.Regexp
	}{{"headings", headingLine}, {"list items", listLine}, {"table rows", tableLine}} {
		if a, b := len(c.re.FindAllString(src, -1)), len(c.re.FindAllString(dst, -1)); a != b {
			probs = append(probs, fmt.Sprintf("%s: %d in the source, %d in the translation", c.name, a, b))
		}
	}
	if a, b := numbers(src), numbers(dst); a != b && !sameNumbers(src, dst) {
		probs = append(probs, fmt.Sprintf("numbers differ: %s → %s", a, b))
	}
	sl, dl := letters(src), letters(dst)
	// a piece of option names or identifiers only ("[--cacert](⟦3⟧)") has
	// nothing to translate: no length or language to check
	if sl >= 30 && letters(prose(src)) >= 30 {
		r := float64(dl) / float64(sl)
		if r < 0.6 || r > 1.9 {
			probs = append(probs, fmt.Sprintf("length %.0f%% of the source: something is left out or added", r*100))
		}
		// names in links and code-like words are Latin in any language
		if got := Lang(prose(dst)); got != to && got != "" {
			probs = append(probs, "not in "+LangName(to))
		}
	}
	return probs
}

func tokens(s string) string {
	m := tokenRe.FindAllString(s, -1)
	sortStrings(m)
	return strings.Join(m, "")
}

// thousands joins groups of digits ("4,000", "4 000", "4 000") the way
// each language writes them, so they compare as one number.
var thousands = regexp.MustCompile(`(\d)[,\x{00a0}\x{202f} ](\d{3})\b`)

var (
	clock12 = regexp.MustCompile(`(?i)\b(\d{1,2})(?::(\d\d))?\s?([ap])\.?\s?m\b\.?`)
	clock24 = regexp.MustCompile(`\b(\d{1,2}):(\d\d)\b`)
	kilo    = regexp.MustCompile(`(?i)\b(\d+)k\b`)
)

// plainNumbers writes numbers the way any language may: "6pm" and "18:00"
// as 18, "8:30" as 8 30, "1k" as 1000, "4,000" as 4000.
func plainNumbers(s string) string {
	s = clock12.ReplaceAllStringFunc(s, func(m string) string {
		g := clock12.FindStringSubmatch(m)
		h, _ := strconv.Atoi(g[1])
		if h > 12 {
			return m
		}
		h %= 12
		if strings.EqualFold(g[3], "p") {
			h += 12
		}
		return " " + strconv.Itoa(h) + ":" + cmp.Or(g[2], "00") + " "
	})
	s = clock24.ReplaceAllStringFunc(s, func(m string) string {
		g := clock24.FindStringSubmatch(m)
		h, _ := strconv.Atoi(g[1])
		if h > 24 {
			return m
		}
		if g[2] == "00" {
			return strconv.Itoa(h)
		}
		return strconv.Itoa(h) + " " + g[2]
	})
	s = kilo.ReplaceAllString(s, "${1}000")
	return joinThousands(s)
}

func joinThousands(s string) string {
	for {
		t := thousands.ReplaceAllString(s, "$1$2")
		if t == s {
			return s
		}
		s = t
	}
}

func numbers(s string) string {
	s = plainNumbers(tokenRe.ReplaceAllString(s, " "))
	m := numberRe.FindAllString(s, -1)
	sortStrings(m)
	return strings.Join(m, ",")
}

// numberWords are how small numbers are written as words ("2 different
// proxies" → «двум разным прокси»): stems, lower case.
var numberWords = map[string][]string{
	"0":  {"zero", "ноль", "нул"},
	"1":  {"one", "first", "once", "один", "одн", "перв"},
	"2":  {"two", "second", "twice", "both", "два", "две", "двух", "двум", "двое", "втор", "оба", "обе", "обо"},
	"3":  {"three", "third", "три", "трёх", "трех", "трём", "трем", "трет"},
	"4":  {"four", "четыр", "четвёрт", "четверт"},
	"5":  {"five", "fifth", "пят"},
	"6":  {"six", "шест"},
	"7":  {"seven", "сем", "седьм"},
	"8":  {"eight", "восем", "восьм"},
	"9":  {"nine", "ninth", "девят"},
	"10": {"ten", "tenth", "десят"},
}

// sameNumbers forgives numbers up to ten that one side writes in figures
// and the other in words.
func sameNumbers(src, dst string) bool {
	count := func(s string) map[string]int {
		m := map[string]int{}
		for _, n := range numberRe.FindAllString(plainNumbers(tokenRe.ReplaceAllString(s, " ")), -1) {
			m[n]++
		}
		return m
	}
	a, b := count(src), count(dst)
	has := func(text, n string) bool {
		low := strings.ToLower(text)
		for _, w := range numberWords[n] {
			if strings.Contains(low, w) {
				return true
			}
		}
		return false
	}
	for n := range a {
		for a[n] > b[n] {
			if numberWords[n] == nil || !has(dst, n) {
				return false
			}
			a[n]--
		}
	}
	for n := range b {
		for b[n] > a[n] {
			if numberWords[n] == nil || !has(src, n) {
				return false
			}
			b[n]--
		}
	}
	return true
}

var (
	codeLikeLink = regexp.MustCompile(`\[\s*-[^\]]*\]|\[[^\]\s]*\]`)
	codeLikeWord = regexp.MustCompile(`\S*[-_./=@:]\S*|\b[A-Z0-9]{2,}\b`)
)

// prose is a text without what is not words to translate: tokens, links
// named by an option or a single name, words with signs in them.
func prose(s string) string {
	s = tokenRe.ReplaceAllString(s, " ")
	s = codeLikeLink.ReplaceAllString(s, " ")
	return codeLikeWord.ReplaceAllString(s, " ")
}

func letters(s string) int {
	s = tokenRe.ReplaceAllString(s, "")
	n := 0
	for _, r := range s {
		if unicode.IsLetter(r) {
			n++
		}
	}
	return n
}

func sortStrings(a []string) {
	for i := 1; i < len(a); i++ {
		for j := i; j > 0 && a[j] < a[j-1]; j-- {
			a[j], a[j-1] = a[j-1], a[j]
		}
	}
}

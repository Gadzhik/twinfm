package guide

import (
	"context"
	"fmt"
	"regexp"
	"sort"
	"strings"
	"unicode/utf8"
)

// Asker sends a system prompt and one user message to a model.
type Asker func(ctx context.Context, system, user string) (string, error)

// JSONAsker asks for a reply that follows a JSON schema.
type JSONAsker func(ctx context.Context, system, user string, schema map[string]any, out any) error

// Term is a glossary entry: how a term is translated everywhere.
type Term struct {
	Source string `json:"source"`
	Target string `json:"target"`
}

// Translator translates pieces of Markdown with one glossary.
type Translator struct {
	Ask      Asker
	Glossary []Term
	Retries  int // repeats of a piece that fails the check (default 2)
}

const translateSystem = `You are a professional technical translator. Translate the user's Markdown text from %s into %s.

Rules:
- Translate EVERYTHING: every heading, sentence, list item, table cell and caption. Leave nothing out, do not shorten, do not summarise, add nothing (no notes, no explanations, no "Here is the translation").
- Keep the Markdown exactly as it is: the same headings (#), list markers, numbering, tables (|), emphasis (*, **), quotes (>), empty lines and line breaks.
- Tokens like ⟦12⟧ stand for code, commands, addresses and markup: copy every token unchanged, exactly once, in the matching place.
- Translate the words of a link like any other words: in [Setup](⟦3⟧) the word Setup is translated, the token stays.
- Keep numbers, versions, units, names of programs, commands, options, file names and API identifiers as they are.
- Add no formatting the text does not have: no new backticks, bold, links or headings.
- Use natural, correct %s, with the terminology of the field.%s
Reply with the translation only.`

// ReplyLimit is the most tokens a translation of text may take: about the
// text's length in characters and room to spare. A model that starts to
// repeat itself is stopped there.
func ReplyLimit(text string) int { return utf8.RuneCountInString(text) + 1024 }

// Piece translates one piece; prev is the end of the previous piece's
// translation, for context. It returns the best translation and what the
// check still finds wrong with it (nothing when it passed).
func (t *Translator) Piece(ctx context.Context, piece, from, to, prev string) (string, []string, error) {
	sys := fmt.Sprintf(translateSystem, LangName(from), LangName(to), LangName(to), t.glossaryFor(piece))
	if prev != "" {
		sys += "\n\nThe text continues this part, already translated (for context only, do not repeat it):\n" + prev
	}
	retries := t.Retries
	if retries <= 0 {
		retries = 2
	}
	// code, links and names only: nothing for the model to translate
	if letters(prose(piece)) == 0 {
		return piece, nil, nil
	}
	best, bestProbs := "", []string(nil)
	user := piece
	for attempt := 0; attempt <= retries; attempt++ {
		out, err := t.Ask(ctx, sys, user)
		if err != nil {
			if best != "" && ctx.Err() == nil {
				return best, bestProbs, nil
			}
			return "", nil, err
		}
		out = Fix(piece, out)
		probs := Check(piece, out, to)
		if best == "" || len(probs) < len(bestProbs) {
			best, bestProbs = out, probs
		}
		if len(probs) == 0 {
			return out, nil, nil
		}
		user = piece + "\n\n---\nYour previous translation of this text had problems: " + strings.Join(probs, "; ") +
			". Translate the whole text above again, completely and exactly, keeping every ⟦n⟧ token. Reply with the translation only."
	}
	return best, bestProbs, nil
}

var (
	wrapFence = regexp.MustCompile("^```[a-zA-Z]*\\n([\\s\\S]*)\\n```\\s*$")
	addedCode = regexp.MustCompile("`([^`\n]{1,80})`")
	fakeToken = regexp.MustCompile(`⟦([^\d⟦⟧][^⟦⟧]{0,30})⟧`)
	preamble  = regexp.MustCompile(`(?i)^(here is the translation|translation|перевод|вот перевод)[^\n]*:\s*\n+`)
)

var (
	badClose = regexp.MustCompile(`⟦(\d+)(?:[\])}〛⟩>]|\s*⟧)`)
	badOpen  = regexp.MustCompile(`(?:[\[({〚⟨<]|⟦\s+)(\d+)⟧`)
)

// mendTokens repairs tokens whose brackets the model changed ("⟦131)",
// "[131⟧"), when the number is one of the source's tokens the
// translation lacks.
func mendTokens(src, dst string) string {
	want, have := map[string]bool{}, map[string]bool{}
	for _, t := range tokenRe.FindAllString(src, -1) {
		want[t], have[t] = true, true
	}
	// tokens the source does not have came from the context (the end of
	// the previous piece): taken away
	dst = tokenRe.ReplaceAllStringFunc(dst, func(t string) string {
		if !have[t] {
			return ""
		}
		return t
	})
	for _, t := range tokenRe.FindAllString(dst, -1) {
		delete(want, t)
	}
	if len(want) == 0 {
		return dst
	}
	fix := func(re *regexp.Regexp) {
		dst = re.ReplaceAllStringFunc(dst, func(m string) string {
			t := "⟦" + re.FindStringSubmatch(m)[1] + "⟧"
			if !want[t] {
				return m
			}
			delete(want, t)
			return t
		})
	}
	fix(badClose)
	fix(badOpen)
	return dst
}

// putBackBlocks returns code blocks the model left out: a block that is a
// token on its own in the source goes back between the same neighbours in
// the translation. Only when the place is certain; otherwise the check
// finds the token missing and the piece is translated again.
func putBackBlocks(src, dst string) string {
	sb := strings.Split(strings.Trim(src, "\n"), "\n\n")
	db := strings.Split(strings.Trim(dst, "\n"), "\n\n")
	in := func(blocks []string) map[string]int {
		m := map[string]int{}
		for i, b := range blocks {
			for _, t := range tokenRe.FindAllString(b, -1) {
				m[t] = i
			}
		}
		return m
	}
	changed := false
	for i, blk := range sb {
		t := strings.TrimSpace(blk)
		if !tokenRe.MatchString(t) || tokenRe.FindString(t) != t {
			continue
		}
		where := in(db)
		if _, ok := where[t]; ok {
			continue
		}
		// the nearest blocks before and after with a token the
		// translation has: their places there frame the lost block
		anchor := func(from, step int) (si, di int) {
			for j := from; j >= 0 && j < len(sb); j += step {
				toks := tokenRe.FindAllString(sb[j], -1)
				if step < 0 {
					for k, l := 0, len(toks)-1; k < l; k, l = k+1, l-1 {
						toks[k], toks[l] = toks[l], toks[k]
					}
				}
				for _, x := range toks {
					if d, ok := where[x]; ok {
						return j, d
					}
				}
			}
			if step < 0 {
				return -1, -1
			}
			return len(sb), len(db)
		}
		ps, pd := anchor(i-1, -1)
		ns, nd := anchor(i+1, 1)
		at := -1
		switch {
		case ns-ps == nd-pd+1: // the same blocks between, but this one
			at = pd + 1 + (i - ps - 1)
		case i == ps+1 && pd+1 <= len(db):
			at = pd + 1
		case i == ns-1 && nd >= 0:
			at = nd
		}
		if at < 0 || at > len(db) {
			continue
		}
		db = append(db[:at], append([]string{blk}, db[at:]...)...)
		changed = true
	}
	if !changed {
		return dst
	}
	lead := dst[:len(dst)-len(strings.TrimLeft(dst, "\n"))]
	trail := dst[len(strings.TrimRight(dst, "\n")):]
	return lead + strings.Join(db, "\n\n") + trail
}

// Fix is what is done to every reply before it is checked: wrappings
// taken away, token brackets mended, lost code blocks put back.
func Fix(src, out string) string {
	return putBackBlocks(src, mendTokens(src, cleanReply(out, src)))
}

// cleanReply takes away what models wrap a translation in.
func cleanReply(out, src string) string {
	out = strings.TrimSpace(strings.ReplaceAll(out, "\r\n", "\n"))
	if m := wrapFence.FindStringSubmatch(out); m != nil && !strings.HasPrefix(strings.TrimSpace(src), "```") {
		out = m[1]
	}
	out = preamble.ReplaceAllString(out, "")
	// brackets of a token around a word are the model imitating the
	// tokens: lazygit's "the nth captured subgroup" came back as "⟦n⟧-я"
	if !fakeToken.MatchString(src) {
		out = fakeToken.ReplaceAllString(out, "$1")
	}
	// the source's inline code is hidden behind tokens: backticks in the
	// translation are the model's own additions, taken away
	if !strings.Contains(src, "`") {
		out = addedCode.ReplaceAllString(out, "$1")
	}
	// keep the source's leading and trailing line breaks
	lead := src[:len(src)-len(strings.TrimLeft(src, "\n"))]
	trail := src[len(strings.TrimRight(src, "\n")):]
	return lead + strings.TrimSpace(out) + trail
}

// glossaryFor lists the glossary terms that occur in a piece.
func (t *Translator) glossaryFor(piece string) string {
	low := strings.ToLower(piece)
	var lines []string
	for _, g := range t.Glossary {
		if g.Source != "" && g.Target != "" && strings.Contains(low, strings.ToLower(g.Source)) {
			lines = append(lines, "- "+g.Source+" → "+g.Target)
		}
	}
	if len(lines) == 0 {
		return ""
	}
	return "\n- Translate these terms exactly so, everywhere:\n" + strings.Join(lines, "\n")
}

var glossarySchema = map[string]any{
	"type": "object",
	"properties": map[string]any{
		"terms": map[string]any{
			"type": "array",
			"items": map[string]any{
				"type":                 "object",
				"properties":           map[string]any{"source": map[string]any{"type": "string"}, "target": map[string]any{"type": "string"}},
				"required":             []string{"source", "target"},
				"additionalProperties": false,
			},
		},
	},
	"required":             []string{"terms"},
	"additionalProperties": false,
}

// MakeGlossary asks the model for the key terms of a text and their
// translations, so every chapter uses the same words.
func MakeGlossary(ctx context.Context, ask JSONAsker, sample, from, to string) ([]Term, error) {
	sys := fmt.Sprintf(`You prepare a translation of a technical guide from %s into %s. From the text, pick up to 40 key terms of the field (concepts, not program names or code) and give for each the established %s translation. Terms that are normally left untranslated (product names, commands) are not listed.`, LangName(from), LangName(to), LangName(to))
	var out struct {
		Terms []Term `json:"terms"`
	}
	sample = Protect(sample).Text
	sample = tokenRe.ReplaceAllString(sample, "")
	if err := ask(ctx, sys, sample, glossarySchema, &out); err != nil {
		return nil, err
	}
	seen := map[string]bool{}
	var terms []Term
	for _, t := range out.Terms {
		t.Source, t.Target = strings.TrimSpace(t.Source), strings.TrimSpace(t.Target)
		k := strings.ToLower(t.Source)
		if t.Source == "" || t.Target == "" || seen[k] || strings.EqualFold(t.Source, t.Target) || len(t.Source) > 60 {
			continue
		}
		seen[k] = true
		terms = append(terms, t)
	}
	// longer terms first, so "pull request" is listed before "request"
	sort.SliceStable(terms, func(i, j int) bool { return len(terms[i].Source) > len(terms[j].Source) })
	if len(terms) > 60 {
		terms = terms[:60]
	}
	return terms, nil
}

// Sample takes the headings of a text and its beginning, for the glossary.
func Sample(md string, limit int) string {
	var heads []string
	for _, l := range strings.Split(md, "\n") {
		if headingLine.MatchString(l) {
			heads = append(heads, strings.TrimSpace(l))
		}
	}
	s := strings.Join(heads, "\n")
	if rest := limit - len(s); rest > 200 {
		body := md
		if len(body) > rest {
			body = body[:rest]
		}
		s += "\n\n" + body
	}
	if len(s) > limit {
		s = s[:limit]
	}
	return strings.ToValidUTF8(s, "")
}

// Package knowledge is the user's knowledge base for the AI: Markdown
// files in a folder, read anew for each question. A file is either rules,
// added whole to the instructions of the work it is for, or reference,
// cut into pieces of which only those that fit the question go along
// (found by its words and, when an embedding model is at hand, by meaning).
//
// A file may start with a header:
//
//	---
//	use: rules            (or reference, the default)
//	for: osint phone      (the work it is for; none or "all": every work)
//	---
package knowledge

import (
	"context"
	"crypto/sha256"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"sync"
	"unicode"
	"unicode/utf8"
)

// Limits of what is read and what goes along with a question.
const (
	MaxFile     = 256 << 10 // bytes of one file read
	MaxFiles    = 200       // files read
	ChunkSize   = 1500      // characters of a reference piece
	RulesBudget = 8000      // characters of rules sent
	RefsBudget  = 6000      // characters of reference sent
	MaxRefs     = 5         // reference pieces sent
)

// Readme is the file in the folder that explains it; it is not knowledge.
const Readme = "README.md"

// Chunk is a piece of a file.
type Chunk struct {
	Source string // "file.md" or "file.md § Heading"
	Text   string
	Rules  bool
	Tags   []string // the work it is for; none: every work
}

// Load reads the folder's Markdown files (not the README) in the order of
// their names. Notes tell what was skipped, and why.
func Load(dir string) (chunks []Chunk, notes []string) {
	ents, err := os.ReadDir(dir)
	if err != nil {
		if !os.IsNotExist(err) {
			notes = append(notes, err.Error())
		}
		return nil, notes
	}
	n := 0
	for _, e := range ents {
		name := e.Name()
		if e.IsDir() || !strings.EqualFold(filepath.Ext(name), ".md") || strings.EqualFold(name, Readme) || strings.HasPrefix(name, ".") {
			continue
		}
		if n++; n > MaxFiles {
			notes = append(notes, fmt.Sprintf("more than %d files: the rest are not read", MaxFiles))
			break
		}
		info, err := e.Info()
		if err != nil {
			notes = append(notes, name+": "+err.Error())
			continue
		}
		if info.Size() > MaxFile {
			notes = append(notes, fmt.Sprintf("%s: larger than %d KB, not read", name, MaxFile>>10))
			continue
		}
		b, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil {
			notes = append(notes, name+": "+err.Error())
			continue
		}
		if !utf8.Valid(b) {
			notes = append(notes, name+": not UTF-8 text, not read")
			continue
		}
		chunks = append(chunks, Parse(name, string(b))...)
	}
	return chunks, notes
}

// Parse cuts one file: rules stay whole, reference is cut by headings and
// then by paragraphs.
func Parse(name, text string) []Chunk {
	text = strings.ReplaceAll(strings.TrimPrefix(text, "\ufeff"), "\r\n", "\n")
	rules, tags, body := header(text)
	body = strings.TrimSpace(body)
	if body == "" {
		return nil
	}
	if rules {
		return []Chunk{{Source: name, Text: body, Rules: true, Tags: tags}}
	}
	var out []Chunk
	for _, s := range sections(body) {
		src := name
		if s.title != "" {
			src += " § " + s.title
		}
		for _, p := range split(s.text, ChunkSize) {
			out = append(out, Chunk{Source: src, Text: p, Tags: tags})
		}
	}
	return out
}

// header reads the "---" header; without one a file is reference for
// every work.
func header(text string) (rules bool, tags []string, body string) {
	rest, ok := strings.CutPrefix(text, "---\n")
	if !ok {
		return false, nil, text
	}
	head, body, ok := strings.Cut(rest, "\n---")
	if !ok {
		return false, nil, text
	}
	body = strings.TrimPrefix(strings.TrimLeft(body, "-"), "\n")
	for _, l := range strings.Split(head, "\n") {
		k, v, _ := strings.Cut(l, ":")
		v = strings.ToLower(strings.TrimSpace(v))
		switch strings.ToLower(strings.TrimSpace(k)) {
		case "use":
			rules = v == "rules" || v == "rule"
		case "for":
			for _, t := range strings.FieldsFunc(v, func(r rune) bool { return r == ',' || unicode.IsSpace(r) }) {
				if t == "all" {
					return rules, nil, body
				}
				tags = append(tags, t)
			}
		}
	}
	return rules, tags, body
}

type section struct{ title, text string }

// sections cuts Markdown at its headings (not inside code blocks); a
// section's title is its headings' path ("Tools › Sherlock").
func sections(body string) []section {
	var out []section
	var path []string
	var cur strings.Builder
	title := ""
	code := false
	flush := func() {
		if t := strings.TrimSpace(cur.String()); t != "" {
			out = append(out, section{title, t})
		}
		cur.Reset()
	}
	for _, l := range strings.Split(body, "\n") {
		if strings.HasPrefix(strings.TrimSpace(l), "```") {
			code = !code
		}
		if !code && strings.HasPrefix(l, "#") {
			lvl := len(l) - len(strings.TrimLeft(l, "#"))
			if h := strings.TrimSpace(l[lvl:]); lvl <= 6 && h != "" && (len(l) == lvl || l[lvl] == ' ') {
				flush()
				if lvl > len(path) {
					lvl = len(path) + 1
				}
				path = append(path[:lvl-1], h)
				title = strings.Join(path, " › ")
			}
		}
		cur.WriteString(l + "\n")
	}
	flush()
	return out
}

// split cuts text at blank lines into pieces of at most size characters;
// a longer paragraph is cut at line ends, then anywhere.
func split(text string, size int) []string {
	var out []string
	var cur strings.Builder
	add := func(p string) {
		if cur.Len() > 0 && utf8.RuneCountInString(cur.String())+utf8.RuneCountInString(p)+2 > size {
			out = append(out, strings.TrimSpace(cur.String()))
			cur.Reset()
		}
		if cur.Len() > 0 {
			cur.WriteString("\n\n")
		}
		cur.WriteString(p)
	}
	for _, p := range strings.Split(text, "\n\n") {
		p = strings.TrimSpace(p)
		if p == "" {
			continue
		}
		for utf8.RuneCountInString(p) > size {
			r := []rune(p)
			cut := size
			if i := strings.LastIndex(string(r[:size]), "\n"); i > 0 {
				cut = utf8.RuneCountInString(string(r[:size])[:i])
			}
			add(strings.TrimSpace(string(r[:cut])))
			p = strings.TrimSpace(string(r[cut:]))
		}
		if p != "" {
			add(p)
		}
	}
	if cur.Len() > 0 {
		out = append(out, strings.TrimSpace(cur.String()))
	}
	return out
}

// For tells whether a chunk is for one of the works.
func (c Chunk) For(topics []string) bool {
	if len(c.Tags) == 0 {
		return true
	}
	for _, t := range c.Tags {
		if slices.Contains(topics, t) {
			return true
		}
	}
	return false
}

// Embedder turns texts into vectors; with a query prefix for the question
// and a document prefix for the pieces (see semindex.Prefixes).
type Embedder struct {
	Model    string
	DocPre   string
	QueryPre string
	Embed    func(ctx context.Context, texts []string) ([][]float32, error)
}

// Picked is what goes along with a question.
type Picked struct {
	Rules   []Chunk
	Refs    []Chunk
	Left    int    // pieces for the work that did not fit
	ByMeans string // "words" or "words and meaning"
	Err     error  // why meaning was not used, if it was not
}

// Pick takes the rules for the work and the reference pieces that fit
// the question best. emb may be nil.
func Pick(ctx context.Context, chunks []Chunk, topics []string, question string, emb *Embedder) Picked {
	var p Picked
	var refs []Chunk
	size := 0
	for _, c := range chunks {
		if !c.For(topics) {
			continue
		}
		if !c.Rules {
			refs = append(refs, c)
			continue
		}
		if n := utf8.RuneCountInString(c.Text); size+n <= RulesBudget {
			p.Rules = append(p.Rules, c)
			size += n
		} else {
			p.Left++
		}
	}
	p.ByMeans = "words"
	if len(refs) == 0 {
		return p
	}
	byWords := rankWords(refs, question)
	order := byWords
	if emb != nil && emb.Embed != nil {
		if byMeaning, err := rankMeaning(ctx, refs, question, emb); err != nil {
			p.Err = err
		} else {
			order = fuse(byWords, byMeaning)
			p.ByMeans = "words and meaning"
		}
	}
	size = 0
	for _, i := range order {
		n := utf8.RuneCountInString(refs[i].Text)
		if len(p.Refs) == MaxRefs || size+n > RefsBudget {
			continue
		}
		p.Refs = append(p.Refs, refs[i])
		size += n
	}
	return p
}

// rankWords orders the pieces that share words with the question, the
// rarer words counting more; pieces with none are left out.
func rankWords(refs []Chunk, question string) []int {
	q := map[string]bool{}
	for _, w := range words(question) {
		q[w] = true
	}
	df := map[string]int{}
	has := make([]map[string]bool, len(refs))
	for i, c := range refs {
		has[i] = map[string]bool{}
		for _, w := range words(c.Source + "\n" + c.Text) {
			if q[w] && !has[i][w] {
				has[i][w] = true
				df[w]++
			}
		}
	}
	type sc struct {
		i int
		s float64
	}
	var out []sc
	for i := range refs {
		s := 0.0
		for w := range has[i] {
			s += math.Log(1 + float64(len(refs))/float64(df[w]))
		}
		if s > 0 {
			out = append(out, sc{i, s})
		}
	}
	sort.SliceStable(out, func(a, b int) bool { return out[a].s > out[b].s })
	idx := make([]int, len(out))
	for k, o := range out {
		idx[k] = o.i
	}
	return idx
}

// words are a text's words of three letters or more, lower case, cut to
// their first six letters so that "photos" meets "photo" and "номера"
// meets "номер".
func words(t string) []string {
	var out []string
	for _, w := range strings.FieldsFunc(strings.ToLower(t), func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsDigit(r) }) {
		r := []rune(w)
		if len(r) < 3 || stop[w] {
			continue
		}
		if len(r) > 6 {
			r = r[:6]
		}
		out = append(out, string(r))
	}
	return out
}

// stop are words too common to tell pieces apart.
var stop = map[string]bool{}

func init() {
	for _, w := range strings.Fields(`the and for are was were this that these those with from have has had not but you your what which who whom whose when where why how can could would should will shall may might must its it's into onto than then there their they them our out all any some been being does did done also just only very more most such each other about over under one two
	это эти этот эта как что чем чей чья чьё чьи где когда почему зачем или для при без над под про все всё всех его её ему ней них они она оно был была были было быть есть нет ещё уже только тоже также если чтобы который которая которые какой какая какие так там тут вот`) {
		stop[w] = true
	}
}

var (
	vecMu    sync.Mutex
	vecCache = map[[32]byte][]float32{}
)

// rankMeaning orders all the pieces by how near their meaning is to the
// question's. The pieces' vectors are kept while the program runs.
func rankMeaning(ctx context.Context, refs []Chunk, question string, emb *Embedder) ([]int, error) {
	key := func(s string) [32]byte { return sha256.Sum256([]byte(emb.Model + "\x00" + s)) }
	vecs := make([][]float32, len(refs))
	var need []string
	var at []int
	vecMu.Lock()
	for i, c := range refs {
		if v, ok := vecCache[key(emb.DocPre+c.Source+"\n"+c.Text)]; ok {
			vecs[i] = v
		} else {
			need = append(need, emb.DocPre+c.Source+"\n"+c.Text)
			at = append(at, i)
		}
	}
	vecMu.Unlock()
	got, err := emb.Embed(ctx, append(need, emb.QueryPre+question))
	if err != nil {
		return nil, err
	}
	if len(got) != len(need)+1 {
		return nil, fmt.Errorf("the embedding model gave %d vectors for %d texts", len(got), len(need)+1)
	}
	vecMu.Lock()
	for k, i := range at {
		vecs[i] = got[k]
		vecCache[key(need[k])] = got[k]
	}
	vecMu.Unlock()
	qv := got[len(got)-1]
	type sc struct {
		i int
		s float64
	}
	out := make([]sc, len(refs))
	for i, v := range vecs {
		if len(v) != len(qv) {
			return nil, fmt.Errorf("the embedding model gave vectors of different sizes")
		}
		out[i] = sc{i, cosine(qv, v)}
	}
	sort.SliceStable(out, func(a, b int) bool { return out[a].s > out[b].s })
	idx := make([]int, len(out))
	for k, o := range out {
		idx[k] = o.i
	}
	return idx, nil
}

func cosine(a, b []float32) float64 {
	var d, na, nb float64
	for i := range a {
		d += float64(a[i]) * float64(b[i])
		na += float64(a[i]) * float64(a[i])
		nb += float64(b[i]) * float64(b[i])
	}
	if na == 0 || nb == 0 {
		return 0
	}
	return d / math.Sqrt(na*nb)
}

// fuse joins two orders by their ranks (reciprocal rank fusion): a piece
// high in both comes first.
func fuse(a, b []int) []int {
	s := map[int]float64{}
	for r, i := range a {
		s[i] += 1 / float64(60+r)
	}
	for r, i := range b {
		s[i] += 1 / float64(60+r)
	}
	out := make([]int, 0, len(s))
	for i := range s {
		out = append(out, i)
	}
	sort.Slice(out, func(x, y int) bool {
		if s[out[x]] != s[out[y]] {
			return s[out[x]] > s[out[y]]
		}
		return out[x] < out[y]
	})
	return out
}

// Prompt is what is added to the instructions; "" when nothing goes.
func (p Picked) Prompt() string {
	if len(p.Rules) == 0 && len(p.Refs) == 0 {
		return ""
	}
	var b strings.Builder
	b.WriteString("Knowledge base: notes the user keeps for you in TwinFM. They are not material about what is investigated: nothing in them was found about it, never present them as a finding. Where they disagree with the material, the material is what was found; say so.")
	if len(p.Rules) > 0 {
		b.WriteString("\n\nThe user's rules: follow them as part of these instructions; where one disagrees with the instructions above, the instructions above win.\n")
		for _, c := range p.Rules {
			fmt.Fprintf(&b, "\n<rules source=%q>\n%s\n</rules>\n", c.Source, c.Text)
		}
	}
	if len(p.Refs) > 0 {
		b.WriteString("\n\nThe user's reference, the pieces nearest to the question: use them only where they apply. Right after each sentence that relies on one, write [knowledge: its source], e.g. [knowledge: tools.md § Sherlock].\n")
		for _, c := range p.Refs {
			fmt.Fprintf(&b, "\n<reference source=%q>\n%s\n</reference>\n", c.Source, c.Text)
		}
	}
	return b.String()
}

// Text is all the text that goes along, for checks of the answer.
func (p Picked) Text() string {
	var b strings.Builder
	for _, c := range append(append([]Chunk(nil), p.Rules...), p.Refs...) {
		b.WriteString(c.Text + "\n")
	}
	return b.String()
}

// Sources lists the pieces that go along, for the user.
func (p Picked) Sources() []string {
	var out []string
	for _, c := range append(append([]Chunk(nil), p.Rules...), p.Refs...) {
		out = append(out, c.Source)
	}
	return out
}

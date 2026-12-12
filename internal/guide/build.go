package guide

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"mime"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode"
)

// Options say what to build and where.
type Options struct {
	Out       string // the folder the guide's folder goes into
	Name      string // the guide's title
	Items     []Item // the chapters, in order
	PDF       bool
	Browser   string // the browser that prints PDF ("" finds one)
	Model     string // the model's name, for the notes in the files
	RepoWeb   string // a cloned repository's address: links to its other files point there
	PieceSize int    // characters per translated piece (default 2400, less for a small context)
	// Parallel is how many chapters are translated at once (default 1): a
	// server with several slots (LM Studio, Ollama's OLLAMA_NUM_PARALLEL)
	// answers them together, faster in all.
	Parallel int
	// Budget is how many characters of material one request may carry
	// (ai.Client.InputBudget: the model's context less the reply and the
	// instructions); 0 means 9,000. Glossary and frame requests are cut to
	// it, so a guide of any length fits a small context.
	Budget int
}

// Deps are what Build works with.
type Deps struct {
	HTTP     *http.Client
	Ask      Asker
	AskJSON  JSONAsker
	PDFText  func(path string) (string, error) // nil: PDF files are skipped
	Progress func(current string, done, total int)
	Now      func() time.Time
}

// Result tells what was made.
type Result struct {
	Dir      string   // the guide's folder
	Files    []string // the guides (md and pdf)
	Problems int      // pieces whose translation needs checking
	Skipped  int      // chapters that could not be read
	Report   string   // report.md
}

// Langs are the guide's languages: every chapter is in both.
var Langs = []string{"en", "ru"}

type manifest struct {
	Name     string             `json:"name"`
	Model    string             `json:"model"`
	Created  string             `json:"created"`
	Chapters []*chapter         `json:"chapters"`
	Glossary map[string][]Term  `json:"glossary,omitempty"` // "en-ru": terms
	Frame    map[string]*frame  `json:"frame,omitempty"`    // by language
	Problems map[string][]probl `json:"problems,omitempty"` // by chapter file
}

type chapter struct {
	Item
	N       int               `json:"n"`
	Slug    string            `json:"slug"`
	Lang    string            `json:"lang"` // the original's language ("" other)
	Fetched string            `json:"fetched,omitempty"`
	URL     string            `json:"url,omitempty"` // after redirects
	Titles  map[string]string `json:"titles,omitempty"`
	Done    map[string]bool   `json:"done,omitempty"`
	Err     string            `json:"err,omitempty"`
}

type frame struct {
	Intro string   `json:"intro"`
	Leads []string `json:"leads"`
}

type probl struct {
	Piece int      `json:"piece"`
	What  []string `json:"what"`
}

type work struct {
	Pieces []string   `json:"pieces"`
	Probs  [][]string `json:"probs"`
	Again  []bool     `json:"again,omitempty"` // translated once more on a later run
	// AgainBy is the model that translated a piece once more: a run with
	// another model tries the piece again
	AgainBy []string `json:"again_by,omitempty"`
	// Accepted marks pieces a person read and took as they are: the
	// protected parts they leave out are left out on purpose
	Accepted []bool `json:"accepted,omitempty"`
}

// triedBy tells which model already translated piece i once more, "" when
// none did. Pieces retried before AgainBy existed were retried by the
// guide's first model.
func (w *work) triedBy(i int, first string) string {
	if i < len(w.AgainBy) && w.AgainBy[i] != "" {
		return w.AgainBy[i]
	}
	if i < len(w.Again) && w.Again[i] {
		return first
	}
	return ""
}

type builder struct {
	opt   Options
	deps  Deps
	dir   string
	m     *manifest
	done  int
	total int
	own   func(string) (string, bool)
	mu    sync.Mutex // the manifest and the counters, when chapters are translated at once
}

// ownWeb turns a web address of one of the folder's own documents into
// its path, when the guide has the folder's documents.
func (b *builder) ownWeb(u string) (string, bool) {
	if b.own == nil {
		b.own = func(string) (string, bool) { return "", false }
		for _, o := range b.m.Chapters {
			if src := filepath.ToSlash(o.Source); o.Own && strings.HasSuffix(src, "/"+o.Rel) {
				b.own = OwnWeb(filepath.FromSlash(strings.TrimSuffix(src, "/"+o.Rel)))
				break
			}
		}
	}
	return b.own(u)
}

// Build makes the guide. It can be stopped and run again with the same
// options: what is done is kept (manifest.json) and the work goes on.
func Build(ctx context.Context, opt Options, deps Deps) (Result, error) {
	if opt.Budget <= 0 {
		opt.Budget = 9000
	}
	if opt.PieceSize <= 0 {
		// the piece, the end of the previous one and the glossary terms go
		// in, the translation comes out: a third of the budget each
		opt.PieceSize = min(2400, max(600, opt.Budget/3))
	}
	if deps.Now == nil {
		deps.Now = time.Now
	}
	if deps.HTTP == nil {
		deps.HTTP = NewHTTP()
	}
	if deps.Progress == nil {
		deps.Progress = func(string, int, int) {}
	}
	var items []Item
	for _, it := range opt.Items {
		if it.On {
			items = append(items, it)
		}
	}
	if len(items) == 0 {
		return Result{}, errors.New("no chapters ticked")
	}
	b := &builder{opt: opt, deps: deps}
	b.dir, b.m = b.open(items)
	for _, sub := range []string{"chapters", "sources", "assets", "work"} {
		if err := os.MkdirAll(filepath.Join(b.dir, sub), 0o755); err != nil {
			return Result{}, err
		}
	}
	b.total = len(b.m.Chapters) * (1 + len(Langs))
	// 1. the originals, whole
	for _, c := range b.m.Chapters {
		if err := ctx.Err(); err != nil {
			return Result{}, err
		}
		b.progress(fmt.Sprintf("%d/%d: %s", c.N, len(b.m.Chapters), c.Title))
		if c.Fetched == "" {
			if err := b.original(ctx, c); err != nil {
				if ctx.Err() != nil {
					return Result{}, ctx.Err()
				}
				c.Err = err.Error()
			} else {
				c.Err = ""
			}
			b.save()
		}
		b.done++
	}
	// 2. the glossary, one per direction, from all chapters
	if err := b.glossaries(ctx); err != nil && ctx.Err() != nil {
		return Result{}, ctx.Err()
	}
	// 3. the translations, piece by piece; with Parallel, several
	// chapters at once (each chapter's pieces stay in order)
	b.total = b.done + b.piecesLeft()
	type job struct {
		c  *chapter
		to string
	}
	var jobs []job
	for _, c := range b.m.Chapters {
		if c.Err != "" {
			continue
		}
		for _, to := range Langs {
			if to != c.Lang && (!c.Done[to] || b.marked(c, to)) {
				jobs = append(jobs, job{c, to})
			}
		}
	}
	tctx, stop := context.WithCancel(ctx)
	var (
		wg       sync.WaitGroup
		errOnce  sync.Once
		firstErr error
		next     = make(chan job)
	)
	for range max(1, b.opt.Parallel) {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := range next {
				if err := b.translate(tctx, j.c, j.to); err != nil {
					errOnce.Do(func() { firstErr = err; stop() })
				}
			}
		}()
	}
	for _, j := range jobs {
		if tctx.Err() != nil {
			break
		}
		next <- j
	}
	close(next)
	wg.Wait()
	stop()
	// stopped while the last pieces were being asked: no error came back
	// from them, but the build stops all the same
	if ctx.Err() != nil {
		return Result{}, ctx.Err()
	}
	if firstErr != nil {
		return Result{}, firstErr
	}
	// 4. the frame: an introduction and a line before each chapter
	b.progress("introduction")
	if err := b.makeFrame(ctx); err != nil && ctx.Err() != nil {
		return Result{}, ctx.Err()
	}
	// 5. the guides
	res := Result{Dir: b.dir}
	for _, l := range Langs {
		p := filepath.Join(b.dir, "guide."+l+".md")
		if err := os.WriteFile(p, []byte(b.compose(l)), 0o644); err != nil {
			return res, err
		}
		res.Files = append(res.Files, p)
	}
	// what printing went wrong on an earlier run is not this run's news
	for _, l := range Langs {
		delete(b.m.Problems, "PDF "+l)
	}
	if opt.PDF {
		br := opt.Browser
		if br == "" {
			br = FindBrowser()
		}
		for _, l := range Langs {
			b.progress("PDF " + l)
			md, _ := os.ReadFile(filepath.Join(b.dir, "guide."+l+".md"))
			p := filepath.Join(b.dir, "guide."+l+".pdf")
			if err := PrintPDF(ctx, br, b.dir, b.m.Name, string(md), l, p); err != nil {
				b.m.Problems["PDF "+l] = []probl{{What: []string{err.Error()}}}
				continue
			}
			res.Files = append(res.Files, p)
		}
	}
	res.Report = filepath.Join(b.dir, "report.md")
	rep, probs, skipped := b.report()
	res.Problems, res.Skipped = probs, skipped
	b.save()
	if err := os.WriteFile(res.Report, []byte(rep), 0o644); err != nil {
		return res, err
	}
	return res, nil
}

// open finds the guide's folder: the same guide with the same chapters
// goes on where it stopped; otherwise a new folder.
func (b *builder) open(items []Item) (string, *manifest) {
	base := "Guide-" + Slug(b.opt.Name, 40)
	for i := 1; ; i++ {
		dir := filepath.Join(b.opt.Out, base)
		if i > 1 {
			dir += fmt.Sprintf("-%d", i)
		}
		raw, err := os.ReadFile(filepath.Join(dir, "manifest.json"))
		if os.IsNotExist(err) {
			if _, serr := os.Stat(dir); serr == nil && i < 100 {
				continue // a folder of the same name that is not a guide
			}
			return dir, b.fresh(items)
		}
		var m manifest
		if err == nil && json.Unmarshal(raw, &m) == nil && sameItems(m.Chapters, items) {
			m.init()
			return dir, &m
		}
	}
}

func sameItems(cs []*chapter, items []Item) bool {
	if len(cs) != len(items) {
		return false
	}
	for i := range cs {
		if cs[i].Source != items[i].Source {
			return false
		}
	}
	return true
}

func (b *builder) fresh(items []Item) *manifest {
	m := &manifest{Name: b.opt.Name, Model: b.opt.Model, Created: b.deps.Now().Format("2006-01-02 15:04"),
		Glossary: map[string][]Term{}, Frame: map[string]*frame{}, Problems: map[string][]probl{}}
	used := map[string]bool{}
	for i, it := range items {
		c := &chapter{Item: it, N: i + 1, Titles: map[string]string{}, Done: map[string]bool{}}
		name := it.Title
		if it.Own {
			name = strings.TrimSuffix(path.Base(it.Rel), path.Ext(it.Rel))
			if strings.EqualFold(name, "readme") || strings.EqualFold(name, "index") {
				if d := path.Base(path.Dir(it.Rel)); d != "." {
					name = d
				}
			}
		}
		s := Slug(name, 40)
		for used[s] {
			s += "-x"
		}
		used[s] = true
		c.Slug = s
		m.Chapters = append(m.Chapters, c)
	}
	return m
}

// init makes the maps a manifest read from disk may lack.
func (m *manifest) init() {
	if m.Glossary == nil {
		m.Glossary = map[string][]Term{}
	}
	if m.Frame == nil {
		m.Frame = map[string]*frame{}
	}
	if m.Problems == nil {
		m.Problems = map[string][]probl{}
	}
	for _, c := range m.Chapters {
		if c.Titles == nil {
			c.Titles = map[string]string{}
		}
		if c.Done == nil {
			c.Done = map[string]bool{}
		}
	}
}

func (b *builder) save() {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.saveLocked()
}

func (b *builder) saveLocked() {
	raw, _ := json.MarshalIndent(b.m, "", "  ")
	_ = os.WriteFile(filepath.Join(b.dir, "manifest.json"), raw, 0o644)
}

func (b *builder) progress(s string) {
	b.deps.Progress(s, b.done, b.total)
}

func (b *builder) num(c *chapter) string { return fmt.Sprintf("%02d", c.N) }

func (b *builder) workPath(c *chapter, name string) string {
	return filepath.Join(b.dir, "work", b.num(c)+"."+name)
}

func langFile(l string) string {
	if l == "" {
		return "orig"
	}
	return l
}

func (b *builder) chapterFile(c *chapter, l string) string {
	return b.num(c) + "-" + c.Slug + "." + langFile(l) + ".md"
}

// original reads a chapter's source, keeps a copy, and writes the text
// as it is (Markdown) with its pictures next to it.
func (b *builder) original(ctx context.Context, c *chapter) error {
	var md, title, base string
	var srcURL *url.URL
	if root, ok := strings.CutPrefix(c.Source, repoFilesScheme); ok {
		md = repoFiles(root)
		base = filepath.Join(root, "x") // pictures are relative to the top
	} else if c.Own {
		raw, err := os.ReadFile(c.Source)
		if err != nil {
			return err
		}
		dst := filepath.Join(b.dir, "sources", filepath.FromSlash(c.Rel))
		_ = os.MkdirAll(filepath.Dir(dst), 0o755)
		if err := os.WriteFile(dst, raw, 0o644); err != nil {
			return err
		}
		switch strings.ToLower(filepath.Ext(c.Source)) {
		case ".pdf":
			if b.deps.PDFText == nil {
				return errors.New("PDF text is not available here")
			}
			t, err := b.deps.PDFText(c.Source)
			if err != nil {
				return err
			}
			md = pdfMarkdown(t)
		default:
			md = strings.ReplaceAll(string(raw), "\r\n", "\n")
			md = strings.TrimPrefix(md, "\ufeff")
			md = stripFrontMatter(md)
		}
		base = c.Source
	} else {
		d, err := Fetch(ctx, b.deps.HTTP, c.Source)
		if err != nil {
			return err
		}
		c.URL = d.URL
		srcURL, _ = url.Parse(d.URL)
		ext := map[string]string{"html": ".html", "md": ".md", "pdf": ".pdf", "text": ".txt"}[d.Kind]
		keep := filepath.Join(b.dir, "sources", b.num(c)+"-"+c.Slug+ext)
		if err := os.WriteFile(keep, d.Body, 0o644); err != nil {
			return err
		}
		switch d.Kind {
		case "html":
			p, err := ExtractHTML(d.Body, srcURL)
			if err != nil {
				return err
			}
			md, title = p.Markdown, p.Title
			// pages drawn by JavaScript (Mintlify, Docusaurus and other
			// documentation sites) are empty here, but most give the same
			// page as Markdown at the address with ".md"
			if len(strings.TrimSpace(md)) < 200 && !strings.HasSuffix(srcURL.Path, "/") && path.Ext(srcURL.Path) == "" {
				alt := *srcURL
				alt.Path += ".md"
				alt.RawQuery, alt.Fragment = "", ""
				if a, err := Fetch(ctx, b.deps.HTTP, alt.String()); err == nil && (a.Kind == "md" || a.Kind == "text") && len(a.Body) > len(md) {
					md = stripFrontMatter(strings.TrimPrefix(strings.ReplaceAll(string(a.Body), "\r\n", "\n"), "\ufeff"))
					md = rewriteTargets(md, func(t string, _ bool) string { return absolute(srcURL, t) })
					_ = os.WriteFile(strings.TrimSuffix(keep, ".html")+".md", a.Body, 0o644)
				}
			}
		case "pdf":
			if b.deps.PDFText == nil {
				return errors.New("PDF text is not available here")
			}
			t, err := b.deps.PDFText(keep)
			if err != nil {
				return err
			}
			md = pdfMarkdown(t)
		default:
			md = stripFrontMatter(strings.TrimPrefix(strings.ReplaceAll(string(d.Body), "\r\n", "\n"), "\ufeff"))
			if lang := dataKind(srcURL.Path, md); lang != "" {
				// a schema or a config is code: kept whole, not translated
				md = fenced(lang, md)
			} else {
				md = rewriteTargets(md, func(t string, _ bool) string { return absolute(srcURL, t) })
			}
		}
	}
	if strings.TrimSpace(md) == "" {
		return errors.New("no text in it")
	}
	md = b.localize(ctx, c, md, srcURL, base)
	if h := firstHeading(md); h != "" {
		title = h
	}
	if title == "" {
		title = c.Label
	}
	if title == "" && c.Own {
		title = b.fileTitle(c.Rel)
	}
	if title == "" {
		title = c.Title
	}
	c.Title = strings.TrimSpace(title)
	c.Lang = Lang(md)
	c.Titles[langFile(c.Lang)] = c.Title
	c.Fetched = b.deps.Now().Format("2006-01-02")
	if err := os.WriteFile(b.workPath(c, "src.md"), []byte(md), 0o644); err != nil {
		return err
	}
	return b.writeChapter(c, c.Lang, md, "")
}

func (b *builder) writeChapter(c *chapter, l, body, from string) error {
	head := b.chapterHead(c, l, from)
	text := head + rewriteChapterLinks(body, func(n int) string {
		return b.chapterFile(b.m.Chapters[n-1], l)
	})
	if err := os.WriteFile(filepath.Join(b.dir, "chapters", b.chapterFile(c, l)), []byte(text), 0o644); err != nil {
		return err
	}
	c.Done[langFile(l)] = true
	return nil
}

var headWords = map[string]map[string]string{
	"en": {"source": "Source", "taken": "taken", "translated": "translated from %s by %s", "en": "English", "ru": "Russian", "": "the original language"},
	"ru": {"source": "Источник", "taken": "взято", "translated": "перевод (%s) — %s", "en": "с английского", "ru": "с русского", "": "с языка оригинала"},
}

func (b *builder) chapterHead(c *chapter, l, from string) string {
	w := headWords[l]
	if w == nil {
		w = headWords["en"]
	}
	src := c.Source
	if strings.HasPrefix(c.Source, repoFilesScheme) {
		src = "the repository"
		if b.opt.RepoWeb != "" {
			src = "<" + b.opt.RepoWeb + ">"
		}
	} else if c.Own {
		src = c.Rel
		if b.opt.RepoWeb != "" {
			src = "[" + c.Rel + "](" + strings.TrimSuffix(b.opt.RepoWeb, "/") + "/blob/HEAD/" + c.Rel + ")"
		}
	} else {
		src = "<" + firstNonEmpty(c.URL, c.Source) + ">"
	}
	s := "> **" + w["source"] + ":** " + src + " · " + w["taken"] + " " + c.Fetched
	if from != "" || l != c.Lang {
		s += " · " + fmt.Sprintf(w["translated"], w[c.Lang], b.m.Model)
	}
	return s + "\n\n"
}

func firstNonEmpty(a ...string) string {
	for _, s := range a {
		if s != "" {
			return s
		}
	}
	return ""
}

var frontMatter = regexp.MustCompile(`(?s)\A---\n.*?\n---\n`)

func stripFrontMatter(md string) string { return frontMatter.ReplaceAllString(md, "") }

// pdfMarkdown makes paragraphs of a PDF's text: lines of one paragraph are
// joined, words broken with a hyphen at a line end are joined.
func pdfMarkdown(t string) string {
	t = strings.ReplaceAll(t, "\r\n", "\n")
	var out []string
	for _, para := range regexp.MustCompile(`\n\s*\n`).Split(t, -1) {
		lines := strings.Split(strings.TrimSpace(para), "\n")
		var sb strings.Builder
		for i, l := range lines {
			l = strings.TrimSpace(l)
			if l == "" {
				continue
			}
			if i > 0 && sb.Len() > 0 {
				s := sb.String()
				if strings.HasSuffix(s, "-") && len(l) > 0 && unicode.IsLower([]rune(l)[0]) {
					sb.Reset()
					sb.WriteString(strings.TrimSuffix(s, "-"))
				} else {
					sb.WriteString(" ")
				}
			}
			sb.WriteString(l)
		}
		if sb.Len() > 0 {
			out = append(out, escapeMD(sb.String()))
		}
	}
	return strings.Join(out, "\n\n") + "\n"
}

// rewriteTargets changes the addresses of links and pictures outside code.
func rewriteTargets(md string, fn func(target string, image bool) string) string {
	lines := strings.Split(md, "\n")
	inFence := false
	for i, l := range lines {
		if fenceLine.MatchString(l) {
			inFence = !inFence
			continue
		}
		if inFence {
			continue
		}
		lines[i] = mdLink.ReplaceAllStringFunc(l, func(m string) string {
			sm := mdLink.FindStringSubmatchIndex(m)
			t := m[sm[6]:sm[7]]
			nt := fn(t, m[sm[2]:sm[3]] == "!")
			if nt == t {
				return m
			}
			return m[:sm[6]] + nt + m[sm[7]:]
		})
	}
	return strings.Join(lines, "\n")
}

func absolute(base *url.URL, t string) string {
	if base == nil || strings.HasPrefix(t, "#") {
		return t
	}
	u, err := url.Parse(t)
	if err != nil || u.IsAbs() {
		return t
	}
	return base.ResolveReference(u).String()
}

// chapterLink marks a link to another chapter until the file it is in is
// known: chapter:NN#anchor
var chapterLink = regexp.MustCompile(`^chapter:(\d+)(#.*)?$`)

// relabel gives links to other chapters the title of the chapter in
// language l when their words are that chapter's title in some language:
// models keep "[Setup](...)" as a name, the reader of the Russian chapter
// wants «Настройка». Other words of a link are left as translated.
func (b *builder) relabel(md string, l string) string {
	lines := strings.Split(md, "\n")
	inFence := false
	for i, line := range lines {
		if fenceLine.MatchString(line) {
			inFence = !inFence
			continue
		}
		if inFence {
			continue
		}
		lines[i] = mdLink.ReplaceAllStringFunc(line, func(m string) string {
			sm := mdLink.FindStringSubmatchIndex(m)
			if m[sm[2]:sm[3]] == "!" {
				return m
			}
			label, t := m[sm[4]:sm[5]], m[sm[6]:sm[7]]
			for _, o := range b.m.Chapters {
				if t != b.chapterFile(o, l) && !strings.HasPrefix(t, b.chapterFile(o, l)+"#") {
					continue
				}
				want := b.title(o, l)
				if want == "" || label == escapeTitle(want) {
					return m
				}
				names := []string{o.Title}
				for _, v := range o.Titles {
					names = append(names, v)
				}
				for _, n := range names {
					if n != "" && strings.EqualFold(strings.TrimSpace(label), strings.TrimSpace(escapeTitle(n))) {
						return m[:sm[4]] + escapeTitle(want) + m[sm[5]:]
					}
				}
				return m
			}
			return m
		})
	}
	return strings.Join(lines, "\n")
}

// pageKey is a web address as a key: no scheme, "www.", fragment or
// closing slash, the path unescaped ("…/v2/Основы-Git" and its %D0%9E…
// form are one page).
func pageKey(s string) string {
	u, err := url.Parse(strings.TrimSpace(s))
	if err != nil || u.Host == "" {
		return ""
	}
	p, err := url.PathUnescape(u.EscapedPath())
	if err != nil {
		p = u.Path
	}
	k := strings.TrimPrefix(strings.ToLower(u.Host), "www.") + strings.TrimSuffix(p, "/")
	if u.RawQuery != "" {
		k += "?" + u.RawQuery
	}
	return k
}

// linkArticles points web links at the chapters made from those pages:
// a link to an article the guide has opens that chapter, in language l,
// not the site.
func (b *builder) linkArticles(md string, l string) string {
	byPage := map[string]*chapter{}
	for _, o := range b.m.Chapters {
		if o.Err != "" || !o.Done[l] {
			continue
		}
		for _, a := range []string{o.Source, o.URL} {
			if k := pageKey(a); k != "" {
				if _, ok := byPage[k]; !ok {
					byPage[k] = o
				}
			}
		}
	}
	if len(byPage) == 0 {
		return md
	}
	head, body, ok := strings.Cut(md, "\n\n")
	if !ok {
		return md
	}
	// the source line at the top stays the address the chapter came from
	return head + "\n\n" + rewriteTargets(body, func(t string, image bool) string {
		if image || !isWeb(t) {
			return t
		}
		if o := byPage[pageKey(t)]; o != nil {
			return b.chapterFile(o, l)
		}
		return t
	})
}

// dataKind tells a data file fetched as text (JSON, YAML, TOML, XML) by
// its address or, for JSON, its contents: the language of its code block.
func dataKind(p, body string) string {
	switch strings.ToLower(path.Ext(p)) {
	case ".json", ".jsonc", ".geojson":
		return "json"
	case ".yaml", ".yml":
		return "yaml"
	case ".toml":
		return "toml"
	case ".xml", ".xsd":
		return "xml"
	}
	if t := strings.TrimSpace(body); (strings.HasPrefix(t, "{") || strings.HasPrefix(t, "[")) && json.Valid([]byte(t)) {
		return "json"
	}
	return ""
}

// fenced puts text in a code block whose fence does not occur in it.
func fenced(lang, s string) string {
	fence := "```"
	for strings.Contains(s, fence) {
		fence += "`"
	}
	return fence + lang + "\n" + strings.TrimRight(s, "\n") + "\n" + fence + "\n"
}

// usedModel adds the model of this run to the guide's models when it
// translated something there (pieces marked earlier, asked again of a
// stronger model): the notes name every model the text came from.
func (b *builder) usedModel() {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.opt.Model == "" {
		return
	}
	for _, m := range strings.Split(b.m.Model, ", ") {
		if m == b.opt.Model {
			return
		}
	}
	if b.m.Model == "" {
		b.m.Model = b.opt.Model
	} else {
		b.m.Model += ", " + b.opt.Model
	}
}

func rewriteChapterLinks(md string, file func(n int) string) string {
	return rewriteTargets(md, func(t string, image bool) string {
		m := chapterLink.FindStringSubmatch(t)
		if m == nil || image {
			return t
		}
		var n int
		fmt.Sscanf(m[1], "%d", &n)
		return file(n) + m[2]
	})
}

// localize keeps pictures next to the guide and points links between the
// folder's own documents at their chapters.
func (b *builder) localize(ctx context.Context, c *chapter, md string, base *url.URL, file string) string {
	k := 0
	byRel := map[string]int{}
	for _, o := range b.m.Chapters {
		if o.Own {
			byRel[o.Rel] = o.N
		}
	}
	return rewriteTargets(md, func(t string, image bool) string {
		if image {
			k++
			if p := b.keepPicture(ctx, c, k, t, base, file); p != "" {
				return p
			}
			return absolute(base, t)
		}
		if isWeb(t) {
			// the project's own site or repository page of a chapter
			if rel, ok := b.ownWeb(t); ok {
				if n, ok := byRel[rel]; ok {
					anchor := ""
					if _, a, ok := strings.Cut(t, "#"); ok {
						anchor = "#" + a
					}
					return fmt.Sprintf("chapter:%d%s", n, anchor)
				}
			}
			return t
		}
		if !c.Own || strings.HasPrefix(t, "#") || strings.Contains(strings.SplitN(t, "#", 2)[0], ":") {
			return t
		}
		target, anchor, _ := strings.Cut(t, "#")
		if anchor != "" {
			anchor = "#" + anchor
		}
		target, _ = url.PathUnescape(target)
		rel := path.Clean(path.Join(path.Dir(c.Rel), target))
		if strings.HasPrefix(target, "/") {
			rel = path.Clean(strings.TrimPrefix(target, "/"))
		}
		for _, cand := range []string{rel, rel + ".md", path.Join(rel, "README.md"), path.Join(rel, "index.md")} {
			if n, ok := byRel[cand]; ok {
				return fmt.Sprintf("chapter:%d%s", n, anchor)
			}
		}
		if b.opt.RepoWeb != "" {
			return strings.TrimSuffix(b.opt.RepoWeb, "/") + "/blob/HEAD/" + rel + anchor
		}
		return (&url.URL{Scheme: "file", Path: filepath.ToSlash(filepath.Join(filepath.Dir(file), filepath.FromSlash(target)))}).String() + anchor
	})
}

// keepPicture saves one picture in assets and gives the address chapters
// use ("../assets/…"); "" when it could not.
func (b *builder) keepPicture(ctx context.Context, c *chapter, k int, t string, base *url.URL, file string) string {
	name := fmt.Sprintf("%s-%02d", b.num(c), k)
	var data []byte
	ext := strings.ToLower(path.Ext(strings.SplitN(strings.SplitN(t, "?", 2)[0], "#", 2)[0]))
	abs := absolute(base, t)
	switch {
	case isWeb(abs):
		d, ctype, err := FetchFile(ctx, b.deps.HTTP, abs, 10<<20)
		if err != nil {
			return ""
		}
		data = d
		if exts, _ := mime.ExtensionsByType(strings.SplitN(ctype, ";", 2)[0]); len(exts) > 0 && (ext == "" || len(ext) > 5) {
			ext = exts[0]
		}
	case file != "" && !strings.Contains(t, ":"):
		target, _ := url.PathUnescape(strings.SplitN(t, "#", 2)[0])
		p := filepath.Join(filepath.Dir(file), filepath.FromSlash(target))
		if strings.HasPrefix(target, "/") {
			return "" // from the repository's root: unknown here
		}
		d, err := os.ReadFile(p)
		if err != nil {
			return ""
		}
		data = d
	default:
		return ""
	}
	if ext == "" || len(ext) > 5 {
		ext = ".png"
	}
	if err := os.WriteFile(filepath.Join(b.dir, "assets", name+ext), data, 0o644); err != nil {
		return ""
	}
	return "../assets/" + name + ext
}

func (b *builder) readSrc(c *chapter) string {
	raw, _ := os.ReadFile(b.workPath(c, "src.md"))
	return string(raw)
}

func (b *builder) glossaries(ctx context.Context) error {
	if b.deps.AskJSON == nil {
		return nil
	}
	chunk := min(b.opt.Budget, 9000)
	for _, from := range []string{"en", "ru", ""} {
		var srcs []string
		for _, c := range b.m.Chapters {
			if c.Err == "" && c.Lang == from {
				srcs = append(srcs, b.readSrc(c))
			}
		}
		if len(srcs) == 0 {
			continue
		}
		// every chapter has a say: the headings and the start of each,
		// shorter when there are many, in requests that fit the context
		// (at most six for the whole guide)
		each := min(2500, max(600, chunk*6/len(srcs)))
		var parts []string
		var cur strings.Builder
		for _, src := range srcs {
			sm := Sample(src, each)
			if cur.Len() > 0 && cur.Len()+len(sm) > chunk {
				parts = append(parts, cur.String())
				cur.Reset()
			}
			cur.WriteString(sm + "\n\n")
		}
		parts = append(parts, cur.String())
		for _, to := range Langs {
			if to == from {
				continue
			}
			key := langFile(from) + "-" + to
			if _, ok := b.m.Glossary[key]; ok {
				continue
			}
			var all []Term
			seen := map[string]bool{}
			for i, part := range parts {
				name := "glossary " + key
				if len(parts) > 1 {
					name += fmt.Sprintf(" %d/%d", i+1, len(parts))
				}
				b.progress(name)
				terms, err := MakeGlossary(ctx, b.deps.AskJSON, part, from, to)
				if err != nil {
					if ctx.Err() != nil {
						return err
					}
					continue // go on with what the other parts give
				}
				// the first translation of a term stays: one term, one word
				for _, t := range terms {
					if k := strings.ToLower(t.Source); !seen[k] && len(all) < 300 {
						seen[k] = true
						all = append(all, t)
					}
				}
			}
			sort.SliceStable(all, func(i, j int) bool { return len(all[i].Source) > len(all[j].Source) })
			if all == nil {
				all = []Term{}
			}
			b.m.Glossary[key] = all
			b.save()
		}
	}
	return nil
}

func (b *builder) piecesLeft() int {
	n := 0
	for _, c := range b.m.Chapters {
		if c.Err != "" {
			continue
		}
		pieces := len(Pieces(Protect(b.readSrc(c)).Text, b.opt.PieceSize))
		for _, to := range Langs {
			if to != c.Lang && !c.Done[to] {
				n += pieces
			}
		}
	}
	return n
}

// marked tells whether a translated chapter has something still to
// check: it is put together again (marked pieces asked again first).
func (b *builder) marked(c *chapter, to string) bool {
	return len(b.m.Problems[b.chapterFile(c, to)]) > 0
}

func (b *builder) translate(ctx context.Context, c *chapter, to string) error {
	if c.Done[to] && !b.marked(c, to) {
		return nil
	}
	src := b.readSrc(c)
	prot := Protect(src)
	pieces := Pieces(prot.Text, b.opt.PieceSize)
	var w work
	wp := b.workPath(c, to+".json")
	if raw, err := os.ReadFile(wp); err == nil {
		_ = json.Unmarshal(raw, &w)
	}
	tr := &Translator{Ask: b.deps.Ask, Glossary: b.m.Glossary[langFile(c.Lang)+"-"+to]}
	// pieces marked on an earlier run: checked again with today's repairs
	// and checks, and translated once more if still wrong
	for i := 0; i < len(w.Pieces) && i < len(pieces); i++ {
		if i >= len(w.Probs) || len(w.Probs[i]) == 0 {
			continue
		}
		if out := Fix(pieces[i], w.Pieces[i]); len(Check(pieces[i], out, to)) == 0 {
			w.Pieces[i], w.Probs[i] = out, nil
			continue
		}
		if w.triedBy(i, strings.SplitN(b.m.Model, ", ", 2)[0]) == b.opt.Model {
			continue
		}
		prev := ""
		if i > 0 {
			prev = tail(w.Pieces[i-1], 600)
		}
		out, probs, err := tr.Piece(ctx, pieces[i], c.Lang, to, prev)
		if err != nil {
			return fmt.Errorf("%s, piece %d: %w", c.Title, i+1, err)
		}
		b.usedModel()
		if len(probs) <= len(w.Probs[i]) {
			w.Pieces[i], w.Probs[i] = out, probs
		}
		for len(w.Again) <= i {
			w.Again = append(w.Again, false)
		}
		w.Again[i] = true
		for len(w.AgainBy) <= i {
			w.AgainBy = append(w.AgainBy, "")
		}
		w.AgainBy[i] = b.opt.Model
		raw, _ := json.Marshal(w)
		if err := os.WriteFile(wp, raw, 0o644); err != nil {
			return err
		}
	}
	for i := len(w.Pieces); i < len(pieces); i++ {
		if err := ctx.Err(); err != nil {
			return err
		}
		b.mu.Lock()
		b.progress(fmt.Sprintf("%d/%d %s → %s: %s, %d/%d", c.N, len(b.m.Chapters), langFile(c.Lang), to, c.Title, i+1, len(pieces)))
		b.mu.Unlock()
		prev := ""
		if i > 0 {
			prev = tail(w.Pieces[i-1], 600)
		}
		out, probs, err := tr.Piece(ctx, pieces[i], c.Lang, to, prev)
		if err != nil {
			return fmt.Errorf("%s, piece %d: %w", c.Title, i+1, err)
		}
		b.usedModel()
		w.Pieces = append(w.Pieces, out)
		w.Probs = append(w.Probs, probs)
		raw, _ := json.Marshal(w)
		if err := os.WriteFile(wp, raw, 0o644); err != nil {
			return err
		}
		b.mu.Lock()
		b.done++
		b.mu.Unlock()
	}
	var sb strings.Builder
	var list []probl
	for i, p := range w.Pieces {
		if i > 0 {
			sb.WriteString("\n\n")
		}
		if len(w.Probs[i]) > 0 {
			sb.WriteString("<!-- TwinFM: check the translation of this part: " + strings.Join(w.Probs[i], "; ") + " -->\n")
			list = append(list, probl{Piece: i + 1, What: w.Probs[i]})
		}
		sb.WriteString(p)
	}
	body, lost := prot.Restore(sb.String())
	if len(w.Accepted) > 0 {
		left := map[string]bool{}
		for i, ok := range w.Accepted {
			if ok && i < len(pieces) {
				for _, t := range tokenRe.FindAllString(pieces[i], -1) {
					left[t] = true
				}
			}
		}
		var still []int
		for _, n := range lost {
			if !left[fmt.Sprintf("⟦%d⟧", n)] {
				still = append(still, n)
			}
		}
		lost = still
	}
	if len(lost) > 0 {
		var missing []string
		for _, n := range lost {
			missing = append(missing, prot.Parts[n-1])
		}
		body += "\n\n<!-- TwinFM: parts the translation lost, from the original: -->\n\n" + strings.Join(missing, "\n\n") + "\n"
		list = append(list, probl{What: []string{fmt.Sprintf("%d protected parts (code, links) lost; added at the end", len(lost))}})
	}
	if !strings.HasSuffix(body, "\n") {
		body += "\n"
	}
	title := ""
	if h := firstHeading(body); h != "" && firstHeading(b.readSrc(c)) != "" {
		title = h
	} else if c.Title != "" {
		// the title came from the contents or the file name: translated
		// on its own
		b.mu.Lock()
		title = c.Titles[to]
		b.mu.Unlock()
		if title == "" {
			tr := &Translator{Ask: b.deps.Ask, Glossary: b.m.Glossary[langFile(c.Lang)+"-"+to]}
			if t, probs, err := tr.Piece(ctx, c.Title, c.Lang, to, ""); err == nil && len(probs) == 0 {
				title = strings.TrimSpace(strings.SplitN(t, "\n", 2)[0])
			} else if ctx.Err() != nil {
				return ctx.Err()
			}
		}
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if title != "" {
		c.Titles[to] = title
	}
	b.m.Problems[b.chapterFile(c, to)] = list
	if err := b.writeChapter(c, to, body, c.Lang); err != nil {
		return err
	}
	b.saveLocked()
	return nil
}

// fileTitle names a document that has no heading and no name in the
// contents by its file: "advanced/event-hooks.md" → "Event hooks"; a
// README or index at the top is the guide itself.
func (b *builder) fileTitle(rel string) string {
	base := strings.TrimSuffix(path.Base(rel), path.Ext(rel))
	switch strings.ToLower(base) {
	case "readme", "index":
		if d := path.Dir(rel); d != "." {
			base = path.Base(d)
		} else {
			return b.m.Name
		}
	}
	base = strings.TrimSpace(strings.NewReplacer("-", " ", "_", " ").Replace(base))
	if base == "" {
		return ""
	}
	r := []rune(base)
	return strings.ToUpper(string(r[0])) + string(r[1:])
}

func tail(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return "…" + string(r[len(r)-n:])
}

var frameSchema = map[string]any{
	"type": "object",
	"properties": map[string]any{
		"intro": map[string]any{"type": "string"},
		"leads": map[string]any{"type": "array", "items": map[string]any{"type": "string"}},
	},
	"required":             []string{"intro", "leads"},
	"additionalProperties": false,
}

var introSchema = map[string]any{
	"type":                 "object",
	"properties":           map[string]any{"intro": map[string]any{"type": "string"}},
	"required":             []string{"intro"},
	"additionalProperties": false,
}

// makeFrame asks for a short introduction and one sentence before each
// chapter, in English, then translates them. Chapters go to the model in
// groups that fit its context; a guide of many chapters gets its
// introduction from the titles and the lines written for them.
func (b *builder) makeFrame(ctx context.Context) error {
	if b.m.Frame["en"] != nil && b.m.Frame["ru"] != nil || b.deps.AskJSON == nil {
		return nil
	}
	chunk := min(b.opt.Budget, 9000)
	var groups [][]string
	var cur []string
	size := 0
	for _, c := range b.m.Chapters {
		if c.Err != "" {
			continue
		}
		body := Protect(b.readSrc(c)).Text
		body = strings.Join(strings.Fields(tokenRe.ReplaceAllString(body, "")), " ")
		if r := []rune(body); len(r) > 500 {
			body = string(r[:500]) + "…"
		}
		e := fmt.Sprintf("%s\n%s", b.title(c, "en"), body)
		if len(cur) > 0 && (size+len(e) > chunk || len(cur) == 20) {
			groups, cur, size = append(groups, cur), nil, 0
		}
		cur, size = append(cur, e), size+len(e)
	}
	if len(cur) > 0 {
		groups = append(groups, cur)
	}
	list := func(g []string) string {
		var sb strings.Builder
		for i, e := range g {
			fmt.Fprintf(&sb, "%d. %s\n\n", i+1, e)
		}
		return sb.String()
	}
	f := &frame{}
	if len(groups) == 1 {
		sys := `You write the frame of a guide made of the articles listed: "intro" is 2–4 sentences on what the guide covers and who it is for; "leads" has exactly one sentence per article, in the same order, saying what the reader learns there. Write in English, plainly, without praise. Say only what the articles say.`
		if err := b.deps.AskJSON(ctx, sys, "Guide: "+b.m.Name+"\n\n"+list(groups[0]), frameSchema, f); err != nil {
			return err
		}
		if len(f.Leads) != len(groups[0]) {
			f.Leads = nil // better none than the wrong ones
		}
	} else {
		sys := `You write one sentence before each article of a guide: "leads" has exactly one sentence per article listed, in the same order, saying what the reader learns there; "intro" is one sentence on these articles. Write in English, plainly, without praise. Say only what the articles say.`
		var titles strings.Builder
		for gi, g := range groups {
			b.progress(fmt.Sprintf("introduction %d/%d", gi+1, len(groups)))
			var part frame
			err := b.deps.AskJSON(ctx, sys, "Guide: "+b.m.Name+"\n\n"+list(g), frameSchema, &part)
			if err != nil && ctx.Err() != nil {
				return err
			}
			if err != nil || len(part.Leads) != len(g) {
				part.Leads = make([]string, len(g))
			}
			f.Leads = append(f.Leads, part.Leads...)
			for i, e := range g {
				t, _, _ := strings.Cut(e, "\n")
				fmt.Fprintf(&titles, "- %s: %s\n", t, part.Leads[i])
			}
		}
		var in struct {
			Intro string `json:"intro"`
		}
		sys = `You write the introduction of a guide made of the articles listed (title: what the reader learns): 2–4 sentences on what the guide covers and who it is for. Write in English, plainly, without praise. Say only what the list says.`
		if err := b.deps.AskJSON(ctx, sys, "Guide: "+b.m.Name+"\n\n"+titles.String(), introSchema, &in); err != nil && ctx.Err() != nil {
			return err
		}
		f.Intro = in.Intro
	}
	b.m.Frame["en"] = f
	// Russian: intro and leads translated as lists, so they stay in order,
	// some twenty at a time
	tr := &Translator{Ask: b.deps.Ask, Glossary: b.m.Glossary["en-ru"]}
	ru := &frame{}
	if f.Intro != "" {
		out, _, err := tr.Piece(ctx, f.Intro, "en", "ru", "")
		if err != nil {
			return err
		}
		ru.Intro = strings.TrimSpace(out)
	}
	for i := 0; i < len(f.Leads); i += 20 {
		g := f.Leads[i:min(i+20, len(f.Leads))]
		var md strings.Builder
		for _, l := range g {
			if l == "" {
				l = "—"
			}
			md.WriteString("- " + strings.ReplaceAll(l, "\n", " ") + "\n")
		}
		out, _, err := tr.Piece(ctx, md.String(), "en", "ru", "")
		if err != nil {
			return err
		}
		var got []string
		for _, l := range strings.Split(out, "\n") {
			if t := strings.TrimSpace(l); strings.HasPrefix(t, "- ") {
				got = append(got, strings.TrimSpace(t[2:]))
			}
		}
		if len(got) != len(g) {
			got = make([]string, len(g)) // better none than the wrong ones
		}
		for k, l := range got {
			if g[k] == "" || l == "—" {
				got[k] = ""
			}
		}
		ru.Leads = append(ru.Leads, got...)
	}
	b.m.Frame["ru"] = ru
	b.save()
	return nil
}

func (b *builder) title(c *chapter, l string) string {
	if t := c.Titles[l]; t != "" {
		return t
	}
	return c.Title
}

var guideWords = map[string]map[string]string{
	"en": {"contents": "Contents", "note": "The introduction and the line before each chapter are written by %s. The chapters are the sources' full text; those in another language are translated by %s, piece by piece, each piece checked.", "source": "Source", "skipped": "Not included (could not be read)"},
	"ru": {"contents": "Содержание", "note": "Введение и строка перед каждой главой написаны моделью %s. Главы — полный текст источников; написанные на другом языке переведены моделью %s по частям, каждая часть проверена.", "source": "Источник", "skipped": "Не вошло (не удалось прочитать)"},
}

// compose makes one language's guide from the chapters.
func (b *builder) compose(l string) string {
	w := guideWords[l]
	var sb strings.Builder
	sb.WriteString("# " + b.m.Name + "\n\n")
	sb.WriteString("> *" + fmt.Sprintf(w["note"], b.m.Model, b.m.Model) + "*\n\n")
	f := b.m.Frame[l]
	if f != nil && f.Intro != "" {
		sb.WriteString(f.Intro + "\n\n")
	}
	sb.WriteString("## " + w["contents"] + "\n\n")
	var ok []*chapter
	for _, c := range b.m.Chapters {
		if c.Err == "" && c.Done[l] {
			ok = append(ok, c)
		}
	}
	// the folder's documents at the top, the articles they link to under
	// them: the guide's structure is the repository's
	ownChapter := map[string]bool{}
	for _, c := range ok {
		if c.Own {
			ownChapter[c.Rel] = true
		}
	}
	for i, c := range ok {
		indent := ""
		if !c.Own && ownChapter[c.From] {
			indent = "    "
		}
		fmt.Fprintf(&sb, "%s- %d\\. [%s](#ch-%02d)\n", indent, i+1, escapeTitle(b.title(c, l)), c.N)
	}
	sb.WriteString("\n")
	leadOf := map[int]string{}
	if f != nil && len(f.Leads) > 0 {
		k := 0
		for _, c := range b.m.Chapters {
			if c.Err != "" {
				continue
			}
			if k < len(f.Leads) {
				leadOf[c.N] = f.Leads[k]
			}
			k++
		}
	}
	for i, c := range ok {
		cf := filepath.Join(b.dir, "chapters", b.chapterFile(c, l))
		raw, _ := os.ReadFile(cf)
		body := b.relabel(b.linkArticles(string(raw), l), l)
		if body != string(raw) {
			_ = os.WriteFile(cf, []byte(body), 0o644)
		}
		// the chapter file starts with its source line: keep it under the title
		head, rest, _ := strings.Cut(body, "\n\n")
		rest = dropFirstH1(rest)
		rest = demote(rest)
		rest = strings.ReplaceAll(rest, "](../assets/", "](assets/")
		rest = rewriteTargets(rest, func(t string, image bool) string {
			if image {
				return t
			}
			for _, o := range b.m.Chapters {
				if f := b.chapterFile(o, l); strings.HasPrefix(t, f) {
					return fmt.Sprintf("#ch-%02d", o.N)
				}
			}
			return t
		})
		fmt.Fprintf(&sb, "<a id=\"ch-%02d\"></a>\n\n## %d. %s\n\n", c.N, i+1, b.title(c, l))
		if s := leadOf[c.N]; s != "" {
			sb.WriteString("*" + s + "*\n\n")
		}
		sb.WriteString(head + "\n\n" + strings.TrimSpace(rest) + "\n\n")
	}
	var skipped []string
	for _, c := range b.m.Chapters {
		if c.Err != "" {
			skipped = append(skipped, "- "+c.Source+" — "+c.Err)
		}
	}
	if len(skipped) > 0 {
		sb.WriteString("## " + w["skipped"] + "\n\n" + strings.Join(skipped, "\n") + "\n")
	}
	return sb.String()
}

func escapeTitle(s string) string { return strings.NewReplacer("[", `\[`, "]", `\]`).Replace(s) }

func dropFirstH1(md string) string {
	lines := strings.SplitN(strings.TrimLeft(md, "\n"), "\n", 2)
	if strings.HasPrefix(lines[0], "# ") {
		if len(lines) == 2 {
			return lines[1]
		}
		return ""
	}
	return md
}

// demote moves headings one level down (# → ##), outside code: a chapter's
// title is a second-level heading of the guide.
func demote(md string) string {
	lines := strings.Split(md, "\n")
	inFence := false
	for i, l := range lines {
		if fenceLine.MatchString(l) {
			inFence = !inFence
			continue
		}
		if !inFence && strings.HasPrefix(l, "#") {
			n := len(l) - len(strings.TrimLeft(l, "#"))
			if n < 6 && len(l) > n && l[n] == ' ' {
				lines[i] = "#" + l
			}
		}
	}
	return strings.Join(lines, "\n")
}

func (b *builder) report() (string, int, int) {
	var sb strings.Builder
	probs, skipped := 0, 0
	fmt.Fprintf(&sb, "# %s — report\n\nModel: %s. Started %s, finished %s.\n\n## Chapters\n\n", b.m.Name, b.m.Model, b.m.Created, b.deps.Now().Format("2006-01-02 15:04"))
	for _, c := range b.m.Chapters {
		src := c.Source
		if c.Own {
			src = c.Rel
		}
		if c.Err != "" {
			skipped++
			fmt.Fprintf(&sb, "%d. **not included**: %s — %s\n", c.N, src, c.Err)
			continue
		}
		fmt.Fprintf(&sb, "%d. %s — %s, original in %s\n", c.N, b.title(c, "en"), src, LangName(c.Lang))
	}
	var lines []string
	for file, list := range b.m.Problems {
		for _, p := range list {
			probs++
			at := file
			if p.Piece > 0 {
				at = fmt.Sprintf("%s, part %d", file, p.Piece)
			}
			lines = append(lines, "- "+at+": "+strings.Join(p.What, "; "))
		}
	}
	sortStrings(lines)
	sb.WriteString("\n## To check\n\n")
	if len(lines) == 0 {
		sb.WriteString("Every translated part passed the checks (same headings, list items, table rows, numbers, code and links; length and language as expected).\n")
	} else {
		sb.WriteString("These parts did not pass the checks even after translating again; they are marked in the files with `<!-- TwinFM: check… -->`.\n\n" + strings.Join(lines, "\n") + "\n")
	}
	return sb.String(), probs, skipped
}

var translit = map[rune]string{'а': "a", 'б': "b", 'в': "v", 'г': "g", 'д': "d", 'е': "e", 'ё': "e", 'ж': "zh", 'з': "z", 'и': "i", 'й': "y", 'к': "k", 'л': "l", 'м': "m", 'н': "n", 'о': "o", 'п': "p", 'р': "r", 'с': "s", 'т': "t", 'у': "u", 'ф': "f", 'х': "h", 'ц': "ts", 'ч': "ch", 'ш': "sh", 'щ': "sch", 'ъ': "", 'ы': "y", 'ь': "", 'э': "e", 'ю': "yu", 'я': "ya"}

// Slug makes a file name part from a title: Latin letters, digits, dashes.
func Slug(s string, max int) string {
	var sb strings.Builder
	dash := false
	for _, r := range strings.ToLower(s) {
		switch {
		case r < 128 && (unicode.IsLetter(r) || unicode.IsDigit(r)):
			sb.WriteRune(r)
			dash = false
		case translit[r] != "" || (r >= 'а' && r <= 'я') || r == 'ё':
			sb.WriteString(translit[r])
			dash = false
		default:
			if !dash && sb.Len() > 0 {
				sb.WriteByte('-')
				dash = true
			}
		}
		if sb.Len() >= max {
			break
		}
	}
	out := strings.Trim(sb.String(), "-")
	if out == "" {
		return "guide"
	}
	return out
}

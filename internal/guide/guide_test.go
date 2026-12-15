package guide

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

const articleHTML = `<!DOCTYPE html><html><head><title>Site — Getting started</title></head><body>
<nav class="navbar"><a href="/">Home</a> <a href="/blog">Blog</a></nav>
<div class="sidebar">Popular posts: nothing</div>
<article>
<div class="SiteBreadcrumb"><ol><li class="BreadcrumbNav-li"><a href="/doc/">Docs</a></li></ol></div>
<h1>Getting started with Widgets</h1>
<p>Widgets are <strong>small</strong> parts. Read the <a href="/docs/intro">introduction</a> first, it takes 5 minutes.</p>
<h2>Install</h2>
<ol><li>Download version 2.4.1</li><li>Run the installer</li></ol>
<pre><code class="language-sh">go install example.com/widgets@v2.4.1
widgets --help</code></pre>
<p><img src="/img/shot.png" alt="Screen"></p>
<table><tr><th>Option</th><th>Meaning</th></tr><tr><td><code>-v</code></td><td>Verbose output</td></tr></table>
<blockquote><p>Tip: use <em>defaults</em>.</p></blockquote>
</article>
<footer>© 2026 Example. <a href="/privacy">Privacy</a></footer>
</body></html>`

func TestExtractHTML(t *testing.T) {
	base, _ := url.Parse("https://example.com/blog/start")
	p, err := ExtractHTML([]byte(articleHTML), base)
	if err != nil {
		t.Fatal(err)
	}
	md := p.Markdown
	for _, want := range []string{
		"# Getting started with Widgets",
		"Widgets are **small** parts. Read the [introduction](https://example.com/docs/intro) first, it takes 5 minutes.",
		"## Install",
		"1. Download version 2.4.1\n2. Run the installer",
		"```sh\ngo install example.com/widgets@v2.4.1\nwidgets --help\n```",
		"![Screen](https://example.com/img/shot.png)",
		"| Option | Meaning |\n| --- | --- |\n| `-v` | Verbose output |",
		"> Tip: use *defaults*.",
	} {
		if !strings.Contains(md, want) {
			t.Errorf("missing %q in:\n%s", want, md)
		}
	}
	for _, not := range []string{"Home", "Popular posts", "Privacy", "© 2026", "Docs"} {
		if strings.Contains(md, not) {
			t.Errorf("boilerplate %q kept:\n%s", not, md)
		}
	}
	if p.Title != "Getting started with Widgets" || len(p.Images) != 1 {
		t.Errorf("title %q images %v", p.Title, p.Images)
	}
}

func TestMarkdownLinks(t *testing.T) {
	md := "# Awesome\n[![Build](https://img.shields.io/x.svg)](https://ci.example.com)\n" +
		"Start with [the tour](https://go.dev/tour) and `[not](https://code.example)`.\n" +
		"![logo](logo.png)\n" +
		"```\n[inside](https://fence.example)\n```\n" +
		"- [Local doc](docs/a.md#part)\n- [Ref][r] and <a href=\"https://html.example/x\">html</a>\n" +
		"- See https://bare.example/path.\n\n[r]: https://ref.example/page \"Title\"\n"
	var got []string
	for _, l := range MarkdownLinks(md) {
		got = append(got, l.Text+"="+l.Target)
	}
	want := "the tour=https://go.dev/tour|Local doc=docs/a.md#part|Ref=https://ref.example/page|html=https://html.example/x|https://bare.example/path=https://bare.example/path"
	if strings.Join(got, "|") != want {
		t.Errorf("links\n got %s\nwant %s", strings.Join(got, "|"), want)
	}
	for target, want := range map[string]bool{
		"https://go.dev/doc/effective_go":           true,
		"https://img.shields.io/badge/x":            false,
		"https://github.com/o/r/issues":             false,
		"https://github.com/o/r/blob/main/guide.md": true,
		"#anchor":                      false,
		"https://example.com/file.zip": false,
		"mailto:a@b.c":                 false,
	} {
		if IsArticle(target) != want {
			t.Errorf("IsArticle(%q) = %v", target, !want)
		}
	}
}

func writeFiles(t *testing.T, root string, files map[string]string) {
	t.Helper()
	for name, body := range files {
		p := filepath.Join(root, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

func order(items []Item) string {
	var s []string
	for _, it := range items {
		n := it.Rel
		if !it.Own {
			n = it.Source
		}
		if !it.On {
			n = "(" + n + ")"
		}
		s = append(s, n)
	}
	return strings.Join(s, " ")
}

func TestCollectFolder(t *testing.T) {
	root := t.TempDir()
	writeFiles(t, root, map[string]string{
		"README.md":         "# Project\nRead [setup](docs/setup.md), then [the tour](https://go.dev/tour).\n[Badge](https://img.shields.io/x)\n",
		"docs/setup.md":     "# Setup\nSee [usage](usage.md) and [spec](https://spec.example/a).\n",
		"docs/usage.md":     "# Usage\nBack to [setup](./setup.md).\n",
		"docs/10-later.md":  "# Ten\n",
		"docs/2-early.md":   "# Two\n",
		"docs/manual.pdf":   "%PDF-1.4",
		"LICENSE.md":        "MIT",
		"CHANGELOG.md":      "# Changes",
		"node_modules/x.md": "# skip",
		"src/main.go":       "package main",
		"src/notes.txt":     "not docs",
	})
	items, err := CollectFolder(root)
	if err != nil {
		t.Fatal(err)
	}
	want := "README.md docs/setup.md docs/usage.md (https://spec.example/a) https://go.dev/tour (CHANGELOG.md) (LICENSE.md) docs/2-early.md docs/10-later.md docs/manual.pdf"
	if got := order(items); got != want {
		t.Errorf("order\n got %s\nwant %s", got, want)
	}

	// a table of contents decides the order
	writeFiles(t, root, map[string]string{
		"SUMMARY.md": "# Summary\n- [Usage](docs/usage.md)\n- [Early](docs/2-early.md)\n- [Setup](docs/setup.md)\n",
	})
	items, _ = CollectFolder(root)
	if got := order(items); !strings.HasPrefix(got, "README.md https://go.dev/tour docs/usage.md docs/2-early.md docs/setup.md (https://spec.example/a)") || strings.Contains(got, "SUMMARY") {
		t.Errorf("SUMMARY order: %s", got)
	}

	// MkDocs nav, in its order, with MkDocs' own tags
	mk := t.TempDir()
	writeFiles(t, mk, map[string]string{
		"mkdocs.yml":      "site_name: X\ndocs_dir: site\nnav:\n  - Home: index.md\n  - Guide:\n    - Second: guide/b.md\n    - First: guide/a.md\n  - External: https://ext.example/doc\nmarkdown_extensions:\n  - pymdownx.superfences:\n      custom_fences:\n        - format: !!python/name:pymdownx.superfences.fence_code_format\n",
		"site/index.md":   "# Home",
		"site/guide/a.md": "# A",
		"site/guide/b.md": "# B",
		"site/extra.md":   "# Extra",
	})
	items, _ = CollectFolder(mk)
	if got := order(items); got != "https://ext.example/doc site/index.md site/guide/b.md site/guide/a.md site/extra.md" {
		t.Errorf("mkdocs order: %s", got)
	}
}

// An older project's README has no extension (github.com/octocat/Hello-World):
// it is the guide, not "no documentation files".
func TestCollectPlainReadme(t *testing.T) {
	root := t.TempDir()
	writeFiles(t, root, map[string]string{
		"README":       "Hello World!\n",
		"docs/INSTALL": "Run make.\n",
		"src/README":   "not the project's",
		"Makefile":     "all:",
		"readme.go":    "package x",
	})
	items, err := CollectFolder(root)
	if err != nil {
		t.Fatal(err)
	}
	if got := order(items); got != "README docs/INSTALL" {
		t.Errorf("got %s", got)
	}
}

// A manual page's text (pcre2.txt) breaks a long address with a hyphen.
func TestLinkHyphenated(t *testing.T) {
	txt := "       dard  39   (\"Unicode   Security   Mechanisms\",   http://unicode.org/re-\n       ports/tr39/) in allowing such mixtures.\n" +
		"See https://example.org/a-\n\nNext paragraph.\n"
	ls := MarkdownLinks(txt)
	if len(ls) != 2 || ls[0].Target != "http://unicode.org/reports/tr39/" || ls[1].Target != "https://example.org/a-" {
		t.Errorf("%+v", ls)
	}
}

func TestNatLess(t *testing.T) {
	if !natLess("ch2.md", "ch10.md") || natLess("ch10.md", "ch2.md") || !natLess("a", "b") {
		t.Error("natural order")
	}
	if !natLess(docKey("docs/README.md"), docKey("docs/a.md")) || !natLess(docKey("docs/z.md"), docKey("docs/sub/a.md")) {
		t.Error("index first, files before subfolders")
	}
}

func TestIsRepoAndRaw(t *testing.T) {
	for s, want := range map[string]bool{
		"https://github.com/o/r": true, "https://github.com/o/r.git": true, "git@github.com:o/r.git": true,
		"https://github.com/o/r/tree/dev": true, "https://github.com/o/r/blob/main/a.md": false, "https://go.dev/doc": false,
	} {
		if IsRepo(s) != want {
			t.Errorf("IsRepo(%q)", s)
		}
	}
	if got := RawURL("https://github.com/o/r/blob/main/docs/a.md"); got != "https://raw.githubusercontent.com/o/r/main/docs/a.md" {
		t.Errorf("raw %s", got)
	}
}

func TestProtectRestore(t *testing.T) {
	md := "# Title\n\nRun `go test ./...` and see [the docs](https://x.example/d \"t\").\n\n```go\nfunc main() {}\n```\n\nVisit https://y.example/p now. <br>\n\n[ref]: https://z.example\n"
	p := Protect(md)
	if strings.Contains(p.Text, "go test") || strings.Contains(p.Text, "x.example") || strings.Contains(p.Text, "func main") || strings.Contains(p.Text, "y.example") || strings.Contains(p.Text, "z.example") {
		t.Fatalf("not protected:\n%s", p.Text)
	}
	back, lost := p.Restore(p.Text)
	if back != strings.ReplaceAll(md, "\r\n", "\n") || len(lost) != 0 {
		t.Errorf("restore\n%q\n%q lost %v", back, md, lost)
	}
	_, lost = p.Restore(strings.Replace(p.Text, "⟦1⟧", "", 1))
	if len(lost) != 1 || lost[0] != 1 {
		t.Errorf("lost %v", lost)
	}
}

func TestPieces(t *testing.T) {
	var paras []string
	for i := range 10 {
		paras = append(paras, strings.Repeat(fmt.Sprintf("Sentence %d here. ", i), 10))
	}
	text := strings.Join(paras, "\n\n")
	ps := Pieces(text, 500)
	if strings.Join(ps, "\n\n") != text {
		t.Error("pieces do not join back")
	}
	for _, p := range ps {
		if len([]rune(p)) > 500 {
			t.Errorf("piece of %d", len(p))
		}
	}
	long := strings.Repeat("Word word word. ", 100)
	if ps := Pieces(long, 300); len(ps) < 5 || strings.Join(ps, "") != strings.TrimRight(long, " ")+"" && strings.Join(ps, "") != long {
		t.Errorf("long paragraph: %d pieces", len(ps))
	}
}

// A page of options is mostly code: few characters, many tokens. A
// piece holds pieceTokens of them at most.
func TestPiecesTokens(t *testing.T) {
	md := ""
	for i := range 60 {
		md += fmt.Sprintf("## Option %d\n\nSet `opt%d` like this:\n\n```yaml\nopt%d: true\n```\n\n", i, i, i)
	}
	md += "| key | what |\n| --- | --- |\n"
	for i := range 90 {
		md += fmt.Sprintf("| `k%d` | the k%d thing |\n", i, i)
	}
	prot := Protect(md)
	ps := Pieces(prot.Text, 2400)
	total := 0
	for _, p := range ps {
		n := strings.Count(p, "⟦")
		total += n
		if n > pieceTokens {
			t.Errorf("a piece of %d tokens", n)
		}
	}
	if total != len(prot.Parts) || len(ps) < 4 {
		t.Errorf("%d pieces, %d of %d tokens", len(ps), total, len(prot.Parts))
	}
}

// lazygit's Config.md: a comment with one backtick, then code and text.
func TestProtectUnpairedBacktick(t *testing.T) {
	md := "Intro text.\n\n<!-- GENERATED with `go generate ./..., DO NOT UPDATE -->\n```yaml\ngui: {}\n```\n<!-- END -->\n\n" +
		"## Editor\n\nSet `os.edit` to open files in your editor.\n\nPlain words here.\n"
	p := Protect(md)
	if !strings.Contains(p.Text, "to open files in your editor") || !strings.Contains(p.Text, "Plain words here") || strings.Contains(p.Text, "os.edit") {
		t.Errorf("%q", p.Text)
	}
	if r, lost := p.Restore(p.Text); r != strings.ReplaceAll(md, "\r\n", "\n") || len(lost) != 0 {
		t.Errorf("restore %q %v", r, lost)
	}
	// a code span may still go over a line end inside a paragraph
	if got := inlineCode.FindString("a `b\nc` d"); got != "`b\nc`" {
		t.Errorf("%q", got)
	}
	if got := inlineCode.FindString("a `b\n\nc` d"); got != "" {
		t.Errorf("across a paragraph: %q", got)
	}
}

func TestCheck(t *testing.T) {
	src := "## Install\n\n1. Download version 2.4.1 ⟦1⟧\n2. Run the installer, it takes 5 minutes.\n\n| A | B |\n| --- | --- |\n| x | y |"
	good := "## Установка\n\n1. Скачайте версию 2.4.1 ⟦1⟧\n2. Запустите установщик, это займёт 5 минут.\n\n| А | Б |\n| --- | --- |\n| x | y |"
	if p := Check(src, good, "ru"); len(p) != 0 {
		t.Errorf("good translation flagged: %v", p)
	}
	for name, bad := range map[string]string{
		"lost item":   "## Установка\n\n1. Скачайте версию 2.4.1 ⟦1⟧\n\n| А | Б |\n| --- | --- |\n| x | y |",
		"lost token":  strings.Replace(good, "⟦1⟧", "", 1),
		"number":      strings.Replace(good, "5 минут", "15 минут", 1),
		"english":     src,
		"empty":       " ",
		"added stuff": good + "\n\nПримечание переводчика: этот текст был переведён автоматически и может содержать неточности, проверьте его, пожалуйста, внимательно ещё раз полностью.",
	} {
		if p := Check(src, bad, "ru"); len(p) == 0 {
			t.Errorf("%s not caught", name)
		}
	}
	if p := Check(src, strings.Replace(good, "5 минут", "пять минут", 1), "ru"); len(p) != 0 {
		t.Errorf("a number in words flagged: %v", p)
	}
	if Lang("Привет, это `code` и Docker") != "ru" || Lang("Hello there") != "en" || Lang("Grüße aus Köln, schöne Straße") != "en" && Lang("Grüße aus Köln, schöne Straße") != "" {
		t.Error("lang")
	}
}

// fakeTranslate "translates" by swapping scripts, keeping tokens, numbers
// and Markdown, so the checks pass as with a good model.
func fakeTranslate(text, to string) string {
	var sb strings.Builder
	lat := "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ"
	cyr := "абцдефгхийклмнопярстуввхызАБЦДЕФГХИЙКЛМНОПЯРСТУВВХЫЗ"
	cr := []rune(cyr)
	inTok := false
	for _, r := range text {
		switch {
		case r == '⟦':
			inTok = true
		case r == '⟧':
			inTok = false
		}
		if inTok {
			sb.WriteRune(r)
			continue
		}
		if to == "ru" {
			if i := strings.IndexRune(lat, r); i >= 0 {
				sb.WriteRune(cr[i])
				continue
			}
		} else {
			for i, c := range cr {
				if c == r {
					sb.WriteByte(lat[i])
					goto next
				}
			}
		}
		sb.WriteRune(r)
	next:
	}
	return sb.String()
}

var intoRe = regexp.MustCompile(`into (English|Russian)`)

func TestFakeToken(t *testing.T) {
	src := "it puts the nth captured subgroup ⟦7⟧ there"
	out := Fix(src, "на этом месте будет вставлена ⟦n⟧-я захваченная подгруппа ⟦7⟧")
	if out != "на этом месте будет вставлена n-я захваченная подгруппа ⟦7⟧" {
		t.Errorf("%q", out)
	}
}

func TestCleanReply(t *testing.T) {
	if got := cleanReply("Файл `go.mod` и ⟦1⟧.", "The go.mod file and ⟦1⟧."); got != "Файл go.mod и ⟦1⟧." {
		t.Errorf("added backticks kept: %q", got)
	}
	if got := cleanReply("```\nПривет\n```", "Hello"); got != "Привет" {
		t.Errorf("wrapping fence kept: %q", got)
	}
}

func TestTranslatorRetry(t *testing.T) {
	calls := 0
	tr := &Translator{Ask: func(_ context.Context, sys, user string) (string, error) {
		calls++
		src := strings.SplitN(user, "\n\n---\n", 2)[0]
		out := fakeTranslate(src, "ru")
		if calls == 1 {
			return "Here is the translation:\n" + strings.SplitN(out, "\n\n", 2)[0], nil // loses a paragraph
		}
		if !strings.Contains(user, "had problems") {
			t.Error("the repeat does not say what was wrong")
		}
		return out, nil
	}, Glossary: []Term{{"installer", "установщик"}, {"unused term", "x"}}}
	piece := "## Install the tool\n\nRun the installer, it takes 5 minutes and asks nothing at all."
	out, probs, err := tr.Piece(context.Background(), piece, "en", "ru", "")
	if err != nil || len(probs) != 0 || calls != 2 || out != fakeTranslate(piece, "ru") {
		t.Fatalf("out %q probs %v calls %d err %v", out, probs, calls, err)
	}
	if g := tr.glossaryFor(piece); !strings.Contains(g, "installer → установщик") || strings.Contains(g, "unused") {
		t.Errorf("glossary %q", g)
	}

	// a piece that keeps failing comes back marked
	tr = &Translator{Ask: func(context.Context, string, string) (string, error) { return "short", nil }}
	_, probs, _ = tr.Piece(context.Background(), piece, "en", "ru", "")
	if len(probs) == 0 {
		t.Error("bad piece not reported")
	}
}

func TestBuild(t *testing.T) {
	png := []byte("\x89PNG\r\n\x1a\nfake")
	mux := http.NewServeMux()
	mux.HandleFunc("/blog/start", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		fmt.Fprint(w, articleHTML)
	})
	mux.HandleFunc("/img/shot.png", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "image/png")
		w.Write(png)
	})
	mux.HandleFunc("/ru.md", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/markdown; charset=utf-8")
		fmt.Fprint(w, "# Настройка виджетов\n\nОткройте файл `config.yml` и укажите порт 8080.\n\nСм. [введение](intro.md).\n")
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()

	// the folder's own documents
	repo := t.TempDir()
	writeFiles(t, repo, map[string]string{
		"README.md":      "# Widgets\n\nSee [usage](docs/usage.md). ![logo](docs/logo.png)\n",
		"docs/usage.md":  "# Usage\n\nCall `widgets run` twice. Back to [the start](../README.md).\n",
		"docs/logo.png":  string(png),
		"docs/extra.txt": "plain notes",
	})
	own, err := CollectFolder(repo)
	if err != nil {
		t.Fatal(err)
	}
	items := append([]Item{{Title: "start", Source: srv.URL + "/blog/start", On: true}, {Title: "ru", Source: srv.URL + "/ru.md", On: true}, {Title: "gone", Source: srv.URL + "/missing", On: true}}, own...)

	var asks atomic.Int32
	ask := func(_ context.Context, sys, user string) (string, error) {
		asks.Add(1)
		to := "ru"
		if m := intoRe.FindStringSubmatch(sys); m != nil && m[1] == "English" {
			to = "en"
		}
		return fakeTranslate(strings.SplitN(user, "\n\n---\n", 2)[0], to), nil
	}
	askJSON := func(_ context.Context, sys, user string, schema map[string]any, out any) error {
		asks.Add(1)
		var raw string
		if _, ok := schema["properties"].(map[string]any)["terms"]; ok {
			raw = `{"terms":[{"source":"installer","target":"установщик"}]}`
		} else {
			n := len(regexp.MustCompile(`(?m)^\d+\. `).FindAllString(user, -1)) // one per chapter
			leads := make([]string, n)
			for i := range leads {
				leads[i] = fmt.Sprintf("Chapter %d shows a step.", i+1)
			}
			b, _ := json.Marshal(map[string]any{"intro": "This guide shows widgets from install to use.", "leads": leads})
			raw = string(b)
		}
		return json.Unmarshal([]byte(raw), out)
	}
	out := t.TempDir()
	opt := Options{Out: out, Name: "Widgets handbook", Items: items, Model: "test-model", PieceSize: 300}
	deps := Deps{Ask: ask, AskJSON: askJSON, Now: func() time.Time { return time.Date(2026, 12, 11, 10, 0, 0, 0, time.UTC) }}

	// stop in the middle, then go on
	ctx, cancel := context.WithCancel(context.Background())
	n := 0
	deps.Progress = func(s string, done, total int) {
		if strings.Contains(s, "→") {
			n++
			if n == 3 {
				cancel()
			}
		}
	}
	if _, err := Build(ctx, opt, deps); err == nil {
		t.Fatal("no error after cancel")
	}
	deps.Progress = nil
	res, err := Build(context.Background(), opt, deps)
	if err != nil {
		t.Fatal(err)
	}
	if res.Dir != filepath.Join(out, "Guide-widgets-handbook") || res.Skipped != 1 || res.Problems != 0 {
		t.Errorf("result %+v", res)
	}
	read := func(rel string) string {
		b, err := os.ReadFile(filepath.Join(res.Dir, filepath.FromSlash(rel)))
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
	en, ru := read("guide.en.md"), read("guide.ru.md")
	// order: the two pages, then README and usage; the missing page is listed as not included
	for _, g := range []string{en, ru} {
		i1 := strings.Index(g, `<a id="ch-01">`)
		i2 := strings.Index(g, `<a id="ch-02">`)
		i4 := strings.Index(g, `<a id="ch-04">`)
		i5 := strings.Index(g, `<a id="ch-05">`)
		if !(i1 > 0 && i1 < i2 && i2 < i4 && i4 < i5) || strings.Contains(g, `id="ch-03"`) {
			t.Errorf("chapter order in:\n%s", g)
		}
		if !strings.Contains(g, "/missing") {
			t.Error("missing page not listed")
		}
	}
	// the English page is whole in English, with code and the kept picture
	for _, want := range []string{"## 1. Getting started with Widgets", "go install example.com/widgets@v2.4.1", "](assets/01-01.png)", "This guide shows widgets", "*Chapter 1 shows a step.*", "> **Source:** <" + srv.URL + "/blog/start>"} {
		if !strings.Contains(en, want) {
			t.Errorf("en guide lacks %q", want)
		}
	}
	// … and translated into Russian with code untouched
	if !strings.Contains(ru, "go install example.com/widgets@v2.4.1") || !strings.Contains(ru, "перевод (с английского) — test-model") || !strings.Contains(ru, "## Содержание") {
		t.Errorf("ru guide:\n%s", ru)
	}
	// the Russian page is kept as it is and translated into English
	if !strings.Contains(ru, "Откройте файл `config.yml` и укажите порт 8080.") || !strings.Contains(en, "`config.yml`") || !strings.Contains(en, "8080") {
		t.Error("ru page")
	}
	// own documents: a link between them goes to the chapter
	usage := read("chapters/05-usage.en.md")
	if !strings.Contains(usage, "[the start](04-readme.en.md)") || !strings.Contains(read("chapters/05-usage.ru.md"), "(04-readme.ru.md)") {
		t.Errorf("own link:\n%s", usage)
	}
	if !strings.Contains(en, "(#ch-04)") {
		t.Error("guide link to chapter")
	}
	// pictures and sources kept
	for _, f := range []string{"assets/01-01.png", "assets/04-01.png", "sources/README.md", "sources/docs/usage.md", "sources/01-start.html", "report.md", "manifest.json"} {
		if _, err := os.Stat(filepath.Join(res.Dir, filepath.FromSlash(f))); err != nil {
			t.Errorf("no %s", f)
		}
	}
	if !strings.Contains(read("report.md"), "**not included**") {
		t.Error("report")
	}
	// all done: a new run asks the model nothing
	before := asks.Load()
	if _, err := Build(context.Background(), opt, deps); err != nil {
		t.Fatal(err)
	}
	if asks.Load() != before {
		t.Errorf("a finished guide asked the model again: %d more", asks.Load()-before)
	}
}

func TestPrintPDF(t *testing.T) {
	if os.Getenv("TWINFM_TEST_PDF") == "" {
		t.Skip("set TWINFM_TEST_PDF=1 to print with the browser")
	}
	br := FindBrowser()
	if br == "" {
		t.Skip("no browser")
	}
	dir := t.TempDir()
	out := filepath.Join(dir, "g.pdf")
	md := "# Руководство\n\nТекст на русском и English.\n\n```go\nfunc main() {}\n```\n\n| A | B |\n| --- | --- |\n| 1 | 2 |\n"
	if err := PrintPDF(context.Background(), br, dir, "Guide", md, "ru", out); err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(out)
	if !strings.HasPrefix(string(b), "%PDF") {
		t.Errorf("not a PDF: %q", b[:min(len(b), 20)])
	}
}

// Links to chapters whose words are the chapter's title get its title in
// the guide's language; other words stay.
func TestRelabel(t *testing.T) {
	b := &builder{m: &manifest{Chapters: []*chapter{
		{N: 1, Slug: "readme", Title: "Garden planner", Titles: map[string]string{"en": "Garden planner", "ru": "Планировщик сада"}},
		{N: 2, Slug: "setup", Title: "Setup", Titles: map[string]string{"en": "Setup", "ru": "Настройка"}},
	}}}
	in := "1. Начните с [Setup](02-setup.ru.md).\n2. [см. настройку](02-setup.ru.md#beds)\n3. [Setup](https://example.com/setup)\n```\n[Setup](02-setup.ru.md)\n```\n"
	want := "1. Начните с [Настройка](02-setup.ru.md).\n2. [см. настройку](02-setup.ru.md#beds)\n3. [Setup](https://example.com/setup)\n```\n[Setup](02-setup.ru.md)\n```\n"
	if got := b.relabel(in, "ru"); got != want {
		t.Errorf("got\n%s", got)
	}
}

// A guide of many chapters for a model with a small context: no request
// carries more than the budget allows, every chapter still gets its line,
// and the glossary is asked in parts that cover all the chapters.
func TestBuildSmallContext(t *testing.T) {
	repo := t.TempDir()
	files := map[string]string{}
	var toc strings.Builder
	toc.WriteString("# Book\n\n")
	for i := 1; i <= 30; i++ {
		name := fmt.Sprintf("docs/part%02d.md", i)
		files[name] = fmt.Sprintf("# Part %d\n\n%s\n", i, strings.Repeat(fmt.Sprintf("Term%d is explained here in plain words. ", i), 40))
		fmt.Fprintf(&toc, "- [Part %d](%s)\n", i, name)
	}
	files["README.md"] = toc.String()
	writeFiles(t, repo, files)
	items, err := CollectFolder(repo)
	if err != nil {
		t.Fatal(err)
	}
	const budget = 3000
	var mu sync.Mutex
	var biggest, glossaryAsks int
	note := func(user string) {
		mu.Lock()
		defer mu.Unlock()
		biggest = max(biggest, len(user))
	}
	ask := func(_ context.Context, sys, user string) (string, error) {
		note(user)
		to := "ru"
		if m := intoRe.FindStringSubmatch(sys); m != nil && m[1] == "English" {
			to = "en"
		}
		return fakeTranslate(strings.SplitN(user, "\n\n---\n", 2)[0], to), nil
	}
	askJSON := func(_ context.Context, sys, user string, schema map[string]any, out any) error {
		note(user)
		props := schema["properties"].(map[string]any)
		var v any
		switch {
		case props["terms"] != nil:
			mu.Lock()
			glossaryAsks++
			mu.Unlock()
			v = map[string]any{"terms": []any{map[string]any{"source": "plain words", "target": "простые слова"}}}
		case props["leads"] != nil:
			n := len(regexp.MustCompile(`(?m)^\d+\. `).FindAllString(user, -1))
			leads := make([]string, n)
			for i := range leads {
				leads[i] = "A line for this part."
			}
			v = map[string]any{"intro": "x", "leads": leads}
		default:
			v = map[string]any{"intro": "This book explains thirty terms."}
		}
		b, _ := json.Marshal(v)
		return json.Unmarshal(b, out)
	}
	res, err := Build(context.Background(), Options{Out: t.TempDir(), Name: "Book", Items: items, Model: "m", Budget: budget, Parallel: 4},
		Deps{Ask: ask, AskJSON: askJSON})
	if err != nil {
		t.Fatal(err)
	}
	if biggest > budget+600 { // the material may end a little past a cut
		t.Errorf("a request carried %d characters, budget %d", biggest, budget)
	}
	if glossaryAsks < 2 {
		t.Errorf("glossary asked %d times", glossaryAsks)
	}
	b, _ := os.ReadFile(filepath.Join(res.Dir, "guide.en.md"))
	if got := strings.Count(string(b), "*A line for this part.*"); got != 31 {
		t.Errorf("%d chapter lines, want 31", got)
	}
	if !strings.Contains(string(b), "This book explains thirty terms.") {
		t.Error("no introduction")
	}
}

// A project whose site is built from its own documents: README's links to
// the site and to the repository's files are the documents themselves, not
// web articles; addresses in HTML attributes are not links.
func TestCollectOwnSite(t *testing.T) {
	root := t.TempDir()
	writeFiles(t, root, map[string]string{
		"mkdocs.yml":               "site_url: https://www.example-docs.org/\nrepo_url: https://github.com/acme/tool/\nnav:\n  - Home: index.md\n  - Quick start: quickstart.md\n  - Advanced:\n    - advanced/clients.md\n",
		"README.md":                "# Tool\n\n<img src=\"x.png\" alt='tool http://httpbin.org/json'>\n\nSee the [QuickStart](https://www.example-docs.org/quickstart/), [Advanced](https://example-docs.org/advanced/), [clients](https://www.example-docs.org/advanced/clients/#pools), [BSD](https://github.com/acme/tool/blob/master/LICENSE.md) and [requests](https://requests.readthedocs.io/).\n",
		"LICENSE.md":               "BSD",
		"docs/index.md":            "# Home\n",
		"docs/quickstart.md":       "# Quick start\n",
		"docs/advanced/clients.md": "# Clients\n",
	})
	items, err := CollectFolder(root)
	if err != nil {
		t.Fatal(err)
	}
	var on []string
	for _, it := range items {
		if it.On {
			on = append(on, it.Title)
		}
	}
	want := []string{"README.md", "requests", "docs/index.md", "docs/quickstart.md", "docs/advanced/clients.md"}
	if strings.Join(on, "|") != strings.Join(want, "|") {
		t.Errorf("ticked %q, want %q", on, want)
	}
	own := OwnWeb(root)
	if p, ok := own("https://github.com/acme/tool/blob/master/LICENSE.md"); !ok || p != "LICENSE.md" {
		t.Errorf("repository file (case kept for Linux): %q %v", p, ok)
	}
	if p, ok := own("https://example-docs.org/advanced/clients/#pools"); !ok || p != "docs/advanced/clients.md" {
		t.Errorf("site link: %q %v", p, ok)
	}
}

// Names from code written as plain text and site directives are kept from
// the model; a code block the model left out goes back to its place.
func TestProtectNamesAndPutBack(t *testing.T) {
	p := Protect("* TransportError\n    * HTTPStatusError\n\nUse httpx.Client() with max_connections, e.g. 10.\n\n::: httpx.Client\n    :docstring:\n")
	for _, w := range []string{"TransportError", "HTTPStatusError", "httpx.Client()", "max_connections", ":docstring:"} {
		if strings.Contains(p.Text, w) {
			t.Errorf("%s not protected: %q", w, p.Text)
		}
	}
	if !strings.Contains(p.Text, "e.g. 10") {
		t.Errorf("plain words taken: %q", p.Text)
	}
	src := "Send form data:\n\n⟦1⟧\n\nForm data may hold lists.\n\n⟦2⟧\n\nDone."
	dst := "Отправьте данные формы:\n\nДанные формы могут содержать списки.\n\n⟦2⟧\n\nГотово."
	want := "Отправьте данные формы:\n\n⟦1⟧\n\nДанные формы могут содержать списки.\n\n⟦2⟧\n\nГотово."
	if got := putBackBlocks(src, dst); got != want {
		t.Errorf("put back:\n%s", got)
	}
	// the place is not certain (the paragraphs were merged): left alone
	dst = "Отправьте данные формы. Данные формы могут содержать списки.\n\n⟦2⟧\n\nГотово."
	if got := putBackBlocks("A\n\nB\n\n⟦1⟧\n\nC\n\n⟦2⟧\n\nD", dst); got != dst {
		t.Errorf("guessed:\n%s", got)
	}
}

func TestMendTokens(t *testing.T) {
	src := "Uses [⟦1⟧](⟦2⟧) and [examples](⟦3⟧), also ⟦4⟧."
	dst := "Использует [⟦1⟧](⟦2)) и [примеры](⟦3]), а также [4⟧ и [5]."
	want := "Использует [⟦1⟧](⟦2⟧) и [примеры](⟦3⟧), а также ⟦4⟧ и [5]."
	if got := mendTokens(src, dst); got != want {
		t.Errorf("got %q", got)
	}
}

// Chapter titles: a "# comment" in code is no heading; a document without
// a heading is named by the contents, else by its file.
func TestTitles(t *testing.T) {
	if h := firstHeading("Intro.\n\n```python\n# Using the top-level API:\n```\n\n# Real\n"); h != "Real" {
		t.Errorf("heading %q", h)
	}
	root := t.TempDir()
	writeFiles(t, root, map[string]string{
		"mkdocs.yml":                   "nav:\n  - Introduction: index.md\n  - Advanced:\n    - Clients: advanced/clients.md\n    - advanced/event-hooks.md\n",
		"docs/index.md":                "Plain text.\n",
		"docs/advanced/clients.md":     "Text.\n",
		"docs/advanced/event-hooks.md": "Text.\n",
	})
	items, err := CollectFolder(root)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, it := range items {
		got = append(got, it.Label)
	}
	if strings.Join(got, "|") != "Introduction|Clients|" {
		t.Errorf("labels %q", got)
	}
	b := &builder{m: &manifest{Name: "tool"}}
	if b.fileTitle("docs/advanced/event-hooks.md") != "Event hooks" || b.fileTitle("README.md") != "tool" || b.fileTitle("docs/api/index.md") != "Api" {
		t.Error("file titles")
	}
}

// A page drawn by JavaScript has no text in its HTML; the same page as
// Markdown at the address with ".md" is taken instead.
func TestJSPageMarkdown(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("/docs/check", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		fmt.Fprint(w, `<!doctype html><html><head><title>Check</title></head><body><div id="root"></div><script src="/app.js"></script></body></html>`)
	})
	mux.HandleFunc("/docs/check.md", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/markdown")
		fmt.Fprint(w, "---\nagent: x\n---\n\n# Perform a check\n\nCall the [API](/api) to check that a user may read a document. "+strings.Repeat("The answer is allowed or not. ", 10)+"\n")
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()
	ask := func(_ context.Context, sys, user string) (string, error) {
		return fakeTranslate(strings.SplitN(user, "\n\n---\n", 2)[0], "ru"), nil
	}
	res, err := Build(context.Background(), Options{Out: t.TempDir(), Name: "JS", Items: []Item{{Title: "check", Source: srv.URL + "/docs/check", On: true}}, Model: "m"},
		Deps{Ask: ask})
	if err != nil || res.Skipped != 0 {
		t.Fatalf("%v %+v", err, res)
	}
	b, _ := os.ReadFile(filepath.Join(res.Dir, "guide.en.md"))
	if !strings.Contains(string(b), "Perform a check") || !strings.Contains(string(b), srv.URL+"/api") || strings.Contains(string(b), "agent: x") {
		t.Errorf("guide:\n%s", b)
	}
}

func TestFetchTooManyRequests(t *testing.T) {
	var n atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if n.Add(1) == 1 {
			w.Header().Set("Retry-After", "1")
			w.WriteHeader(http.StatusTooManyRequests)
			return
		}
		w.Header().Set("Content-Type", "text/markdown")
		fmt.Fprint(w, "# Article 6\n")
	}))
	defer srv.Close()
	d, err := Fetch(context.Background(), NewHTTP(), srv.URL+"/a.md")
	if err != nil || !strings.Contains(string(d.Body), "Article 6") || n.Load() != 2 {
		t.Fatalf("%v %q %d", err, d.Body, n.Load())
	}
}

func TestOptionsOnlyAndExtraTokens(t *testing.T) {
	src := "[--abstract-unix-socket](⟦1⟧) [--alt-svc](⟦2⟧) [-a, --append](⟦3⟧) [--aws-sigv4](⟦4⟧) [--cacert](⟦5⟧) [--compressed-ssh](⟦6⟧)"
	if p := Check(src, src, "ru"); len(p) != 0 {
		t.Errorf("options only flagged: %v", p)
	}
	if got := mendTokens("Run ⟦1⟧ now.", "Запустите ⟦1⟧ сейчас ⟦7⟧."); got != "Запустите ⟦1⟧ сейчас ." {
		t.Errorf("extra token kept: %q", got)
	}
}

// A piece marked on one run is checked again, and translated once more,
// on the next.
func TestRecheckMarked(t *testing.T) {
	dir := t.TempDir()
	writeFiles(t, dir, map[string]string{"a.md": "# Start\n\nRun `tool` to begin the work on the project today.\n"})
	bad := true
	ask := func(_ context.Context, sys, user string) (string, error) {
		out := fakeTranslate(strings.SplitN(user, "\n\n---\n", 2)[0], "ru")
		if bad {
			out = tokenRe.ReplaceAllString(out, "")
		}
		return out, nil
	}
	opt := Options{Out: t.TempDir(), Name: "R", Items: []Item{{Title: "a.md", Source: filepath.Join(dir, "a.md"), Own: true, Rel: "a.md", On: true}}, Model: "m"}
	res, err := Build(context.Background(), opt, Deps{Ask: ask})
	if err != nil || res.Problems == 0 {
		t.Fatalf("first run: %v %+v", err, res)
	}
	bad = false
	res, err = Build(context.Background(), opt, Deps{Ask: ask})
	if err != nil || res.Problems != 0 {
		t.Fatalf("second run: %v %+v", err, res)
	}
}

func TestGithubReadme(t *testing.T) {
	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/repos/o/tool/readme":
			fmt.Fprintf(w, `{"name":"README.md","download_url":%q}`, srv.URL+"/raw/README.md")
		case "/repos/o/tool/readme/docs":
			fmt.Fprintf(w, `{"name":"README.md","download_url":%q}`, srv.URL+"/raw/docs/README.md")
		case "/raw/README.md":
			fmt.Fprint(w, "# Tool\n\nScans repositories.\n")
		case "/raw/docs/README.md":
			fmt.Fprint(w, "# Docs\n")
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	old := githubAPI
	githubAPI = srv.URL
	defer func() { githubAPI = old }()
	for addr, want := range map[string]string{"https://github.com/o/tool": "# Tool", "https://github.com/o/tool/tree/main/docs": "# Docs"} {
		d, err := Fetch(context.Background(), NewHTTP(), addr)
		if err != nil || d.Kind != "md" || !strings.HasPrefix(string(d.Body), want) {
			t.Errorf("%s: %v %s %q", addr, err, d.Kind, d.Body)
		}
	}
}

func TestThousands(t *testing.T) {
	if p := Check("It holds 4,000 rows and 2,048 columns in 60000 ms.", "Он содержит 4 000 строк и 2048 столбцов за 60000 мс.", "ru"); len(p) != 0 {
		t.Errorf("thousands: %v", p)
	}
	if p := Check("Wait 3 seconds, then 10.", "Подождите 30 секунд, затем 10.", "ru"); len(p) == 0 {
		t.Error("a wrong number passed")
	}
}

func TestLanguageOfProseOnly(t *testing.T) {
	src := "Localized versions of the **git-diff** manual\n\n1. [English](⟦2⟧)\n2. [Español](⟦3⟧)\n3. [Svenska](⟦4⟧)\n\n- [git](⟦10⟧)\n- [config](⟦11⟧)\n- [bugreport](⟦13⟧)\n- [Credential helpers](⟦14⟧)"
	dst := "Локализованные версии руководства **git-diff**\n\n1. [English](⟦2⟧)\n2. [Español](⟦3⟧)\n3. [Svenska](⟦4⟧)\n\n- [git](⟦10⟧)\n- [config](⟦11⟧)\n- [bugreport](⟦13⟧)\n- [Помощники учётных данных](⟦14⟧)"
	if p := Check(src, dst, "ru"); len(p) != 0 {
		t.Errorf("flagged: %v", p)
	}
}

func TestLinkArticles(t *testing.T) {
	b := &builder{m: &manifest{Chapters: []*chapter{
		{Item: Item{Source: "https://jqlang.org/manual/"}, N: 4, Slug: "jq", Done: map[string]bool{"ru": true}},
		{Item: Item{Source: "https://git-scm.com/book/ru/v2/Основы-Git"}, N: 152, Slug: "pro-git", Done: map[string]bool{"ru": true}},
		{Item: Item{Source: "https://gone.example/x"}, N: 9, Slug: "gone", Err: "404", Done: map[string]bool{}},
	}}}
	md := "> **Источник:** <https://jqlang.org/manual/>\n\n" +
		"[Руководство jq](https://www.jqlang.org/manual#filters) · [Pro Git](https://git-scm.com/book/ru/v2/%D0%9E%D1%81%D0%BD%D0%BE%D0%B2%D1%8B-Git/) · [x](https://gone.example/x) · ![p](https://jqlang.org/manual/)"
	got := b.linkArticles(md, "ru")
	want := "> **Источник:** <https://jqlang.org/manual/>\n\n" +
		"[Руководство jq](" + b.chapterFile(b.m.Chapters[0], "ru") + ") · [Pro Git](" + b.chapterFile(b.m.Chapters[1], "ru") + ") · [x](https://gone.example/x) · ![p](https://jqlang.org/manual/)"
	if got != want {
		t.Errorf("got  %q\nwant %q", got, want)
	}
}

func TestDataFilesAndWordlessPieces(t *testing.T) {
	for _, c := range []struct{ p, body, want string }{
		{"/config-schema.json", "{}", "json"}, {"/a.yml", "a: 1", "yaml"}, {"/x", "{\"a\": [1, 2]}", "json"},
		{"/x", "{not json", ""}, {"/notes.txt", "Plain words.", ""},
	} {
		if got := dataKind(c.p, c.body); got != c.want {
			t.Errorf("dataKind(%q) = %q, want %q", c.p, got, c.want)
		}
	}
	if got := fenced("json", "{\"a\": \"```\"}\n"); got != "````json\n{\"a\": \"```\"}\n````\n" {
		t.Errorf("fenced: %q", got)
	}
	tr := &Translator{Ask: func(context.Context, string, string) (string, error) {
		t.Fatal("asked the model")
		return "", nil
	}}
	if out, probs, err := tr.Piece(context.Background(), "⟦1⟧\n\n- [--cacert](⟦2⟧)", "en", "ru", ""); err != nil || len(probs) != 0 || out != "⟦1⟧\n\n- [--cacert](⟦2⟧)" {
		t.Errorf("wordless piece: %q %v %v", out, probs, err)
	}
	b := &builder{m: &manifest{Model: "small"}, opt: Options{Model: "big"}}
	b.usedModel()
	b.usedModel()
	if b.m.Model != "small, big" {
		t.Errorf("models: %q", b.m.Model)
	}
}

// A piece still wrong after one more try is tried again only by another
// model, and the notes then name both models.
func TestRecheckOtherModel(t *testing.T) {
	dir := t.TempDir()
	writeFiles(t, dir, map[string]string{"a.md": "# Start\n\nRun `tool` to begin the work on the project today.\n"})
	var asked atomic.Int32
	bad := true
	ask := func(_ context.Context, sys, user string) (string, error) {
		asked.Add(1)
		out := fakeTranslate(strings.SplitN(user, "\n\n---\n", 2)[0], "ru")
		if bad {
			out = tokenRe.ReplaceAllString(out, "")
		}
		return out, nil
	}
	opt := Options{Out: t.TempDir(), Name: "R", Items: []Item{{Title: "a.md", Source: filepath.Join(dir, "a.md"), Own: true, Rel: "a.md", On: true}}, Model: "small"}
	for range 2 { // the first run, then the one more try
		if _, err := Build(context.Background(), opt, Deps{Ask: ask}); err != nil {
			t.Fatal(err)
		}
	}
	asked.Store(0)
	if res, err := Build(context.Background(), opt, Deps{Ask: ask}); err != nil || res.Problems == 0 || asked.Load() != 0 {
		t.Fatalf("same model asked again: %v %+v %d", err, res, asked.Load())
	}
	bad = false
	opt.Model = "big"
	res, err := Build(context.Background(), opt, Deps{Ask: ask})
	if err != nil || res.Problems != 0 || asked.Load() == 0 {
		t.Fatalf("other model: %v %+v %d", err, res, asked.Load())
	}
	ru, _ := os.ReadFile(filepath.Join(opt.Out, "Guide-r", "guide.ru.md"))
	if !strings.Contains(string(ru), "small, big") {
		t.Errorf("notes do not name both models:\n%.300s", ru)
	}
}

func TestClockNumbers(t *testing.T) {
	for _, c := range [][2]string{
		{"Up to 40 hours, typically between 8am-5pm.", "До 40 часов, обычно с 8:00 до 17:00."},
		{"Between 1 a.m. and 10 a.m. Pacific time.", "С 1:00 до 10:00 по тихоокеанскому времени."},
		{"A table at 6:30pm, facts about 1k+ topics.", "Столик на 18:30, факты о 1000+ темах."},
	} {
		if p := Check(c[0], c[1], "ru"); len(p) != 0 {
			t.Errorf("%q: %v", c[0], p)
		}
	}
	if p := Check("Meet at 6pm.", "Встреча в 16:00.", "ru"); len(p) == 0 {
		t.Error("a wrong hour passed")
	}
}

// A piece a person accepted leaves out the parts it lacks; they are not
// added at the end of the chapter.
func TestAcceptedPiece(t *testing.T) {
	dir := t.TempDir()
	writeFiles(t, dir, map[string]string{"a.md": "# Start\n\nRun `tool` to begin the work on the project today.\n"})
	ask := func(_ context.Context, sys, user string) (string, error) {
		return tokenRe.ReplaceAllString(fakeTranslate(strings.SplitN(user, "\n\n---\n", 2)[0], "ru"), ""), nil
	}
	opt := Options{Out: t.TempDir(), Name: "R", Items: []Item{{Title: "a.md", Source: filepath.Join(dir, "a.md"), Own: true, Rel: "a.md", On: true}}, Model: "m"}
	if _, err := Build(context.Background(), opt, Deps{Ask: ask}); err != nil {
		t.Fatal(err)
	}
	wf, _ := filepath.Glob(filepath.Join(opt.Out, "Guide-r", "work", "*.ru.json"))
	raw, _ := os.ReadFile(wf[0])
	var w work
	json.Unmarshal(raw, &w)
	for i := range w.Probs {
		w.Probs[i] = nil
		w.Accepted = append(w.Accepted, true)
	}
	raw, _ = json.Marshal(w)
	os.WriteFile(wf[0], raw, 0o644)
	res, err := Build(context.Background(), opt, Deps{Ask: ask})
	if err != nil || res.Problems != 0 {
		t.Fatalf("%v %+v", err, res)
	}
	ch, _ := filepath.Glob(filepath.Join(opt.Out, "Guide-r", "chapters", "*.ru.md"))
	body, _ := os.ReadFile(ch[0])
	if strings.Contains(string(body), "TwinFM") || strings.Contains(string(body), "`tool`") {
		t.Errorf("dropped part added back:\n%s", body)
	}
}

// A failed PDF is reported by the run that failed, not by the next ones.
func TestPDFProblemNotKept(t *testing.T) {
	dir := t.TempDir()
	writeFiles(t, dir, map[string]string{"a.md": "# Start\n\nRun the tool to begin the work on the project today.\n"})
	ask := func(_ context.Context, sys, user string) (string, error) {
		return fakeTranslate(strings.SplitN(user, "\n\n---\n", 2)[0], "ru"), nil
	}
	opt := Options{Out: t.TempDir(), Name: "R", Items: []Item{{Title: "a.md", Source: filepath.Join(dir, "a.md"), Own: true, Rel: "a.md", On: true}}, Model: "m",
		PDF: true, Browser: filepath.Join(dir, "no-browser.exe")}
	if res, err := Build(context.Background(), opt, Deps{Ask: ask}); err != nil || res.Problems == 0 {
		t.Fatalf("printing without a browser: %v %+v", err, res)
	}
	opt.PDF = false
	if res, err := Build(context.Background(), opt, Deps{Ask: ask}); err != nil || res.Problems != 0 {
		t.Fatalf("old PDF problem kept: %v %+v", err, res)
	}
}

// A snap browser prints through ~/snap/<name>/common; it reads only the
// home folder's visible folders.
func TestSnapStage(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("snaps are Linux")
	}
	home := t.TempDir()
	t.Setenv("HOME", home)
	if got := snapStage("/snap/bin/chromium"); got != filepath.Join(home, "snap", "chromium", "common") {
		t.Errorf("stage %q", got)
	}
	if got := snapStage("/usr/bin/true"); got != "" {
		t.Errorf("not a snap: %q", got)
	}
	for dir, want := range map[string]bool{
		filepath.Join(home, "Guides", "x"):                    true,
		filepath.Join(home, ".local", "share", "twinfm", "g"): false,
		"/tmp/guide": false,
		home:         true,
	} {
		if got := snapReadable(dir); got != want {
			t.Errorf("snapReadable(%s) = %v", dir, got)
		}
	}
}

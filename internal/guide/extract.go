// Package guide builds a guide (a book) from articles: web pages, Markdown
// and PDF files, a git repository or a folder. The text of each article is
// taken by code, whole and unchanged; a model only translates it, piece by
// piece, and code checks every piece.
package guide

import (
	"bytes"
	"fmt"
	"net/url"
	"regexp"
	"strings"

	"golang.org/x/net/html"
	"golang.org/x/net/html/atom"
)

// Page is the readable part of a web page as Markdown.
type Page struct {
	Title    string
	Markdown string
	Images   []string // absolute addresses of the pictures, in order
}

// skipped elements never hold the article's text
var skipped = map[atom.Atom]bool{
	atom.Script: true, atom.Style: true, atom.Noscript: true, atom.Template: true,
	atom.Nav: true, atom.Footer: true, atom.Aside: true, atom.Form: true,
	atom.Button: true, atom.Select: true, atom.Input: true, atom.Textarea: true,
	atom.Svg: true, atom.Iframe: true, atom.Object: true, atom.Embed: true,
	atom.Dialog: true, atom.Menu: true,
}

// boilerplateIn are words that mark such blocks even inside a longer class
// name ("SiteBreadcrumb", "BreadcrumbNav-li", "cookieBanner")
var boilerplateIn = regexp.MustCompile(`(?i)(breadcrumb|cookie|navbar|sidebar|newsletter|advert|skip-?link|sr-only|visually-?hidden|share-?buttons|social-?(links|share))`)

// boilerplate marks blocks by class or id that are menus, banners and the like
var boilerplate = regexp.MustCompile(`(?i)(^|[\s_-])(nav|navbar|menu|sidebar|footer|header-nav|breadcrumbs?|cookie|banner|advert|ads|promo|share|social|comments?|related|subscribe|newsletter|toc-sidebar|skip-link|sr-only|visually-hidden)([\s_-]|$)`)

// ExtractHTML finds the article in a page and writes it as Markdown.
// base resolves relative links and pictures.
func ExtractHTML(src []byte, base *url.URL) (Page, error) {
	doc, err := html.Parse(bytes.NewReader(src))
	if err != nil {
		return Page{}, err
	}
	var p Page
	if t := find(doc, func(n *html.Node) bool { return n.DataAtom == atom.Title }); t != nil {
		p.Title = strings.TrimSpace(textOf(t))
	}
	root := mainNode(doc)
	if root == nil {
		return p, fmt.Errorf("the page has no text")
	}
	w := &mdWriter{base: base}
	w.block(root)
	p.Markdown = tidy(w.sb.String())
	p.Images = w.images
	if h := firstHeading(p.Markdown); h != "" {
		p.Title = h
	}
	return p, nil
}

// mainNode picks the element holding the article: <article> or <main>, the
// role=main element, else the block with the most paragraph text.
func mainNode(doc *html.Node) *html.Node {
	var arts []*html.Node
	walk(doc, func(n *html.Node) bool {
		if n.Type == html.ElementNode && (n.DataAtom == atom.Article || n.DataAtom == atom.Main || attr(n, "role") == "main") {
			arts = append(arts, n)
		}
		return true
	})
	best, bestLen := (*html.Node)(nil), 0
	for _, n := range arts {
		if l := len(strings.TrimSpace(textOf(n))); l > bestLen {
			best, bestLen = n, l
		}
	}
	if best != nil && bestLen > 200 {
		return best
	}
	body := find(doc, func(n *html.Node) bool { return n.DataAtom == atom.Body })
	if body == nil {
		return doc
	}
	// the block whose own paragraphs hold the most text
	score := map[*html.Node]int{}
	walk(body, func(n *html.Node) bool {
		if n.Type == html.ElementNode && (skipped[n.DataAtom] || isBoilerplate(n)) {
			return false
		}
		if n.Type == html.ElementNode && (n.DataAtom == atom.P || n.DataAtom == atom.Pre || n.DataAtom == atom.Li) && n.Parent != nil {
			score[n.Parent] += len(strings.TrimSpace(textOf(n)))
		}
		return true
	})
	for n, s := range score {
		if s > bestLen {
			best, bestLen = n, s
		}
	}
	if best == nil {
		return body
	}
	// climb while the parent adds headings or more text of its own
	for best.Parent != nil && best.Parent != body && best.Parent.DataAtom != atom.Html {
		if len(textOf(best.Parent)) > len(textOf(best))*3/2 {
			break
		}
		best = best.Parent
	}
	return best
}

func isBoilerplate(n *html.Node) bool {
	if attr(n, "aria-hidden") == "true" || attr(n, "hidden") != "" {
		return true
	}
	if r := attr(n, "role"); r == "navigation" || r == "banner" || r == "contentinfo" || r == "complementary" {
		return true
	}
	if r := strings.ToLower(attr(n, "aria-label")); strings.Contains(r, "breadcrumb") {
		return true
	}
	for _, v := range []string{attr(n, "class"), attr(n, "id")} {
		if boilerplate.MatchString(v) || boilerplateIn.MatchString(v) {
			return true
		}
	}
	return false
}

type mdWriter struct {
	sb     strings.Builder
	base   *url.URL
	images []string
	list   []listState
	quote  int
}

type listState struct {
	ordered bool
	n       int
}

func (w *mdWriter) linePrefix() string {
	p := strings.Repeat("> ", w.quote)
	if len(w.list) > 0 {
		p += strings.Repeat("   ", len(w.list))
	}
	return p
}

// para starts a new block: an empty line (inside quotes, a quoted one)
func (w *mdWriter) para() {
	s := w.sb.String()
	if s == "" || strings.HasSuffix(s, "\n\n") {
		return
	}
	if !strings.HasSuffix(s, "\n") {
		w.sb.WriteString("\n")
	}
	w.sb.WriteString(strings.TrimRight(strings.Repeat("> ", w.quote), " ") + "\n")
}

func (w *mdWriter) block(n *html.Node) {
	for c := n.FirstChild; c != nil; c = c.NextSibling {
		w.node(c)
	}
}

func (w *mdWriter) node(n *html.Node) {
	switch n.Type {
	case html.TextNode:
		t := collapse(n.Data)
		if t == "" {
			return
		}
		s := w.sb.String()
		if strings.HasSuffix(s, "\n") || s == "" {
			t = strings.TrimLeft(t, " ")
			if t == "" {
				return
			}
			w.sb.WriteString(w.linePrefix())
		}
		w.sb.WriteString(escapeMD(t))
		return
	case html.ElementNode:
	default:
		return
	}
	if skipped[n.DataAtom] || isBoilerplate(n) {
		return
	}
	switch n.DataAtom {
	case atom.H1, atom.H2, atom.H3, atom.H4, atom.H5, atom.H6:
		w.para()
		level := int(n.Data[1] - '0')
		t := strings.TrimSpace(collapse(inlineText(n)))
		if t != "" {
			w.sb.WriteString(w.linePrefix() + strings.Repeat("#", level) + " " + t + "\n")
		}
		w.para()
	case atom.P, atom.Div, atom.Section, atom.Header, atom.Figure, atom.Details, atom.Dl, atom.Article, atom.Main, atom.Center:
		w.para()
		w.block(n)
		w.para()
	case atom.Summary, atom.Dt, atom.Figcaption:
		w.para()
		w.sb.WriteString(w.linePrefix() + "**")
		w.sb.WriteString(strings.TrimSpace(collapse(inlineText(n))))
		w.sb.WriteString("**\n")
	case atom.Dd:
		w.para()
		w.block(n)
		w.para()
	case atom.Br:
		w.sb.WriteString("  \n")
	case atom.Hr:
		w.para()
		w.sb.WriteString(w.linePrefix() + "---\n")
		w.para()
	case atom.Pre:
		w.para()
		lang := codeLang(n)
		code := strings.TrimRight(preText(n), "\n")
		fence := "```"
		for strings.Contains(code, fence) {
			fence += "`"
		}
		pre := w.linePrefix()
		w.sb.WriteString(pre + fence + lang + "\n")
		for _, l := range strings.Split(code, "\n") {
			w.sb.WriteString(pre + l + "\n")
		}
		w.sb.WriteString(pre + fence + "\n")
		w.para()
	case atom.Code, atom.Kbd, atom.Samp, atom.Tt:
		t := preText(n)
		if strings.Contains(t, "\n") {
			w.para()
			w.sb.WriteString(w.linePrefix() + "```\n" + strings.TrimRight(t, "\n") + "\n```\n")
			w.para()
			return
		}
		tick := "`"
		for strings.Contains(t, tick) {
			tick += "`"
		}
		w.inline(tick + t + tick)
	case atom.Strong, atom.B:
		if t := strings.TrimSpace(collapse(inlineText(n))); t != "" {
			w.inline("**" + escapeMD(t) + "**")
		}
	case atom.Em, atom.I, atom.Cite:
		if t := strings.TrimSpace(collapse(inlineText(n))); t != "" {
			w.inline("*" + escapeMD(t) + "*")
		}
	case atom.A:
		href := w.resolve(attr(n, "href"))
		t := strings.TrimSpace(collapse(inlineText(n)))
		img := find(n, func(c *html.Node) bool { return c.DataAtom == atom.Img })
		switch {
		case img != nil && t == "":
			w.node(img)
		case t == "":
		case href == "" || strings.HasPrefix(href, "javascript:"):
			w.inline(escapeMD(t))
		default:
			w.inline("[" + escapeMD(t) + "](" + href + ")")
		}
	case atom.Img:
		src := attr(n, "src")
		if src == "" || strings.HasPrefix(src, "data:") {
			if s := attr(n, "data-src"); s != "" {
				src = s
			}
		}
		if src == "" || strings.HasPrefix(src, "data:") {
			return
		}
		src = w.resolve(src)
		w.images = append(w.images, src)
		w.inline("![" + escapeMD(attr(n, "alt")) + "](" + src + ")")
	case atom.Ul, atom.Ol:
		w.para()
		w.list = append(w.list, listState{ordered: n.DataAtom == atom.Ol})
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			if c.Type == html.ElementNode && c.DataAtom == atom.Li {
				w.item(c)
			}
		}
		w.list = w.list[:len(w.list)-1]
		w.para()
	case atom.Li:
		w.list = append(w.list, listState{})
		w.item(n)
		w.list = w.list[:len(w.list)-1]
	case atom.Blockquote:
		w.para()
		w.quote++
		w.block(n)
		w.quote--
		w.para()
	case atom.Table:
		w.para()
		w.table(n)
		w.para()
	default:
		w.block(n)
	}
}

func (w *mdWriter) inline(s string) {
	cur := w.sb.String()
	if strings.HasSuffix(cur, "\n") || cur == "" {
		w.sb.WriteString(w.linePrefix())
	}
	w.sb.WriteString(s)
}

func (w *mdWriter) item(li *html.Node) {
	st := &w.list[len(w.list)-1]
	st.n++
	marker := "- "
	if st.ordered {
		marker = fmt.Sprintf("%d. ", st.n)
	}
	cur := w.sb.String()
	if !strings.HasSuffix(cur, "\n") && cur != "" {
		w.sb.WriteString("\n")
	}
	w.sb.WriteString(strings.Repeat("> ", w.quote) + strings.Repeat("   ", len(w.list)-1) + marker)
	// the item's text goes on the marker's line: write children without
	// the line prefix for the first text
	inner := &mdWriter{base: w.base, list: append([]listState(nil), w.list...), quote: w.quote}
	inner.block(li)
	w.images = append(w.images, inner.images...)
	body := strings.TrimLeft(tidy(inner.sb.String()), " ")
	body = strings.TrimSpace(body)
	w.sb.WriteString(body + "\n")
}

func (w *mdWriter) table(t *html.Node) {
	var rows [][]string
	head := 0
	walk(t, func(n *html.Node) bool {
		if n.Type != html.ElementNode {
			return true
		}
		if n.DataAtom == atom.Table && n != t {
			return false
		}
		if n.DataAtom == atom.Tr {
			var row []string
			allTh := true
			for c := n.FirstChild; c != nil; c = c.NextSibling {
				if c.DataAtom == atom.Td || c.DataAtom == atom.Th {
					if c.DataAtom == atom.Td {
						allTh = false
					}
					cell := &mdWriter{base: w.base}
					cell.block(c)
					w.images = append(w.images, cell.images...)
					s := strings.Join(strings.Fields(strings.ReplaceAll(tidy(cell.sb.String()), "\n", " ")), " ")
					row = append(row, strings.ReplaceAll(s, "|", `\|`))
				}
			}
			if len(row) > 0 {
				if allTh && len(rows) == head {
					head++
				}
				rows = append(rows, row)
			}
			return false
		}
		return true
	})
	if len(rows) == 0 {
		return
	}
	cols := 0
	for _, r := range rows {
		cols = max(cols, len(r))
	}
	pre := w.linePrefix()
	writeRow := func(r []string) {
		for len(r) < cols {
			r = append(r, "")
		}
		w.sb.WriteString(pre + "| " + strings.Join(r, " | ") + " |\n")
	}
	if head == 0 {
		writeRow(rows[0])
		rows = rows[1:]
	} else {
		writeRow(rows[0])
		rows = rows[1:]
	}
	w.sb.WriteString(pre + "|" + strings.Repeat(" --- |", cols) + "\n")
	for _, r := range rows {
		writeRow(r)
	}
}

func (w *mdWriter) resolve(ref string) string {
	ref = strings.TrimSpace(ref)
	if ref == "" || w.base == nil {
		return ref
	}
	u, err := url.Parse(ref)
	if err != nil {
		return ref
	}
	if u.Scheme == "javascript" || u.Scheme == "mailto" {
		return ref
	}
	return w.base.ResolveReference(u).String()
}

func codeLang(pre *html.Node) string {
	for _, n := range []*html.Node{pre, find(pre, func(c *html.Node) bool { return c.DataAtom == atom.Code })} {
		if n == nil {
			continue
		}
		for _, c := range strings.Fields(attr(n, "class")) {
			for _, p := range []string{"language-", "lang-", "highlight-source-"} {
				if strings.HasPrefix(c, p) {
					return strings.TrimPrefix(c, p)
				}
			}
		}
		if l := attr(n, "data-lang"); l != "" {
			return l
		}
	}
	return ""
}

// preText is the text of a code block as it shows: line breaks kept.
func preText(n *html.Node) string {
	var sb strings.Builder
	var rec func(*html.Node)
	rec = func(n *html.Node) {
		switch {
		case n.Type == html.TextNode:
			sb.WriteString(n.Data)
		case n.Type == html.ElementNode && n.DataAtom == atom.Br:
			sb.WriteString("\n")
		default:
			for c := n.FirstChild; c != nil; c = c.NextSibling {
				rec(c)
			}
		}
	}
	rec(n)
	return sb.String()
}

func inlineText(n *html.Node) string {
	var sb strings.Builder
	walk(n, func(c *html.Node) bool {
		if c.Type == html.ElementNode && skipped[c.DataAtom] {
			return false
		}
		if c.Type == html.TextNode {
			sb.WriteString(c.Data)
		}
		return true
	})
	return sb.String()
}

func textOf(n *html.Node) string {
	var sb strings.Builder
	walk(n, func(c *html.Node) bool {
		if c.Type == html.ElementNode && (skipped[c.DataAtom] || isBoilerplate(c)) {
			return false
		}
		if c.Type == html.TextNode {
			sb.WriteString(c.Data)
		}
		return true
	})
	return sb.String()
}

var spaces = regexp.MustCompile(`[\s\x{00a0}]+`)

func collapse(s string) string { return spaces.ReplaceAllString(s, " ") }

var mdSpecial = regexp.MustCompile("([\\\\`*_\\[\\]])")

// escapeMD keeps page text from turning into Markdown markup.
func escapeMD(s string) string { return mdSpecial.ReplaceAllString(s, `\$1`) }

var manyBlank = regexp.MustCompile(`\n(\s*\n){2,}`)

func tidy(s string) string {
	lines := strings.Split(s, "\n")
	for i, l := range lines {
		lines[i] = strings.TrimRight(l, " \t")
		if strings.HasSuffix(l, "  ") && !strings.HasSuffix(lines[i], "  ") && strings.TrimSpace(l) != "" {
			lines[i] += "  " // a hard line break
		}
	}
	s = manyBlank.ReplaceAllString(strings.Join(lines, "\n"), "\n\n")
	return strings.TrimSpace(s) + "\n"
}

// firstHeading is the text's first level-one heading, outside code blocks
// (where "# " starts a comment).
func firstHeading(md string) string {
	inFence := false
	for _, l := range strings.Split(md, "\n") {
		if fenceLine.MatchString(l) {
			inFence = !inFence
			continue
		}
		if !inFence && strings.HasPrefix(l, "# ") {
			return strings.TrimSpace(l[2:])
		}
	}
	return ""
}

func attr(n *html.Node, key string) string {
	for _, a := range n.Attr {
		if a.Key == key {
			return a.Val
		}
	}
	return ""
}

func walk(n *html.Node, fn func(*html.Node) bool) {
	if !fn(n) {
		return
	}
	for c := n.FirstChild; c != nil; c = c.NextSibling {
		walk(c, fn)
	}
}

func find(n *html.Node, pred func(*html.Node) bool) *html.Node {
	var res *html.Node
	walk(n, func(c *html.Node) bool {
		if res != nil {
			return false
		}
		if c.Type == html.ElementNode && pred(c) {
			res = c
			return false
		}
		return true
	})
	return res
}

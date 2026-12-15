package guide

import (
	"context"
	"fmt"
	"net/url"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"go.yaml.in/yaml/v3"

	"twinfm/internal/platform"
)

// Item is one chapter to be: a web address or a file of the folder.
type Item struct {
	Title  string `json:"title"`
	Source string `json:"source"` // web address, or the file's full path
	Own    bool   `json:"own"`    // a documentation file of the folder or repository
	Rel    string `json:"rel"`    // for own files: the path inside the folder (slashes)
	From   string `json:"from"`   // where the link was found
	On     bool   `json:"on"`     // ticked in the checklist
	// Label is the document's name in the table of contents (MkDocs nav,
	// SUMMARY.md), the chapter's title when the document has no heading
	Label string `json:"label,omitempty"`
}

// Link is a link in a text, in the order it appears.
type Link struct {
	Text, Target string
}

var (
	fenceLine = regexp.MustCompile("^\\s*(```|~~~)")
	// inline code: within a paragraph (CommonMark's code spans do not
	// cross an empty line), so one unpaired backtick does not turn the
	// rest of a document inside out
	inlineCode = regexp.MustCompile("`+[^`\n]*(?:\n[^`\n]+)*`+")
	mdLink     = regexp.MustCompile(`(!?)\[((?:[^\[\]]|\[[^\]]*\])*)\]\(\s*<?([^)\s>]+)>?(?:\s+["'(][^)]*["')])?\s*\)`)
	refLink    = regexp.MustCompile(`(!?)\[([^\[\]]+)\]\[([^\[\]]*)\]`)
	refDef     = regexp.MustCompile(`(?m)^ {0,3}\[([^\]]+)\]:\s*<?(\S+?)>?(?:\s+.*)?$`)
	htmlHref   = regexp.MustCompile(`(?i)<a\s[^>]*href\s*=\s*["']([^"']+)["'][^>]*>(.*?)</a>`)
	urlTail    = regexp.MustCompile(`^\r?\n[ \t]*([^\s<>()\[\]"']*[^\s<>()\[\]"'.,;:!?])`)
	bareURL    = regexp.MustCompile(`(?:^|[\s(<])(https?://[^\s<>()\[\]"']+[^\s<>()\[\]"'.,;:!?])`)
	tagRe      = regexp.MustCompile(`<[^>]+>`)
)

// MarkdownLinks lists the links of a Markdown text in the order they come,
// leaving out pictures and what is inside code.
func MarkdownLinks(md string) []Link {
	defs := map[string]string{}
	for _, m := range refDef.FindAllStringSubmatch(md, -1) {
		defs[strings.ToLower(m[1])] = m[2]
	}
	type pos struct {
		at int
		l  Link
	}
	var found []pos
	inFence := false
	off := 0
	for _, line := range strings.SplitAfter(md, "\n") {
		start := off
		off += len(line)
		if fenceLine.MatchString(line) {
			inFence = !inFence
			continue
		}
		if inFence || refDef.MatchString(strings.TrimRight(line, "\r\n")) {
			continue
		}
		// blank out inline code, keeping offsets
		clean := inlineCode.ReplaceAllStringFunc(line, func(s string) string { return strings.Repeat(" ", len(s)) })
		taken := make([]bool, len(clean))
		mark := func(a, b int) {
			for i := a; i < b && i < len(taken); i++ {
				taken[i] = true
			}
		}
		for _, m := range mdLink.FindAllStringSubmatchIndex(clean, -1) {
			mark(m[0], m[1])
			if clean[m[2]:m[3]] == "!" {
				continue // a picture
			}
			text := clean[m[4]:m[5]]
			if strings.HasPrefix(strings.TrimSpace(text), "![") {
				continue // a badge: a picture inside a link
			}
			found = append(found, pos{start + m[0], Link{plainText(text), clean[m[6]:m[7]]}})
		}
		for _, m := range refLink.FindAllStringSubmatchIndex(clean, -1) {
			if taken[m[0]] {
				continue
			}
			mark(m[0], m[1])
			if clean[m[2]:m[3]] == "!" {
				continue
			}
			text, id := clean[m[4]:m[5]], clean[m[6]:m[7]]
			if id == "" {
				id = text
			}
			if t, ok := defs[strings.ToLower(id)]; ok {
				found = append(found, pos{start + m[0], Link{plainText(text), t}})
			}
		}
		for _, m := range htmlHref.FindAllStringSubmatchIndex(clean, -1) {
			if taken[m[0]] {
				continue
			}
			mark(m[0], m[1])
			inner := clean[m[4]:m[5]]
			if strings.Contains(strings.ToLower(inner), "<img") && strings.TrimSpace(tagRe.ReplaceAllString(inner, "")) == "" {
				continue
			}
			found = append(found, pos{start + m[0], Link{plainText(tagRe.ReplaceAllString(inner, "")), clean[m[2]:m[3]]}})
		}
		// addresses inside HTML tags are attributes (pictures, alt text),
		// not links: the tags are blanked, the positions stay
		bare := tagRe.ReplaceAllStringFunc(clean, func(t string) string { return strings.Repeat(" ", len(t)) })
		for _, m := range bareURL.FindAllStringSubmatchIndex(bare, -1) {
			if taken[m[2]] {
				continue
			}
			u := clean[m[2]:m[3]]
			if tail := clean[m[3]:]; strings.HasSuffix(u, "-") && strings.TrimRight(tail, "\r\n") == "" {
				// a manual page's text breaks a long address with a hyphen
				// at the line's end: "http://unicode.org/re-\n   ports/tr39/"
				if c := urlTail.FindStringSubmatch(tail + md[off:]); c != nil {
					u = u[:len(u)-1] + c[1]
				}
			}
			found = append(found, pos{start + m[2], Link{u, u}})
		}
	}
	sort.SliceStable(found, func(i, j int) bool { return found[i].at < found[j].at })
	out := make([]Link, len(found))
	for i, p := range found {
		out[i] = p.l
	}
	return out
}

func plainText(s string) string {
	s = strings.NewReplacer("**", "", "__", "", "`", "", "\\", "").Replace(s)
	return strings.Join(strings.Fields(s), " ")
}

var notArticle = regexp.MustCompile(`(?i)(shields\.io|badge|badgen\.net|travis-ci|circleci\.com|codecov\.io|coveralls\.io|goreportcard\.com|pkg\.go\.dev/badge|img\.shields|\.(png|jpe?g|gif|svg|webp|ico|zip|tar|gz|tgz|7z|exe|msi|dmg|deb|rpm|apk|mp4|mp3|woff2?)(\?|#|$)|^mailto:|^javascript:|^tel:)`)

// gitHubChrome are repository pages that are not documents.
var gitHubChrome = regexp.MustCompile(`^https?://(www\.)?github\.com/[^/]+/[^/]+/(issues|pulls|actions|releases|tags|stargazers|network|graphs|discussions|security|projects|wiki/_|fork|compare|commits|milestones|labels)(/|$|\?)|^https?://(www\.)?github\.com/(login|signup|sponsors|features|pricing|marketplace)(/|$|\?)`)

// IsArticle says whether a link may lead to something to read: not a
// picture, badge, download, anchor or a site's menu page.
func IsArticle(target string) bool {
	t := strings.TrimSpace(target)
	if t == "" || strings.HasPrefix(t, "#") || notArticle.MatchString(t) || gitHubChrome.MatchString(t) {
		return false
	}
	return true
}

// docExt are the files taken as documentation of a folder.
var docExt = map[string]bool{".md": true, ".markdown": true, ".mdx": true, ".rst": true, ".adoc": true, ".asciidoc": true, ".txt": true, ".pdf": true}

// plainDoc are documents written without an extension (README, INSTALL…),
// taken at the top of a folder and in its docs folders.
var plainDoc = regexp.MustCompile(`(?i)^(readme|install|usage|guide|tutorial|faq|getting_started|quickstart)$`)

// notDocs are files a guide hardly wants: they are listed, not ticked.
var notDocs = regexp.MustCompile(`(?i)^(license|licence|copying|notice|authors|contributors|code_of_conduct|security|changelog|changes|history|news|pull_request_template|issue_template|codeowners|funding)(\.|$)`)

var skipDirs = map[string]bool{".git": true, "node_modules": true, "vendor": true, "dist": true, "build": true, "target": true, "bin": true, "obj": true, "out": true, "__pycache__": true, "site-packages": true, ".venv": true, "venv": true, "third_party": true, "testdata": true}

// IsDocFile says whether a file name looks like documentation.
func IsDocFile(name string) bool { return docExt[strings.ToLower(filepath.Ext(name))] }

// docFiles lists the documentation files of a folder (slash paths, relative).
func docFiles(root string) []string {
	var out []string
	_ = filepath.WalkDir(root, func(p string, d os.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		name := d.Name()
		if d.IsDir() {
			if p != root && (skipDirs[strings.ToLower(name)] || strings.HasPrefix(name, ".")) {
				return filepath.SkipDir
			}
			return nil
		}
		rel, _ := filepath.Rel(root, p)
		rel = filepath.ToSlash(rel)
		if plainDoc.MatchString(name) && (!strings.Contains(rel, "/") || inDocsDir(rel)) {
			out = append(out, rel) // README without an extension, as older projects have it
			return nil
		}
		if !IsDocFile(name) {
			return nil
		}
		ext := strings.ToLower(filepath.Ext(name))
		// plain text files only from a docs folder or the top
		if ext == ".txt" && strings.Contains(rel, "/") && !inDocsDir(rel) {
			return nil
		}
		if ext == ".txt" && strings.EqualFold(name, "requirements.txt") || strings.EqualFold(name, "CMakeLists.txt") {
			return nil
		}
		out = append(out, rel)
		return nil
	})
	sort.Slice(out, func(i, j int) bool { return natLess(docKey(out[i]), docKey(out[j])) })
	return out
}

func inDocsDir(rel string) bool {
	for _, part := range strings.Split(path.Dir(rel), "/") {
		switch strings.ToLower(part) {
		case "doc", "docs", "documentation", "guide", "guides", "manual", "book", "wiki", "tutorial", "tutorials", "handbook":
			return true
		}
	}
	return false
}

// docKey makes a folder's index file (README, index) come before the rest
// of the folder, and a folder's own files before its subfolders.
func docKey(rel string) string {
	dir, name := path.Split(rel)
	base := strings.ToLower(strings.TrimSuffix(name, path.Ext(name)))
	prefix := "b"
	switch base {
	case "readme", "index", "_index", "intro", "introduction", "overview", "summary":
		prefix = "a"
	}
	// files sort before subfolders: "\x00" before any name
	return strings.ReplaceAll(dir, "/", "/\x01") + "\x00" + prefix + strings.ToLower(name)
}

// natLess compares with numbers as numbers: "2-x" before "10-x".
func natLess(a, b string) bool {
	for a != "" && b != "" {
		ad, bd := digitsPrefix(a), digitsPrefix(b)
		if ad != "" && bd != "" {
			ai, _ := strconv.ParseUint(strings.TrimLeft(ad, "0")+"0", 10, 64)
			bi, _ := strconv.ParseUint(strings.TrimLeft(bd, "0")+"0", 10, 64)
			if ai != bi {
				return ai < bi
			}
			a, b = a[len(ad):], b[len(bd):]
			continue
		}
		if a[0] != b[0] {
			return a[0] < b[0]
		}
		a, b = a[1:], b[1:]
	}
	return len(a) < len(b)
}

func digitsPrefix(s string) string {
	i := 0
	for i < len(s) && s[i] >= '0' && s[i] <= '9' {
		i++
	}
	return s[:i]
}

// CollectFolder orders a folder's documentation and the web links in it,
// as exactly as the folder tells:
//  1. a table of contents if there is one (mdBook/GitBook SUMMARY.md,
//     MkDocs mkdocs.yml nav, docsify _sidebar.md), else
//  2. README and then what it links to, in order, following the folder's
//     own documents the same way (depth first),
//  3. then the folder's other documentation files, numbers as numbers.
//
// Web links from the table of contents and README are ticked; those found
// in other documents are listed after the document, not ticked.
func CollectFolder(root string) ([]Item, error) {
	files := docFiles(root)
	if len(files) == 0 {
		return nil, fmt.Errorf("no documentation files (Markdown, PDF, text) in %s", root)
	}
	have := map[string]bool{}
	for _, f := range files {
		have[f] = true
	}
	c := &collector{root: root, have: have, seenDoc: map[string]bool{}, seenURL: map[string]bool{}}
	c.webRoots()
	readme := findReadme(files)
	if nav, from := c.tableOfContents(); len(nav) > 0 {
		if readme != "" && !contains(nav, readme) {
			c.addDoc(readme, "", true)
			c.linksOf(readme, true)
		}
		for _, rel := range nav {
			c.addDoc(rel, from, true)
			// the author put it in the contents: ticked even if it is a
			// LICENSE or a CODE_OF_CONDUCT
			if n := len(c.items); n > 0 && c.items[n-1].Rel == rel {
				c.items[n-1].On = true
			}
			c.linksOf(rel, false)
		}
	} else if readme != "" {
		c.follow(readme, "", true)
	}
	for _, f := range files {
		if !c.seenDoc[f] {
			c.addDoc(f, "", !notDocs.MatchString(path.Base(f)))
			c.linksOf(f, false)
		}
	}
	return c.items, nil
}

// label keeps the name the table of contents gives a document.
func (c *collector) label(rel, name string) {
	name = strings.TrimSpace(name)
	if name == "" || name == rel || isWeb(name) {
		return
	}
	if c.labels == nil {
		c.labels = map[string]string{}
	}
	if c.labels[rel] == "" {
		c.labels[rel] = name
	}
}

func contains(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}

func findReadme(files []string) string {
	for _, f := range files {
		if !strings.Contains(f, "/") && strings.HasPrefix(strings.ToLower(f), "readme.") {
			return f
		}
	}
	for _, f := range files {
		if !strings.Contains(f, "/") && strings.HasPrefix(strings.ToLower(f), "index.") {
			return f
		}
	}
	return ""
}

type collector struct {
	root    string
	have    map[string]bool
	seenDoc map[string]bool
	seenURL map[string]bool
	items   []Item
	web     []webRoot
	labels  map[string]string // the names the table of contents gives
}

// webRoot is where the folder's own documents are on the web: the site
// built from them (MkDocs site_url) or the repository's pages.
type webRoot struct {
	prefix string // without scheme and "www.", with a trailing slash
	dir    string // the folder of the documents ("docs"), for a site
	repo   bool
}

// webPath is an address without scheme, "www.", query and fragment, in
// its own case (paths in a repository are case-sensitive on Linux);
// webKey is the same in lower case, for comparing.
func webPath(u string) string {
	l := strings.SplitN(strings.SplitN(u, "#", 2)[0], "?", 2)[0]
	for _, p := range []string{"https://", "http://", "www."} {
		if len(l) >= len(p) && strings.EqualFold(l[:len(p)], p) {
			l = l[len(p):]
		}
	}
	return l
}

func webKey(u string) string { return strings.ToLower(webPath(u)) }

// webRoots finds the addresses of the folder's own documents: MkDocs'
// site_url and repo_url, and the clone's origin.
func (c *collector) webRoots() {
	add := func(u, dir string, repo bool) {
		if !isWeb(u) {
			return
		}
		k := strings.TrimSuffix(strings.TrimSuffix(webKey(u), "/"), ".git") + "/"
		if strings.Count(k, "/") < 1 || k == "/" {
			return
		}
		c.web = append(c.web, webRoot{prefix: k, dir: dir, repo: repo})
	}
	for _, n := range []string{"mkdocs.yml", "mkdocs.yaml"} {
		b, err := os.ReadFile(filepath.Join(c.root, n))
		if err != nil {
			continue
		}
		var doc yaml.Node
		if yaml.Unmarshal(b, &doc) != nil || len(doc.Content) == 0 || doc.Content[0].Kind != yaml.MappingNode {
			break
		}
		top := doc.Content[0]
		dir, site, repo := "docs", "", ""
		for i := 0; i+1 < len(top.Content); i += 2 {
			switch v := top.Content[i+1].Value; top.Content[i].Value {
			case "docs_dir":
				if v != "" {
					dir = path.Clean(v)
				}
			case "site_url":
				site = v
			case "repo_url":
				repo = v
			}
		}
		add(site, dir, false)
		add(repo, "", true)
		break
	}
	if b, err := os.ReadFile(filepath.Join(c.root, ".git", "config")); err == nil {
		if m := originURL.FindStringSubmatch(string(b)); m != nil {
			u := m[1]
			if g := sshRemote.FindStringSubmatch(u); g != nil {
				u = "https://" + g[1] + "/" + g[2]
			}
			add(u, "", true)
		}
	}
}

var (
	originURL = regexp.MustCompile(`(?s)\[remote "origin"\][^\[]*?url\s*=\s*(\S+)`)
	sshRemote = regexp.MustCompile(`^git@([^:]+):(.+)$`)
	repoPage  = regexp.MustCompile(`^(?:-/)?(?:blob|tree|raw|src)/[^/]+/(.+)$`)
)

// ownWeb turns a web address of one of the folder's own documents (its
// site, its repository page) into the document's path.
func (c *collector) ownWeb(target string) (string, bool) {
	orig := webPath(target)
	k := strings.ToLower(orig)
	for _, w := range c.web {
		if !strings.HasPrefix(k+"/", w.prefix) {
			continue
		}
		rest := strings.Trim((orig + "/")[len(w.prefix):], "/")
		if w.repo {
			m := repoPage.FindStringSubmatch(rest)
			if m == nil {
				continue
			}
			rest = m[1]
		} else {
			rest = strings.TrimSuffix(rest, ".html")
			rest = strings.TrimSuffix(rest, "/index")
			rest = path.Join(w.dir, rest)
		}
		// a document, another file of the folder, or a folder (a section
		// of the site): all are the folder's own, not articles to fetch
		if p, ok := c.local("", "/"+rest); ok {
			return p, true
		}
		if st, err := os.Stat(filepath.Join(c.root, filepath.FromSlash(rest))); err == nil && st.IsDir() {
			return path.Clean(rest), true
		}
	}
	return "", false
}

// OwnWeb gives a function that turns a web address of one of the folder's
// own documents (its MkDocs site, its repository pages) into the
// document's path in the folder.
func OwnWeb(root string) func(string) (string, bool) {
	have := map[string]bool{}
	for _, f := range docFiles(root) {
		have[f] = true
	}
	c := &collector{root: root, have: have}
	c.webRoots()
	return c.ownWeb
}

func (c *collector) addDoc(rel, from string, on bool) {
	if c.seenDoc[rel] {
		return
	}
	c.seenDoc[rel] = true
	c.items = append(c.items, Item{Title: rel, Source: filepath.Join(c.root, filepath.FromSlash(rel)), Own: true, Rel: rel, From: from, On: on && !notDocs.MatchString(path.Base(rel)), Label: c.labels[rel]})
}

func (c *collector) addURL(u, title, from string, on bool) {
	key := strings.TrimSuffix(strings.SplitN(u, "#", 2)[0], "/")
	if c.seenURL[key] {
		return
	}
	c.seenURL[key] = true
	if title == "" || title == u {
		title = u
	}
	c.items = append(c.items, Item{Title: title, Source: strings.SplitN(u, "#", 2)[0], From: from, On: on})
}

// follow adds a document, then what it links to in order; the folder's own
// documents it links to are followed the same way.
func (c *collector) follow(rel, from string, top bool) {
	if c.seenDoc[rel] {
		return
	}
	c.addDoc(rel, from, true)
	for _, l := range c.read(rel) {
		local, ok := c.local(rel, l.Target)
		if !ok {
			local, ok = c.ownWeb(l.Target)
		}
		if ok {
			if c.have[local] {
				c.follow(local, rel, false)
			}
			continue
		}
		if isWeb(l.Target) && IsArticle(l.Target) {
			c.addURL(l.Target, l.Text, rel, top)
		}
	}
}

// linksOf adds a document's web links (not its own documents).
func (c *collector) linksOf(rel string, on bool) {
	for _, l := range c.read(rel) {
		if _, ok := c.local(rel, l.Target); ok {
			continue
		}
		if _, ok := c.ownWeb(l.Target); ok {
			continue // the site built from the folder's own documents
		}
		if isWeb(l.Target) && IsArticle(l.Target) {
			c.addURL(l.Target, l.Text, rel, on)
		}
	}
}

func (c *collector) read(rel string) []Link {
	ext := strings.ToLower(path.Ext(rel))
	if ext == ".pdf" {
		return nil
	}
	b, err := os.ReadFile(filepath.Join(c.root, filepath.FromSlash(rel)))
	if err != nil {
		return nil
	}
	return MarkdownLinks(string(b))
}

// local turns a relative link in document rel into a path of the folder.
func (c *collector) local(rel, target string) (string, bool) {
	if isWeb(target) || strings.Contains(target, ":") || strings.HasPrefix(target, "#") || strings.HasPrefix(target, "//") {
		return "", false
	}
	t := strings.SplitN(strings.SplitN(target, "#", 2)[0], "?", 2)[0]
	if u, err := url.PathUnescape(t); err == nil {
		t = u
	}
	if t == "" {
		return "", false
	}
	var p string
	if strings.HasPrefix(t, "/") {
		p = path.Clean(strings.TrimPrefix(t, "/"))
	} else {
		p = path.Clean(path.Join(path.Dir(rel), t))
	}
	if strings.HasPrefix(p, "../") || p == ".." {
		return "", false
	}
	if c.have[p] {
		return p, true
	}
	// a link to a folder means its README or index
	for _, idx := range []string{"README.md", "readme.md", "index.md", "README.markdown"} {
		if q := path.Join(p, idx); c.have[q] {
			return q, true
		}
	}
	// docsify and some sites leave ".md" out
	if c.have[p+".md"] {
		return p + ".md", true
	}
	if st, err := os.Stat(filepath.Join(c.root, filepath.FromSlash(p))); err == nil && !st.IsDir() {
		return p, true // a file of the folder, not documentation (code, picture)
	}
	return "", false
}

func isWeb(s string) bool {
	l := strings.ToLower(s)
	return strings.HasPrefix(l, "http://") || strings.HasPrefix(l, "https://")
}

// tableOfContents reads the folder's table of contents, if it has one, and
// gives its documents in order and the contents file's name.
func (c *collector) tableOfContents() ([]string, string) {
	if nav := c.mkdocsNav(); len(nav) > 0 {
		return nav, "mkdocs.yml"
	}
	for _, f := range []string{"SUMMARY.md", "src/SUMMARY.md", "docs/SUMMARY.md", "book/SUMMARY.md", "_sidebar.md", "docs/_sidebar.md"} {
		if !c.have[f] {
			continue
		}
		var nav []string
		seen := map[string]bool{}
		for _, l := range c.read(f) {
			if p, ok := c.local(f, l.Target); ok && c.have[p] && !seen[p] {
				seen[p] = true
				nav = append(nav, p)
				c.label(p, l.Text)
			}
		}
		if len(nav) > 0 {
			c.seenDoc[f] = true // the contents itself is not a chapter
			return nav, f
		}
	}
	return nil, ""
}

func (c *collector) mkdocsNav() []string {
	var b []byte
	var err error
	for _, n := range []string{"mkdocs.yml", "mkdocs.yaml"} {
		if b, err = os.ReadFile(filepath.Join(c.root, n)); err == nil {
			break
		}
	}
	if err != nil {
		return nil
	}
	// a yaml.Node keeps the order of the entries and does not stumble on
	// MkDocs' own tags (!!python/name:…)
	var doc yaml.Node
	if yaml.Unmarshal(b, &doc) != nil || len(doc.Content) == 0 || doc.Content[0].Kind != yaml.MappingNode {
		return nil
	}
	top := doc.Content[0]
	dir := "docs"
	var nav *yaml.Node
	for i := 0; i+1 < len(top.Content); i += 2 {
		switch top.Content[i].Value {
		case "docs_dir":
			if v := top.Content[i+1].Value; v != "" {
				dir = path.Clean(v)
			}
		case "nav":
			nav = top.Content[i+1]
		}
	}
	if nav == nil {
		return nil
	}
	var out []string
	seen := map[string]bool{}
	var rec func(n *yaml.Node, label string)
	rec = func(n *yaml.Node, label string) {
		switch n.Kind {
		case yaml.ScalarNode:
			t := n.Value
			if isWeb(t) {
				c.addURL(t, "", "mkdocs.yml", true)
				return
			}
			p := path.Clean(path.Join(dir, t))
			if !c.have[p] {
				for _, idx := range []string{"index.md", "README.md"} {
					if c.have[path.Join(p, idx)] {
						p = path.Join(p, idx)
						break
					}
				}
			}
			if c.have[p] && !seen[p] {
				seen[p] = true
				out = append(out, p)
				c.label(p, label)
			}
		case yaml.SequenceNode:
			for _, x := range n.Content {
				rec(x, "")
			}
		case yaml.MappingNode: // "Title: page.md" or "Section: [...]"
			for i := 1; i < len(n.Content); i += 2 {
				rec(n.Content[i], n.Content[i-1].Value)
			}
		}
	}
	rec(nav, "")
	return out
}

// IsRepo says whether an address is a git repository to clone (not a page
// or file in it).
func IsRepo(s string) bool {
	s = strings.TrimSpace(s)
	if strings.HasPrefix(s, "git@") || strings.HasSuffix(s, ".git") {
		return true
	}
	u, err := url.Parse(s)
	if err != nil || !isWeb(s) {
		return false
	}
	parts := strings.Split(strings.Trim(u.Path, "/"), "/")
	switch strings.TrimPrefix(u.Host, "www.") {
	case "github.com", "gitlab.com", "codeberg.org", "bitbucket.org":
		return len(parts) == 2 || (len(parts) == 4 && parts[2] == "tree")
	}
	return false
}

// Clone fetches a repository's last version into dir (git clone --depth 1).
func Clone(ctx context.Context, repo, dir string) error {
	repo = strings.TrimSpace(repo)
	branch := ""
	if u, err := url.Parse(repo); err == nil && isWeb(repo) {
		parts := strings.Split(strings.Trim(u.Path, "/"), "/")
		if len(parts) == 4 && parts[2] == "tree" {
			branch = parts[3]
			u.Path = "/" + parts[0] + "/" + parts[1]
			repo = u.String()
		}
	}
	args := []string{"clone", "--depth", "1", "--quiet"}
	if branch != "" {
		args = append(args, "--branch", branch)
	}
	args = append(args, "--", repo, dir)
	cmd := exec.CommandContext(ctx, "git", args...)
	cmd.Env = append(os.Environ(), "GIT_TERMINAL_PROMPT=0")
	platform.HideWindow(cmd)
	if out, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("git clone %s: %v: %s", repo, err, strings.TrimSpace(string(out)))
	}
	return nil
}

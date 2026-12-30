package ui

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"unicode"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"

	"twinfm/internal/ai"
	"twinfm/internal/media"
	"twinfm/internal/semindex"
	"twinfm/internal/vfs"
)

// Search by meaning (Alt+Shift+F): a local embedding model turns the
// folder's files into vectors once (kept in the cache, updated for what
// changed), then a question in words finds the files closest to it, even
// without the same words. Nothing leaves the computer.

type semView struct {
	a      *App
	frame  *docFrame
	f      vfs.FS
	dir    string // the folder searched (vfs path)
	ix     *semindex.Index
	c      *ai.Client
	qpre   string
	ready  bool
	hits   []semindex.Hit
	sel    int      // the marked hit: Enter shows it; -1 none
	asked  string   // the query the hits answer
	words  []string // the question's words, to light up in the snippets
	ctx    context.Context
	cancel context.CancelFunc

	query  *dlgEntry
	list   *widget.List
	status *widget.Label
}

// pdfText reads the text of the first pages of a PDF.
func pdfText(path string) string {
	p, err := media.OpenPDF(path)
	if err != nil {
		return ""
	}
	defer p.Close()
	var sb strings.Builder
	for i := 0; i < p.Pages() && i < 40 && sb.Len() < semindex.MaxRead; i++ {
		if t, err := p.Text(i); err == nil {
			sb.WriteString(t)
			sb.WriteByte('\n')
		}
	}
	return sb.String()
}

func semCacheDir() string {
	d, err := os.UserCacheDir()
	if err != nil {
		d = os.TempDir()
	}
	return filepath.Join(d, "twinfm")
}

func (a *App) searchByMeaning() {
	p := a.activePanel()
	t := p.tab()
	lp, ok := t.fs.(vfs.LocalPather)
	if !ok {
		a.info(tr("Search by meaning"), tr("Search by meaning works in local folders."))
		return
	}
	f, dir := t.fs, t.path
	root := lp.LocalPath(dir)
	a.withAIFor("embeddings", tr("the folder's files, to the embedding model"), 0, func(c *ai.Client) {
		a.showSemSearch(f, dir, root, c)
	}, a.focusActive)
}

func (a *App) showSemSearch(f vfs.FS, dir, root string, c *ai.Client) *semView {
	docPre, qPre := semindex.Prefixes(c.Model)
	v := &semView{sel: -1, a: a, f: f, dir: dir, c: c, qpre: qPre, ix: semindex.Open(semCacheDir(), root, c.Model)}
	v.ctx, v.cancel = context.WithCancel(context.Background())
	fr := newDocFrame(a)
	fr.owner = v
	v.frame = fr
	fr.onClosed = v.cancel
	closeB := widget.NewButtonWithIcon("", theme.CancelIcon(), fr.Close)
	closeB.Importance = widget.LowImportance
	header, _ := docHeader(fmt.Sprintf(tr("Search by meaning — %s"), vfs.Base(dir)), closeB)
	v.query = newDlgEntry()
	v.query.SetPlaceHolder(tr("Describe what you are looking for, in your words (Enter searches)"))
	v.query.onEnter = func() {
		// Enter shows the marked hit of this query; a new query searches
		if v.sel >= 0 && v.sel < len(v.hits) && strings.TrimSpace(v.query.Text) == v.asked {
			v.open(v.sel)
			return
		}
		v.search()
	}
	v.query.keys = map[fyne.KeyName]func(){
		fyne.KeyDown: func() { v.mark(v.sel + 1) },
		fyne.KeyUp:   func() { v.mark(v.sel - 1) },
	}
	v.query.onEsc = fr.Close
	v.status = widget.NewLabel("")
	v.status.Truncation = fyne.TextTruncateEllipsis
	v.list = widget.NewList(func() int { return len(v.hits) },
		func() fyne.CanvasObject {
			// one rich text per hit: name and score on the first line, the
			// snippet right under it (two labels left a wide gap)
			// made with both lines so the list gives each row their height
			rt := widget.NewRichText(hitSegments(semindex.Hit{Rel: "x", Snippet: "x"}, nil)...)
			rt.Truncation = fyne.TextTruncateEllipsis
			return rt
		},
		func(i widget.ListItemID, o fyne.CanvasObject) {
			rt := o.(*widget.RichText)
			rt.Segments = hitSegments(v.hits[i], v.words)
			if i == v.sel {
				rt.Segments = append([]widget.RichTextSegment{&widget.TextSegment{Text: "▶ ", Style: widget.RichTextStyle{Inline: true, ColorName: theme.ColorNamePrimary, TextStyle: fyne.TextStyle{Bold: true}}}}, rt.Segments...)
			}
			rt.Refresh()
		})
	v.list.OnSelected = func(i widget.ListItemID) { v.open(i) }
	fr.SetContent(container.NewBorder(container.NewVBox(header, v.query, v.status), nil, nil, nil, v.list))
	fr.focusObj = v.query
	a.activePanel().other().openDoc(fr)
	fr.focus()
	v.query.SetText(a.takeSearchSeed()) // from the search window (Ctrl+F)
	v.index(docPre)
	return v
}

// index brings the folder's index up to date.
func (v *semView) index(docPre string) {
	v.status.SetText(fmt.Sprintf(tr("Indexing with %s…"), v.c.Model))
	ctx := v.ctx
	go func() {
		err := v.ix.Update(ctx, v.c.Embed, pdfText, docPre, func(done, total int) {
			uiDo(func() {
				if ctx.Err() == nil && total > 0 {
					v.status.SetText(fmt.Sprintf(tr("Indexing with %s: %d of %d files (once; then only what changes)"), v.c.Model, done, total))
				}
			})
		})
		uiDo(func() {
			if ctx.Err() != nil {
				return
			}
			if err != nil {
				v.status.SetText("")
				v.a.aiError(err)
				return
			}
			v.ready = true
			msg := fmt.Sprintf(tr("Ready: %s, model %s. Enter searches."), v.ix.String(), v.c.Model)
			if v.ix.Capped() {
				msg += "\n" + fmt.Sprintf(tr("The folder has more files than the index holds (%d): files with text went in first, the rest were left out. Start the search in a smaller folder to search them."), semindex.MaxFiles)
			}
			if !semindex.Multilingual(v.c.Model) {
				msg += "\n" + fmt.Sprintf(tr("%s matches a query poorly with files in another language (a Russian query, English files): bge-m3 knows many languages (ollama pull bge-m3), set it in AI settings."), v.c.Model)
			}
			v.status.SetText(msg)
			if strings.TrimSpace(v.query.Text) != "" {
				v.search()
			}
		})
	}()
}

func (v *semView) search() {
	q := strings.TrimSpace(v.query.Text)
	if q == "" {
		return
	}
	if !v.ready {
		v.status.SetText(tr("Still indexing: the search runs when it is done."))
		return
	}
	ctx := v.ctx
	v.status.SetText(tr("Searching…"))
	go func() {
		vecs, err := v.c.Embed(ctx, []string{v.qpre + q})
		uiDo(func() {
			if ctx.Err() != nil {
				return
			}
			if err != nil {
				v.status.SetText("")
				v.a.aiError(err)
				return
			}
			v.hits = v.ix.Search(vecs[0], 50)
			v.words = queryWords(q)
			v.list.UnselectAll()
			v.sel, v.asked = 0, strings.TrimSpace(v.query.Text)
			if len(v.hits) == 0 {
				v.sel = -1
			}
			v.list.Refresh()
			v.list.ScrollToTop()
			v.status.SetText(fmt.Sprintf(tr("%d closest files. ↑ ↓ mark one, Enter or a click shows it in the panel."), len(v.hits)))
		})
	}()
}

// mark moves the mark to hit i.
func (v *semView) mark(i int) {
	if len(v.hits) == 0 {
		return
	}
	v.sel = max(0, min(i, len(v.hits)-1))
	v.list.Refresh()
	v.list.ScrollTo(v.sel)
}

// open shows a found file in the panel next to the results.
func (v *semView) open(i int) {
	if i < 0 || i >= len(v.hits) {
		return
	}
	parts := strings.Split(v.hits[i].Rel, "/")
	full := v.f.Join(append([]string{v.dir}, parts...)...)
	p := v.frame.panel.other()
	p.showFiles()
	p.navigate(v.f, v.f.Parent(full), nil, parts[len(parts)-1])
	p.focus()
}

// hitSegments lays out one hit: the file and its score, then the snippet
// with the words that look like the question's words lit up.
func hitSegments(h semindex.Hit, words []string) []widget.RichTextSegment {
	segs := []widget.RichTextSegment{
		&widget.TextSegment{Text: h.Rel + "   ", Style: widget.RichTextStyle{Inline: true, TextStyle: fyne.TextStyle{Bold: true}}},
		&widget.TextSegment{Text: fmt.Sprintf("%.0f%%", h.Score*100), Style: widget.RichTextStyle{ColorName: theme.ColorNamePrimary, TextStyle: fyne.TextStyle{Bold: true}}},
	}
	plain := widget.RichTextStyle{Inline: true, SizeName: theme.SizeNameCaptionText}
	lit := widget.RichTextStyle{Inline: true, SizeName: theme.SizeNameCaptionText, ColorName: theme.ColorNamePrimary, TextStyle: fyne.TextStyle{Bold: true}}
	var run strings.Builder
	flush := func() {
		if run.Len() > 0 {
			segs = append(segs, &widget.TextSegment{Text: run.String(), Style: plain})
			run.Reset()
		}
	}
	for _, part := range splitWords(h.Snippet) {
		if matchesWord(part, words) {
			flush()
			segs = append(segs, &widget.TextSegment{Text: part, Style: lit})
		} else {
			run.WriteString(part)
		}
	}
	flush()
	if len(segs) == 2 {
		segs = append(segs, &widget.TextSegment{Text: " ", Style: plain})
	}
	return segs
}

// splitWords cuts text into words and the runs between them, keeping all.
func splitWords(t string) []string {
	var out []string
	start, inWord := 0, false
	for i, r := range t {
		w := unicode.IsLetter(r) || unicode.IsDigit(r)
		if i > 0 && w != inWord {
			out = append(out, t[start:i])
			start = i
		}
		inWord = w
	}
	if start < len(t) {
		out = append(out, t[start:])
	}
	return out
}

var stopWords = map[string]bool{
	"the": true, "and": true, "for": true, "with": true, "where": true, "what": true, "which": true, "who": true, "how": true,
	"that": true, "this": true, "from": true, "about": true, "are": true, "was": true, "can": true, "find": true, "file": true, "files": true,
	"где": true, "что": true, "как": true, "это": true, "для": true, "или": true, "файл": true, "файлы": true, "найди": true, "про": true,
}

// queryWords keeps the question's words worth lighting up.
func queryWords(q string) []string {
	var out []string
	for _, w := range splitWords(strings.ToLower(q)) {
		r := []rune(w)
		if len(r) >= 3 && unicode.IsLetter(r[0]) && !stopWords[w] {
			out = append(out, w)
		}
	}
	return out
}

// matchesWord says whether a snippet word looks like one of the question's
// words: the same beginning, so "rent" lights up "rental" and "pay" "pays".
func matchesWord(part string, words []string) bool {
	p := []rune(strings.ToLower(part))
	if len(p) < 3 || !unicode.IsLetter(p[0]) {
		return false
	}
	for _, w := range words {
		q := []rune(w)
		n := 0
		for n < len(p) && n < len(q) && p[n] == q[n] {
			n++
		}
		if n == len(q) || n >= 5 || (n >= 4 && n >= len(p)) {
			return true
		}
	}
	return false
}

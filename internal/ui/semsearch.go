package ui

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"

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
	v := &semView{a: a, f: f, dir: dir, c: c, qpre: qPre, ix: semindex.Open(semCacheDir(), root, c.Model)}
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
	v.query.onEnter = v.search
	v.query.onEsc = fr.Close
	v.status = widget.NewLabel("")
	v.status.Truncation = fyne.TextTruncateEllipsis
	v.list = widget.NewList(func() int { return len(v.hits) },
		func() fyne.CanvasObject {
			name := widget.NewLabel("")
			name.TextStyle.Bold = true
			name.Truncation = fyne.TextTruncateEllipsis
			snip := widget.NewLabel("")
			snip.Truncation = fyne.TextTruncateEllipsis
			snip.Importance = widget.LowImportance
			return container.NewVBox(name, snip)
		},
		func(i widget.ListItemID, o fyne.CanvasObject) {
			h := v.hits[i]
			box := o.(*fyne.Container)
			box.Objects[0].(*widget.Label).SetText(fmt.Sprintf("%s   %.0f%%", h.Rel, h.Score*100))
			box.Objects[1].(*widget.Label).SetText(h.Snippet)
		})
	v.list.OnSelected = func(i widget.ListItemID) { v.open(i) }
	fr.SetContent(container.NewBorder(container.NewVBox(header, v.query, v.status), nil, nil, nil, v.list))
	fr.focusObj = v.query
	a.activePanel().other().openDoc(fr)
	fr.focus()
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
			v.status.SetText(fmt.Sprintf(tr("Ready: %s, model %s. Enter searches."), v.ix.String(), v.c.Model))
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
			v.list.UnselectAll()
			v.list.Refresh()
			v.list.ScrollToTop()
			v.status.SetText(fmt.Sprintf(tr("%d closest files. Enter or a click shows one in the panel."), len(v.hits)))
		})
	}()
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

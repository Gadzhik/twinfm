package ui

import (
	"context"
	"fmt"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"

	"twinfm/internal/ftindex"
	"twinfm/internal/semindex"
	"twinfm/internal/vfs"
)

// Search the words in files (Ctrl+Alt+W): a word index of the folder (or
// of a folder above it indexed before) finds at once the files with all
// the words of the question, "a phrase", none of the -excluded; each hit
// shows the place in its text. The index is brought up to date first,
// reading only what changed.

// ftCacheDir is where indexes are kept (tests set their own).
var ftCacheDir = func() string { return filepath.Join(semCacheDir(), "ftindex") }

const (
	ftLimit    = 1000 // files listed
	ftSnippets = 200  // of them with the place in the text (phrases checked)
)

type ftHit struct {
	ftindex.Hit
	snippet string
}

type ftView struct {
	a      *App
	frame  *docFrame
	f      vfs.FS
	root   string // the indexed folder (vfs path)
	sub    string // the folder searched, below root ("" all)
	ix     *ftindex.Index
	ready  bool
	hits   []ftHit
	sel    int
	asked  string
	words  []string
	gen    int
	ctx    context.Context
	cancel context.CancelFunc

	query  *dlgEntry
	list   *widget.List
	status *widget.Label
}

// ftRoot finds the indexed folder at or above dir; else dir itself.
func (a *App) ftRoot(dir string) (root, sub string) {
	best := ""
	for _, r := range a.cfg.TextIndexes {
		if (samePath(r, dir) || pathBelow(dir, r)) && len(r) > len(best) {
			best = r
		}
	}
	if best == "" {
		return dir, ""
	}
	rel, err := filepath.Rel(best, dir)
	if err != nil || rel == "." {
		rel = ""
	}
	return best, filepath.ToSlash(rel)
}

// pathBelow says whether p is inside dir (letters' case ignored on
// Windows, as its file systems do).
func pathBelow(p, dir string) bool {
	pre := strings.TrimRight(dir, `/\`) + string(filepath.Separator)
	if runtime.GOOS == "windows" {
		return strings.HasPrefix(strings.ToLower(p), strings.ToLower(pre))
	}
	return strings.HasPrefix(p, pre)
}

func (a *App) searchWords() {
	t := a.activePanel().tab()
	lp, ok := t.fs.(vfs.LocalPather)
	if !ok || t.fs.Scheme() != "local" || len(t.stack) > 0 {
		a.info(tr("Search the words in files"), tr("The word index works in folders on this computer's drives."))
		return
	}
	root, sub := a.ftRoot(lp.LocalPath(t.path))
	a.showWordSearch(t.fs, vfs.FromOS(root), root, sub)
}

func (a *App) showWordSearch(f vfs.FS, rootVP, root, sub string) *ftView {
	v := &ftView{a: a, f: f, root: rootVP, sub: sub, sel: -1, ix: ftindex.Open(ftCacheDir(), root)}
	v.ctx, v.cancel = context.WithCancel(context.Background())
	fr := newDocFrame(a)
	fr.owner = v
	v.frame = fr
	fr.onClosed = v.cancel
	closeB := widget.NewButtonWithIcon("", theme.CancelIcon(), fr.Close)
	closeB.Importance = widget.LowImportance
	forget := widget.NewButton(tr("Forget the index"), v.forget)
	forget.Importance = widget.LowImportance
	where := filepath.Base(root)
	if sub != "" {
		where += "/" + sub
	}
	header, _ := docHeader(fmt.Sprintf(tr("Words in files — %s"), where), forget, closeB)
	v.query = newDlgEntry()
	v.query.SetPlaceHolder(tr(`Words the files must have, "an exact phrase", -a word they must not (Enter searches)`))
	v.query.onEnter = func() {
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
	v.status.Wrapping = fyne.TextWrapWord
	v.list = widget.NewList(func() int { return len(v.hits) },
		func() fyne.CanvasObject {
			rt := widget.NewRichText(v.segments(ftHit{Hit: ftindex.Hit{Rel: "x"}, snippet: "x"})...)
			rt.Truncation = fyne.TextTruncateEllipsis
			return rt
		},
		func(i widget.ListItemID, o fyne.CanvasObject) {
			rt := o.(*widget.RichText)
			rt.Segments = v.segments(v.hits[i])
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
	v.update(root)
	return v
}

// update brings the index up to date and keeps its folder in the list.
func (v *ftView) update(root string) {
	first := v.ix.Len() == 0
	if first {
		v.status.SetText(tr("Making the word index of the folder: once, then only what changes is read again…"))
	} else {
		v.status.SetText(tr("Bringing the index up to date…"))
	}
	ctx := v.ctx
	start := time.Now()
	go func() {
		err := v.ix.Update(ctx, pdfText, func(done, total int) {
			uiDo(func() {
				if ctx.Err() == nil && total > 0 && done%20 == 0 {
					v.status.SetText(fmt.Sprintf(tr("Reading the files' text: %d of %d (once; then only what changes)"), done, total))
				}
			})
		})
		if err == nil {
			err = v.ix.Save()
		}
		uiDo(func() {
			if ctx.Err() != nil {
				return
			}
			if err != nil {
				v.status.SetText(err.Error())
				return
			}
			v.ready = true
			found := false
			for _, r := range v.a.cfg.TextIndexes {
				found = found || samePath(r, root)
			}
			if !found {
				v.a.cfg.TextIndexes = append(v.a.cfg.TextIndexes, root)
				_ = v.a.cfg.Save()
			}
			msg := fmt.Sprintf(tr("Ready: %s with text in the index (%s). Enter searches."), plural(v.ix.Len(), "file"), time.Since(start).Round(100*time.Millisecond))
			if v.ix.Capped() {
				msg += " " + fmt.Sprintf(tr("The folder has more than %d such files: the rest are not in the index."), ftindex.MaxFiles)
			}
			v.status.SetText(msg)
			if strings.TrimSpace(v.query.Text) != "" {
				v.search()
			}
		})
	}()
}

func (v *ftView) search() {
	text := strings.TrimSpace(v.query.Text)
	q := ftindex.Parse(text)
	if q.Empty() {
		return
	}
	if !v.ready {
		v.status.SetText(tr("Still reading the files: the search runs when it is done."))
		return
	}
	v.gen++
	gen, ctx := v.gen, v.ctx
	start := time.Now()
	found := v.ix.Search(q, v.sub, ftLimit)
	v.status.SetText(tr("Searching…"))
	go func() {
		var hits []ftHit
		for i, h := range found {
			if ctx.Err() != nil {
				return
			}
			if i >= ftSnippets {
				if len(q.Phrases) > 0 {
					break // a phrase is checked in the text: only so many
				}
				hits = append(hits, ftHit{Hit: h})
				continue
			}
			sn, ok := ftindex.Snippet(semindex.FileText(h.Path, pdfText), q, 160)
			if !ok {
				continue // the words are there, not the phrase
			}
			hits = append(hits, ftHit{Hit: h, snippet: sn})
		}
		uiDo(func() {
			if ctx.Err() != nil || gen != v.gen {
				return
			}
			v.hits, v.asked, v.words = hits, text, q.All()
			v.sel = 0
			if len(hits) == 0 {
				v.sel = -1
			}
			v.list.UnselectAll()
			v.list.Refresh()
			v.list.ScrollToTop()
			msg := fmt.Sprintf(tr("%s found (%s). ↑ ↓ mark one, Enter or a click shows it in the panel."), plural(len(hits), "file"), time.Since(start).Round(time.Millisecond))
			if len(found) == ftLimit || len(q.Phrases) > 0 && len(found) > ftSnippets {
				msg += " " + tr("Only the first are listed: add a word to narrow it.")
			}
			v.status.SetText(msg)
		})
	}()
}

func (v *ftView) mark(i int) {
	if len(v.hits) == 0 {
		return
	}
	v.sel = max(0, min(i, len(v.hits)-1))
	v.list.Refresh()
	v.list.ScrollTo(v.sel)
}

func (v *ftView) open(i int) {
	if i < 0 || i >= len(v.hits) {
		return
	}
	parts := strings.Split(v.hits[i].Rel, "/")
	full := v.f.Join(append([]string{v.root}, parts...)...)
	p := v.frame.panel.other()
	p.showFiles()
	p.navigate(v.f, v.f.Parent(full), nil, parts[len(parts)-1])
	p.focus()
}

// forget deletes the index and takes its folder off the list.
func (v *ftView) forget() {
	v.cancel()
	_ = v.ix.Remove()
	var keep []string
	for _, r := range v.a.cfg.TextIndexes {
		if !samePath(r, v.ix.Root) {
			keep = append(keep, r)
		}
	}
	v.a.cfg.TextIndexes = keep
	_ = v.a.cfg.Save()
	v.frame.Close()
	v.a.activePanel().holdNote(fmt.Sprintf(tr("The word index of %s is deleted"), v.ix.Root))
}

// segments lays out a hit: the file, its folder and date, then the place
// in its text with the question's words lit up.
func (v *ftView) segments(h ftHit) []widget.RichTextSegment {
	segs := []widget.RichTextSegment{
		&widget.TextSegment{Text: filepath.Base(h.Rel) + "   ", Style: widget.RichTextStyle{Inline: true, TextStyle: fyne.TextStyle{Bold: true}}},
	}
	info := h.Mod.Format("2006-01-02")
	if d := filepath.Dir(h.Rel); d != "." {
		info = d + "   ·   " + info
	}
	segs = append(segs, &widget.TextSegment{Text: info, Style: widget.RichTextStyle{ColorName: theme.ColorNamePlaceHolder}})
	plain := widget.RichTextStyle{Inline: true, SizeName: theme.SizeNameCaptionText}
	lit := widget.RichTextStyle{Inline: true, SizeName: theme.SizeNameCaptionText, ColorName: theme.ColorNamePrimary, TextStyle: fyne.TextStyle{Bold: true}}
	var run strings.Builder
	flush := func() {
		if run.Len() > 0 {
			segs = append(segs, &widget.TextSegment{Text: run.String(), Style: plain})
			run.Reset()
		}
	}
	for _, part := range splitWords(h.snippet) {
		w := ftindex.Fold(part)
		hit := false
		for _, q := range v.words {
			hit = hit || strings.HasPrefix(w, q)
		}
		if hit {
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

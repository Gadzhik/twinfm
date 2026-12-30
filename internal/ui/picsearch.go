package ui

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"

	"twinfm/internal/ai"
	"twinfm/internal/ftindex"
	"twinfm/internal/photodesc"
	"twinfm/internal/pics"
	"twinfm/internal/vfs"
)

// Find pictures by what they show (Ctrl+Alt+I): a local model that sees
// pictures (LM Studio or Ollama) writes once what each picture of the
// folder shows, in English and the interface's language; then words
// ("a cat on a sofa", "море на закате") find the pictures. Pictures are
// never sent to Claude: only a model on this computer or the local
// server set in AI settings sees them.

var picCacheDir = func() string { return filepath.Join(semCacheDir(), "picdesc") }

const picPrompt = `Describe this picture for a search index, so that it can be found later by words. Name what is visible: the objects, animals and plants, the people (how many, what they do and wear; never guess who they are), the place and the scene (indoors or out, city, sea, mountains…), the time of day, the weather and the season, the main colours, and any text written in the picture, as written. Plain sentences, no lists, no preamble, at most 50 words%s.`

func picPromptFor(lang string) string {
	if lang == "English" {
		return fmt.Sprintf(picPrompt, "")
	}
	return fmt.Sprintf(picPrompt, " in each language. Write it twice: first in English, then the same in "+lang)
}

type picView struct {
	a      *App
	frame  *docFrame
	f      vfs.FS
	root   string // vfs path
	ix     *photodesc.Index
	c      *ai.Client
	hits   []photodesc.Hit
	sel    int
	asked  string
	words  []string
	busy   bool
	ctx    context.Context
	cancel context.CancelFunc

	query  *dlgEntry
	list   *widget.List
	status *widget.Label
	stop   *widget.Button
}

func (a *App) searchPictures() {
	t := a.activePanel().tab()
	lp, ok := t.fs.(vfs.LocalPather)
	if !ok || t.fs.Scheme() != "local" || len(t.stack) > 0 {
		a.info(tr("Find pictures by what they show"), tr("This works in folders on this computer's drives."))
		return
	}
	if !a.aiLocal() {
		a.info(tr("Find pictures by what they show"), tr("Pictures are described by a local model that sees them, so that they never leave the computer: choose LM Studio or Ollama in AI → AI settings, with a vision model (for example qwen3-vl or gemma)."))
		return
	}
	f, dir := t.fs, t.path
	root := lp.LocalPath(dir)
	a.withAIFor("vision", tr("the folder's pictures, to the model that sees them"), 0, func(c *ai.Client) {
		a.showPicSearch(f, dir, root, c)
	}, a.focusActive)
}

func (a *App) showPicSearch(f vfs.FS, dir, root string, c *ai.Client) *picView {
	v := &picView{a: a, f: f, root: dir, c: c, sel: -1, ix: photodesc.Open(picCacheDir(), root)}
	v.ctx, v.cancel = context.WithCancel(context.Background())
	fr := newDocFrame(a)
	fr.owner = v
	v.frame = fr
	fr.onClosed = func() { v.cancel(); _ = v.ix.Save() }
	closeB := widget.NewButtonWithIcon("", theme.CancelIcon(), fr.Close)
	closeB.Importance = widget.LowImportance
	v.stop = widget.NewButton(tr("Stop describing"), func() { v.cancel(); v.stop.Disable() })
	v.stop.Importance = widget.LowImportance
	header, _ := docHeader(fmt.Sprintf(tr("Pictures by what they show — %s"), vfs.Base(dir)), v.stop, closeB)
	v.query = newDlgEntry()
	v.query.SetPlaceHolder(tr("What is in the picture, in words: a cat on a sofa, sunset over the sea… (Enter searches)"))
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
			rt := widget.NewRichText(v.segments(photodesc.Hit{Rel: "x", Text: "x"})...)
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
	v.describe()
	return v
}

// describe has the model describe the pictures not described yet, the
// newest first, keeping each as it comes: closing the window stops it,
// opening it again goes on.
func (v *picView) describe() {
	ctx, c := v.ctx, v.c
	c.SetNoThinking(true) // a description needs no reasoning: much faster
	prompt := picPromptFor(langName())
	v.busy = true
	v.status.SetText(tr("Looking for pictures…"))
	go func() {
		todo, total, err := v.ix.Pending()
		start := time.Now()
		done, failed, inRow := 0, 0, 0
		var lastErr error
		for _, rel := range todo {
			if ctx.Err() != nil || err != nil {
				break
			}
			full := filepath.Join(v.ix.Root, filepath.FromSlash(rel))
			text, derr := describePicture(ctx, c, full, prompt)
			if ctx.Err() != nil {
				break
			}
			if derr != nil {
				failed++
				inRow++
				lastErr = derr
				if inRow >= 3 { // the model or the server, not this picture
					err = derr
					break
				}
				continue
			}
			inRow = 0
			if st, serr := os.Stat(full); serr == nil {
				v.ix.Set(rel, photodesc.Desc{Size: st.Size(), Mod: st.ModTime(), Model: c.Model, Text: text})
			}
			done++
			if done%5 == 0 {
				_ = v.ix.Save()
			}
			left := len(todo) - done - failed
			per := time.Since(start) / time.Duration(done)
			uiDo(func() {
				if ctx.Err() == nil {
					v.status.SetText(fmt.Sprintf(tr("Described %d of %d pictures by %s; %d left, about %s. You can search already."),
						v.ix.Len(), total, c.Model, left, (per * time.Duration(left)).Round(time.Minute)))
				}
			})
		}
		_ = v.ix.Save()
		uiDo(func() {
			v.busy = false
			v.stop.Disable()
			if v.frame.closed {
				return
			}
			var msg string
			switch {
			case err != nil:
				msg = fmt.Sprintf(tr("Describing stopped: %v"), err)
			case ctx.Err() != nil:
				msg = fmt.Sprintf(tr("Stopped: %d of %d pictures described; opening the search here again goes on."), v.ix.Len(), total)
			default:
				msg = fmt.Sprintf(tr("Ready: %d of %d pictures described by %s. Enter searches."), v.ix.Len(), total, c.Model)
			}
			if failed > 0 && lastErr != nil && err == nil {
				msg += " " + fmt.Sprintf(tr("%d could not be read (%v)."), failed, lastErr)
			}
			v.status.SetText(msg)
			if strings.TrimSpace(v.query.Text) != "" {
				v.search()
			}
		})
	}()
}

// describePicture sends a small copy of the picture (640 pixels at most,
// upright, as JPEG) to the model and gives its words.
func describePicture(ctx context.Context, c *ai.Client, path, prompt string) (string, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return "", err
	}
	small, err := pics.Convert(bytes.NewReader(data), pics.Options{MaxW: 640, MaxH: 640, Format: "jpg", Quality: 80, AutoOrient: true})
	if err != nil {
		return "", err
	}
	text, err := c.Ask(ctx, "You describe pictures for a search index, in plain words.", []ai.Turn{{User: true, Text: prompt, Images: [][]byte{small.Data}}}, "low", nil)
	text = strings.TrimSpace(strings.NewReplacer("**", "", "__", "", "#", "").Replace(text)) // some models mark their answer up
	if err == nil && text == "" {
		err = errors.New(tr("the model gave no words"))
	}
	return text, err
}

func (v *picView) search() {
	q := strings.TrimSpace(v.query.Text)
	if q == "" {
		return
	}
	hits, all := v.ix.Search(q, "")
	v.hits, v.asked, v.words = hits, q, nil
	for _, w := range ftindex.Words(q) {
		v.words = append(v.words, photodesc.Stem(w))
	}
	v.sel = 0
	if len(hits) == 0 {
		v.sel = -1
	}
	v.list.UnselectAll()
	v.list.Refresh()
	v.list.ScrollToTop()
	msg := fmt.Sprintf(tr("Found: %s. ↑ ↓ mark one, Enter or a click shows it in the panel (F3 there to look)."), plural(len(hits), "picture"))
	if !all && len(hits) > 0 {
		msg = fmt.Sprintf(tr("None has all the words; with most of them: %s."), plural(len(hits), "picture"))
	}
	if v.busy {
		msg += " " + tr("Still describing: search again later for more.")
	}
	v.status.SetText(msg)
}

func (v *picView) mark(i int) {
	if len(v.hits) == 0 {
		return
	}
	v.sel = max(0, min(i, len(v.hits)-1))
	v.list.Refresh()
	v.list.ScrollTo(v.sel)
}

func (v *picView) open(i int) {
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

func (v *picView) segments(h photodesc.Hit) []widget.RichTextSegment {
	segs := []widget.RichTextSegment{
		&widget.TextSegment{Text: h.Rel, Style: widget.RichTextStyle{TextStyle: fyne.TextStyle{Bold: true}}},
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
	for _, part := range splitWords(strings.Join(strings.Fields(h.Text), " ")) {
		w := ftindex.Fold(part)
		hit := false
		for _, q := range v.words {
			hit = hit || len([]rune(q)) >= 3 && photodesc.Matches(w, q)
		}
		if hit {
			flush()
			segs = append(segs, &widget.TextSegment{Text: part, Style: lit})
		} else {
			run.WriteString(part)
		}
	}
	flush()
	if len(segs) == 1 {
		segs = append(segs, &widget.TextSegment{Text: " ", Style: plain})
	}
	return segs
}

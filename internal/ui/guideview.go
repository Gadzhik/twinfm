package ui

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/dialog"
	"fyne.io/fyne/v2/layout"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"

	"twinfm/internal/ai"
	"twinfm/internal/guide"
	"twinfm/internal/media"
	"twinfm/internal/ops"
	"twinfm/internal/vfs"
)

// Build a guide from links (Alt+Shift+L): web pages, Markdown and PDF
// files, a git repository or a folder become one guide in English and in
// Russian, Markdown and PDF. The articles are kept whole; a model only
// translates them, piece by piece, and every piece is checked.

const guideModelSettings = "" // the select's value for "the model in AI settings"

// guideRequest is what the first dialog asks.
type guideRequest struct {
	sources string // lines: addresses, repositories, paths; empty = the folder
	name    string
	model   string
	pdf     bool
}

func (a *App) buildGuide() {
	p := a.activePanel()
	t := p.tab()
	lp, ok := t.fs.(vfs.LocalPather)
	if !ok || t.fs.ReadOnly() {
		a.info(tr("Build a guide"), tr("The guide is saved into a local folder: open one in the panel first."))
		return
	}
	out := lp.LocalPath(t.path)
	src := newDlgEntry()
	src.MultiLine = true
	src.Wrapping = fyne.TextWrapOff
	src.SetMinRowsVisible(5)
	src.SetPlaceHolder(tr("Links, one per line: articles, .md or .pdf files, or a git repository (https://github.com/…).\nEmpty: the documentation of the folder in the panel."))
	name := newDlgEntry()
	name.SetPlaceHolder(vfs.Base(t.path))
	pdf := widget.NewCheck(tr("Also PDF"), nil)
	browser := guide.FindBrowser()
	if browser == "" {
		pdf.Disable()
		pdf.Text = tr("Also PDF (needs Edge, Chrome or Chromium)")
	} else {
		pdf.SetChecked(true)
	}
	form := container.New(layout.NewFormLayout(),
		widget.NewLabel(tr("Sources")), src,
		widget.NewLabel(tr("Title")), name)
	var modelSel *widget.Select
	if a.aiLocal() {
		modelSel = widget.NewSelect(nil, nil)
		opts, labels := a.guideModels()
		modelSel.Options = labels
		modelSel.SetSelectedIndex(0)
		for i, id := range opts {
			if id == a.cfg.AIGuideModel {
				modelSel.SetSelectedIndex(i)
			}
		}
		modelSel.OnChanged = func(string) {}
		form.Add(widget.NewLabel(tr("Model")))
		form.Add(modelSel)
		// the server's models, fresh: the list may not have been asked for yet
		go func() {
			if _, err := a.probeLocal(context.Background()); err != nil {
				return
			}
			uiDo(func() {
				opts, labels := a.guideModels()
				cur := a.cfg.AIGuideModel
				if i := modelSel.SelectedIndex(); i > 0 && i < len(modelSel.Options) {
					cur = strings.SplitN(modelSel.Options[i], " · ", 2)[0]
				}
				modelSel.Options = labels
				modelSel.SetSelectedIndex(0)
				for i, id := range opts {
					if id == cur && id != "" {
						modelSel.SetSelectedIndex(i)
					}
				}
				modelSel.Refresh()
			})
		}()
	}
	form.Add(layout.NewSpacer())
	form.Add(pdf)
	note := widget.NewLabel(fmt.Sprintf(tr("Into %s. Each article is kept whole, with its translation into the other language (English ↔ Russian) next to it. You see the chapters before anything is downloaded."), t.Display()))
	note.Wrapping = fyne.TextWrapWord
	var d *dialog.ConfirmDialog
	d = dialog.NewCustomConfirm(tr("Build a guide from links"), tr("Collect"), tr("Cancel"), container.NewVBox(form, note), func(ok bool) {
		if !ok {
			a.focusActive()
			return
		}
		req := guideRequest{sources: strings.TrimSpace(src.Text), name: strings.TrimSpace(name.Text), pdf: pdf.Checked}
		if req.name == "" {
			req.name = name.PlaceHolder
		}
		if modelSel != nil {
			opts, _ := a.guideModels()
			if i := modelSel.SelectedIndex(); i >= 0 && i < len(opts) {
				req.model = opts[i]
				if a.cfg.AIGuideModel != req.model {
					a.cfg.AIGuideModel = req.model
					_ = a.cfg.Save()
				}
			}
		}
		a.collectGuide(lp.LocalPath(t.path), out, req)
	}, a.win)
	src.ctrlEnter = func() { d.Confirm() }
	src.onEsc = func() { d.Dismiss() }
	name.onEnter = func() { d.Confirm() }
	name.onEsc = func() { d.Dismiss() }
	d.Resize(fyne.NewSize(760, 0))
	showDialog(a.win, d)
	a.win.Canvas().Focus(src)
}

// guideModels lists the local chat models for the select: the settings'
// model first, then the others, larger ones (better translators) first.
func (a *App) guideModels() (ids, labels []string) {
	ids = []string{guideModelSettings}
	set := a.localModel("chat")
	labels = []string{fmt.Sprintf(tr("as in AI settings (%s)"), shortModel(set))}
	localModels.Lock()
	list := append([]ai.ModelInfo(nil), localModels.list...)
	localModels.Unlock()
	for _, m := range list {
		if m.Kind == "embeddings" {
			continue
		}
		ids = append(ids, m.ID)
		l := m.ID
		if m.Loaded {
			l += " · " + tr("loaded")
		}
		labels = append(labels, l)
	}
	return ids, labels
}

func shortModel(id string) string {
	if i := strings.LastIndex(id, "/"); i >= 0 {
		return id[i+1:]
	}
	if id == "" {
		return "?"
	}
	return id
}

// collectGuide turns the sources into a list of chapters, in order.
func (a *App) collectGuide(folder, out string, req guideRequest) {
	ctx, cancel := context.WithCancel(context.Background())
	a.runQuick(tr("Collecting the chapters…"), func() (func(), error) {
		defer cancel()
		items, repoWeb, err := guideItems(ctx, folder, req.sources)
		if err != nil {
			return nil, err
		}
		if len(items) == 0 {
			return nil, errors.New(tr("Nothing to read was found in the sources."))
		}
		return func() { a.showGuideChapters(out, req, items, repoWeb) }, nil
	})
}

// guideItems reads the sources: each line an address, a repository or a
// path; no lines means the folder's documentation.
func guideItems(ctx context.Context, folder, sources string) ([]guide.Item, string, error) {
	var items []guide.Item
	repoWeb := ""
	lines := strings.Split(strings.ReplaceAll(sources, "\r\n", "\n"), "\n")
	if strings.TrimSpace(sources) == "" {
		lines = []string{folder}
	}
	seen := map[string]bool{}
	add := func(list ...guide.Item) {
		for _, it := range list {
			if !seen[it.Source] {
				seen[it.Source] = true
				items = append(items, it)
			}
		}
	}
	for _, l := range lines {
		l = strings.TrimSpace(strings.Trim(strings.TrimSpace(l), "<>\"'"))
		if l == "" || strings.HasPrefix(l, "#") {
			continue
		}
		switch {
		case guide.IsRepo(l):
			dir, err := cloneDir(l)
			if err != nil {
				return nil, "", err
			}
			_ = os.RemoveAll(dir)
			if err := guide.Clone(ctx, l, dir); err != nil {
				return nil, "", err
			}
			list, err := guide.CollectFolder(dir)
			if err != nil {
				return nil, "", err
			}
			if repoWeb == "" && strings.HasPrefix(l, "http") {
				repoWeb = strings.TrimSuffix(strings.TrimSuffix(l, "/"), ".git")
				if i := strings.Index(repoWeb, "/tree/"); i > 0 {
					repoWeb = repoWeb[:i]
				}
			}
			add(list...)
		case strings.HasPrefix(l, "http://") || strings.HasPrefix(l, "https://"):
			add(guide.Item{Title: l, Source: l, On: true})
		default:
			p := l
			if !filepath.IsAbs(p) {
				p = filepath.Join(folder, p)
			}
			st, err := os.Stat(p)
			if err != nil {
				return nil, "", fmt.Errorf("%s: %w", l, err)
			}
			if st.IsDir() {
				list, err := guide.CollectFolder(p)
				if err != nil {
					return nil, "", err
				}
				add(list...)
			} else {
				add(guide.Item{Title: filepath.Base(p), Source: p, Own: true, Rel: filepath.Base(p), On: true})
			}
		}
	}
	return items, repoWeb, nil
}

// cloneDir is where a repository is cloned: the user's cache, by address.
func cloneDir(repo string) (string, error) {
	base, err := os.UserCacheDir()
	if err != nil {
		return "", err
	}
	name := repo
	if u, err := url.Parse(repo); err == nil && u.Host != "" {
		name = u.Host + "-" + u.Path
	}
	return filepath.Join(base, "twinfm", "guide-repos", guide.Slug(name, 80)), nil
}

// guideChapters is the chapter list dialog (its parts, for tests).
type guideChapters struct {
	d     *dialog.CustomDialog
	items []guide.Item
	build *widget.Button
	count *widget.Label
	list  *fyne.Container
}

func (a *App) showGuideChapters(out string, req guideRequest, items []guide.Item, repoWeb string) *guideChapters {
	g := &guideChapters{items: items, list: container.NewVBox(), count: widget.NewLabel("")}
	var refill func()
	refill = func() {
		g.list.RemoveAll()
		on := 0
		for i := range g.items {
			it := &g.items[i]
			if it.On {
				on++
			}
			ck := widget.NewCheck(chapterLine(*it), func(v bool) { it.On = v; refill() })
			ck.Checked = it.On
			up := widget.NewButtonWithIcon("", theme.MoveUpIcon(), func() { g.move(i, -1); refill() })
			down := widget.NewButtonWithIcon("", theme.MoveDownIcon(), func() { g.move(i, 1); refill() })
			up.Importance, down.Importance = widget.LowImportance, widget.LowImportance
			if i == 0 {
				up.Disable()
			}
			if i == len(g.items)-1 {
				down.Disable()
			}
			row := container.NewBorder(nil, nil, nil, container.NewHBox(up, down), ck)
			box := container.NewVBox(row)
			if it.From != "" {
				l := widget.NewLabel("      " + fmt.Sprintf(tr("linked from %s"), it.From))
				l.Importance = widget.LowImportance
				l.Truncation = fyne.TextTruncateEllipsis
				box.Add(l)
			}
			g.list.Add(box)
		}
		g.count.SetText(fmt.Sprintf(tr("%d of %d chapters ticked, in this order. Arrows change the order."), on, len(g.items)))
		if g.build != nil {
			if on == 0 {
				g.build.Disable()
			} else {
				g.build.Enable()
			}
		}
	}
	g.build = widget.NewButtonWithIcon(tr("Build the guide"), theme.ConfirmIcon(), func() {
		g.d.Hide()
		a.startGuide(out, req, g.items, repoWeb)
	})
	g.build.Importance = widget.HighImportance
	refill()
	cancel := widget.NewButton(tr("Cancel"), func() { g.d.Hide() })
	scroll := container.NewVScroll(g.list)
	scroll.SetMinSize(fyne.NewSize(0, 380))
	title := widget.NewLabel(req.name)
	title.TextStyle.Bold = true
	bottom := container.NewVBox(g.count, container.NewHBox(layout.NewSpacer(), cancel, g.build))
	g.d = dialog.NewCustomWithoutButtons(tr("Chapters of the guide"), container.NewBorder(title, bottom, nil, nil, scroll), a.win)
	g.d.SetOnClosed(a.focusActive)
	g.d.Resize(fyne.NewSize(900, 640))
	showDialog(a.win, g.d)
	return g
}

func (g *guideChapters) move(i, by int) {
	j := i + by
	if j < 0 || j >= len(g.items) {
		return
	}
	g.items[i], g.items[j] = g.items[j], g.items[i]
}

func chapterLine(it guide.Item) string {
	if it.Own {
		if it.Label != "" {
			return it.Label + " — " + it.Rel
		}
		return it.Rel
	}
	if it.Title != "" && it.Title != it.Source {
		return it.Title + " — " + it.Source
	}
	return it.Source
}

// startGuide asks for the model (and, for Claude, the consent) and runs the
// build as a job: it shows progress, can be cancelled, and a new run with
// the same chapters goes on where it stopped.
func (a *App) startGuide(out string, req guideRequest, items []guide.Item, repoWeb string) {
	on := 0
	for _, it := range items {
		if it.On {
			on++
		}
	}
	a.withAI(tr("the text of the chosen articles, to translate"), on*30000, func(c *ai.Client) {
		if req.model != "" && c.Local() {
			c.Model = req.model
			if info, ok := localInfo(a.aiLocalURL(), req.model); ok && info.Loaded && info.Context > 0 {
				c.SetContext(info.Context)
			}
		}
		c.SetTemperature(0)
		// reasoning models would think for thousands of tokens per page
		c.SetNoThinking(true)
		c.OnThinking, c.OnDone, c.OnTrim = nil, nil, nil // the job shows its own progress
		opt := guide.Options{Out: out, Name: req.name, Items: items, PDF: req.pdf, Model: c.Name(), RepoWeb: repoWeb, Budget: c.InputBudget()}
		var res guide.Result
		a.runJob(fmt.Sprintf(tr("Guide: %s"), req.name), func(ctx context.Context, pr *ops.Progress) error {
			deps := guide.Deps{
				Ask: func(ctx context.Context, system, user string) (string, error) {
					return c.Ask(ai.WithMaxTokens(ctx, guide.ReplyLimit(user)), a.knowledgeSystem(ctx, "guide", system, user), []ai.Turn{{User: true, Text: user}}, "medium", nil)
				},
				AskJSON: func(ctx context.Context, system, user string, schema map[string]any, out any) error {
					return c.AskJSON(ai.WithMaxTokens(ctx, 4096), a.knowledgeSystem(ctx, "guide", system, user), []ai.Turn{{User: true, Text: user}}, "medium", schema, out)
				},
				PDFText: guidePDFText,
				Progress: func(s string, done, total int) {
					pr.TotalFiles.Store(int64(total))
					pr.DoneFiles.Store(int64(done))
					pr.SetCurrent(s)
				},
			}
			var err error
			res, err = guide.Build(ctx, opt, deps)
			return err
		}, func(err error) {
			if err != nil {
				if errors.Is(err, context.Canceled) {
					a.setStatusNote(tr("Guide stopped: build it again with the same chapters to go on where it stopped"))
					return
				}
				a.aiError(err)
				return
			}
			a.guideDone(res)
		})
	}, a.focusActive)
}

// guideDone shows the guide in the panel: the folder, the cursor on the
// guide in the interface's language.
func (a *App) guideDone(res guide.Result) {
	p := a.activePanel()
	f := p.tab().fs
	if _, ok := f.(vfs.LocalPather); !ok {
		f = vfs.NewLocal()
	}
	name := "guide.en.md"
	if curLang == "ru" {
		name = "guide.ru.md"
	}
	p.showFiles()
	p.navigate(f, res.Dir, nil, name)
	msg := fmt.Sprintf(tr("Guide ready: %d files"), len(res.Files))
	if res.Problems > 0 {
		msg += "; " + fmt.Sprintf(tr("%d translated parts to check (report.md)"), res.Problems)
	}
	if res.Skipped > 0 {
		msg += "; " + fmt.Sprintf(tr("%d sources could not be read"), res.Skipped)
	}
	a.setStatusNote(msg)
}

// guidePDFText reads all the text of a PDF.
func guidePDFText(path string) (string, error) {
	p, err := media.OpenPDF(path)
	if err != nil {
		return "", err
	}
	defer p.Close()
	var sb strings.Builder
	for i := 0; i < p.Pages(); i++ {
		t, err := p.Text(i)
		if err != nil {
			continue
		}
		sb.WriteString(t)
		sb.WriteString("\n\n")
	}
	if strings.TrimSpace(sb.String()) == "" {
		return "", errors.New(tr("the PDF has no text (a scan?)"))
	}
	return sb.String(), nil
}

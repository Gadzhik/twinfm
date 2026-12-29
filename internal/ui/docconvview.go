package ui

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"

	"twinfm/internal/docconv"
	"twinfm/internal/ops"
	"twinfm/internal/vfs"
)

// Documents to PDF (LibreOffice; Markdown through a browser) and Markdown
// to a web page, from the Files menu: each result next to its file.

func init() { docconv.Tr = func(s string) string { return tr(s) } }

func (a *App) docFiles(ok func(string) bool, none string) (*Panel, []string, error) {
	p := a.activePanel()
	t := p.tab()
	lp, local := t.fs.(vfs.LocalPather)
	if !local || len(t.stack) > 0 || t.fs.ReadOnly() {
		return p, nil, errors.New(tr("This works on files on this computer's drives: copy the file here first."))
	}
	var files []string
	for _, it := range p.selectedItems() {
		if !it.Entry.IsDir && ok(it.Entry.Name) {
			files = append(files, lp.LocalPath(it.Path))
		}
	}
	if len(files) == 0 {
		return p, nil, errors.New(tr(none))
	}
	return p, files, nil
}

func (a *App) docsToPDF() {
	p, files, err := a.docFiles(docconv.CanPDF, "Put the cursor on a document (Word, Excel, PowerPoint, OpenDocument, RTF, CSV) or a Markdown file first.")
	if err != nil {
		a.showError(err)
		return
	}
	a.runDocJob(p, tr("To PDF"), files, docconv.ToPDF)
}

func (a *App) markdownToHTML() {
	p, files, err := a.docFiles(docconv.Markdown, "Put the cursor on a Markdown file (.md) first.")
	if err != nil {
		a.showError(err)
		return
	}
	a.runDocJob(p, tr("Markdown to a web page"), files, func(_ context.Context, in string) (string, error) { return docconv.MarkdownHTML(in) })
}

func (a *App) runDocJob(p *Panel, title string, files []string, do func(context.Context, string) (string, error)) {
	var results []string
	a.runJob(title, func(ctx context.Context, pr *ops.Progress) error {
		pr.TotalFiles.Store(int64(len(files)))
		for _, f := range files {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			pr.SetCurrent(f)
			out, err := do(ctx, f)
			if err != nil {
				return fmt.Errorf("%s: %w", filepath.Base(f), err)
			}
			results = append(results, out)
			pr.DoneFiles.Add(1)
		}
		return nil
	}, func(err error) {
		if len(results) == 0 {
			return
		}
		focus := ""
		if lp, ok := p.tab().fs.(vfs.LocalPather); ok && samePath(filepath.Dir(results[0]), lp.LocalPath(p.tab().path)) {
			focus = filepath.Base(results[0])
		}
		msg := fmt.Sprintf(tr("%s: %s"), title, filepath.Base(results[0]))
		if len(results) > 1 {
			msg = fmt.Sprintf(tr("%s: %s"), title, plural(len(results), "file"))
		}
		p.load(p.tab(), focus)
		p.holdNote(msg)
	})
}

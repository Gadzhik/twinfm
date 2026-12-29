package ui

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/dialog"
	"fyne.io/fyne/v2/widget"

	"twinfm/internal/ops"
	"twinfm/internal/pdftools"
	"twinfm/internal/vfs"
)

// PDF tools (internal/pdftools): the selected PDFs (or pictures) of a
// folder on this computer; each result is a new file next to them, with
// the cursor put on it.

type pdfOp struct {
	id, name string
	needs    string // "pages", "pagesAll" (empty: all), "deg", "pw", ""
	many     bool   // works on several files at once (join, pictures)
}

var pdfOps = []pdfOp{
	{"join", "Join the PDFs into one", "", true},
	{"split", "Split: every page a PDF of its own", "", false},
	{"keep", "Take out pages (a new PDF of only these)", "pages", false},
	{"remove", "Remove pages", "pages", false},
	{"rotate", "Turn pages", "deg", false},
	{"smaller", "Make it smaller (repeated pictures and fonts kept once)", "", false},
	{"lock", "Lock with a password (AES-256)", "pw", false},
	{"unlock", "Take the password off", "pw", false},
	{"pictures", "Pictures into one PDF, a page each", "", true},
}

func isPDF(n string) bool { return strings.EqualFold(filepath.Ext(n), ".pdf") }

func isPicture(n string) bool {
	switch strings.ToLower(filepath.Ext(n)) {
	case ".jpg", ".jpeg", ".png", ".tif", ".tiff", ".webp":
		return true
	}
	return false
}

// pdfFiles: the OS paths of the selection in the order it was made
// (the panel's order), or the file under the cursor.
func (a *App) pdfFiles() (p *Panel, files []string, err error) {
	p = a.activePanel()
	t := p.tab()
	lp, ok := t.fs.(vfs.LocalPather)
	if !ok || len(t.stack) > 0 {
		return p, nil, errors.New(tr("The PDF tools work on files on this computer's drives: copy the file here first."))
	}
	for _, it := range p.selectedItems() {
		if !it.Entry.IsDir {
			files = append(files, lp.LocalPath(it.Path))
		}
	}
	if len(files) == 0 {
		return p, nil, errors.New(tr("Put the cursor on a PDF or select some first."))
	}
	return p, files, nil
}

func (a *App) showPDFTools() {
	p, files, err := a.pdfFiles()
	if err != nil {
		a.showError(err)
		return
	}
	var pdfs, pics []string
	for _, f := range files {
		switch {
		case isPDF(f):
			pdfs = append(pdfs, f)
		case isPicture(f):
			pics = append(pics, f)
		}
	}
	if len(pdfs) == 0 && len(pics) == 0 {
		a.showError(errors.New(tr("Select PDF files (or pictures, to make a PDF of them).")))
		return
	}
	// what fits the selection
	var choices []pdfOp
	for _, o := range pdfOps {
		switch {
		case o.id == "pictures":
			if len(pics) > 0 {
				choices = append(choices, o)
			}
		case o.id == "join":
			if len(pdfs) > 1 {
				choices = append(choices, o)
			}
		case len(pdfs) > 0:
			choices = append(choices, o)
		}
	}
	if len(pdfs) > 1 || len(pics) > 0 {
		// "join" or "pictures" first: what several files are selected for
		for i, o := range choices {
			if o.many {
				choices[0], choices[i] = choices[i], choices[0]
				break
			}
		}
	}
	info := widget.NewLabel("")
	info.Wrapping = fyne.TextWrapWord
	pages := newDlgEntry()
	pages.SetPlaceHolder(tr("Pages: 1-3,5,8- (from 8 to the end), even, odd"))
	deg := widget.NewRadioGroup([]string{tr("90° clockwise"), tr("180°"), tr("90° counterclockwise")}, nil)
	deg.Horizontal = true
	deg.SetSelected(tr("90° clockwise"))
	pw := newDlgPassword()
	pw.SetPlaceHolder(tr("Password"))
	fields := container.NewVBox()
	sel := 0
	show := func(i int) {
		sel = i
		o := choices[i]
		fields.RemoveAll()
		switch o.needs {
		case "pages":
			fields.Add(pages)
		case "deg":
			fields.Add(deg)
			pages.SetPlaceHolder(tr("Pages: empty for all, or 1-3,5"))
			fields.Add(pages)
		case "pw":
			fields.Add(pw)
		}
		n := len(pdfs)
		if o.id == "pictures" {
			n = len(pics)
		}
		what := filepath.Base(pdfs0(pdfs, pics, o))
		if !o.many && n > 1 {
			info.SetText(fmt.Sprintf(tr("Each of the %d PDFs selected; the results go next to them."), n))
		} else if o.many {
			info.SetText(fmt.Sprintf(tr("%s, in the panel's order (sort or rename them for another); the result goes next to the first."), plural(n, "file")))
		} else {
			info.SetText(fmt.Sprintf(tr("%s; the result goes next to it, the PDF itself is not changed."), what))
		}
		fields.Refresh()
	}
	list := widget.NewList(func() int { return len(choices) },
		func() fyne.CanvasObject { return widget.NewLabel("") },
		func(i widget.ListItemID, o fyne.CanvasObject) { o.(*widget.Label).SetText(tr(choices[i].name)) })
	var d *dialog.ConfirmDialog
	var k *keyCatcher
	run := func() {
		o := choices[sel]
		in := pdfs
		if o.id == "pictures" {
			in = pics
		}
		ps, password := pages.Text, pw.Text
		if o.needs == "pages" && strings.TrimSpace(ps) == "" {
			a.showError(errors.New(tr("Write which pages, e.g. 1-3,5.")))
			return
		}
		if _, err := pdftools.Selection(ps); err != nil {
			a.showError(fmt.Errorf(tr("These pages are not understood: %s"), ps))
			return
		}
		if o.needs == "pw" && password == "" {
			a.showError(errors.New(tr("Give the password.")))
			return
		}
		degrees := map[string]int{tr("90° clockwise"): 90, tr("180°"): 180, tr("90° counterclockwise"): 270}[deg.Selected]
		d.Hide()
		a.runPDF(p, o, in, ps, degrees, password)
	}
	// the keys go where the choice needs them: into its pages or password
	// field (Up / Down there still choose), else to the list
	focusFor := func(i int) {
		switch choices[i].needs {
		case "pages", "deg":
			a.win.Canvas().Focus(pages)
		case "pw":
			a.win.Canvas().Focus(pw)
		default:
			if k != nil {
				a.win.Canvas().Focus(k)
			}
		}
	}
	list.OnSelected = func(i widget.ListItemID) {
		show(i)
		if k != nil {
			focusFor(i)
		}
	}
	note := widget.NewLabel(tr("Up / Down choose, Enter does it. Nothing is installed or sent anywhere; the originals stay as they are."))
	note.Wrapping = fyne.TextWrapWord
	body := container.NewBorder(nil, container.NewVBox(fields, info, note), nil, nil, list)
	var content fyne.CanvasObject
	content, k = withKeys(body, run, func() { d.Hide(); a.focusActive() })
	move := func(dlt int) {
		i := min(max(sel+dlt, 0), len(choices)-1)
		list.Select(i)
		list.ScrollTo(i)
	}
	k.keys = map[fyne.KeyName]func(){
		fyne.KeyDown: func() { move(1) },
		fyne.KeyUp:   func() { move(-1) },
	}
	keysBack(a.win, deg, func() fyne.Focusable { return pages })
	for _, e := range []*dlgEntry{pages, pw} {
		e.onEnter = run
		e.onEsc = func() { d.Hide(); a.focusActive() }
		e.keys = map[fyne.KeyName]func(){fyne.KeyDown: func() { move(1) }, fyne.KeyUp: func() { move(-1) }}
	}
	d = dialog.NewCustomConfirm(tr("PDF tools"), tr("Do it"), tr("Cancel"), content, func(ok bool) {
		if ok {
			run()
		}
	}, a.win)
	d.Resize(fyne.NewSize(620, 560))
	showDialog(a.win, d)
	list.Select(0)
	focusFor(0)
}

func pdfs0(pdfs, pics []string, o pdfOp) string {
	if o.id == "pictures" && len(pics) > 0 {
		return pics[0]
	}
	if len(pdfs) > 0 {
		return pdfs[0]
	}
	return ""
}

// runPDF does o in the background and puts the cursor on the result.
func (a *App) runPDF(p *Panel, o pdfOp, in []string, pages string, deg int, password string) {
	var results []string
	var note string
	title := tr(o.name)
	a.runJob(title, func(ctx context.Context, pr *ops.Progress) error {
		first := in[0]
		dir, base := filepath.Dir(first), strings.TrimSuffix(filepath.Base(first), filepath.Ext(first))
		out := func(suffix string) string { return filepath.Join(dir, base+" "+suffix+".pdf") }
		switch o.id {
		case "join":
			r, err := pdftools.Join(ctx, in, filepath.Join(dir, fmt.Sprintf(tr("%s and %d more"), base, len(in)-1)+".pdf"))
			results = append(results, r)
			return err
		case "pictures":
			r, err := pdftools.FromPictures(ctx, in, filepath.Join(dir, base+".pdf"))
			results = append(results, r)
			return err
		}
		var before, after int64
		for _, f := range in {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			pr.SetCurrent(f)
			dir, base = filepath.Dir(f), strings.TrimSuffix(filepath.Base(f), filepath.Ext(f))
			var r string
			var err error
			switch o.id {
			case "split":
				r, err = pdftools.Split(ctx, f)
			case "keep":
				r, err = pdftools.Keep(ctx, f, pages, out(tr("pages")+" "+strings.ReplaceAll(pages, " ", "")))
			case "remove":
				r, err = pdftools.Remove(ctx, f, pages, out(tr("without")+" "+strings.ReplaceAll(pages, " ", "")))
			case "rotate":
				r, err = pdftools.Rotate(ctx, f, deg, pages, out(tr("turned")))
			case "smaller":
				var b, c int64
				r, b, c, err = pdftools.Smaller(ctx, f, out(tr("smaller")))
				if err == nil && c >= b { // no copy named "smaller" that is not
					_ = os.Remove(r)
					before, after = before+b, after+b
					continue
				}
				before, after = before+b, after+c
			case "lock":
				r, err = pdftools.Lock(ctx, f, password, out(tr("locked")))
			case "unlock":
				r, err = pdftools.Unlock(ctx, f, password, out(tr("unlocked")))
			}
			if errors.Is(err, pdftools.ErrPassword) {
				return fmt.Errorf(tr("%s is locked: the password is missing or wrong (Take the password off first)"), filepath.Base(f))
			}
			if err != nil {
				return fmt.Errorf("%s: %w", filepath.Base(f), err)
			}
			results = append(results, r)
		}
		if o.id == "smaller" && before > 0 {
			if after < before {
				note = fmt.Sprintf(tr("%s instead of %s (%d%% smaller)"), humanSize(after), humanSize(before), 100-after*100/before)
			} else {
				note = tr("It could not be made smaller: the pictures in it take the room (they are kept as they are, not blurred).")
			}
		}
		return nil
	}, func(err error) {
		if err == nil && len(results) == 0 && note != "" { // nothing could be made smaller
			p.holdNote(note)
			return
		}
		if err != nil || len(results) == 0 {
			return
		}
		focus := ""
		if lp, ok := p.tab().fs.(vfs.LocalPather); ok && filepath.Dir(results[0]) == lp.LocalPath(p.tab().path) {
			focus = filepath.Base(results[0])
		}
		msg := fmt.Sprintf(tr("%s: %s"), title, filepath.Base(results[0]))
		if len(results) > 1 {
			msg = fmt.Sprintf(tr("%s: %s"), title, plural(len(results), "file"))
		}
		if note != "" {
			msg += " — " + note
		}
		p.load(p.tab(), focus)
		p.holdNote(msg)
	})
}

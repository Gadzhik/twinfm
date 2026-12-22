package ui

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"

	"twinfm/internal/maldoc"
	"twinfm/internal/vfs"
)

// Dangerous content in documents: macros, automatic actions, scripts in
// PDFs, links that fetch code, shortcuts that run commands.

const maldocMaxFiles = 20000

func (a *App) showMaldoc() {
	p := a.activePanel()
	t := p.tab()
	if t == nil {
		return
	}
	dir, ok := p.currentDirLocal()
	if !ok {
		a.showError(errors.New(tr("Open a folder on this computer.")))
		return
	}
	target := dir
	if e, has := t.current(); has && e.Name != ".." {
		target = filepath.Join(dir, e.Name)
	}
	a.runQuick(fmt.Sprintf(tr("Looking into %s…"), filepath.Base(target)), func() (func(), error) {
		reps, n, err := maldocScan(target, maldoc.Scan)
		if err != nil {
			return nil, err
		}
		return func() { a.maldocDoc(p, target, reps, n, maldocLook()) }, nil
	})
}

// docLook is what a report window of files says.
type docLook struct {
	title   string // "Dangerous content — "
	summary string // "%d files read: %d with…, %d to look at."
	help    string
	empty   string
}

func maldocLook() docLook {
	return docLook{
		title:   tr("Dangerous content — "),
		summary: tr("Files read: %d. With dangerous content: %d. To look at: %d."),
		help:    tr("Nothing is opened or run. Enter shows the file, M its macros, Q moves it into quarantine. A sign is a reason to look, not proof."),
		empty:   tr("Nothing that makes these files act by themselves: no macros, scripts, automatic actions or outside links found."),
	}
}

// maldocScan reads target, a file or a folder with its folders; it gives
// the reports with findings and how many files were read.
func maldocScan(target string, scan func(string) (*maldoc.Report, error)) ([]*maldoc.Report, int, error) {
	fi, err := os.Stat(target)
	if err != nil {
		return nil, 0, err
	}
	var paths []string
	if fi.IsDir() {
		filepath.WalkDir(target, func(p string, d fs.DirEntry, err error) error {
			if err != nil {
				return nil
			}
			if d.IsDir() {
				if n := d.Name(); n == ".git" || n == "node_modules" {
					return filepath.SkipDir
				}
				return nil
			}
			if d.Type().IsRegular() && len(paths) < maldocMaxFiles {
				paths = append(paths, p)
			}
			return nil
		})
	} else {
		paths = []string{target}
	}
	var reps []*maldoc.Report
	n := 0
	for _, p := range paths {
		r, err := scan(p)
		if err != nil {
			continue
		}
		n++
		if len(r.Findings) > 0 {
			reps = append(reps, r)
		}
	}
	sort.SliceStable(reps, func(i, j int) bool { return reps[i].Worst() > reps[j].Worst() })
	return reps, n, nil
}

func maldocMark(l maldoc.Level) (string, widget.Importance) {
	switch l {
	case maldoc.Bad:
		return "✗", widget.DangerImportance
	case maldoc.Warn:
		return "!", widget.WarningImportance
	}
	return "i", widget.MediumImportance
}

func maldocText(f maldoc.Finding) string {
	return fmt.Sprintf(tr(f.Text), f.Args...)
}

type maldocRow struct {
	rep *maldoc.Report
	f   *maldoc.Finding // nil: the file's own row
}

func (a *App) maldocDoc(p *Panel, target string, reps []*maldoc.Report, scanned int, look docLook) {
	f := newDocFrame(a)
	base := target
	if fi, err := os.Stat(target); err == nil && !fi.IsDir() {
		base = filepath.Dir(target)
	}
	rel := func(path string) string {
		if r, err := filepath.Rel(base, path); err == nil && r != "." {
			return r
		}
		return filepath.Base(path)
	}
	var rows []maldocRow
	build := func() {
		rows = rows[:0]
		for _, r := range reps {
			rows = append(rows, maldocRow{rep: r})
			for i := range r.Findings {
				rows = append(rows, maldocRow{rep: r, f: &r.Findings[i]})
			}
		}
	}
	build()
	rowText := func(x maldocRow) (string, widget.Importance) {
		if x.f == nil {
			mark, imp := maldocMark(x.rep.Worst())
			s := mark + "  " + rel(x.rep.Path)
			if x.rep.Kind != "" {
				s += " — " + tr(x.rep.Kind)
			}
			if len(x.rep.Modules) > 0 {
				s += "  · " + fmt.Sprintf(tr("%d macro modules (M shows them)"), len(x.rep.Modules))
			}
			return s, imp
		}
		mark, imp := maldocMark(x.f.Level)
		s := "      " + mark + "  " + maldocText(*x.f)
		if x.f.Where != "" {
			s += "  · " + x.f.Where
		}
		return s, imp
	}
	sel := 0
	detail := widget.NewLabel("")
	detail.Wrapping = fyne.TextWrapWord
	detail.TextStyle = fyne.TextStyle{Monospace: true}
	showDetail := func() {
		if sel < 0 || sel >= len(rows) {
			detail.SetText("")
			return
		}
		x := rows[sel]
		var s string
		if x.f != nil {
			s = x.f.Detail
		} else if len(x.rep.URLs) > 0 {
			s = tr("Addresses in it:") + "\n" + strings.Join(x.rep.URLs[:min(len(x.rep.URLs), 30)], "\n")
		}
		detail.SetText(s)
	}
	list := newDocList(f,
		func() int { return len(rows) },
		func() fyne.CanvasObject {
			l := widget.NewLabel("")
			l.Truncation = fyne.TextTruncateEllipsis
			return l
		},
		func(i widget.ListItemID, o fyne.CanvasObject) {
			l := o.(*widget.Label)
			l.Text, l.Importance = rowText(rows[i])
			l.TextStyle = fyne.TextStyle{Bold: rows[i].f == nil}
			l.Refresh()
		})
	list.OnSelected = func(i widget.ListItemID) { sel = i; showDetail(); f.Unfocus() }
	all := func() string {
		var b strings.Builder
		for _, x := range rows {
			s, _ := rowText(x)
			b.WriteString(s + "\n")
			if x.f != nil && x.f.Detail != "" {
				b.WriteString("          " + x.f.Detail + "\n")
			}
		}
		return b.String()
	}
	low := func(b *widget.Button) *widget.Button { b.Importance = widget.LowImportance; return b }
	header, _ := docHeader(look.title+filepath.Base(target),
		low(widget.NewButtonWithIcon(tr("Copy all"), theme.ContentCopyIcon(), func() { a.fa.Clipboard().SetContent(all()) })),
		low(widget.NewButtonWithIcon("", theme.ViewFullScreenIcon(), func() { f.toggleMaximize() })),
		low(widget.NewButtonWithIcon("", theme.CancelIcon(), f.Close)))
	bad, warn := 0, 0
	for _, r := range reps {
		switch r.Worst() {
		case maldoc.Bad:
			bad++
		case maldoc.Warn:
			warn++
		}
	}
	text := fmt.Sprintf(look.summary, scanned, bad, warn)
	if scanned >= maldocMaxFiles {
		text += " " + fmt.Sprintf(tr("Only the first %d files were read."), maldocMaxFiles)
	}
	text += " " + look.help
	sum := widget.NewLabel(text)
	sum.Wrapping = fyne.TextWrapWord
	var body fyne.CanvasObject = list
	if len(rows) == 0 {
		body = centered(look.empty)
	}
	f.owner = list
	f.SetContent(container.NewBorder(container.NewVBox(header, sum), container.NewVScroll(detail), nil, nil, body))
	cur := func() (maldocRow, bool) {
		if sel < 0 || sel >= len(rows) {
			return maldocRow{}, false
		}
		return rows[sel], true
	}
	f.onKey = func(ev *fyne.KeyEvent) {
		switch ev.Name {
		case fyne.KeyEscape:
			f.Close()
		case fyne.KeyReturn, fyne.KeyEnter:
			if x, ok := cur(); ok {
				p.navigate(a.local, vfs.FromOS(filepath.Dir(x.rep.Path)), nil, filepath.Base(x.rep.Path))
				p.showFiles()
			}
		case fyne.KeyUp, fyne.KeyDown:
			if len(rows) == 0 {
				return
			}
			d := 1
			if ev.Name == fyne.KeyUp {
				d = -1
			}
			sel = max(0, min(len(rows)-1, sel+d))
			list.Select(sel)
			list.ScrollTo(sel)
		}
	}
	f.onRune = func(ch rune) {
		x, ok := cur()
		if !ok {
			return
		}
		switch ch {
		case 'm', 'M', 'ь', 'Ь':
			if len(x.rep.Modules) == 0 {
				a.setStatusNote(tr("No macros in this file"))
				return
			}
			a.maldocMacros(p, x.rep)
		case 'q', 'Q', 'й', 'Й':
			path := x.rep.Path
			msg := fmt.Sprintf(tr("Move %s into quarantine? It is kept in a zip encrypted with the password \"infected\" and removed from here; it can be restored."), path)
			confirm(a.win, tr("Quarantine"), msg, tr("Quarantine"), func(yes bool) {
				if !yes {
					return
				}
				reason := ""
				if len(x.rep.Findings) > 0 {
					reason = maldocText(x.rep.Findings[0])
				}
				if _, err := a.quarantineStore().Add(path, reason, time.Now()); err != nil {
					a.showError(err)
					return
				}
				kept := reps[:0:0]
				for _, r := range reps {
					if r.Path != path {
						kept = append(kept, r)
					}
				}
				reps = kept
				build()
				sel = min(sel, max(0, len(rows)-1))
				list.Refresh()
				showDetail()
				a.refreshBoth()
				a.setStatusNote(fmt.Sprintf(tr("Quarantined: %d"), 1))
			})
		}
	}
	p.other().openDoc(f)
	f.focus()
	if len(rows) > 0 {
		list.Select(0)
	}
}

// maldocMacros shows a file's macro sources, as text (never run).
// Escape goes back to the list it was opened from.
func (a *App) maldocMacros(p *Panel, r *maldoc.Report) {
	f := newDocFrame(a)
	host := p.other()
	back := host.doc
	var b strings.Builder
	for _, m := range r.Modules {
		fmt.Fprintf(&b, "' ===== %s =====\n%s\n\n", m.Name, strings.TrimRight(m.Code, "\n"))
	}
	text := b.String()
	low := func(b *widget.Button) *widget.Button { b.Importance = widget.LowImportance; return b }
	header, _ := docHeader(tr("Macros — ")+filepath.Base(r.Path),
		low(widget.NewButtonWithIcon(tr("Copy all"), theme.ContentCopyIcon(), func() { a.fa.Clipboard().SetContent(text) })),
		low(widget.NewButtonWithIcon("", theme.ViewFullScreenIcon(), func() { f.toggleMaximize() })),
		low(widget.NewButtonWithIcon("", theme.CancelIcon(), f.Close)))
	lb := widget.NewLabel(text)
	lb.TextStyle = fyne.TextStyle{Monospace: true}
	lb.Wrapping = fyne.TextWrapBreak
	f.owner = lb
	f.SetContent(container.NewBorder(header, nil, nil, nil, container.NewVScroll(lb)))
	f.onKey = func(ev *fyne.KeyEvent) {
		if ev.Name != fyne.KeyEscape {
			return
		}
		if back != nil && host.doc == f {
			host.openDoc(back)
			back.focus()
			return
		}
		f.Close()
	}
	host.openDoc(f)
	f.focus()
}

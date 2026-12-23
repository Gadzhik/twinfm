package ui

import (
	"context"
	"fmt"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"

	"twinfm/internal/gitstat"
	"twinfm/internal/secrets"
	"twinfm/internal/vfs"
)

// Find secrets: keys, tokens and passwords left in the files below the
// current folder and, in a git repository, in its whole history. Read
// here, sent nowhere; a secret is shown only by its start.

type secretsView struct {
	a       *App
	frame   *docFrame
	fs      vfs.FS
	root    string
	stack   []archFrame
	repo    string // the git work tree holding root, "" when none
	all     []secrets.Finding
	shown   []secrets.Finding
	sel     int
	cancel  context.CancelFunc
	busy    bool            // a scan runs
	ctx     context.Context // the current scan's
	files   int64           // files read
	hidden  int             // findings in tests and examples, hidden
	histErr error           // the history could not be read

	hideTests *widget.Check
	body      *fyne.Container
	list      *docList
	summary   *widget.Label
	advice    *widget.Label
	outer     *fyne.Container
}

func (a *App) showSecrets() {
	p := a.activePanel()
	t := p.tab()
	if t == nil || t.loading {
		return
	}
	v := &secretsView{a: a, fs: t.fs, root: t.path, stack: append([]archFrame(nil), t.stack...)}
	if lp, ok := t.fs.(*vfs.Local); ok && len(t.stack) == 0 && gitstat.Available() {
		v.repo = gitstat.Root(context.Background(), lp.LocalPath(t.path))
	}
	f := newDocFrame(a)
	f.owner = v
	v.frame = f
	low := func(b *widget.Button) *widget.Button { b.Importance = widget.LowImportance; return b }
	v.hideTests = widget.NewCheck(tr("Hide tests and examples"), nil)
	v.hideTests.Checked = true // before OnChanged: the list is not made yet
	v.hideTests.OnChanged = func(bool) { v.filter(); f.Unfocus() }
	header, _ := docHeader(tr("Secrets — ")+locDisplay(t.fs, t.path),
		v.hideTests,
		low(widget.NewButtonWithIcon(tr("Again"), theme.ViewRefreshIcon(), v.scan)),
		low(widget.NewButtonWithIcon("", theme.ViewFullScreenIcon(), func() { f.toggleMaximize() })),
		low(widget.NewButtonWithIcon("", theme.CancelIcon(), f.Close)))
	v.summary = widget.NewLabel("")
	v.summary.Truncation = fyne.TextTruncateEllipsis
	v.advice = widget.NewLabel("")
	v.advice.Wrapping = fyne.TextWrapWord
	v.advice.Hide()
	v.body = container.NewStack()
	v.outer = container.NewBorder(container.NewVBox(header, v.advice), v.summary, nil, nil, v.body)
	f.SetContent(v.outer)
	f.onKey = v.key
	f.onRune = func(r rune) {
		switch r {
		case 'g', 'G', 'п', 'П':
			v.reveal()
		}
	}
	f.onClosed = func() {
		if v.cancel != nil {
			v.cancel()
		}
	}
	p.other().openDoc(f)
	f.focus()
	v.scan()
}

func (v *secretsView) scan() {
	if v.cancel != nil {
		v.cancel()
	}
	ctx, cancel := context.WithCancel(context.Background())
	v.cancel, v.ctx = cancel, ctx
	v.busy = true
	var pr secrets.Progress
	label := widget.NewLabel(tr("Reading files…"))
	label.Alignment = fyne.TextAlignCenter
	v.body.Objects = []fyne.CanvasObject{container.NewCenter(container.NewVBox(widget.NewProgressBarInfinite(), label))}
	v.body.Refresh()
	v.summary.SetText(tr("Esc: stop"))
	tick := time.NewTicker(200 * time.Millisecond)
	go func() {
		var mu sync.Mutex
		var found []secrets.Finding
		add := func(f secrets.Finding) { mu.Lock(); found = append(found, f); mu.Unlock() }
		done := make(chan struct{})
		go func() {
			for {
				select {
				case <-done:
					return
				case <-tick.C:
					n := pr.Files.Load()
					uiDo(func() { label.SetText(fmt.Sprintf(tr("Reading files… %d read"), n)) })
				}
			}
		}()
		err := secrets.ScanDir(ctx, v.fs, v.root, &pr, add)
		var histErr error
		if err == nil && v.repo != "" {
			uiDo(func() { label.SetText(tr("Reading the git history…")) })
			histErr = secrets.ScanHistory(ctx, v.repo, func(f secrets.Finding) {
				// the history's paths are from the work tree's root: kept
				// when below the folder scanned, made relative to it
				rel, ok := v.underRoot(f.Path)
				if !ok {
					return
				}
				f.Path = rel
				add(f)
			})
		}
		close(done)
		tick.Stop()
		uiDo(func() {
			if v.ctx != ctx {
				return // a newer scan runs
			}
			v.busy = false
			if ctx.Err() != nil {
				v.summary.SetText(tr("Stopped."))
				return
			}
			if err != nil {
				v.body.Objects = []fyne.CanvasObject{centered(err.Error())}
				v.body.Refresh()
				return
			}
			v.all = found
			sortFindings(v.all)
			v.files = pr.Files.Load()
			v.histErr = histErr
			v.filter()
		})
	}()
}

// underRoot makes a path of the repository relative to the folder scanned.
func (v *secretsView) underRoot(p string) (string, bool) {
	lp, ok := v.fs.(*vfs.Local)
	if !ok {
		return "", false
	}
	rel, err := filepath.Rel(v.repo, lp.LocalPath(v.root))
	if err != nil {
		return "", false
	}
	rel = filepath.ToSlash(rel)
	if rel == "." {
		return p, true
	}
	if strings.HasPrefix(p, rel+"/") {
		return strings.TrimPrefix(p, rel+"/"), true
	}
	return "", false
}

// sortFindings: sure ones first, the files' own before tests, then the
// work tree before the history, by path and line.
func sortFindings(fs []secrets.Finding) {
	sort.SliceStable(fs, func(i, j int) bool {
		a, b := fs[i], fs[j]
		if a.Sure != b.Sure {
			return a.Sure
		}
		if a.Test != b.Test {
			return !a.Test
		}
		if (a.Commit == "") != (b.Commit == "") {
			return a.Commit == ""
		}
		if a.Path != b.Path {
			return a.Path < b.Path
		}
		return a.Line < b.Line
	})
}

func (v *secretsView) filter() {
	if v.busy {
		return
	}
	v.shown = v.shown[:0]
	tests, inHistory := 0, 0
	for _, f := range v.all {
		if f.Test {
			tests++
			if v.hideTests.Checked {
				continue
			}
		}
		if f.Commit != "" {
			inHistory++
		}
		v.shown = append(v.shown, f)
	}
	v.hidden = 0
	if v.hideTests.Checked {
		v.hidden = tests
	}
	if inHistory > 0 {
		v.advice.SetText(tr("A secret in a commit stays in the history for everyone who has a copy of the repository, even after the file is changed: revoke it at its service and make a new one. Rewriting the history (git filter-repo) helps only before anyone has copied it."))
		v.advice.Show()
	} else {
		v.advice.Hide()
	}
	v.outer.Refresh() // the wrapped advice takes its height: the list goes below it
	if len(v.shown) == 0 {
		msg := tr("No secrets found.")
		if v.hidden > 0 {
			msg += " " + fmt.Sprintf(tr("%d in tests and examples are hidden."), v.hidden)
		}
		v.body.Objects = []fyne.CanvasObject{centered(msg)}
		v.body.Refresh()
		v.updateSummary()
		return
	}
	if v.list == nil {
		v.list = newDocList(v.frame,
			func() int { return len(v.shown) },
			func() fyne.CanvasObject { return newSecretRow() },
			func(i widget.ListItemID, o fyne.CanvasObject) { o.(*secretRow).set(v.shown[i]) },
		)
		v.list.OnSelected = func(i widget.ListItemID) { v.sel = i; v.updateSummary(); v.frame.Unfocus() }
	}
	v.body.Objects = []fyne.CanvasObject{v.list}
	v.body.Refresh()
	v.list.Refresh()
	v.sel = max(0, min(v.sel, len(v.shown)-1))
	v.list.Select(v.sel)
	v.updateSummary()
}

func (v *secretsView) updateSummary() {
	sure := 0
	for _, f := range v.shown {
		if f.Sure {
			sure++
		}
	}
	s := fmt.Sprintf(tr("Found: %d (%d by their own format), files read: %d"), len(v.shown), sure, v.files)
	if v.hidden > 0 {
		s += fmt.Sprintf(tr(", %d in tests and examples hidden"), v.hidden)
	}
	if v.repo == "" {
		s += tr(", no git history here")
	} else if v.histErr != nil {
		s += ", " + tr("the history was not read: ") + v.histErr.Error()
	}
	v.summary.SetText(s + tr("   ·   Enter: show in the panel   F4: edit   Esc: close"))
}

func (v *secretsView) current() (secrets.Finding, bool) {
	if v.sel < 0 || v.sel >= len(v.shown) {
		return secrets.Finding{}, false
	}
	return v.shown[v.sel], true
}

// full is a finding's file on the scanned file system.
func (v *secretsView) full(f secrets.Finding) string {
	p := v.root
	for _, part := range strings.Split(f.Path, "/") {
		p = v.fs.Join(p, part)
	}
	return p
}

func (v *secretsView) reveal() {
	f, ok := v.current()
	if !ok {
		return
	}
	full := v.full(f)
	if _, err := v.fs.Stat(full); err != nil {
		v.summary.SetText(fmt.Sprintf(tr("%s is no longer in the folder: it is only in the history (commit %s)."), f.Path, short(f.Commit)))
		return
	}
	p := v.frame.panel.other()
	p.showFiles()
	p.navigate(v.fs, v.fs.Parent(full), v.stack, vfs.Base(full))
	p.focus()
}

func (v *secretsView) edit() {
	f, ok := v.current()
	if !ok {
		return
	}
	full := v.full(f)
	if _, err := v.fs.Stat(full); err != nil {
		v.reveal() // says it is gone
		return
	}
	v.a.editPath(v.fs, full)
}

func short(commit string) string { return commit[:min(len(commit), 8)] }

func (v *secretsView) move(d int) {
	if len(v.shown) == 0 || v.list == nil {
		return
	}
	v.sel = max(0, min(len(v.shown)-1, v.sel+d))
	v.list.Select(v.sel)
	v.list.ScrollTo(v.sel)
}

func (v *secretsView) key(ev *fyne.KeyEvent) {
	switch ev.Name {
	case fyne.KeyEscape:
		if v.busy {
			v.cancel()
			return
		}
		v.frame.Close()
	case fyne.KeyUp:
		v.move(-1)
	case fyne.KeyDown:
		v.move(1)
	case fyne.KeyPageUp:
		v.move(-10)
	case fyne.KeyPageDown:
		v.move(10)
	case fyne.KeyReturn, fyne.KeyEnter:
		v.reveal()
	case fyne.KeyF4:
		v.edit()
	}
}

// ---- rows

type secretRow struct {
	widget.BaseWidget
	mark  *widget.Icon
	where *widget.Label
	what  *widget.Label
	when  *widget.Label
}

func newSecretRow() *secretRow {
	r := &secretRow{mark: widget.NewIcon(theme.WarningIcon()), where: widget.NewLabel(""), what: widget.NewLabel(""), when: widget.NewLabel("")}
	r.where.Truncation = fyne.TextTruncateEllipsis
	r.what.Truncation = fyne.TextTruncateEllipsis
	r.when.Importance = widget.LowImportance
	r.ExtendBaseWidget(r)
	return r
}

func (r *secretRow) CreateRenderer() fyne.WidgetRenderer {
	when := container.NewGridWrap(fyne.NewSize(190, r.when.MinSize().Height), r.when)
	return widget.NewSimpleRenderer(container.NewBorder(nil, nil, r.mark, when, container.NewGridWithColumns(2, r.where, r.what)))
}

func (r *secretRow) set(f secrets.Finding) {
	if f.Sure {
		r.mark.SetResource(theme.NewErrorThemedResource(theme.WarningIcon()))
	} else {
		r.mark.SetResource(theme.QuestionIcon())
	}
	where := f.Path
	if f.Line > 0 {
		where += fmt.Sprintf(":%d", f.Line)
	}
	if f.Test {
		where += tr(" (test or example)")
	}
	r.where.SetText(where)
	what := tr(f.Rule)
	if strings.HasPrefix(f.Rule, "value of ") {
		what = tr("value of ") + strings.TrimPrefix(f.Rule, "value of ") + tr(" (may be a secret)")
	}
	switch {
	case f.Shown == "":
		r.what.SetText(what + ": " + tr("the whole file"))
	case f.Len == 0:
		r.what.SetText(what + ": " + f.Shown)
	default:
		r.what.SetText(what + ": " + fmt.Sprintf(tr("%s (%d characters)"), f.Shown, f.Len))
	}
	if f.Commit != "" {
		r.when.SetText(tr("history ") + f.Date + " " + short(f.Commit))
	} else {
		r.when.SetText("")
	}
}

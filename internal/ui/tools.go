package ui

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	_ "image/gif"
	_ "image/jpeg"
	_ "image/png"
	"io"
	"io/fs"
	"net/url"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	_ "golang.org/x/image/bmp"
	_ "golang.org/x/image/webp"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/dialog"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"

	"twinfm/internal/config"
	"twinfm/internal/ops"
	"twinfm/internal/platform"
	"twinfm/internal/undo"
	"twinfm/internal/vfs"
)

func bookmarkOf(name, path, conn string) config.Bookmark {
	return config.Bookmark{Name: name, Path: path, Conn: conn}
}

// ---------------------------------------------------------------- viewer

const viewerLimit = 8 << 20

func isBinary(b []byte) bool {
	n := len(b)
	if n > 8192 {
		n = 8192
	}
	if bytes.IndexByte(b[:n], 0) >= 0 {
		return true
	}
	return !utf8.Valid(b[:n]) && n > 0 && !utf8.Valid(b[:n-3])
}

func hexDump(b []byte) string {
	var sb strings.Builder
	for off := 0; off < len(b); off += 16 {
		end := off + 16
		if end > len(b) {
			end = len(b)
		}
		fmt.Fprintf(&sb, "%08x  ", off)
		for i := off; i < off+16; i++ {
			if i < end {
				fmt.Fprintf(&sb, "%02x ", b[i])
			} else {
				sb.WriteString("   ")
			}
			if i == off+7 {
				sb.WriteByte(' ')
			}
		}
		sb.WriteString(" |")
		for _, c := range b[off:end] {
			if c >= 32 && c < 127 {
				sb.WriteByte(c)
			} else {
				sb.WriteByte('.')
			}
		}
		sb.WriteString("|\n")
	}
	return sb.String()
}

// ---------------------------------------------------------------- editor

func (a *App) openEditor(f vfs.FS, p string) {
	if f.ReadOnly() {
		a.showError(vfs.ErrReadOnly)
		return
	}
	a.runQuick(tr("Loading…"), func() (func(), error) {
		e, err := f.Stat(p)
		if err != nil {
			return nil, err
		}
		if e.Size > viewerLimit {
			if _, ok := f.(vfs.LocalPather); ok {
				return func() { a.openExternal(f, p) }, nil
			}
			return nil, fmt.Errorf(tr("file is too large for the built-in editor (%s)"), humanSize(e.Size))
		}
		r, err := f.Open(p)
		if err != nil {
			return nil, err
		}
		data, err := io.ReadAll(r)
		r.Close()
		if err != nil {
			return nil, err
		}
		if isBinary(data) {
			return nil, fmt.Errorf(tr("%s looks like a binary file"), vfs.Base(p))
		}
		return func() { a.showEditor(f, p, string(data)) }, nil
	})
}

func (a *App) showEditor(f vfs.FS, p string, text string) {
	if isMarkdownName(p) {
		a.showMDEditor(f, p, text)
		return
	}
	w := newDocFrame(a)
	ed := newEditEntry()
	ed.SetText(text)
	ed.TextStyle.Monospace = true
	ed.Wrapping = fyne.TextWrapOff
	saved := text
	status := widget.NewLabel(locDisplay(f, p))
	status.Truncation = fyne.TextTruncateEllipsis
	save := func() {
		wr, err := f.Create(p)
		if err == nil {
			_, err = io.WriteString(wr, ed.Text)
			if cerr := wr.Close(); err == nil {
				err = cerr
			}
		}
		if err != nil {
			showErrorIn(a.win, err, func() { w.focus() })
			return
		}
		saved = ed.Text
		if ed.OnChanged != nil {
			ed.OnChanged(ed.Text) // no longer marked as changed
		}
		status.SetText(tr("Saved: ") + locDisplay(f, p))
		a.refreshBoth()
	}
	closeBtn := widget.NewButtonWithIcon("", theme.CancelIcon(), w.Close)
	maxBtn := widget.NewButtonWithIcon("", theme.ViewFullScreenIcon(), w.toggleMaximize)
	saveBtn := widget.NewButtonWithIcon(tr("Save"), theme.DocumentSaveIcon(), save)
	for _, b := range []*widget.Button{closeBtn, maxBtn, saveBtn} {
		b.Importance = widget.LowImportance
	}
	zoom := a.newZoomable()
	header, title := docHeader(tr("Edit — ")+vfs.Base(p), append(zoom.buttons(), saveBtn, maxBtn, closeBtn)...)
	ed.OnChanged = func(s string) {
		if s != saved {
			title.SetText(tr("Edit — ") + vfs.Base(p) + " *")
		} else {
			title.SetText(tr("Edit — ") + vfs.Base(p))
		}
	}
	ed.on(w, "Ctrl+S", save)
	zoom.keys(func(k string, fn func()) { ed.on(w, k, fn) })
	ed.onEsc = w.Close
	ed.onF11 = w.toggleMaximize
	hint := widget.NewLabel(tr("Ctrl+S save · Ctrl+= Ctrl+- text size · Ctrl+Alt+= Ctrl+Alt+- line spacing · Esc close · F11 maximize"))
	w.SetContent(container.NewBorder(header, container.NewBorder(nil, nil, nil, hint, status), nil, nil, zoom.wrap(ed)))
	w.focusObj = ed
	w.closeIntercept = func() {
		if ed.Text == saved {
			w.forceClose()
			return
		}
		confirm(a.win, tr("Unsaved changes"), tr("Discard changes to ")+vfs.Base(p)+"?", tr("Discard"), func(ok bool) {
			if ok {
				w.forceClose()
			} else {
				w.focus()
			}
		})
	}
	a.activePanel().openDoc(w)
	w.focus()
}

// ---------------------------------------------------------------- checksums & properties

func (a *App) checksums() {
	p := a.activePanel()
	t := p.tab()
	var files []ops.Item
	for _, it := range p.selectedItems() {
		if !it.Entry.IsDir {
			files = append(files, it)
		}
	}
	if len(files) == 0 {
		return
	}
	var sb strings.Builder
	a.runJob(tr("Calculating checksums"), func(ctx context.Context, pr *ops.Progress) error {
		pr.TotalFiles.Store(int64(len(files)))
		for _, it := range files {
			pr.SetCurrent(it.Path)
			h, err := ops.Hashes(ctx, t.fs, it.Path)
			if err != nil {
				return err
			}
			fmt.Fprintf(&sb, "%s\n  MD5     %s\n  SHA-1   %s\n  SHA-256 %s\n\n", it.Entry.Name, h["MD5"], h["SHA-1"], h["SHA-256"])
			pr.DoneFiles.Add(1)
		}
		return nil
	}, func(err error) {
		if err != nil {
			return
		}
		ent := widget.NewMultiLineEntry()
		ent.SetText(sb.String())
		ent.TextStyle.Monospace = true
		showCustom(a.win, tr("Checksums"), tr("Close"), ent, fyne.NewSize(820, 400), a.focusActive)
	})
}

func (a *App) properties() {
	p := a.activePanel()
	t := p.tab()
	e, ok := t.current()
	if !ok || e.Name == ".." {
		e = vfs.Entry{Name: vfs.Base(t.path), IsDir: true}
		if st, err := t.fs.Stat(t.path); err == nil {
			e = st
		}
	}
	full := t.fs.Join(t.path, e.Name)
	if e.Name == vfs.Base(t.path) && (!ok || t.items[t.cursor].Name == "..") {
		full = t.path
	}
	sizeLbl := widget.NewLabel(humanSize(e.Size))
	if e.IsDir {
		sizeLbl.SetText(tr("calculating…"))
		go func() {
			s, nf, nd, err := ops.DirSize(context.Background(), t.fs, full)
			uiDo(func() {
				if err != nil {
					sizeLbl.SetText(err.Error())
				} else {
					sizeLbl.SetText(fmt.Sprintf(tr("%s (%d bytes), %s, %s"), humanSize(s), s, plural(nf, "file"), plural(nd, "folder")))
				}
			})
		}()
	} else {
		sizeLbl.SetText(fmt.Sprintf(tr("%s (%d bytes)"), humanSize(e.Size), e.Size))
	}
	typ := tr("File")
	switch {
	case e.IsLink:
		typ = tr("Symbolic link")
	case e.IsDir:
		typ = tr("Folder")
	}
	wrapped := func(s string) *widget.Label { // long names/paths wrap instead of widening the dialog
		l := widget.NewLabel(s)
		l.Wrapping = fyne.TextWrapBreak
		return l
	}
	form := widget.NewForm(
		widget.NewFormItem(tr("Name"), wrapped(e.Name)),
		widget.NewFormItem(tr("Location"), wrapped(locDisplay(t.fs, t.fs.Parent(full)))),
		widget.NewFormItem(tr("Type"), widget.NewLabel(typ)),
		widget.NewFormItem(tr("Size"), sizeLbl),
		widget.NewFormItem(tr("Modified"), widget.NewLabel(e.ModTime.Format("2006-01-02 15:04:05"))),
	)
	if e.Attrs != "" {
		form.Append(tr("Attributes"), widget.NewLabel(attrNames(e.Attrs)))
	} else {
		form.Append(tr("Mode"), widget.NewLabel(e.Mode.String()))
	}
	content := container.NewVBox(form)
	chm, canChmod := t.fs.(vfs.Chmoder)
	var checks []*widget.Check
	var readOnly, hidden *widget.Check // Windows disks: attributes instead of permissions
	wasHidden := len(e.Attrs) > 1 && e.Attrs[1] == 'H'
	local, isLocal := t.fs.(*vfs.Local)
	if canChmod && !t.fs.ReadOnly() && isLocal && runtime.GOOS == "windows" {
		readOnly = widget.NewCheck(tr("Read-only"), nil)
		readOnly.SetChecked(e.Mode&0o200 == 0)
		hidden = widget.NewCheck(tr("Hidden"), nil)
		hidden.SetChecked(wasHidden)
		content.Add(widget.NewSeparator())
		content.Add(container.NewHBox(readOnly, hidden))
	} else if canChmod && !t.fs.ReadOnly() {
		grid := container.NewGridWithColumns(4, widget.NewLabel(""), widget.NewLabel(tr("Read")), widget.NewLabel(tr("Write")), widget.NewLabel(tr("Exec")))
		who := []string{tr("Owner"), tr("Group"), tr("Others")}
		for i := 0; i < 3; i++ {
			grid.Add(widget.NewLabel(who[i]))
			for j := 0; j < 3; j++ {
				bit := fs.FileMode(1) << uint(8-(i*3+j))
				c := widget.NewCheck("", nil)
				c.SetChecked(e.Mode&bit != 0)
				checks = append(checks, c)
				grid.Add(c)
			}
		}
		content.Add(widget.NewSeparator())
		content.Add(widget.NewLabel(tr("Permissions")))
		content.Add(grid)
	}
	var d *dialog.ConfirmDialog
	keyed, kc := withKeys(content, func() { d.Confirm() }, func() { d.Dismiss() })
	d = dialog.NewCustomConfirm(tr("Properties"), tr("Apply"), tr("Close"), keyed, func(ok bool) {
		defer a.focusActive()
		if ok && readOnly != nil {
			changed := false
			if hidden.Checked != wasHidden {
				if err := platform.SetHidden(local.LocalPath(full), hidden.Checked); err != nil {
					a.showError(err)
					return
				}
				changed = true
			}
			if readOnly.Checked != (e.Mode&0o200 == 0) {
				mode := e.Mode.Perm() | 0o200
				if readOnly.Checked {
					mode &^= 0o222
				}
				if err := chm.Chmod(full, mode); err != nil {
					a.showError(err)
					return
				}
				changed = true
			}
			if changed {
				p.reload()
			}
			return
		}
		if !ok || len(checks) == 0 {
			return
		}
		var mode fs.FileMode
		for k, c := range checks {
			if c.Checked {
				mode |= 1 << uint(8-k)
			}
		}
		mode |= e.Mode & (fs.ModeSetuid | fs.ModeSetgid | fs.ModeSticky)
		if mode == e.Mode.Perm()|(e.Mode&(fs.ModeSetuid|fs.ModeSetgid|fs.ModeSticky)) {
			return
		}
		if err := chm.Chmod(full, mode); err != nil {
			a.showError(err)
			return
		}
		p.reload()
	}, a.win)
	d.Resize(fyne.NewSize(560, 420))
	showDialog(a.win, d)
	a.win.Canvas().Focus(kc)
}

// ---------------------------------------------------------------- compare

func (a *App) compareDirs() {
	l, r := a.panels[0].tab(), a.panels[1].tab()
	strip := func(es []vfs.Entry) []vfs.Entry {
		out := make([]vfs.Entry, 0, len(es))
		for _, e := range es {
			if e.Name != ".." {
				out = append(out, e)
			}
		}
		return out
	}
	l.cmp, r.cmp = ops.CompareDirs(strip(l.items), strip(r.items))
	// select files that differ so they can be copied with F5 right away
	for _, t := range []*Tab{l, r} {
		t.sel = map[string]bool{}
		for n, st := range t.cmp {
			if st == ops.CmpOnlyHere || st == ops.CmpNewer {
				t.sel[n] = true
			}
		}
	}
	for _, p := range a.panels {
		p.list.refreshItems()
		p.updateStatus()
	}
	a.activePanel().status.SetText(tr("Compared: green = only here, blue = newer, grey = older, purple = size differs. Unique/newer are selected. Esc clears."))
}

// ---------------------------------------------------------------- batch rename

func (a *App) batchRename() {
	p := a.activePanel()
	t := p.tab()
	items := p.selectedItems()
	if len(items) == 0 {
		return
	}
	if t.fs.ReadOnly() {
		a.showError(vfs.ErrReadOnly)
		return
	}
	entries := make([]vfs.Entry, len(items))
	for i, it := range items {
		entries[i] = it.Entry
	}
	mask := newDlgEntry()
	mask.SetText(tr("[N].[E]"))
	find := newDlgEntry()
	repl := newDlgEntry()
	regex := widget.NewCheck(tr("Regular expression"), nil)
	caseSel := widget.NewSelect([]string{tr("Unchanged"), "lower", "UPPER", tr("Title Case")}, nil)
	caseSel.SetSelectedIndex(0)
	start := newDlgEntry()
	start.SetText("1")
	width := newDlgEntry()
	width.SetText("1")

	newNames := make([]string, len(entries))
	var aiNames []string // Claude's names, while the rules are not touched
	var previewErr string
	preview := widget.NewList(func() int { return len(entries) },
		func() fyne.CanvasObject { return widget.NewLabel("") },
		func(i widget.ListItemID, o fyne.CanvasObject) {
			o.(*widget.Label).SetText(entries[i].Name + "  →  " + newNames[i])
		})
	errLbl := widget.NewLabel("")
	errLbl.Wrapping = fyne.TextWrapWord
	update := func() {
		if aiNames != nil {
			copy(newNames, aiNames)
			preview.Refresh()
			return
		}
		st, _ := strconv.Atoi(start.Text)
		wd, _ := strconv.Atoi(width.Text)
		names, err := ops.ApplyRename(ops.RenameRule{Mask: mask.Text, Find: find.Text, Replace: repl.Text,
			Regex: regex.Checked, Case: caseSel.SelectedIndex(), CounterStart: st, CounterStep: 1, CounterWidth: wd}, entries)
		previewErr = ""
		if err != nil {
			previewErr = err.Error()
		} else {
			copy(newNames, names)
		}
		errLbl.SetText(previewErr)
		preview.Refresh()
	}
	ruleChanged := func() {
		if aiNames != nil {
			aiNames = nil
			errLbl.SetText("")
		}
		update()
	}
	for _, e := range []*dlgEntry{mask, find, repl, start, width} {
		e.OnChanged = func(string) { ruleChanged() }
	}
	regex.OnChanged = func(bool) { ruleChanged() }
	caseSel.OnChanged = func(string) { ruleChanged() }
	update()

	describe := newDlgEntry()
	describe.SetPlaceHolder(tr("…or describe the new names in words, e.g. “photos as 2024-05-01 Trip 01.jpg by date”"))
	aiBtn := widget.NewButtonWithIcon(trAI("Claude (Ctrl+I)"), theme.QuestionIcon(), nil)
	askAI := func() {
		desc := strings.TrimSpace(describe.Text)
		if desc == "" {
			a.win.Canvas().Focus(describe)
			return
		}
		aiBtn.Disable()
		a.askAIRename(t.fs, items, entries, desc, func(names []string, note string) {
			aiBtn.Enable()
			if names == nil {
				return
			}
			aiNames = names
			previewErr = ""
			errLbl.SetText(strings.TrimSpace(trAI("Names by Claude: check them below. Changing the mask goes back to the rules.") + "\n" + note))
			update()
			a.win.Canvas().Focus(describe)
		})
	}
	aiBtn.OnTapped = askAI

	help := widget.NewLabel(tr("[N] name  [E] extension  [C] counter  [D] date (YYYYMMDD)"))
	form := widget.NewForm(
		widget.NewFormItem(tr("Mask"), mask),
		widget.NewFormItem(tr("Find"), find),
		widget.NewFormItem(tr("Replace with"), repl),
		widget.NewFormItem("", regex),
		widget.NewFormItem(tr("Case"), caseSel),
		widget.NewFormItem(tr("Counter start / width"), container.NewGridWithColumns(2, start, width)),
		widget.NewFormItem(aiName, container.NewBorder(nil, nil, nil, aiBtn, describe)),
	)
	content := container.NewBorder(container.NewVBox(help, form, errLbl), nil, nil, nil, preview)
	var d *dialog.ConfirmDialog
	d = dialog.NewCustomConfirm(fmt.Sprintf(tr("Batch rename %d items"), len(entries)), tr("Rename"), tr("Cancel"), content, func(ok bool) {
		if !ok || previewErr != "" {
			a.focusActive()
			return
		}
		// detect duplicates
		seen := map[string]bool{}
		for _, n := range newNames {
			if n == "" || seen[n] || strings.ContainsAny(n, "/\\") {
				a.showError(fmt.Errorf(tr("invalid or duplicate target name: %q"), n))
				return
			}
			seen[n] = true
		}
		var errs []string
		// two-phase rename to allow swaps
		tmp := make([]string, len(entries))
		for i, e := range entries {
			if newNames[i] == e.Name {
				continue
			}
			tmp[i] = t.fs.Join(t.path, fmt.Sprintf(tr(".twinfm-ren-%d-%s"), i, e.Name))
			if err := t.fs.Rename(t.fs.Join(t.path, e.Name), tmp[i]); err != nil {
				errs = append(errs, err.Error())
				tmp[i] = ""
			}
		}
		lp, local := undoLocal(t.fs)
		rec := undo.Record{Kind: undo.KindBatch}
		for i := range entries {
			if tmp[i] == "" {
				continue
			}
			if err := t.fs.Rename(tmp[i], t.fs.Join(t.path, newNames[i])); err != nil {
				errs = append(errs, err.Error())
				_ = t.fs.Rename(tmp[i], t.fs.Join(t.path, entries[i].Name))
			} else if local {
				rec.Steps = append(rec.Steps, undo.Step{Op: undo.Renamed, From: lp.LocalPath(t.fs.Join(t.path, entries[i].Name)), To: lp.LocalPath(t.fs.Join(t.path, newNames[i]))})
			}
		}
		rec.Items = len(rec.Steps)
		a.undo.Add(rec)
		if len(errs) > 0 {
			a.showError(fmt.Errorf(tr("%s"), strings.Join(errs, "\n")))
		}
		t.sel = map[string]bool{}
		p.reload()
		a.focusActive()
	}, a.win)
	d.Resize(fyne.NewSize(760, 620))
	for _, e := range []*dlgEntry{mask, find, repl, start, width, describe} {
		e.onEnter, e.onEsc = d.Confirm, d.Dismiss
		e.ctrlKeys = map[fyne.KeyName]func(){fyne.KeyI: askAI}
	}
	describe.onEnter = askAI // Enter in the description asks, it does not rename
	showDialog(a.win, d)
	a.win.Canvas().Focus(mask)
	mask.selectRange(0, len([]rune(mask.Text)))
}

// ---------------------------------------------------------------- search

// searchView is the search shown in a panel (for tests).
type searchView struct {
	frame             *docFrame
	pattern, contains *dlgEntry
	kinds             *fyne.Container
	list              *widget.List
}

func (a *App) showSearch() {
	p := a.activePanel()
	t := p.tab()
	f, root, stack := t.fs, t.path, t.stack
	w := newDocFrame(a)
	w.title = tr("Search in ") + t.Display()
	pattern := newDlgEntry()
	pattern.onEsc = w.Close
	pattern.SetPlaceHolder(tr("*.go;*.md  or part of a name"))
	pattern.SetText("*")
	contains := newDlgEntry()
	contains.onEsc = w.Close
	contains.SetPlaceHolder(tr("text inside files (optional)"))
	icase := widget.NewCheck(tr("Ignore case"), nil)
	icase.SetChecked(true)
	status := widget.NewLabel("")
	var results []ops.SearchResult
	list := widget.NewList(func() int { return len(results) },
		func() fyne.CanvasObject {
			return container.NewVBox(widget.NewLabel(""), widget.NewLabel(""))
		},
		func(i widget.ListItemID, o fyne.CanvasObject) {
			r := results[i]
			box := o.(*fyne.Container)
			l1, l2 := box.Objects[0].(*widget.Label), box.Objects[1].(*widget.Label)
			name := r.Path
			if r.Entry.IsDir {
				name += "/"
			}
			l1.SetText(name)
			l1.TextStyle.Bold = true
			if r.Binary {
				l2.SetText("    " + fmt.Sprintf(tr("found in a file that is not text (%s)"), humanSize(r.Entry.Size)))
			} else if r.Line != "" {
				l2.SetText("    " + r.Line)
				l2.Show()
			} else {
				l2.SetText(fmt.Sprintf(tr("    %s   %s"), humanSize(r.Entry.Size), r.Entry.ModTime.Format("2006-01-02 15:04")))
			}
		})
	list.OnSelected = func(i widget.ListItemID) {
		r := results[i]
		p.navigate(f, f.Parent(r.Path), stack, r.Entry.Name)
		p.focus()
		list.UnselectAll() // a second click on it jumps again
	}
	var cancel context.CancelFunc
	startBtn := widget.NewButton(tr("Search"), nil)
	stopBtn := widget.NewButton(tr("Stop"), func() {
		if cancel != nil {
			cancel()
		}
	})
	startBtn.Importance = widget.HighImportance
	run := func() {
		if cancel != nil {
			cancel()
		}
		var ctx context.Context
		ctx, cancel = context.WithCancel(context.Background())
		results = nil
		list.UnselectAll()
		list.Refresh()
		status.SetText(tr("Searching…"))
		out := make(chan ops.SearchResult, 256)
		q := ops.SearchQuery{Pattern: pattern.Text, Contains: contains.Text, IgnoreCase: icase.Checked}
		go func() { _ = ops.Search(ctx, f, root, q, out) }()
		go func() {
			batch := []ops.SearchResult{}
			flush := func(final bool) {
				b := batch
				batch = nil
				uiDo(func() {
					results = append(results, b...)
					list.Refresh()
					if final {
						if ctx.Err() != nil {
							status.SetText(fmt.Sprintf(tr("Stopped. %d found"), len(results)))
						} else {
							status.SetText(fmt.Sprintf(tr("Done. %d found"), len(results)))
						}
					} else {
						status.SetText(fmt.Sprintf(tr("Searching… %d found"), len(results)))
					}
				})
			}
			n := 0
			for r := range out {
				batch = append(batch, r)
				n++
				if len(batch) >= 50 {
					flush(false)
				}
			}
			flush(true)
		}()
	}
	startBtn.OnTapped = run
	pattern.OnSubmitted = func(string) { run() }
	contains.OnSubmitted = func(string) { run() }
	form := widget.NewForm(
		widget.NewFormItem(tr("File name"), pattern),
		widget.NewFormItem(tr("Containing"), contains),
		widget.NewFormItem("", icase),
	)
	// the other kinds of search, with what is typed here
	other := func(label, id string) *widget.Button {
		b := widget.NewButton(label, func() {
			seed := strings.TrimSpace(contains.Text)
			if pt := strings.TrimSpace(pattern.Text); seed == "" && pt != "*" && !strings.ContainsAny(pt, "*?;") {
				seed = pt
			}
			a.searchSeed, a.searchSeedAt = seed, time.Now()
			w.Close()
			a.runAction(id)
		})
		b.Importance = widget.LowImportance
		if ks := a.keysFor(id); len(ks) > 0 {
			b.SetText(label + "  " + ks[0])
		}
		return b
	}
	kinds := container.NewHBox(widget.NewLabel(tr("Other kinds of search:")),
		other(tr("Words in documents (index)"), "search_words"),
		other(tr("By meaning (AI)"), "ai_search"),
		other(tr("Pictures by what they show (AI)"), "search_pictures"),
		other(tr("Smart folders"), "smart_folders"))
	closeB := widget.NewButtonWithIcon("", theme.CancelIcon(), w.Close)
	closeB.Importance = widget.LowImportance
	header, _ := docHeader(tr("Search in ")+t.Display(), closeB)
	top := container.NewVBox(header, form, container.NewHBox(startBtn, stopBtn, status), container.NewHScroll(kinds))
	w.SetContent(container.NewBorder(top, widget.NewLabel(tr("Click a result to jump to it in the panel.")), nil, nil, list))
	w.onClosed = func() {
		if cancel != nil {
			cancel()
		}
	}
	w.onKey = func(ev *fyne.KeyEvent) {
		if ev.Name == fyne.KeyEscape {
			w.Close()
		}
	}
	w.owner = &searchView{frame: w, pattern: pattern, contains: contains, kinds: kinds, list: list}
	pattern.tabTo = func() { a.win.Canvas().Focus(contains) }
	contains.tabTo = func() { a.win.Canvas().Focus(pattern) }
	w.focusObj = pattern
	p.other().openDoc(w)
	w.focus()
	pattern.selectRange(0, len([]rune(pattern.Text)))
}

// ---------------------------------------------------------------- network

func parseConnURL(s string) (vfs.ConnParams, error) {
	u, err := url.Parse(s)
	if err != nil {
		return vfs.ConnParams{}, err
	}
	cp := vfs.ConnParams{Proto: u.Scheme, Host: u.Hostname(), Dir: u.Path}
	if u.User != nil {
		cp.User = u.User.Username()
		cp.Password, _ = u.User.Password()
	}
	if ps := u.Port(); ps != "" {
		cp.Port, _ = strconv.Atoi(ps)
	}
	switch cp.Proto {
	case "ftps":
		cp.Proto, cp.TLS = "ftp", true
	case "webdav", "webdavs", "dav", "davs":
		// the URL path is the server base path (e.g. Nextcloud's remote.php/dav/files/u)
		cp.Share, cp.Dir = strings.Trim(u.Path, "/"), ""
		cp.TLS = strings.HasSuffix(cp.Proto, "s")
	}
	return cp, nil
}

// hostKeyPrompt runs on a worker goroutine and asks the user in the UI.
func (a *App) hostKeyPrompt(host, fp string, changed bool) bool {
	ch := make(chan bool, 1)
	uiDo(func() {
		msg := fmt.Sprintf(tr("The authenticity of host %s can't be established.\nKey fingerprint: %s\n\nTrust this host and remember it?"), host, fp)
		if changed {
			msg = fmt.Sprintf(tr("WARNING: the host key for %s HAS CHANGED!\nThis could be a man-in-the-middle attack.\nNew fingerprint: %s\n\nConnect anyway (key will NOT be saved)?"), host, fp)
		}
		a.prompting++ // the "Connecting…" progress must not cover the question
		if a.quickDlg != nil {
			a.quickDlg.Hide()
		}
		confirm(a.win, tr("Host key"), msg, tr("Trust"), func(ok bool) { a.prompting--; ch <- ok })
	})
	return <-ch
}

func (a *App) showConnect(cp vfs.ConnParams) {
	names := []string{}
	for _, c := range a.cfg.Connections {
		names = append(names, c.Name)
	}
	sort.Strings(names)
	proto := widget.NewSelect([]string{"sftp", "ftp", "ftps", "webdav", "webdavs", "smb", "s3"}, nil)
	share := newDlgEntry()
	region := newDlgEntry()
	region.SetPlaceHolder(tr("S3 region, e.g. us-east-1 (optional)"))
	host := newDlgEntry()
	port := newDlgEntry()
	user := newDlgEntry()
	pass := newDlgPassword()
	key := newDlgEntry()
	key.SetPlaceHolder(tr("~/.ssh/id_ed25519 (optional; agent and default keys are tried)"))
	dir := newDlgEntry()
	dir.SetPlaceHolder(tr("start folder (optional)"))
	name := newDlgEntry()
	name.SetPlaceHolder(tr("save as… (optional)"))
	fill := func(c vfs.ConnParams) {
		p := c.Proto
		if c.TLS && p == "ftp" {
			p = "ftps"
		}
		if p == "" {
			p = "sftp"
		}
		proto.SetSelected(p)
		host.SetText(c.Host)
		if c.Port != 0 {
			port.SetText(strconv.Itoa(c.Port))
		} else {
			port.SetText("")
		}
		user.SetText(c.User)
		pass.SetText(c.Password)
		key.SetText(c.KeyFile)
		share.SetText(c.Share)
		region.SetText(c.Region)
		dir.SetText(c.Dir)
		name.SetText(c.Name)
	}
	hints := func(p string) {
		switch p {
		case "smb":
			share.SetPlaceHolder(tr("share name (optional; root lists shares)"))
			user.SetPlaceHolder(tr(`user or DOMAIN\user (empty = guest)`))
			port.SetPlaceHolder("445")
		case "s3":
			share.SetPlaceHolder(tr("bucket (optional; root lists buckets)"))
			host.SetPlaceHolder(tr("s3.amazonaws.com / minio.local:9000 / <account>.r2.cloudflarestorage.com"))
			user.SetPlaceHolder(tr("access key"))
			pass.SetPlaceHolder(tr("secret key"))
			port.SetPlaceHolder("443")
		case "webdav", "webdavs":
			share.SetPlaceHolder(tr("server path, e.g. remote.php/dav/files/USER (Nextcloud)"))
			port.SetPlaceHolder(map[bool]string{true: "443", false: "80"}[p == "webdavs"])
		case "ftp", "ftps":
			share.SetPlaceHolder(tr("(not used)"))
			user.SetPlaceHolder(tr("empty = anonymous"))
			port.SetPlaceHolder("21")
		default:
			share.SetPlaceHolder(tr("(not used)"))
			user.SetPlaceHolder("")
			port.SetPlaceHolder("22")
		}
	}
	proto.OnChanged = hints
	saved := widget.NewSelect(names, func(n string) {
		for _, c := range a.cfg.Connections {
			if c.Name == n {
				fill(c)
			}
		}
	})
	saved.PlaceHolder = "(saved connections)"
	fill(cp)
	items := []*widget.FormItem{
		widget.NewFormItem(tr("Saved"), saved),
		widget.NewFormItem(tr("Protocol"), proto),
		widget.NewFormItem(tr("Host"), host),
		widget.NewFormItem(tr("Port"), port),
		widget.NewFormItem(tr("User"), user),
		widget.NewFormItem(tr("Password"), pass),
		widget.NewFormItem(tr("Key file"), key),
		widget.NewFormItem(tr("Share / bucket / path"), share),
		widget.NewFormItem(tr("Region"), region),
		widget.NewFormItem(tr("Folder"), dir),
		widget.NewFormItem(tr("Save as"), name),
	}
	d := dialog.NewForm(tr("Connect to server"), tr("Connect"), tr("Cancel"), items, func(ok bool) {
		if !ok {
			a.focusActive()
			return
		}
		c := vfs.ConnParams{Proto: proto.Selected, Host: strings.TrimSpace(host.Text), User: strings.TrimSpace(user.Text),
			Password: pass.Text, KeyFile: strings.TrimSpace(key.Text), Dir: strings.TrimSpace(dir.Text), Name: strings.TrimSpace(name.Text),
			Share: strings.Trim(strings.TrimSpace(share.Text), "/"), Region: strings.TrimSpace(region.Text)}
		if c.Proto == "webdavs" {
			c.TLS = true
		}
		c.Port, _ = strconv.Atoi(strings.TrimSpace(port.Text))
		if c.Proto == "ftps" {
			c.Proto, c.TLS = "ftp", true
		}
		if strings.HasPrefix(c.KeyFile, "~") {
			c.KeyFile = vfs.HomeDir() + c.KeyFile[1:]
		}
		if c.Host == "" {
			a.showError(errors.New(tr("host is required")))
			return
		}
		if c.Name != "" {
			found := false
			for i, o := range a.cfg.Connections {
				if o.Name == c.Name {
					a.cfg.Connections[i] = c
					found = true
				}
			}
			if !found {
				a.cfg.Connections = append(a.cfg.Connections, c)
			}
			_ = a.cfg.Save()
		}
		a.connect(c)
	}, a.win)
	d.Resize(fyne.NewSize(560, 560))
	var first fyne.Focusable = host
	if cp.Host != "" && cp.User != "" {
		first = pass
	}
	armForm(a.win, d, first, share, region, host, port, user, pass, key, dir, name)
}

func (a *App) connect(c vfs.ConnParams) {
	p := a.activePanel()
	a.runQuick(tr("Connecting to ")+c.Host+"…", func() (func(), error) {
		f, err := vfs.Dial(c, a.hostKeyPrompt)
		if err != nil {
			return nil, err
		}
		return func() {
			if old, ok := a.conns[f.ID()]; ok {
				f.Close()
				f = old
			} else {
				a.conns[f.ID()] = f
			}
			start := c.Dir
			if start == "" {
				start = "/"
				if h, ok := f.(vfs.Homer); ok {
					start = h.Home()
				}
			}
			p.navigate(f, start, nil, "")
			p.focus()
		}, nil
	})
}

// ---------------------------------------------------------------- bookmarks management

func (a *App) manageBookmarks() {
	var list *widget.List
	sel := -1
	list = widget.NewList(func() int { return len(a.cfg.Bookmarks) },
		func() fyne.CanvasObject { return widget.NewLabel("") },
		func(i widget.ListItemID, o fyne.CanvasObject) {
			b := a.cfg.Bookmarks[i]
			loc := b.Path
			if b.Conn != "" {
				loc = b.Conn + ":" + b.Path
			}
			o.(*widget.Label).SetText(b.Name + "   —   " + loc)
		})
	list.OnSelected = func(i widget.ListItemID) { sel = i }
	move := func(d int) {
		if sel < 0 || sel+d < 0 || sel+d >= len(a.cfg.Bookmarks) {
			return
		}
		bs := a.cfg.Bookmarks
		bs[sel], bs[sel+d] = bs[sel+d], bs[sel]
		sel += d
		list.Select(sel)
		list.Refresh()
	}
	del := widget.NewButton(tr("Delete"), func() {
		if sel < 0 || sel >= len(a.cfg.Bookmarks) {
			return
		}
		a.cfg.Bookmarks = append(a.cfg.Bookmarks[:sel], a.cfg.Bookmarks[sel+1:]...)
		sel = -1
		list.UnselectAll()
		list.Refresh()
	})
	up := widget.NewButton(tr("Up"), func() { move(-1) })
	down := widget.NewButton(tr("Down"), func() { move(1) })
	content := container.NewBorder(nil, container.NewHBox(up, down, del), nil, nil, list)
	showCustom(a.win, tr("Bookmarks"), tr("Close"), content, fyne.NewSize(600, 450), func() { _ = a.cfg.Save(); a.focusActive() })
}

// takeSearchSeed gives what the search window passed on, once, and only
// soon after: a search that did not open (no AI set up) leaves nothing
// for a later one.
func (a *App) takeSearchSeed() string {
	s := a.searchSeed
	a.searchSeed = ""
	if time.Since(a.searchSeedAt) > 2*time.Minute {
		return ""
	}
	return s
}

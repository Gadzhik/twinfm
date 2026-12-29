package ui

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/dialog"
	"fyne.io/fyne/v2/layout"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"

	"twinfm/internal/containers"
	"twinfm/internal/ops"
	"twinfm/internal/platform"
	"twinfm/internal/undo"
	"twinfm/internal/vfs"
	"twinfm/internal/vms"
)

// ---------------------------------------------------------------- jobs

// runQuick runs fn in background with a small busy indicator; fn returns a UI continuation.
func (a *App) runQuick(msg string, fn func() (func(), error)) {
	d := dialog.NewCustomWithoutButtons(msg, widget.NewProgressBarInfinite(), a.win)
	a.quickDlg = d
	finished := make(chan struct{})
	go func() {
		select {
		case <-finished:
		case <-time.After(250 * time.Millisecond):
			uiDo(func() {
				select {
				case <-finished:
				default:
					if a.prompting == 0 {
						d.Show()
					}
				}
			})
		}
	}()
	go func() {
		cont, err := fn()
		close(finished)
		uiDo(func() {
			d.Hide()
			if a.quickDlg == d {
				a.quickDlg = nil
			}
			if err != nil {
				a.showError(err)
				return
			}
			if cont != nil {
				cont()
			}
		})
	}()
}

// conflictAsker returns the Copier's question for a job; the question goes
// away when the job is cancelled.
func (a *App) conflictAsker(ctx context.Context) ops.ConflictFunc {
	return func(dst string, src, existing vfs.Entry) ops.Resolution {
		return a.askConflict(ctx, dst, src, existing)
	}
}

// askConflict is called from a worker goroutine and blocks until the user
// answers or ctx is cancelled.
func (a *App) askConflict(ctx context.Context, dst string, src, existing vfs.Entry) ops.Resolution {
	ch := make(chan ops.Resolution, 1)
	var dismiss func() // UI thread only
	uiDo(func() {
		msg := fmt.Sprintf(tr("%s already exists.\n\nNew:      %s, %s\nExisting: %s, %s"), dst,
			humanSize(src.Size), src.ModTime.Format("2006-01-02 15:04:05"),
			humanSize(existing.Size), existing.ModTime.Format("2006-01-02 15:04:05"))
		var d dialog.Dialog
		answered := false
		answer := func(r ops.Resolution) func() {
			return func() {
				if answered { // a key and a click, or two keys
					return
				}
				answered = true
				a.asking--
				d.Hide()
				ch <- r
			}
		}
		btns := container.NewGridWithColumns(3,
			widget.NewButton(tr("Overwrite (O)"), answer(ops.Overwrite)),
			widget.NewButton(tr("Overwrite all (A)"), answer(ops.OverwriteAll)),
			widget.NewButton(tr("Keep both (K)"), answer(ops.RenameNew)),
			widget.NewButton(tr("Skip (S / Enter)"), answer(ops.Skip)),
			widget.NewButton(tr("Skip all (L)"), answer(ops.SkipAll)),
			widget.NewButton(tr("Cancel (Esc)"), answer(ops.Cancel)),
		)
		keyed, kc := withKeys(container.NewVBox(widget.NewLabel(msg), btns), answer(ops.Skip), answer(ops.Cancel))
		kc.runes = map[rune]func(){
			'o': answer(ops.Overwrite), 'a': answer(ops.OverwriteAll), 'k': answer(ops.RenameNew),
			's': answer(ops.Skip), 'l': answer(ops.SkipAll),
		}
		d = dialog.NewCustomWithoutButtons(tr("File exists"), keyed, a.win)
		a.asking++ // keeps the progress dialog from covering the question
		dismiss = answer(ops.Cancel)
		d.Show()
		a.win.Canvas().Focus(kc)
	})
	select {
	case r := <-ch:
		return r
	case <-ctx.Done(): // cancelled from the progress dialog or Ctrl+J
		uiDo(func() {
			if dismiss != nil {
				dismiss()
			}
		})
		return ops.Cancel
	}
}

// ---------------------------------------------------------------- copy / move

func (a *App) copyOrMove(move bool) {
	src := a.activePanel()
	dst := src.other()
	items := src.selectedItems()
	if len(items) == 0 {
		return
	}
	st, dt := src.tab(), dst.tab()
	verb := tr("Copy")
	if move {
		verb = tr("Move")
	}
	what := fmt.Sprintf(tr("%d items"), len(items))
	if len(items) == 1 {
		what = items[0].Entry.Name
	}
	target := newDlgEntry()
	target.SetText(dt.Display())
	if len(items) == 1 {
		target.SetText(strings.TrimSuffix(dt.Display(), "/") + "/" + items[0].Entry.Name)
		if dt.path == "/" && dt.fs.Scheme() == "local" {
			target.SetText("/" + items[0].Entry.Name)
		}
	}
	var d *dialog.CustomDialog
	run := func(queue bool) {
		d.Hide()
		dstFS, dstDir, newName := dt.fs, dt.path, ""
		txt := strings.TrimSpace(target.Text)
		if txt != dt.Display() {
			// user edited the target: only local paths or a new name within the same location are supported
			base := strings.TrimSuffix(dt.Display(), "/")
			if strings.HasPrefix(txt, base+"/") && !strings.Contains(strings.TrimPrefix(txt, base+"/"), "/") {
				newName = strings.TrimPrefix(txt, base+"/")
			} else if dt.fs.Scheme() == "local" || !strings.Contains(txt, "://") {
				lp := vfs.FromOS(txt)
				if e, err := a.local.Stat(lp); err == nil && e.IsDir {
					dstFS, dstDir = a.local, lp
				} else {
					dstFS, dstDir, newName = a.local, a.local.Parent(lp), vfs.Base(lp)
				}
			}
			if newName != "" && len(items) > 1 {
				newName = ""
			}
		}
		a.doCopy(st.fs, items, dstFS, dstDir, newName, move, queue, func() {
			src.reload()
			dst.reload()
		})
	}
	okBtn := widget.NewButton(verb, func() { run(false) })
	okBtn.Importance = widget.HighImportance
	queueBtn := widget.NewButtonWithIcon(tr("Queue (F2)"), theme.HistoryIcon(), func() { run(true) })
	cancelBtn := widget.NewButton(tr("Cancel"), func() { d.Hide(); a.focusActive() })
	note := widget.NewLabel(tr("Enter: ") + strings.ToLower(verb) + tr(" now   F2: add to the queue (runs after the queued operations)"))
	note.Importance = widget.LowImportance
	if r, q := a.jobs.activeCount(); r+q > 0 {
		note.SetText(fmt.Sprintf(tr("%d operation(s) in progress — F2 puts this one in the queue so they do not compete"), r+q))
		note.Importance = widget.WarningImportance
	}
	note.Wrapping = fyne.TextWrapWord
	content := container.NewVBox(widget.NewForm(widget.NewFormItem(tr("To"), target)), note,
		container.NewHBox(layout.NewSpacer(), cancelBtn, queueBtn, okBtn))
	d = dialog.NewCustomWithoutButtons(fmt.Sprintf(tr("%s %s"), verb, what), content, a.win)
	target.onEnter = func() { run(false) }
	target.onEsc = cancelBtn.OnTapped
	target.keys = map[fyne.KeyName]func(){fyne.KeyF2: func() { run(true) }}
	d.Resize(fyne.NewSize(640, 0))
	d.Show()
	a.win.Canvas().Focus(target)
}

func (a *App) doCopy(srcFS vfs.FS, items []ops.Item, dstFS vfs.FS, dstDir, newName string, move, queue bool, after func()) {
	title := tr("Copying")
	if move {
		title = tr("Moving")
	}
	start := a.runJob
	if queue {
		start = a.queueJob
		title += " " + fmt.Sprint(len(items)) + " item(s) to " + vfs.Base(dstDir)
	}
	u := newCopyUndo(srcFS, dstFS)
	start(title, func(ctx context.Context, pr *ops.Progress) error {
		c := &ops.Copier{Src: srcFS, Dst: dstFS, Move: move, OnConflict: a.conflictAsker(ctx), Progress: pr, Log: u.log()}
		return c.Run(ctx, items, dstDir, newName)
	}, func(error) {
		// what was done is kept, also when it stopped half-way
		u.add(a, move, items, dstDir)
		after()
	})
}

// ---------------------------------------------------------------- clipboard

func (a *App) clipSet(cut bool) {
	p := a.activePanel()
	items := p.selectedItems()
	if len(items) == 0 {
		return
	}
	a.clip = clipboard{fs: p.tab().fs, cut: cut}
	var lines []string
	for _, it := range items {
		a.clip.items = append(a.clip.items, it.Path)
		lines = append(lines, a.displayPath(p.tab().fs, it.Path))
	}
	a.fa.Clipboard().SetContent(strings.Join(lines, "\n"))
	verb := tr("Copied")
	if cut {
		verb = tr("Cut")
	}
	p.status.SetText(fmt.Sprintf(tr("%s %d item(s) to clipboard — Ctrl+V to paste"), verb, len(items)))
}

func (a *App) displayPath(f vfs.FS, p string) string {
	if lp, ok := f.(vfs.LocalPather); ok {
		return lp.LocalPath(p)
	}
	return locDisplay(f, p)
}

func (a *App) clipPaste() {
	p := a.activePanel()
	t := p.tab()
	if a.clip.fs == nil || len(a.clip.items) == 0 {
		// paste paths from the system clipboard (e.g. copied from another app)
		txt := a.fa.Clipboard().Content()
		var items []ops.Item
		for _, l := range strings.Split(txt, "\n") {
			l = strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(l), "file://"))
			if l == "" {
				continue
			}
			vp := vfs.FromOS(l)
			if e, err := a.local.Stat(vp); err == nil {
				items = append(items, ops.Item{Path: vp, Entry: e})
			}
		}
		if len(items) > 0 {
			a.doCopy(a.local, items, t.fs, t.path, "", false, false, p.reload)
		}
		return
	}
	var items []ops.Item
	for _, path := range a.clip.items {
		e, err := a.clip.fs.Stat(path)
		if err != nil {
			continue
		}
		items = append(items, ops.Item{Path: path, Entry: e})
	}
	move := a.clip.cut
	if move {
		a.clip = clipboard{}
	}
	a.doCopy(a.clipFS(), items, t.fs, t.path, "", move, false, func() { a.refreshBoth() })
}

func (a *App) clipFS() vfs.FS {
	if a.clip.fs == nil {
		return a.local
	}
	return a.clip.fs
}

func (a *App) copyPaths() {
	p := a.activePanel()
	var lines []string
	for _, it := range p.selectedItems() {
		lines = append(lines, a.displayPath(p.tab().fs, it.Path))
	}
	a.fa.Clipboard().SetContent(strings.Join(lines, "\n"))
}

// ---------------------------------------------------------------- delete / rename / mkdir

func (a *App) deleteSel(permanent bool) {
	p := a.activePanel()
	t := p.tab()
	items := p.selectedItems()
	if len(items) == 0 {
		return
	}
	a.deleteItems(t.fs, items, permanent, a.cfg.ConfirmDelete, func() { p.reload() })
}

// deleteItems moves items to the trash (local files, when enabled) or
// deletes them, asking first when ask is set; after runs when the job ends.
func (a *App) deleteItems(f vfs.FS, items []ops.Item, permanent, ask bool, after func()) {
	a.deleteItemsThen(f, items, permanent, ask, after, a.focusActive)
}

// deleteItemsThen is deleteItems with what to do when the question is
// answered no.
func (a *App) deleteItemsThen(f vfs.FS, items []ops.Item, permanent, ask bool, after, cancelled func()) {
	if f.ReadOnly() {
		a.showError(vfs.ErrReadOnly)
		return
	}
	lp, isLocal := f.(vfs.LocalPather)
	useTrash := isLocal && !permanent && a.cfg.UseTrash
	what := plural(len(items), "item")
	if len(items) == 1 {
		what = "\"" + items[0].Entry.Name + "\""
	}
	msg := fmt.Sprintf(tr("Move %s to trash?"), what)
	if !useTrash {
		msg = fmt.Sprintf(tr("PERMANENTLY delete %s?"), what)
	}
	if useTrash {
		for _, it := range items {
			// like the desktop, no trash on a system drive such as /tmp:
			// say so, and never delete for good without asking
			if top, no := platform.NoTrash(lp.LocalPath(it.Path)); no {
				useTrash, ask = false, true
				msg = fmt.Sprintf(tr("There is no trash on %s: the desktop keeps none on system folders such as /tmp.\n\nPERMANENTLY delete %s?"), top, what)
				if runtime.GOOS == "windows" {
					msg = fmt.Sprintf(tr("There is no Recycle Bin on %s: Windows keeps none on USB sticks, memory cards and network folders.\n\nPERMANENTLY delete %s?"), top, what)
					if platform.RecycleBinOff(top) {
						msg = fmt.Sprintf(tr("The Recycle Bin is turned off for %s (its Properties: \"Don't move files to the Recycle Bin\"), so Windows would delete for good.\n\nPERMANENTLY delete %s?"), top, what)
					}
				}
				break
			}
		}
	}
	done := func(error) {
		if after != nil {
			after()
		}
	}
	run := func() {
		if useTrash {
			rec := undo.Record{Kind: undo.KindTrash, Items: len(items)}
			if len(items) == 1 {
				rec.Name = items[0].Entry.Name
			}
			a.runJob(tr("Moving to trash"), func(ctx context.Context, pr *ops.Progress) error {
				pr.TotalFiles.Store(int64(len(items)))
				for _, it := range items {
					if ctx.Err() != nil {
						return ctx.Err()
					}
					pr.SetCurrent(it.Path)
					t, err := platform.TrashItem(lp.LocalPath(it.Path))
					if err != nil {
						return err
					}
					rec.Steps = append(rec.Steps, undo.Step{Op: undo.Trashed, From: t.Original, Trash: t})
					pr.DoneFiles.Add(1)
				}
				return nil
			}, func(err error) {
				if _, ok := undoLocal(f); ok {
					a.undo.Add(rec)
				}
				done(err)
			})
			return
		}
		a.runJob(tr("Deleting"), func(ctx context.Context, pr *ops.Progress) error {
			return ops.Delete(ctx, f, items, pr)
		}, done)
	}
	if !ask {
		run()
		return
	}
	confirm(a.win, tr("Delete"), msg, tr("Delete"), func(ok bool) {
		if ok {
			run()
		} else {
			cancelled()
		}
	})
}

func (a *App) rename() {
	p := a.activePanel()
	t := p.tab()
	e, ok := t.current()
	if !ok || e.Name == ".." {
		return
	}
	if t.fs.ReadOnly() {
		a.showError(vfs.ErrReadOnly)
		return
	}
	// in the flat view the name has its folders before it: they stay
	sub, base := "", e.Name
	if i := strings.LastIndex(e.Name, "/"); i >= 0 {
		sub, base = e.Name[:i+1], e.Name[i+1:]
	}
	entry := newDlgEntry()
	entry.SetText(base)
	d := dialog.NewForm(tr("Rename"), tr("Rename"), tr("Cancel"), []*widget.FormItem{widget.NewFormItem(tr("New name"), entry)}, func(ok bool) {
		defer a.focusActive()
		name := strings.TrimSpace(entry.Text)
		if !ok || name == "" || name == base || strings.ContainsAny(name, "/\\") {
			return
		}
		name = sub + name
		to := t.fs.Join(t.path, name)
		if _, err := t.fs.Stat(to); err == nil && !strings.EqualFold(name, e.Name) {
			a.showError(fmt.Errorf(tr("%s already exists"), name))
			return
		}
		from := t.fs.Join(t.path, e.Name)
		if err := t.fs.Rename(from, to); err != nil {
			a.showError(err)
			return
		}
		if lp, ok := undoLocal(t.fs); ok {
			a.undo.Add(undo.Record{Kind: undo.KindRename, Items: 1, Name: e.Name, Where: name,
				Steps: []undo.Step{{Op: undo.Renamed, From: lp.LocalPath(from), To: lp.LocalPath(to)}}})
		}
		p.load(t, name)
	}, a.win)
	d.Resize(fyne.NewSize(480, 150))
	armForm(a.win, d, entry, entry)
	// select the name without its extension, ready to be overtyped
	end := len([]rune(base))
	if i := strings.LastIndex(base, "."); i > 0 && !e.IsDir {
		end = len([]rune(base[:i]))
	}
	entry.selectRange(0, end)
}

func (a *App) mkdir() {
	p := a.activePanel()
	t := p.tab()
	if t.fs.ReadOnly() {
		a.showError(vfs.ErrReadOnly)
		return
	}
	entry := newDlgEntry()
	entry.SetPlaceHolder(tr("name or nested/path"))
	d := dialog.NewForm(tr("New folder"), tr("Create"), tr("Cancel"), []*widget.FormItem{widget.NewFormItem(tr("Name"), entry)}, func(ok bool) {
		defer a.focusActive()
		name := strings.Trim(strings.TrimSpace(strings.ReplaceAll(entry.Text, "\\", "/")), "/")
		if !ok || name == "" {
			return
		}
		full := t.fs.Join(t.path, name)
		lp, local := undoLocal(t.fs)
		var made []string
		if local {
			made = madeDirs(lp.LocalPath(full))
		}
		if err := vfs.MkdirAll(t.fs, full); err != nil {
			a.showError(err)
			return
		}
		if len(made) > 0 {
			rec := undo.Record{Kind: undo.KindMkdir, Items: 1, Name: name}
			for _, d := range made {
				rec.Steps = append(rec.Steps, undo.Step{Op: undo.Made, To: d})
			}
			a.undo.Add(rec)
		}
		first := strings.Split(name, "/")[0]
		p.load(t, first)
	}, a.win)
	d.Resize(fyne.NewSize(420, 150))
	armForm(a.win, d, entry, entry)
}

func (a *App) newFile() {
	p := a.activePanel()
	t := p.tab()
	if t.fs.ReadOnly() {
		a.showError(vfs.ErrReadOnly)
		return
	}
	entry := newDlgEntry()
	d := dialog.NewForm(tr("New file"), tr("Create"), tr("Cancel"), []*widget.FormItem{widget.NewFormItem(tr("Name"), entry)}, func(ok bool) {
		name := strings.TrimSpace(entry.Text)
		if !ok || name == "" {
			a.focusActive()
			return
		}
		full := t.fs.Join(t.path, name)
		if _, err := t.fs.Stat(full); err != nil {
			w, err := t.fs.Create(full)
			if err != nil {
				a.showError(err)
				return
			}
			w.Close()
		}
		p.load(t, name)
		a.openEditor(t.fs, full)
	}, a.win)
	d.Resize(fyne.NewSize(420, 150))
	armForm(a.win, d, entry, entry)
}

// ---------------------------------------------------------------- archives

func (a *App) pack() {
	p := a.activePanel()
	items := p.selectedItems()
	if len(items) == 0 {
		return
	}
	dt := p.other().tab()
	if dt.fs.ReadOnly() {
		dt = p.tab()
	}
	if dt.fs.ReadOnly() {
		a.showError(vfs.ErrReadOnly)
		return
	}
	name := items[0].Entry.Name
	if len(items) > 1 {
		name = vfs.Base(p.tab().path)
		if name == "" || name == "/" {
			name = "archive"
		}
	}
	nameEntry := newDlgEntry()
	nameEntry.SetText(name)
	pw, pw2 := newDlgPassword(), newDlgPassword()
	pw.SetPlaceHolder(tr("none"))
	pw2.SetPlaceHolder(tr("the same again"))
	note := widget.NewLabel("")
	note.Wrapping = fyne.TextWrapWord
	format := widget.NewSelect([]string{".zip", ".7z", ".tar.gz"}, nil)
	format.OnChanged = func(s string) {
		if s == ".tar.gz" {
			pw.SetText("")
			pw2.SetText("")
			pw.Disable()
			pw2.Disable()
			note.SetText(tr("tar.gz has no password."))
			return
		}
		pw.Enable()
		pw2.Enable()
		note.SetText(tr("With a password the files are encrypted with AES-256 (zip: WinZip's format, opened by 7-Zip, WinRAR and most programs). File names stay readable."))
	}
	format.SetSelected(".zip")
	var d *dialog.FormDialog
	d = dialog.NewForm(tr("Pack ")+fmt.Sprint(len(items))+tr(" item(s) to ")+dt.Display(), tr("Pack"), tr("Cancel"),
		[]*widget.FormItem{widget.NewFormItem(tr("Archive name"), nameEntry), widget.NewFormItem(tr("Format"), format),
			widget.NewFormItem(tr("Password"), pw), widget.NewFormItem(tr("Repeat"), pw2), widget.NewFormItem("", note)},
		func(ok bool) {
			if !ok {
				a.focusActive()
				return
			}
			if pw.Text != pw2.Text {
				a.showError(errors.New(tr("The two passwords differ: the archive was not made.")))
				return
			}
			arch := dt.fs.Join(dt.path, strings.TrimSpace(nameEntry.Text)+format.Selected)
			if _, err := dt.fs.Stat(arch); err == nil {
				a.showError(fmt.Errorf(tr("%s already exists"), vfs.Base(arch)))
				return
			}
			srcFS := p.tab().fs
			opts := ops.PackOptions{Password: pw.Text}
			a.runJob(tr("Packing"), func(ctx context.Context, pr *ops.Progress) error {
				return ops.PackWith(ctx, srcFS, items, dt.fs, arch, pr, opts)
			}, func(error) { a.refreshBoth() })
		}, a.win)
	d.Resize(fyne.NewSize(560, 0))
	armForm(a.win, d, nameEntry, nameEntry, pw, pw2)
	nameEntry.selectRange(0, len([]rune(name)))
}

func (a *App) extract() {
	p := a.activePanel()
	t := p.tab()
	e, ok := t.current()
	if !ok || e.IsDir || !vfs.IsArchive(e.Name) {
		a.info(tr("Extract"), tr("Put the cursor on an archive: zip, tar, tar.gz, tar.bz2, tar.xz, 7z or rar."))
		return
	}
	dt := p.other().tab()
	full := t.fs.Join(t.path, e.Name)
	a.runQuick(tr("Opening archive…"), func() (func(), error) {
		arch, err := a.openArchiveAsk(t.fs, full)
		if err != nil {
			return nil, err
		}
		if arch.NeedsPassword() {
			arch.Close()
			return nil, vfs.ErrNeedPassword
		}
		return func() {
			a.runJob(tr("Extracting"), func(ctx context.Context, pr *ops.Progress) error {
				defer arch.Close()
				top, err := arch.List("/")
				if err != nil {
					return err
				}
				var items []ops.Item
				for _, c := range top {
					items = append(items, ops.Item{Path: arch.Join("/", c.Name), Entry: c})
				}
				c := &ops.Copier{Src: arch, Dst: dt.fs, OnConflict: a.conflictAsker(ctx), Progress: pr}
				return c.Run(ctx, items, dt.path, "")
			}, func(error) { p.other().reload() })
		}, nil
	})
}

// ---------------------------------------------------------------- open / view / edit

// localCopy returns a local OS path for the file, downloading it if needed.
func (a *App) localCopy(f vfs.FS, p string) (string, error) {
	if lp, ok := f.(vfs.LocalPather); ok {
		return lp.LocalPath(p), nil
	}
	dir, err := os.MkdirTemp("", "twinfm-open-*")
	if err != nil {
		return "", err
	}
	// the name as one plain name: a server or a disk image may hold "..\x"
	name := strings.NewReplacer(`\`, "_", "/", "_", ":", "_").Replace(vfs.Base(p))
	if name == "" || name == "." || name == ".." {
		name = "file"
	}
	dst := filepath.Join(dir, name)
	r, err := f.Open(p)
	if err != nil {
		return "", err
	}
	defer r.Close()
	w, err := os.Create(dst)
	if err != nil {
		return "", err
	}
	_, err = io.Copy(w, r)
	if cerr := w.Close(); err == nil {
		err = cerr
	}
	return dst, err
}

// openDefault opens a file in its program (tests put a stand-in here).
var openDefault = platform.OpenDefault

func (a *App) openExternal(f vfs.FS, p string) {
	a.noteRecent(f, p, "open")
	a.runQuick(tr("Opening…"), func() (func(), error) {
		lp, err := a.localCopy(f, p)
		if err != nil {
			return nil, err
		}
		return nil, openDefault(lp)
	})
}

func (a *App) openDefaultCurrent() {
	p := a.activePanel()
	t := p.tab()
	if e, ok := t.current(); ok && e.Name != ".." {
		a.openExternal(t.fs, t.fs.Join(t.path, e.Name))
	}
}

func (a *App) view() {
	p := a.activePanel()
	t := p.tab()
	e, ok := t.current()
	if !ok || e.Name == ".." {
		return
	}
	if e.IsDir {
		a.calcSize(p, e.Name)
		return
	}
	a.openViewer(t.fs, t.fs.Join(t.path, e.Name), e)
}

func (a *App) edit() {
	p := a.activePanel()
	t := p.tab()
	e, ok := t.current()
	if !ok || e.IsDir {
		return
	}
	a.editPath(t.fs, t.fs.Join(t.path, e.Name))
}

// editPath opens a file in the configured editor (external for local files).
func (a *App) editPath(f vfs.FS, p string) {
	a.noteRecent(f, p, "edit")
	if lp, local := f.(vfs.LocalPather); local && a.cfg.Editor != "" {
		a.openExternalEditor(lp.LocalPath(p))
		return
	}
	a.openEditor(f, p)
}

// editBuiltin always uses TwinFM's own editor.
func (a *App) editBuiltin() {
	t := a.activePanel().tab()
	if e, ok := t.current(); ok && !e.IsDir {
		a.noteRecent(t.fs, t.fs.Join(t.path, e.Name), "edit")
		a.openEditor(t.fs, t.fs.Join(t.path, e.Name))
	}
}

// ---------------------------------------------------------------- sizes

func (a *App) calcSize(p *Panel, name string) {
	t := p.tab()
	full := t.fs.Join(t.path, name)
	f := t.fs
	go func() {
		size, _, _, err := ops.DirSize(context.Background(), f, full)
		if err != nil {
			return
		}
		uiDo(func() {
			t.sizes[name] = size
			if p.tab() == t {
				p.list.refreshItems()
				p.updateStatus()
			}
		})
	}()
}

func (a *App) calcAllSizes() {
	p := a.activePanel()
	for _, e := range p.tab().items {
		if e.IsDir && e.Name != ".." {
			a.calcSize(p, e.Name)
		}
	}
}

// ---------------------------------------------------------------- selection by mask

func (a *App) askMask(title string, on bool) {
	entry := newDlgEntry()
	entry.SetText("*.*")
	d := dialog.NewForm(title, tr("OK"), tr("Cancel"), []*widget.FormItem{widget.NewFormItem(tr("Mask (a;b)"), entry)}, func(ok bool) {
		if ok {
			a.activePanel().selectMask(entry.Text, on)
		}
		a.focusActive()
	}, a.win)
	d.Resize(fyne.NewSize(380, 150))
	armForm(a.win, d, entry, entry)
}

// ---------------------------------------------------------------- context menu

func (a *App) showContextMenu(p *Panel, pos fyne.Position) {
	item := fyne.NewMenuItem
	t := p.tab()
	e, _ := t.current()
	items := []*fyne.MenuItem{
		item(tr("Open"), func() { p.rowActivated(t.cursor) }),
		item(tr("Open with default app"), a.openDefaultCurrent),
		item(tr("View (F3)"), a.view),
		item(tr("Edit (F4)"), a.edit),
		fyne.NewMenuItemSeparator(),
		item(tr("Copy to other panel (F5)"), func() { a.copyOrMove(false) }),
		item(tr("Move to other panel (F6)"), func() { a.copyOrMove(true) }),
		item(tr("Copy (Ctrl+C)"), func() { a.clipSet(false) }),
		item(tr("Cut (Ctrl+X)"), func() { a.clipSet(true) }),
		item(tr("Paste (Ctrl+V)"), a.clipPaste),
		item(tr("Rename (F2)"), a.rename),
		item(tr("Delete (F8)"), func() { a.deleteSel(false) }),
		fyne.NewMenuItemSeparator(),
		item(tr("Pack… (Alt+F5)"), a.pack),
	}
	if vfs.IsArchive(e.Name) && !e.IsDir {
		if isZipDoc(e.Name) {
			items = append(items, item(tr("Look inside (→)"), func() { p.rowInside(t.cursor) }))
		}
		items = append(items, item(tr("Extract to other panel (Alt+F9)"), a.extract))
	}
	if e.IsDir && e.Name != ".." {
		items = append(items, item(tr("Open in new tab"), a.openInNewTab), item(tr("Calculate size"), func() { a.calcSize(p, e.Name) }))
	}
	if g := a.gitMenuItems(p); g != nil {
		items = append(items, fyne.NewMenuItemSeparator())
		items = append(items, g...)
		items = append(items, fyne.NewMenuItemSeparator())
	}
	items = append(items,
		item(tr("Checksums (Ctrl+K)"), a.checksums),
		item(tr("Copy path"), a.copyPaths),
		item(tr("Terminal show / hide (F9)"), func() { a.term.toggleVisible() }),
		item(tr("Properties (Alt+Enter)"), a.properties),
	)
	widget.ShowPopUpMenuAtPosition(fyne.NewMenu("", items...), a.win.Canvas(), pos)
}

// ---------------------------------------------------------------- locations

func (a *App) showLocationMenu(p *Panel, anchor fyne.CanvasObject) {
	var items []*fyne.MenuItem
	for _, d := range platform.Drives() {
		d := d
		items = append(items, fyne.NewMenuItem("💽 "+d, func() { p.navigate(a.local, d, nil, ""); p.focus() }))
	}
	items = append(items, fyne.NewMenuItem(tr("🏠 Home"), func() { p.navigate(a.local, vfs.HomeDir(), nil, ""); p.focus() }))
	items = append(items, a.cloudMenuItems(p)...)
	items = append(items, fyne.NewMenuItemSeparator())
	for _, b := range a.cfg.Bookmarks {
		b := b
		items = append(items, fyne.NewMenuItem("★ "+b.Name, func() { a.gotoBookmark(p, b.Path, b.Conn) }))
	}
	if len(a.conns) > 0 {
		items = append(items, fyne.NewMenuItemSeparator())
		for _, c := range a.conns {
			c := c
			items = append(items, fyne.NewMenuItem("🌐 "+c.ID(), func() {
				home := "/"
				if h, ok := c.(vfs.Homer); ok {
					home = h.Home()
				}
				p.navigate(c, home, nil, "")
				p.focus()
			}))
		}
	}
	if len(a.cfg.Connections) > 0 {
		items = append(items, fyne.NewMenuItemSeparator())
		for _, c := range a.cfg.Connections {
			c := c
			items = append(items, fyne.NewMenuItem("🔌 "+c.Name, func() { a.showConnect(c) }))
		}
	}
	if hs := a.sshHostItems(p); len(hs) > 0 {
		items = append(items, fyne.NewMenuItemSeparator())
		items = append(items, hs...)
	}
	items = append(items, fyne.NewMenuItemSeparator(), fyne.NewMenuItem(tr("Connect…"), func() { a.showConnect(vfs.ConnParams{Proto: "sftp"}) }))
	menu := fyne.NewMenu("", items...)
	var pos fyne.Position
	if anchor != nil {
		pos = fyne.CurrentApp().Driver().AbsolutePositionForObject(anchor).Add(fyne.NewPos(0, anchor.Size().Height))
	} else {
		pos = fyne.CurrentApp().Driver().AbsolutePositionForObject(p.list).Add(fyne.NewPos(20, 20))
	}
	widget.ShowPopUpMenuAtPosition(menu, a.win.Canvas(), pos)
}

func (a *App) gotoBookmark(p *Panel, path, conn string) {
	if conn == "" {
		p.navigate(a.local, path, nil, "")
		p.focus()
		return
	}
	for _, c := range a.conns {
		if c.ID() == conn {
			p.navigate(c, path, nil, "")
			p.focus()
			return
		}
	}
	if a.cloudBookmark(p, conn, path) {
		return
	}
	for _, cp := range a.cfg.Connections {
		if cp.Name == conn {
			cp.Dir = path
			a.showConnect(cp)
			return
		}
	}
	a.showError(fmt.Errorf(tr("connection %q not found"), conn))
}

func (a *App) addBookmark() {
	p := a.activePanel()
	t := p.tab()
	if len(t.stack) > 0 {
		a.info(tr("Bookmarks"), tr("Folders inside archives cannot be bookmarked."))
		return
	}
	entry := newDlgEntry()
	entry.SetText(t.title())
	d := dialog.NewForm(tr("Add bookmark"), tr("Add"), tr("Cancel"), []*widget.FormItem{
		widget.NewFormItem(tr("Name"), entry), widget.NewFormItem(tr("Location"), widget.NewLabel(t.Display())),
	}, func(ok bool) {
		defer a.focusActive()
		if !ok {
			return
		}
		b := struct{ Name, Path, Conn string }{entry.Text, t.path, ""}
		if t.fs.Scheme() != "local" {
			b.Conn = t.fs.ID()
			for _, c := range a.cfg.Connections {
				if (c.Proto+"://"+c.User+"@"+c.Addr()) == t.fs.ID() || strings.HasSuffix(t.fs.ID(), "@"+c.Addr()) {
					b.Conn = c.Name
				}
			}
		}
		a.cfg.Bookmarks = append(a.cfg.Bookmarks, bookmarkOf(b.Name, b.Path, b.Conn))
		_ = a.cfg.Save()
	}, a.win)
	armForm(a.win, d, entry, entry)
	entry.selectRange(0, len([]rune(entry.Text)))
}

func (a *App) navigateAddress(p *Panel, s string) {
	s = strings.TrimSpace(s)
	if s == "" {
		return
	}
	defer p.focus()
	if strings.HasPrefix(s, "docker://") || strings.HasPrefix(s, "podman://") {
		a.openContainerAddress(p, s)
		return
	}
	if strings.HasPrefix(s, "incus://") || strings.HasPrefix(s, "lxd://") {
		a.openInstanceAddress(p, s)
		return
	}
	if i := strings.Index(s, "://"); i > 0 && !strings.HasPrefix(s, "file://") {
		cp, err := parseConnURL(s)
		if err != nil {
			a.showError(err)
			return
		}
		for _, c := range a.conns {
			if strings.HasSuffix(c.ID(), "@"+cp.Addr()) && c.Scheme() == strings.TrimSuffix(cp.Proto, "s") {
				dir := cp.Dir
				if dir == "" {
					dir = "/"
				}
				p.navigate(c, dir, nil, "")
				return
			}
		}
		a.showConnect(cp)
		return
	}
	if strings.HasPrefix(s, "~") {
		s = vfs.HomeDir() + s[1:]
	}
	t := p.tab()
	var target string
	if filepath.IsAbs(s) || strings.HasPrefix(s, "/") || (len(s) >= 2 && s[1] == ':') {
		target = vfs.FromOS(s)
		e, err := a.local.Stat(target)
		if err != nil {
			a.showError(err)
			return
		}
		if !e.IsDir {
			p.navigate(a.local, a.local.Parent(target), nil, e.Name)
			return
		}
		p.navigate(a.local, target, nil, "")
		return
	}
	// relative to current location (works for remote too)
	target = t.fs.Join(t.path, s)
	if e, err := t.fs.Stat(target); err == nil {
		if e.IsDir {
			p.navigate(t.fs, target, t.stack, "")
		} else {
			p.navigate(t.fs, t.fs.Parent(target), t.stack, e.Name)
		}
		return
	}
	a.showError(fmt.Errorf(tr("not found: %s"), s))
}

// splitContainerAddress reads docker://name-or-id/path.
func splitContainerAddress(s string) (engine, ref, dir string) {
	engine, rest, _ := strings.Cut(s, "://")
	ref, dir, _ = strings.Cut(rest, "/")
	return engine, ref, "/" + dir
}

// findContainer finds a container by name or (the start of) its ID.
func findContainer(list []containers.Container, ref string) (containers.Container, bool) {
	for _, c := range list {
		if c.Name == ref || c.ID == ref {
			return c, true
		}
	}
	for _, c := range list {
		if len(ref) >= 4 && strings.HasPrefix(c.ID, ref) {
			return c, true
		}
	}
	return containers.Container{}, false
}

// openContainerAddress opens docker://name/path (or podman://…) typed in
// the address bar: the files of a running container.
func (a *App) openContainerAddress(p *Panel, s string) {
	engine, ref, dir := splitContainerAddress(s)
	eng, ok := containers.Detect()
	if containers.TestPath == "" && eng.Name != engine {
		bin, err := exec.LookPath(engine)
		if err != nil {
			a.showError(fmt.Errorf(tr("%s is not installed"), engine))
			return
		}
		eng, ok = containers.Engine{Name: engine, Path: bin}, true
	}
	if !ok || ref == "" {
		a.showError(fmt.Errorf(tr("not found: %s"), s))
		return
	}
	a.runQuick(tr("Reading…"), func() (func(), error) {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		list, err := eng.List(ctx)
		if err != nil {
			return nil, err
		}
		c, ok := findContainer(list, ref)
		switch {
		case !ok:
			return nil, fmt.Errorf(tr("no container %s"), ref)
		case !c.Running():
			return nil, fmt.Errorf(tr("the container %s is not running: start it first (Containers, Ctrl+S)"), ref)
		}
		// like a local path: a file opens its folder with the cursor on it
		f, dir := eng.Files(c), path.Clean(dir)
		e, err := f.Stat(dir)
		if err != nil {
			return nil, err
		}
		return func() {
			if e.IsDir {
				p.navigate(f, dir, nil, "")
			} else {
				p.navigate(f, f.Parent(dir), nil, e.Name)
			}
			p.focus()
		}, nil
	})
}

// openInstanceAddress opens incus://name/path (or lxd://…) typed in the
// address bar: the files of a running Incus or LXD instance.
func (a *App) openInstanceAddress(p *Panel, s string) {
	scheme, name, dir := splitContainerAddress(s)
	kind := vms.Incus
	if scheme == "lxd" {
		kind = vms.LXD
	}
	if name == "" {
		a.showError(fmt.Errorf(tr("not found: %s"), s))
		return
	}
	f := instanceFiles(kind, name)
	dir = path.Clean(dir)
	a.runQuick(tr("Reading…"), func() (func(), error) {
		e, err := f.Stat(dir)
		if err != nil {
			return nil, err
		}
		return func() {
			if e.IsDir {
				p.navigate(f, dir, nil, "")
			} else {
				p.navigate(f, f.Parent(dir), nil, e.Name)
			}
			p.focus()
		}, nil
	})
}

// goToLinkTarget follows the link under the cursor to where it points,
// with the cursor on the file: a symbolic link on the disk, or an open
// file of a process (/proc/PID/fd, cwd, exe).
func (a *App) goToLinkTarget() {
	p := a.activePanel()
	t := p.tab()
	e, ok := t.current()
	if !ok || e.Name == ".." || !e.IsLink {
		a.setStatusNote(tr("The cursor is not on a link"))
		return
	}
	full := t.fs.Join(t.path, e.Name)
	var target string
	var err error
	switch f := t.fs.(type) {
	case interface{ Readlink(string) (string, error) }:
		target, err = f.Readlink(full)
	case vfs.LocalPather:
		target, err = os.Readlink(f.LocalPath(full))
		if err == nil && !filepath.IsAbs(target) {
			target = filepath.Join(filepath.Dir(f.LocalPath(full)), target)
		}
	default:
		a.setStatusNote(tr("Links are followed on this computer's disk only"))
		return
	}
	if err != nil {
		a.showError(err)
		return
	}
	if !filepath.IsAbs(target) && !strings.HasPrefix(target, "/") {
		a.setStatusNote(fmt.Sprintf(tr("%s is %s: not a file"), e.Name, target))
		return
	}
	if strings.HasSuffix(target, " (deleted)") {
		a.setStatusNote(fmt.Sprintf(tr("%s was deleted while it is open: F3 still shows it"), target))
		return
	}
	a.navigateAddress(p, target)
}

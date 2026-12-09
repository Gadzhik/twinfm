package ui

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/dialog"
	"fyne.io/fyne/v2/widget"

	"twinfm/internal/ops"
	"twinfm/internal/platform"
	"twinfm/internal/vfs"
)

// ---------------------------------------------------------------- jobs

// runJob runs fn in the background showing a progress dialog with cancel.
func (a *App) runJob(title string, fn func(ctx context.Context, pr *ops.Progress) error, done func(err error)) {
	ctx, cancel := context.WithCancel(context.Background())
	pr := &ops.Progress{Started: time.Now()}
	bar := widget.NewProgressBar()
	cur := widget.NewLabel("")
	cur.Truncation = fyne.TextTruncateEllipsis
	stats := widget.NewLabel("")
	var d dialog.Dialog
	cancelBtn := widget.NewButton("Cancel", func() { cancel() })
	bgBtn := widget.NewButton("Background", func() { d.Hide() })
	content := container.NewVBox(cur, bar, stats, container.NewHBox(bgBtn, cancelBtn))
	keyed, kc := withKeys(container.NewGridWrap(fyne.NewSize(520, content.MinSize().Height), content), func() { d.Hide(); a.focusActive() }, cancel)
	d = dialog.NewCustomWithoutButtons(title, keyed, a.win)
	finished := make(chan struct{})
	// show dialog only if the job takes a while
	go func() {
		select {
		case <-finished:
			return
		case <-time.After(300 * time.Millisecond):
		}
		fyne.Do(func() { d.Show(); a.win.Canvas().Focus(kc) })
		tick := time.NewTicker(200 * time.Millisecond)
		defer tick.Stop()
		for {
			select {
			case <-finished:
				return
			case <-tick.C:
				fyne.Do(func() {
					bar.SetValue(pr.Fraction())
					cur.SetText(pr.Current())
					stats.SetText(fmt.Sprintf("%d / %d files   %s / %s   %s/s",
						pr.DoneFiles.Load(), pr.TotalFiles,
						humanSize(pr.DoneBytes.Load()), humanSize(pr.TotalBytes), humanSize(int64(pr.Speed()))))
				})
			}
		}
	}()
	go func() {
		err := fn(ctx, pr)
		if ferr := a.flushArchives(); err == nil { // write changed archives
			err = ferr
		}
		close(finished)
		cancel()
		fyne.Do(func() {
			d.Hide()
			if err != nil && !errors.Is(err, context.Canceled) {
				a.showError(err)
			}
			if done != nil {
				done(err)
			}
			a.focusActive()
		})
	}()
}

// runQuick runs fn in background with a small busy indicator; fn returns a UI continuation.
func (a *App) runQuick(msg string, fn func() (func(), error)) {
	d := dialog.NewCustomWithoutButtons(msg, widget.NewProgressBarInfinite(), a.win)
	finished := make(chan struct{})
	go func() {
		select {
		case <-finished:
		case <-time.After(250 * time.Millisecond):
			fyne.Do(d.Show)
		}
	}()
	go func() {
		cont, err := fn()
		close(finished)
		fyne.Do(func() {
			d.Hide()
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

// askConflict is called from a worker goroutine and blocks until the user answers.
func (a *App) askConflict(dst string, src, existing vfs.Entry) ops.Resolution {
	ch := make(chan ops.Resolution, 1)
	fyne.Do(func() {
		msg := fmt.Sprintf("%s already exists.\n\nNew:      %s, %s\nExisting: %s, %s", dst,
			humanSize(src.Size), src.ModTime.Format("2006-01-02 15:04:05"),
			humanSize(existing.Size), existing.ModTime.Format("2006-01-02 15:04:05"))
		var d dialog.Dialog
		answer := func(r ops.Resolution) func() {
			return func() { d.Hide(); ch <- r }
		}
		btns := container.NewGridWithColumns(3,
			widget.NewButton("Overwrite (O)", answer(ops.Overwrite)),
			widget.NewButton("Overwrite all (A)", answer(ops.OverwriteAll)),
			widget.NewButton("Keep both (K)", answer(ops.RenameNew)),
			widget.NewButton("Skip (S / Enter)", answer(ops.Skip)),
			widget.NewButton("Skip all (L)", answer(ops.SkipAll)),
			widget.NewButton("Cancel (Esc)", answer(ops.Cancel)),
		)
		keyed, kc := withKeys(container.NewVBox(widget.NewLabel(msg), btns), answer(ops.Skip), answer(ops.Cancel))
		kc.runes = map[rune]func(){
			'o': answer(ops.Overwrite), 'a': answer(ops.OverwriteAll), 'k': answer(ops.RenameNew),
			's': answer(ops.Skip), 'l': answer(ops.SkipAll),
		}
		d = dialog.NewCustomWithoutButtons("File exists", keyed, a.win)
		d.Show()
		a.win.Canvas().Focus(kc)
	})
	return <-ch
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
	verb := "Copy"
	if move {
		verb = "Move"
	}
	what := fmt.Sprintf("%d items", len(items))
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
	form := []*widget.FormItem{widget.NewFormItem("To", target)}
	d := dialog.NewForm(fmt.Sprintf("%s %s", verb, what), verb, "Cancel", form, func(ok bool) {
		if !ok {
			a.focusActive()
			return
		}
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
		a.doCopy(st.fs, items, dstFS, dstDir, newName, move, func() {
			src.reload()
			dst.reload()
		})
	}, a.win)
	d.Resize(fyne.NewSize(600, 160))
	armForm(a.win, d, target, target)
}

func (a *App) doCopy(srcFS vfs.FS, items []ops.Item, dstFS vfs.FS, dstDir, newName string, move bool, after func()) {
	title := "Copying"
	if move {
		title = "Moving"
	}
	a.runJob(title, func(ctx context.Context, pr *ops.Progress) error {
		c := &ops.Copier{Src: srcFS, Dst: dstFS, Move: move, OnConflict: a.askConflict, Progress: pr}
		return c.Run(ctx, items, dstDir, newName)
	}, func(error) { after() })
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
	verb := "Copied"
	if cut {
		verb = "Cut"
	}
	p.status.SetText(fmt.Sprintf("%s %d item(s) to clipboard — Ctrl+V to paste", verb, len(items)))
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
			a.doCopy(a.local, items, t.fs, t.path, "", false, p.reload)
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
	a.doCopy(a.clipFS(), items, t.fs, t.path, "", move, func() { a.refreshBoth() })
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
	if t.fs.ReadOnly() {
		a.showError(vfs.ErrReadOnly)
		return
	}
	_, isLocal := t.fs.(vfs.LocalPather)
	useTrash := isLocal && !permanent && a.cfg.UseTrash
	what := fmt.Sprintf("%d items", len(items))
	if len(items) == 1 {
		what = "\"" + items[0].Entry.Name + "\""
	}
	msg := "Move " + what + " to trash?"
	if !useTrash {
		msg = "PERMANENTLY delete " + what + "?"
	}
	run := func() {
		if useTrash {
			lp := t.fs.(vfs.LocalPather)
			a.runJob("Moving to trash", func(ctx context.Context, pr *ops.Progress) error {
				pr.TotalFiles = int64(len(items))
				for _, it := range items {
					if ctx.Err() != nil {
						return ctx.Err()
					}
					pr.SetCurrent(it.Path)
					if err := platform.Trash(lp.LocalPath(it.Path)); err != nil {
						return err
					}
					pr.DoneFiles.Add(1)
				}
				return nil
			}, func(error) { p.reload() })
			return
		}
		a.runJob("Deleting", func(ctx context.Context, pr *ops.Progress) error {
			return ops.Delete(ctx, t.fs, items, pr)
		}, func(error) { p.reload() })
	}
	if !a.cfg.ConfirmDelete {
		run()
		return
	}
	confirm(a.win, "Delete", msg, "Delete", func(ok bool) {
		if ok {
			run()
		} else {
			a.focusActive()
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
	entry := newDlgEntry()
	entry.SetText(e.Name)
	d := dialog.NewForm("Rename", "Rename", "Cancel", []*widget.FormItem{widget.NewFormItem("New name", entry)}, func(ok bool) {
		defer a.focusActive()
		name := strings.TrimSpace(entry.Text)
		if !ok || name == "" || name == e.Name || strings.ContainsAny(name, "/\\") {
			return
		}
		to := t.fs.Join(t.path, name)
		if _, err := t.fs.Stat(to); err == nil && !strings.EqualFold(name, e.Name) {
			a.showError(fmt.Errorf("%s already exists", name))
			return
		}
		if err := t.fs.Rename(t.fs.Join(t.path, e.Name), to); err != nil {
			a.showError(err)
			return
		}
		p.load(t, name)
	}, a.win)
	d.Resize(fyne.NewSize(480, 150))
	armForm(a.win, d, entry, entry)
	// select the name without its extension, ready to be overtyped
	end := len([]rune(e.Name))
	if i := strings.LastIndex(e.Name, "."); i > 0 && !e.IsDir {
		end = len([]rune(e.Name[:i]))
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
	entry.SetPlaceHolder("name or nested/path")
	d := dialog.NewForm("New folder", "Create", "Cancel", []*widget.FormItem{widget.NewFormItem("Name", entry)}, func(ok bool) {
		defer a.focusActive()
		name := strings.Trim(strings.TrimSpace(strings.ReplaceAll(entry.Text, "\\", "/")), "/")
		if !ok || name == "" {
			return
		}
		if err := vfs.MkdirAll(t.fs, t.fs.Join(t.path, name)); err != nil {
			a.showError(err)
			return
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
	d := dialog.NewForm("New file", "Create", "Cancel", []*widget.FormItem{widget.NewFormItem("Name", entry)}, func(ok bool) {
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
	format := widget.NewSelect([]string{".zip", ".tar.gz"}, nil)
	format.SetSelected(".zip")
	d := dialog.NewForm("Pack "+fmt.Sprint(len(items))+" item(s) to "+dt.Display(), "Pack", "Cancel",
		[]*widget.FormItem{widget.NewFormItem("Archive name", nameEntry), widget.NewFormItem("Format", format)},
		func(ok bool) {
			if !ok {
				a.focusActive()
				return
			}
			arch := dt.fs.Join(dt.path, strings.TrimSpace(nameEntry.Text)+format.Selected)
			srcFS := p.tab().fs
			a.runJob("Packing", func(ctx context.Context, pr *ops.Progress) error {
				return ops.Pack(ctx, srcFS, items, dt.fs, arch, pr)
			}, func(error) { a.refreshBoth() })
		}, a.win)
	d.Resize(fyne.NewSize(520, 200))
	armForm(a.win, d, nameEntry, nameEntry)
	nameEntry.selectRange(0, len([]rune(name)))
}

func (a *App) extract() {
	p := a.activePanel()
	t := p.tab()
	e, ok := t.current()
	if !ok || e.IsDir || !vfs.IsArchive(e.Name) {
		a.info("Extract", "Put the cursor on a zip / tar / tar.gz / tar.bz2 archive.")
		return
	}
	dt := p.other().tab()
	full := t.fs.Join(t.path, e.Name)
	a.runJob("Extracting", func(ctx context.Context, pr *ops.Progress) error {
		arch, err := vfs.OpenArchive(t.fs, full)
		if err != nil {
			return err
		}
		defer arch.Close()
		top, err := arch.List("/")
		if err != nil {
			return err
		}
		var items []ops.Item
		for _, c := range top {
			items = append(items, ops.Item{Path: arch.Join("/", c.Name), Entry: c})
		}
		c := &ops.Copier{Src: arch, Dst: dt.fs, OnConflict: a.askConflict, Progress: pr}
		return c.Run(ctx, items, dt.path, "")
	}, func(error) { p.other().reload() })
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
	dst := filepath.Join(dir, vfs.Base(p))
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

func (a *App) openExternal(f vfs.FS, p string) {
	a.runQuick("Opening…", func() (func(), error) {
		lp, err := a.localCopy(f, p)
		if err != nil {
			return nil, err
		}
		return nil, platform.OpenDefault(lp)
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
		fyne.Do(func() {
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
	d := dialog.NewForm(title, "OK", "Cancel", []*widget.FormItem{widget.NewFormItem("Mask (a;b)", entry)}, func(ok bool) {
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
		item("Open", func() { p.rowActivated(t.cursor) }),
		item("Open with default app", a.openDefaultCurrent),
		item("View (F3)", a.view),
		item("Edit (F4)", a.edit),
		fyne.NewMenuItemSeparator(),
		item("Copy to other panel (F5)", func() { a.copyOrMove(false) }),
		item("Move to other panel (F6)", func() { a.copyOrMove(true) }),
		item("Copy (Ctrl+C)", func() { a.clipSet(false) }),
		item("Cut (Ctrl+X)", func() { a.clipSet(true) }),
		item("Paste (Ctrl+V)", a.clipPaste),
		item("Rename (F2)", a.rename),
		item("Delete (F8)", func() { a.deleteSel(false) }),
		fyne.NewMenuItemSeparator(),
		item("Pack… (Alt+F5)", a.pack),
	}
	if vfs.IsArchive(e.Name) && !e.IsDir {
		items = append(items, item("Extract to other panel (Alt+F9)", a.extract))
	}
	if e.IsDir && e.Name != ".." {
		items = append(items, item("Open in new tab", a.openInNewTab), item("Calculate size", func() { a.calcSize(p, e.Name) }))
	}
	items = append(items,
		item("Checksums (Ctrl+K)", a.checksums),
		item("Copy path", a.copyPaths),
		item("Terminal show / hide (F9)", func() { a.term.toggleVisible() }),
		item("Properties (Alt+Enter)", a.properties),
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
	items = append(items, fyne.NewMenuItem("🏠 Home", func() { p.navigate(a.local, vfs.HomeDir(), nil, ""); p.focus() }))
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
	items = append(items, fyne.NewMenuItemSeparator(), fyne.NewMenuItem("Connect…", func() { a.showConnect(vfs.ConnParams{Proto: "sftp"}) }))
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
	for _, cp := range a.cfg.Connections {
		if cp.Name == conn {
			cp.Dir = path
			a.showConnect(cp)
			return
		}
	}
	a.showError(fmt.Errorf("connection %q not found", conn))
}

func (a *App) addBookmark() {
	p := a.activePanel()
	t := p.tab()
	if len(t.stack) > 0 {
		a.info("Bookmarks", "Folders inside archives cannot be bookmarked.")
		return
	}
	entry := newDlgEntry()
	entry.SetText(t.title())
	d := dialog.NewForm("Add bookmark", "Add", "Cancel", []*widget.FormItem{
		widget.NewFormItem("Name", entry), widget.NewFormItem("Location", widget.NewLabel(t.Display())),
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
	a.showError(fmt.Errorf("not found: %s", s))
}

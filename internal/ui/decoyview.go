package ui

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"sync"
	"time"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"

	"twinfm/internal/decoy"
	"twinfm/internal/maldoc"
	"twinfm/internal/procs"
	"twinfm/internal/vfs"
)

// Decoy files: placed among the user's files, watched while TwinFM is
// open; a change raises the alarm with the programs that may be doing it.

func (a *App) decoyStore() *decoy.Store {
	a.decoyOnce.Do(func() { a.decoys = decoy.NewStore(a.cfg.DecoysFile()) })
	return a.decoys
}

var (
	decoyPoll = time.Minute
	ioEvery   = 15 * time.Second
)

// decoyIO keeps the last two samples of what processes wrote.
type decoyIO struct {
	mu         sync.Mutex
	prev, last decoy.IOSample
}

func (d *decoyIO) sample(ctx context.Context) {
	s := decoy.SampleIO(ctx)
	d.mu.Lock()
	d.prev, d.last = d.last, s
	d.mu.Unlock()
}

// writers: who wrote most since the sample before the last one.
func (d *decoyIO) writers(ctx context.Context) []decoy.Writer {
	d.mu.Lock()
	base := d.prev
	if base == nil {
		base = d.last
	}
	d.mu.Unlock()
	if base == nil {
		return nil
	}
	return decoy.Writers(ctx, base, decoy.SampleIO(ctx), 6)
}

// watchDecoys runs while TwinFM is open.
func (a *App) watchDecoys() {
	ctx := context.Background()
	io := &decoyIO{}
	go func() {
		for {
			if len(a.decoyStore().All()) > 0 {
				io.sample(ctx)
			}
			time.Sleep(ioEvery)
		}
	}()
	for {
		decoy.Watch(ctx, a.decoyStore(), decoyPoll, func(rs []decoy.Result) {
			ws := io.writers(ctx)
			var holders []procs.Holder
			if runtime.GOOS == "linux" {
				dirs := map[string]bool{}
				for _, r := range rs {
					dirs[filepath.Dir(r.Path)] = true
				}
				var ds []string
				for d := range dirs {
					ds = append(ds, d)
				}
				holders = procs.Holding(ds)
			}
			uiDo(func() { a.decoyAlarm(rs, holders, ws) })
		})
		time.Sleep(time.Minute) // the watcher failed: again later
	}
}

// decoyTexts are the texts of decoyFinding (for the translations).
var decoyTexts = []string{
	"%s was overwritten with data that looks encrypted (%.1f bits a byte)",
	"%s was renamed to %s, an ending added as ransomware does",
	"%s was deleted",
	"%s was changed",
	"%s is as it was made",
}

func decoyFinding(r decoy.Result) maldoc.Finding {
	switch r.State {
	case decoy.Encrypted:
		return maldoc.Finding{Level: maldoc.Bad, Text: "%s was overwritten with data that looks encrypted (%.1f bits a byte)", Args: []any{r.Path, r.Entropy}}
	case decoy.Renamed:
		return maldoc.Finding{Level: maldoc.Bad, Text: "%s was renamed to %s, an ending added as ransomware does", Args: []any{r.Path, filepath.Base(r.NewPath)}}
	case decoy.Deleted:
		return maldoc.Finding{Level: maldoc.Bad, Text: "%s was deleted", Args: []any{r.Path}}
	case decoy.Changed:
		return maldoc.Finding{Level: maldoc.Warn, Text: "%s was changed", Args: []any{r.Path}}
	}
	return maldoc.Finding{Level: maldoc.Info, Text: "%s is as it was made", Args: []any{r.Path}}
}

type decoyRow struct {
	mailRow
	res *decoy.Result
	pid int32
	pnm string
}

// decoyAlarm shows what happened to decoys and who may be doing it.
func (a *App) decoyAlarm(rs []decoy.Result, holders []procs.Holder, ws []decoy.Writer) {
	msg := fmt.Sprintf(tr("Decoy files were touched (%d): something may be encrypting your files. Open TwinFM."), len(rs))
	a.fa.SendNotification(fyne.NewNotification("TwinFM", msg))
	a.setStatusNote(msg)
	f := newDocFrame(a)
	var rows []decoyRow
	head := func(s string) { rows = append(rows, decoyRow{mailRow: mailRow{text: s, head: true}}) }
	head(tr("Decoys"))
	for i := range rs {
		r := &rs[i]
		rw := mailFindingRow(decoyFinding(*r), "      ")
		rows = append(rows, decoyRow{mailRow: rw, res: r})
	}
	seen := map[int32]bool{}
	if len(holders) > 0 {
		head(tr("Programs using files in these folders now"))
		for _, h := range holders {
			if seen[h.PID] {
				continue
			}
			seen[h.PID] = true
			rows = append(rows, decoyRow{mailRow: mailRow{text: fmt.Sprintf("      %d  %s  · %s", h.PID, h.Name, h.What), imp: widget.WarningImportance}, pid: h.PID, pnm: h.Name})
		}
	}
	if len(ws) > 0 {
		head(tr("Programs that wrote most in the last seconds"))
		for _, w := range ws {
			rows = append(rows, decoyRow{mailRow: mailRow{text: fmt.Sprintf("      %d  %s  · %s", w.PID, w.Name, humanSize(int64(w.Bytes)))}, pid: w.PID, pnm: w.Name})
		}
	}
	sel := -1
	list := newDocList(f,
		func() int { return len(rows) },
		func() fyne.CanvasObject {
			l := widget.NewLabel("")
			l.Truncation = fyne.TextTruncateEllipsis
			return l
		},
		func(i widget.ListItemID, o fyne.CanvasObject) {
			l := o.(*widget.Label)
			l.Text, l.Importance = rows[i].text, rows[i].imp
			l.TextStyle = fyne.TextStyle{Bold: rows[i].head}
			l.Refresh()
		})
	list.OnSelected = func(i widget.ListItemID) { sel = i; f.Unfocus() }
	help := tr("If you changed these files yourself, R writes the decoy again. Otherwise: select a program and press P to pause it (its memory stays, and the key may still be in it), M to see and dump its memory, K to end it. Pausing does not undo what was encrypted; disconnect from the network and keep your backups safe.")
	if runtime.GOOS == "windows" {
		help = tr("If you changed these files yourself, R writes the decoy again. Otherwise: select a program and press M to see and dump its memory, K to end it. Disconnect from the network and keep your backups safe.")
	}
	hl := widget.NewLabel(help)
	hl.Wrapping = fyne.TextWrapWord
	hl.Importance = widget.DangerImportance
	low := func(b *widget.Button) *widget.Button { b.Importance = widget.LowImportance; return b }
	header, _ := docHeader(tr("Decoy alarm"),
		low(widget.NewButtonWithIcon("", theme.ViewFullScreenIcon(), func() { f.toggleMaximize() })),
		low(widget.NewButtonWithIcon("", theme.CancelIcon(), f.Close)))
	f.owner = list
	f.SetContent(container.NewBorder(container.NewVBox(header, hl), nil, nil, nil, list))
	cur := func() (decoyRow, bool) {
		if sel < 0 || sel >= len(rows) {
			return decoyRow{}, false
		}
		return rows[sel], true
	}
	f.onKey = func(ev *fyne.KeyEvent) {
		switch ev.Name {
		case fyne.KeyEscape:
			f.Close()
		case fyne.KeyUp, fyne.KeyDown:
			d := 1
			if ev.Name == fyne.KeyUp {
				d = -1
			}
			sel = max(0, min(len(rows)-1, sel+d))
			list.Select(sel)
		}
	}
	f.onRune = func(ch rune) {
		x, ok := cur()
		if !ok {
			return
		}
		switch ch {
		case 'r', 'R', 'к', 'К':
			if x.res == nil {
				return
			}
			nd, err := a.decoyStore().Restore(x.res.Decoy)
			if err != nil {
				a.showError(err)
				return
			}
			x.res.State = decoy.OK
			rows[sel].mailRow = mailFindingRow(decoyFinding(decoy.Result{Decoy: nd}), "      ")
			list.Refresh()
			a.refreshBoth()
		case 'p', 'P', 'з', 'З':
			if x.pid == 0 || runtime.GOOS == "windows" {
				return
			}
			if err := procs.Signal(context.Background(), x.pid, "STOP", false); err != nil {
				a.showError(err)
				return
			}
			a.setStatusNote(fmt.Sprintf(tr("Paused: %s (%d). To let it go on: Processes, Ctrl+K, Resume it (SIGCONT)."), x.pnm, x.pid))
		case 'k', 'K', 'л', 'Л':
			if x.pid == 0 {
				return
			}
			confirm(a.win, tr("End the program"), fmt.Sprintf(tr("End %s (%d) now? What it holds in memory is lost."), x.pnm, x.pid), tr("End"), func(yes bool) {
				if yes {
					err := procs.Kill(context.Background(), x.pid, true)
					switch {
					case errors.Is(err, procs.ErrGone):
						a.setStatusNote(fmt.Sprintf(tr("%s (%d) has already ended."), x.pnm, x.pid))
					case err != nil:
						a.showError(err)
					default:
						a.setStatusNote(fmt.Sprintf(tr("%s (%d) was ended."), x.pnm, x.pid))
					}
				}
			})
		case 'm', 'M', 'ь', 'Ь':
			if x.pid != 0 {
				home, _ := os.UserHomeDir()
				a.memoryDoc(a.panels[0], int(x.pid), x.pnm, home)
			}
		}
	}
	// the first decoy touched is selected: R works at once, as the help says
	for i, r := range rows {
		if r.res != nil {
			sel = i
			list.Select(i)
			break
		}
	}
	a.panels[1].openDoc(f)
	f.focus()
	a.win.RequestFocus()
}

// showDecoys lists the decoys; Insert places new ones in the folder of
// the active panel.
func (a *App) showDecoys() {
	p := a.activePanel()
	f := newDocFrame(a)
	var ds []decoy.Decoy
	var rs []decoy.Result
	load := func() {
		ds = a.decoyStore().All()
		sort.Slice(ds, func(i, j int) bool { return ds[i].Path < ds[j].Path })
		rs = rs[:0]
		for _, d := range ds {
			rs = append(rs, decoy.Check(d))
		}
	}
	load()
	sel := -1
	list := newDocList(f,
		func() int { return len(rs) },
		func() fyne.CanvasObject {
			l := widget.NewLabel("")
			l.Truncation = fyne.TextTruncateEllipsis
			return l
		},
		func(i widget.ListItemID, o fyne.CanvasObject) {
			r := mailFindingRow(decoyFinding(rs[i]), "")
			l := o.(*widget.Label)
			l.Text, l.Importance = r.text, r.imp
			l.Refresh()
		})
	list.OnSelected = func(i widget.ListItemID) { sel = i; f.Unfocus() }
	empty := centered(tr("No decoy files yet. Press Insert to place some in the folder of the other panel."))
	stack := container.NewStack(list, empty)
	show := func() {
		if len(rs) == 0 {
			list.Hide()
			empty.Show()
		} else {
			empty.Hide()
			list.Show()
		}
		list.Refresh()
	}
	place := func() {
		dir, ok := p.currentDirLocal()
		if !ok {
			a.showError(errors.New(tr("Open a folder on this computer.")))
			return
		}
		var made []decoy.Decoy
		var skipped int
		for _, k := range decoy.Kinds {
			d, err := decoy.Make(dir, decoy.Names[k])
			if errors.Is(err, os.ErrExist) {
				skipped++
				continue
			}
			if err != nil {
				a.showError(err)
				return
			}
			made = append(made, d)
		}
		if err := a.decoyStore().Add(made...); err != nil {
			a.showError(err)
			return
		}
		load()
		show()
		a.refreshBoth()
		a.setStatusNote(fmt.Sprintf(tr("Decoys placed in %s: %d (%d were there already)"), dir, len(made), skipped))
	}
	remove := func() {
		if sel < 0 || sel >= len(rs) {
			return
		}
		d := rs[sel].Decoy
		confirm(a.win, tr("Remove the decoy"), fmt.Sprintf(tr("Stop watching %s and delete it? A decoy that was changed is kept as it is."), d.Path), tr("Remove"), func(yes bool) {
			if !yes {
				return
			}
			if err := a.decoyStore().Remove(d); err != nil {
				a.showError(err)
				return
			}
			load()
			show()
			a.refreshBoth()
		})
	}
	low := func(b *widget.Button) *widget.Button { b.Importance = widget.LowImportance; return b }
	header, _ := docHeader(tr("Decoy files"),
		low(widget.NewButtonWithIcon(tr("Place here (Insert)"), theme.ContentAddIcon(), place)),
		low(widget.NewButtonWithIcon(tr("Check now"), theme.ViewRefreshIcon(), func() { load(); show() })),
		low(widget.NewButtonWithIcon("", theme.CancelIcon(), f.Close)))
	hl := widget.NewLabel(tr("Ordinary-looking documents among your files that nobody should touch. While TwinFM is open, a change to one — encrypted, renamed, deleted — raises the alarm at once with the programs that may be doing it. Place them in the folders you care about most; leave them be. Del removes the selected one."))
	hl.Wrapping = fyne.TextWrapWord
	f.owner = list
	f.SetContent(container.NewBorder(container.NewVBox(header, hl), nil, nil, nil, stack))
	f.onKey = func(ev *fyne.KeyEvent) {
		switch ev.Name {
		case fyne.KeyEscape:
			f.Close()
		case fyne.KeyInsert:
			place()
		case fyne.KeyDelete:
			remove()
		case fyne.KeyReturn, fyne.KeyEnter:
			if sel >= 0 && sel < len(rs) {
				pth := rs[sel].Path
				p.navigate(a.local, vfs.FromOS(filepath.Dir(pth)), nil, filepath.Base(pth))
				p.showFiles()
			}
		case fyne.KeyUp, fyne.KeyDown:
			d := 1
			if ev.Name == fyne.KeyUp {
				d = -1
			}
			if len(rs) > 0 {
				sel = max(0, min(len(rs)-1, sel+d))
				list.Select(sel)
			}
		}
	}
	show()
	p.other().openDoc(f)
	f.focus()
}

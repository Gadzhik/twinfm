package ui

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"runtime"
	"strings"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/dialog"
	"fyne.io/fyne/v2/widget"

	"twinfm/internal/ops"
	"twinfm/internal/splitjoin"
	"twinfm/internal/vfs"
)

// Split a big file into parts (name.001, name.002… and name.crc, as Total
// Commander and 7-Zip read them) and join them back, checked against the
// CRC. The result goes to the other panel's folder when it is on this
// computer, otherwise next to the file.

var splitSizes = []struct{ label, size string }{
	{"Mail (25 MB)", "25M"},
	{"CD (700 MB)", "700M"},
	{"FAT32 stick (4 GB)", "4095M"},
	{"DVD (4.3 GB)", "4480M"},
}

func init() { splitjoin.Tr = func(s string) string { return tr(s) } }

// splitTarget is where the parts or the joined file go.
func (a *App) splitTarget(p *Panel, src string) string {
	if t := p.other().tab(); t != nil && len(t.stack) == 0 {
		if lp, ok := t.fs.(vfs.LocalPather); ok {
			return lp.LocalPath(t.path)
		}
	}
	return filepath.Dir(src)
}

func (a *App) splitSource() (*Panel, string, vfs.Entry, error) {
	p := a.activePanel()
	t := p.tab()
	lp, ok := t.fs.(vfs.LocalPather)
	if !ok || len(t.stack) > 0 {
		return p, "", vfs.Entry{}, errors.New(tr("Splitting and joining work on files on this computer's drives: copy the file here first."))
	}
	items := p.selectedItems()
	if len(items) != 1 || items[0].Entry.IsDir {
		return p, "", vfs.Entry{}, errors.New(tr("Put the cursor on one file (a folder: pack it into an archive first)."))
	}
	return p, lp.LocalPath(items[0].Path), items[0].Entry, nil
}

func (a *App) showSplit() {
	p, src, e, err := a.splitSource()
	if err != nil {
		a.showError(err)
		return
	}
	dst := a.splitTarget(p, src)
	size := newDlgEntry()
	size.SetText("700M")
	info := widget.NewLabel("")
	info.Wrapping = fyne.TextWrapWord
	update := func() {
		n, err := splitjoin.ParseSize(size.Text)
		if err != nil {
			info.SetText(tr("Part size: a number with K, M or G, e.g. 700M or 1.5G"))
			return
		}
		parts := (e.Size + n - 1) / n
		if parts < 2 { // Split refuses it: say so before, not "1 parts"
			info.SetText(fmt.Sprintf(tr("%s (%s) is not bigger than one part: choose smaller parts."), e.Name, humanSize(e.Size)))
			return
		}
		info.SetText(fmt.Sprintf(tr("%s → %d parts of %s, and a .crc to check them when joined.\nInto: %s"),
			humanSize(e.Size), parts, humanSize(n), dst))
	}
	size.OnChanged = func(string) { update() }
	var presets []fyne.CanvasObject
	for _, s := range splitSizes {
		b := widget.NewButton(tr(s.label), func() { size.SetText(s.size) })
		b.Importance = widget.LowImportance
		presets = append(presets, b)
	}
	update()
	var d *dialog.ConfirmDialog
	run := func() {
		n, err := splitjoin.ParseSize(size.Text)
		if err != nil {
			return
		}
		d.Hide()
		a.runSplit(p, src, dst, n, e.Size)
	}
	size.onEnter = run
	size.onEsc = func() { d.Hide(); a.focusActive() }
	content := container.NewVBox(
		widget.NewLabel(fmt.Sprintf(tr("Split \"%s\" into parts of:"), e.Name)),
		size, container.NewHBox(presets...), info)
	d = dialog.NewCustomConfirm(tr("Split a file"), tr("Split it"), tr("Cancel"), content, func(ok bool) {
		if ok {
			run()
		}
	}, a.win)
	d.Resize(fyne.NewSize(560, 0))
	showDialog(a.win, d)
	a.win.Canvas().Focus(size)
}

func (a *App) runSplit(p *Panel, src, dst string, part, total int64) {
	var names []string
	title := fmt.Sprintf(tr("Split %s"), filepath.Base(src))
	a.runJob(title, func(ctx context.Context, pr *ops.Progress) error {
		pr.TotalBytes.Store(total)
		pr.SetCurrent(src)
		var err error
		names, err = splitjoin.Split(ctx, src, dst, part, func(n int64) { pr.DoneBytes.Store(n) })
		return err
	}, func(err error) {
		if err != nil || len(names) == 0 {
			return
		}
		a.afterSplitJoin(p, names[0], fmt.Sprintf(tr("%s: %d parts and %s"), title, len(names)-1, filepath.Base(names[len(names)-1])))
	})
}

func (a *App) showJoin() {
	p, src, _, err := a.splitSource()
	if err != nil {
		a.showError(err)
		return
	}
	parts, check, err := splitjoin.Parts(src)
	if err != nil {
		a.showError(err)
		return
	}
	dst := a.splitTarget(p, src)
	var total int64
	for _, f := range parts {
		if e, err := vfs.NewLocal().Stat(vfs.FromOS(f)); err == nil {
			total += e.Size
		}
	}
	msg := fmt.Sprintf(tr("Join %d parts (%s … %s, %s) into \"%s\" in %s?"),
		len(parts), filepath.Base(parts[0]), filepath.Base(parts[len(parts)-1]), humanSize(total), filepath.Base(splitjoin.Free(filepath.Join(dst, splitjoin.JoinedName(check)))), dst)
	if check.Has {
		msg += "\n\n" + tr("The .crc is there: the size and CRC-32 are checked, and a whole that does not match is not kept.")
	} else {
		msg += "\n\n" + tr("No .crc next to the parts: they are joined without a check.")
	}
	l := widget.NewLabel(msg)
	l.Wrapping = fyne.TextWrapWord
	var d *dialog.ConfirmDialog
	run := func() {
		d.Hide()
		a.runJoin(p, src, dst, total)
	}
	content, k := withKeys(l, run, func() { d.Hide(); a.focusActive() })
	d = dialog.NewCustomConfirm(tr("Join parts"), tr("Join"), tr("Cancel"), content, func(ok bool) {
		if ok {
			run()
		}
	}, a.win)
	d.Resize(fyne.NewSize(560, 0))
	showDialog(a.win, d)
	a.win.Canvas().Focus(k)
}

func (a *App) runJoin(p *Panel, src, dst string, total int64) {
	var out string
	title := tr("Join parts")
	a.runJob(title, func(ctx context.Context, pr *ops.Progress) error {
		pr.TotalBytes.Store(total)
		pr.SetCurrent(src)
		var err error
		out, err = splitjoin.Join(ctx, src, dst, func(n int64) { pr.DoneBytes.Store(n) })
		return err
	}, func(err error) {
		if err != nil || out == "" {
			return
		}
		a.afterSplitJoin(p, out, fmt.Sprintf(tr("%s: %s"), title, filepath.Base(out)))
	})
}

func samePath(x, y string) bool {
	x, y = filepath.Clean(x), filepath.Clean(y)
	return x == y || runtime.GOOS == "windows" && strings.EqualFold(x, y)
}

// afterSplitJoin reloads the panel showing the result's folder and puts
// the cursor on it.
func (a *App) afterSplitJoin(p *Panel, result, msg string) {
	for _, q := range []*Panel{p.other(), p} {
		t := q.tab()
		if lp, ok := t.fs.(vfs.LocalPather); ok && len(t.stack) == 0 && samePath(lp.LocalPath(t.path), filepath.Dir(result)) {
			q.load(t, filepath.Base(result))
			q.holdNote(msg)
			return
		}
	}
	a.setStatusNote(msg)
}

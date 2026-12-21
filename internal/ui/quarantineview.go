package ui

import (
	"errors"
	"fmt"
	"path/filepath"
	"time"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"

	"twinfm/internal/quarantine"
	"twinfm/internal/vfs"
)

// Quarantine: suspicious files kept in zips encrypted with "infected".

func (a *App) quarantineStore() quarantine.Store {
	return quarantine.Store{Dir: a.cfg.QuarantineDir()}
}

type quarantineView struct {
	a       *App
	from    *Panel
	frame   *docFrame
	items   []quarantine.Entry
	sel     int
	list    *docList
	body    *fyne.Container
	summary *widget.Label
}

// quarantineCurrent puts the file under the cursor (or the selected files)
// into quarantine, after asking.
func (a *App) quarantineCurrent() {
	a.quarantineFrom(a.activePanel(), nil)
}

func (a *App) quarantineFrom(p *Panel, done func()) {
	dir, ok := p.currentDirLocal()
	if !ok {
		a.showError(errors.New(tr("Only files on this computer can be quarantined.")))
		return
	}
	var paths []string
	for _, it := range p.selectedItems() {
		if !it.Entry.IsDir && !it.Entry.IsLink {
			paths = append(paths, filepath.Join(dir, it.Entry.Name))
		}
	}
	if len(paths) == 0 {
		a.showError(errors.New(tr("Put the cursor on a file to quarantine it.")))
		return
	}
	what := filepath.Base(paths[0])
	if len(paths) > 1 {
		what = fmt.Sprintf("%d %s", len(paths), plural(len(paths), "file"))
	}
	msg := fmt.Sprintf(tr("Move %s into quarantine? It is kept in a zip encrypted with the password \"infected\" and removed from here; it can be restored."), what)
	confirm(a.win, tr("Quarantine"), msg, tr("Quarantine"), func(ok bool) {
		if !ok {
			return
		}
		s := a.quarantineStore()
		n := 0
		var firstErr error
		for _, path := range paths {
			if _, err := s.Add(path, "", time.Now()); err != nil {
				if firstErr == nil {
					firstErr = err
				}
				continue
			}
			n++
		}
		p.reload()
		if firstErr != nil {
			a.showError(firstErr)
		} else {
			a.setStatusNote(fmt.Sprintf(tr("Quarantined: %d"), n))
		}
		if done != nil {
			done()
		}
	})
}

func (a *App) showQuarantine() {
	p := a.activePanel()
	v := &quarantineView{a: a, from: p}
	f := newDocFrame(a)
	f.owner = v
	v.frame = f
	low := func(b *widget.Button) *widget.Button { b.Importance = widget.LowImportance; return b }
	header, _ := docHeader(tr("Quarantine"),
		low(widget.NewButtonWithIcon(tr("Add the file under the cursor…"), theme.ContentAddIcon(), func() { a.quarantineFrom(v.from, v.load) })),
		low(widget.NewButtonWithIcon(tr("Restore…"), theme.ContentUndoIcon(), v.restore)),
		low(widget.NewButtonWithIcon(tr("Delete for good…"), theme.DeleteIcon(), v.remove)),
		low(widget.NewButtonWithIcon("", theme.ViewFullScreenIcon(), func() { f.toggleMaximize() })),
		low(widget.NewButtonWithIcon("", theme.CancelIcon(), f.Close)))
	v.list = newDocList(f,
		func() int { return len(v.items) },
		func() fyne.CanvasObject {
			top, sub := widget.NewLabel(""), widget.NewLabel("")
			top.Truncation, sub.Truncation = fyne.TextTruncateEllipsis, fyne.TextTruncateEllipsis
			sub.TextStyle.Monospace = true
			return container.NewVBox(top, sub)
		},
		func(i widget.ListItemID, o fyne.CanvasObject) {
			e := v.items[i]
			box := o.(*fyne.Container)
			box.Objects[0].(*widget.Label).SetText(fmt.Sprintf(tr("%s — from %s, %s"), e.Name, filepath.Dir(e.Original), e.Added.Local().Format("2006-01-02 15:04")))
			box.Objects[1].(*widget.Label).SetText(fmt.Sprintf("SHA-256 %s  ·  %s", e.SHA256, humanSize(e.Size)))
		},
	)
	v.list.OnSelected = func(i widget.ListItemID) { v.sel = i; f.Unfocus() }
	v.body = container.NewStack(v.list)
	v.summary = widget.NewLabel("")
	v.summary.Wrapping = fyne.TextWrapWord
	f.SetContent(container.NewBorder(header, v.summary, nil, nil, v.body))
	f.onKey = v.key
	f.onRune = func(r rune) {
		switch r {
		case 'r', 'R', 'к', 'К':
			v.restore()
		}
	}
	p.other().openDoc(f)
	f.focus()
	v.load()
}

func (v *quarantineView) load() {
	items, err := v.a.quarantineStore().List()
	if err != nil {
		v.a.showError(err)
	}
	v.items = items
	v.sel = min(v.sel, max(0, len(items)-1))
	if len(items) == 0 {
		v.body.Objects = []fyne.CanvasObject{centered(tr("Quarantine is empty."))}
	} else {
		v.body.Objects = []fyne.CanvasObject{v.list}
		v.list.Refresh()
		v.list.Select(v.sel)
	}
	v.body.Refresh()
	v.summary.SetText(fmt.Sprintf(tr("%d in quarantine. R: restore to where it was   Delete: delete for good   Enter: show its zip (password \"infected\") to send to a sandbox   Esc: close"), len(items)))
}

func (v *quarantineView) current() (quarantine.Entry, bool) {
	if v.sel < 0 || v.sel >= len(v.items) {
		return quarantine.Entry{}, false
	}
	return v.items[v.sel], true
}

func (v *quarantineView) restore() {
	e, ok := v.current()
	if !ok {
		return
	}
	confirm(v.a.win, tr("Restore"), fmt.Sprintf(tr("Put %s back to %s? Only if you are sure it is safe."), e.Name, e.Original), tr("Restore"), func(ok bool) {
		if !ok {
			v.frame.focus()
			return
		}
		to, err := v.a.quarantineStore().Restore(e.ID, "")
		if err != nil {
			v.a.showError(err)
			return
		}
		v.a.setStatusNote(tr("Restored: ") + to)
		v.a.refreshBoth()
		v.load()
		v.frame.focus()
	})
}

func (v *quarantineView) remove() {
	e, ok := v.current()
	if !ok {
		return
	}
	confirm(v.a.win, tr("Delete for good"), fmt.Sprintf(tr("Delete %s from quarantine for good? It cannot be restored afterwards."), e.Name), tr("Delete"), func(ok bool) {
		if !ok {
			v.frame.focus()
			return
		}
		if err := v.a.quarantineStore().Delete(e.ID); err != nil {
			v.a.showError(err)
			return
		}
		v.load()
		v.frame.focus()
	})
}

func (v *quarantineView) key(ev *fyne.KeyEvent) {
	switch ev.Name {
	case fyne.KeyEscape:
		v.frame.Close()
	case fyne.KeyDelete:
		v.remove()
	case fyne.KeyUp, fyne.KeyDown:
		if len(v.items) == 0 {
			return
		}
		d := 1
		if ev.Name == fyne.KeyUp {
			d = -1
		}
		v.sel = max(0, min(len(v.items)-1, v.sel+d))
		v.list.Select(v.sel)
		v.list.ScrollTo(v.sel)
	case fyne.KeyReturn, fyne.KeyEnter:
		if e, ok := v.current(); ok {
			zp := v.a.quarantineStore().ZipPath(e.ID)
			p := v.frame.panel.other()
			p.showFiles()
			p.navigate(v.a.local, vfs.FromOS(filepath.Dir(zp)), nil, filepath.Base(zp))
			p.focus()
		}
	}
}

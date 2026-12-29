package ui

import (
	"fmt"
	"os"
	"path/filepath"
	"time"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/dialog"
	"fyne.io/fyne/v2/widget"

	"twinfm/internal/config"
	"twinfm/internal/vfs"
)

// Recent files (Ctrl+Alt+R): the files last opened (Enter), viewed (F3)
// or edited (F4) from TwinFM, on this computer's drives, newest first.
// The list is kept in the settings; it can be emptied or turned off.

var recentHow = map[string]string{"open": "opened", "view": "viewed", "edit": "edited"}

// noteRecent puts a local file at the top of the list.
func (a *App) noteRecent(f vfs.FS, p, how string) {
	if a.cfg.RecentOff || f == nil || f.Scheme() != "local" {
		return
	}
	lp, ok := f.(vfs.LocalPather)
	if !ok {
		return
	}
	path := lp.LocalPath(p)
	list := []config.RecentFile{{Path: path, At: time.Now(), How: how}}
	for _, r := range a.cfg.Recent {
		if !samePath(r.Path, path) && len(list) < config.RecentMax {
			list = append(list, r)
		}
	}
	a.cfg.Recent = list
	_ = a.cfg.Save()
}

func recentWhen(t, now time.Time) string {
	switch d := now.Sub(t); {
	case d < time.Minute:
		return tr("just now")
	case d < time.Hour:
		return fmt.Sprintf(tr("%d min ago"), int(d/time.Minute))
	case t.YearDay() == now.YearDay() && t.Year() == now.Year():
		return t.Format("15:04")
	case d < 7*24*time.Hour:
		return t.Format("Mon 15:04")
	}
	return t.Format("2006-01-02")
}

func (a *App) showRecent() {
	if a.cfg.RecentOff {
		d := dialog.NewConfirm(tr("Recent files"), tr("The list of recent files is turned off. Turn it on?"), func(ok bool) {
			if ok {
				a.cfg.RecentOff = false
				_ = a.cfg.Save()
			}
			a.focusActive()
		}, a.win)
		showDialog(a.win, d)
		return
	}
	if len(a.cfg.Recent) == 0 {
		a.info(tr("Recent files"), tr("No files yet: those you open (Enter), view (F3) or edit (F4) here are listed."))
		return
	}
	gone := map[string]bool{}
	for _, r := range a.cfg.Recent {
		if _, err := os.Stat(r.Path); err != nil {
			gone[r.Path] = true
		}
	}
	now := time.Now()
	sel := 0
	var d *dialog.CustomDialog
	list := widget.NewList(func() int { return len(a.cfg.Recent) },
		func() fyne.CanvasObject {
			l := widget.NewLabel("")
			l.Truncation = fyne.TextTruncateEllipsis
			return l
		},
		func(i widget.ListItemID, o fyne.CanvasObject) {
			r := a.cfg.Recent[i]
			s := fmt.Sprintf("%s   —   %s   ·   %s, %s", filepath.Base(r.Path), filepath.Dir(r.Path), tr(recentHow[r.How]), recentWhen(r.At, now))
			if gone[r.Path] {
				s += "   " + tr("(no longer there)")
			}
			l := o.(*widget.Label)
			l.SetText(s)
			l.Importance = widget.MediumImportance
			if gone[r.Path] {
				l.Importance = widget.LowImportance
			}
			l.Refresh()
		})
	list.OnSelected = func(i widget.ListItemID) { sel = i }
	move := func(n int) {
		sel = max(0, min(len(a.cfg.Recent)-1, sel+n))
		list.Select(sel)
		list.ScrollTo(sel)
	}
	open := func() {
		if sel >= len(a.cfg.Recent) {
			return
		}
		r := a.cfg.Recent[sel]
		vp := vfs.FromOS(r.Path)
		dir := a.local.Parent(vp)
		if gone[r.Path] {
			if _, err := os.Stat(filepath.Dir(r.Path)); err != nil {
				a.showError(fmt.Errorf(tr("%s is no longer there, nor its folder"), r.Path))
				return
			}
		}
		d.Hide()
		a.activePanel().navigate(a.local, dir, nil, filepath.Base(r.Path))
		a.focusActive()
	}
	remove := func() {
		if sel >= len(a.cfg.Recent) {
			return
		}
		a.cfg.Recent = append(a.cfg.Recent[:sel:sel], a.cfg.Recent[sel+1:]...)
		_ = a.cfg.Save()
		if len(a.cfg.Recent) == 0 {
			d.Hide()
			a.focusActive()
			return
		}
		move(0)
		list.Refresh()
	}
	help := widget.NewLabel(tr("Enter: go to the file   Del: take off the list (the file stays)   Esc: close"))
	help.Importance = widget.LowImportance
	clear := widget.NewButton(tr("Empty the list"), func() {
		a.cfg.Recent = nil
		_ = a.cfg.Save()
		d.Hide()
		a.focusActive()
	})
	off := widget.NewButton(tr("Keep no list"), func() {
		a.cfg.Recent, a.cfg.RecentOff = nil, true
		_ = a.cfg.Save()
		d.Hide()
		a.focusActive()
	})
	bottom := container.NewBorder(nil, nil, nil, container.NewHBox(clear, off), help)
	content, k := withKeys(container.NewBorder(nil, bottom, nil, nil, list), open, func() { d.Hide(); a.focusActive() })
	k.keys = map[fyne.KeyName]func(){
		fyne.KeyDown:   func() { move(1) },
		fyne.KeyUp:     func() { move(-1) },
		fyne.KeyDelete: remove,
	}
	d = dialog.NewCustom(tr("Recent files"), tr("Close"), content, a.win)
	d.SetOnClosed(a.focusActive)
	d.Resize(fyne.NewSize(820, 480))
	showDialog(a.win, d)
	list.Select(0)
	a.win.Canvas().Focus(k)
}

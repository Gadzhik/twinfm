package ui

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/dialog"
	"fyne.io/fyne/v2/widget"

	"twinfm/internal/config"
	"twinfm/internal/vfs"
)

// Smart folders: a saved search shown in a panel as one list of the
// files below a folder that meet a condition (smartquery.go). The list
// is worked out again each time the folder is opened or refreshed
// (Ctrl+R), so it always shows what is there now.

// smartFilter keeps the entries that meet q, with their tags. The tags
// are read for every file only when q asks about them.
func smartFolderFilter(ctx context.Context, q smartQuery, lp vfs.LocalPather, local bool, dir string, entries []vfs.Entry) ([]vfs.Entry, map[string][]string) {
	var tg map[string][]string
	if q.needsTags() && local {
		tg = readTags(ctx, lp.LocalPath(dir), entries)
	}
	now := time.Now()
	out := entries[:0:0]
	for _, e := range entries {
		if q.match(e, tg[e.Name], now) {
			out = append(out, e)
		}
	}
	if !q.needsTags() && local {
		tg = readTags(ctx, lp.LocalPath(dir), out) // the dots of what is shown
	}
	return out, tg
}

func smartFolderStatus(t *Tab) string {
	if t.smartErr != nil {
		return fmt.Sprintf(tr("Smart folder %q: %v"), t.smart.Name, t.smartErr)
	}
	s := fmt.Sprintf(tr("Smart folder %q: %s, in %d folders (Ctrl+R: again, Alt+B: leave)"), t.smart.Name, t.smart.Query, t.flatRes.dirs)
	if t.flatRes.cut {
		s += "; " + fmt.Sprintf(tr("only the first %d files looked at"), flatMax)
	}
	return s
}

func (a *App) smartFolder(name string) *config.SmartFolder {
	if name == "" {
		return nil
	}
	for i := range a.cfg.SmartFolders {
		if a.cfg.SmartFolders[i].Name == name {
			sf := a.cfg.SmartFolders[i]
			return &sf
		}
	}
	return nil
}

// openSmart shows sf in the active panel.
func (a *App) openSmartFolder(sf config.SmartFolder) {
	p := a.activePanel()
	if _, err := a.local.Stat(sf.Root); err != nil {
		a.showError(fmt.Errorf(tr("The folder of the smart folder %q is not there: %s"), sf.Name, sf.Root))
		return
	}
	t := p.tab()
	p.pushHistory(t)
	p.setLocation(t, a.local, sf.Root, nil, "")
	t.smart, t.flat = &sf, true
	p.load(t, "")
	p.focus()
}

// editSmart makes a smart folder (old nil) or changes one.
func (a *App) editSmartFolder(old *config.SmartFolder) {
	p := a.activePanel()
	sf := config.SmartFolder{}
	if old != nil {
		sf = *old
	} else {
		t := p.tab()
		if lp, ok := t.fs.(vfs.LocalPather); !ok || len(t.stack) > 0 {
			sf.Root = vfs.HomeDir()
		} else {
			sf.Root = vfs.FromOS(lp.LocalPath(t.path))
		}
		if t.smart != nil {
			sf.Root = t.smart.Root
		}
	}
	name := newDlgEntry()
	name.SetText(sf.Name)
	name.SetPlaceHolder(tr("e.g. Rejected photos"))
	root := newDlgEntry()
	root.SetText(sf.Root)
	query := newDlgEntry()
	query.SetText(sf.Query)
	query.SetPlaceHolder("#red type:photo")
	help := widget.NewLabel(tr("All the words must fit: #red (a tag; # any tag; -#red without it)   *.pdf;*.docx (masks)   type:photo, video, music, doc, pdf, archive, code, text   size>100M   size<1M   changed<30d   changed>1y (d, w, m, y)   other words: in the name (-word: not in it)"))
	help.Wrapping = fyne.TextWrapWord
	help.Importance = widget.LowImportance
	errLbl := widget.NewLabel("")
	errLbl.Wrapping = fyne.TextWrapWord
	errLbl.Importance = widget.DangerImportance
	check := func() error {
		n := strings.TrimSpace(name.Text)
		if n == "" {
			return errors.New(tr("Give it a name."))
		}
		for _, o := range a.cfg.SmartFolders {
			if o.Name == n && (old == nil || old.Name != n) {
				return fmt.Errorf(tr("There is a smart folder %q already."), n)
			}
		}
		st, err := a.local.Stat(strings.TrimSpace(root.Text))
		if err != nil || !st.IsDir {
			return fmt.Errorf(tr("%s is not a folder on this computer."), root.Text)
		}
		_, err = parseSmartQuery(query.Text)
		return err
	}
	update := func(string) {
		if err := check(); err != nil && strings.TrimSpace(query.Text) != "" {
			errLbl.SetText(err.Error())
		} else {
			errLbl.SetText("")
		}
	}
	for _, e := range []*dlgEntry{name, root, query} {
		e.OnChanged = update
	}
	var d *dialog.ConfirmDialog
	save := func() {
		if err := check(); err != nil {
			errLbl.SetText(err.Error())
			return
		}
		nsf := config.SmartFolder{Name: strings.TrimSpace(name.Text), Root: strings.TrimSpace(root.Text), Query: strings.Join(strings.Fields(query.Text), " ")}
		list := a.cfg.SmartFolders[:0:0]
		replaced := false
		for _, o := range a.cfg.SmartFolders {
			if old != nil && o.Name == old.Name {
				list = append(list, nsf)
				replaced = true
				continue
			}
			list = append(list, o)
		}
		if !replaced {
			list = append(list, nsf)
		}
		a.cfg.SmartFolders = list
		_ = a.cfg.Save()
		d.Hide()
		a.openSmartFolder(nsf)
	}
	for _, e := range []*dlgEntry{name, root, query} {
		e.onEnter = save
		e.onEsc = func() { d.Hide(); a.focusActive() }
	}
	form := widget.NewForm(
		widget.NewFormItem(tr("Name"), name),
		widget.NewFormItem(tr("In the folder"), root),
		widget.NewFormItem(tr("Condition"), query),
	)
	title := tr("New smart folder")
	if old != nil {
		title = tr("Change the smart folder")
	}
	d = dialog.NewCustomConfirm(title, tr("Save and open"), tr("Cancel"), container.NewVBox(form, help, errLbl), func(ok bool) {
		if ok {
			save()
		} else {
			a.focusActive()
		}
	}, a.win)
	d.Resize(fyne.NewSize(680, 0))
	showDialog(a.win, d)
	if old == nil {
		a.win.Canvas().Focus(name)
	} else {
		a.win.Canvas().Focus(query)
	}
}

func (a *App) newSmartFolder() { a.editSmartFolder(nil) }

// showSmartFolders lists them: Enter opens, E changes, Del removes (only
// the saved search: no file is touched), N makes a new one.
func (a *App) showSmartFolders() {
	if len(a.cfg.SmartFolders) == 0 {
		a.editSmartFolder(nil)
		return
	}
	sel := 0
	var d *dialog.CustomDialog
	var list *widget.List
	list = widget.NewList(func() int { return len(a.cfg.SmartFolders) },
		func() fyne.CanvasObject {
			l := widget.NewLabel("")
			l.Truncation = fyne.TextTruncateEllipsis
			return l
		},
		func(i widget.ListItemID, o fyne.CanvasObject) {
			sf := a.cfg.SmartFolders[i]
			o.(*widget.Label).SetText(fmt.Sprintf("%s   —   %s   ·   %s", sf.Name, sf.Query, sf.Root))
		})
	list.OnSelected = func(i widget.ListItemID) { sel = i }
	open := func() {
		if sel < len(a.cfg.SmartFolders) {
			d.Hide()
			a.openSmartFolder(a.cfg.SmartFolders[sel])
		}
	}
	help := widget.NewLabel(tr("Enter: open   E: change   N: new   Del: remove (only the search, no file)   Esc: close"))
	help.Importance = widget.LowImportance
	content, k := withKeys(container.NewBorder(nil, help, nil, nil, list), open, func() { d.Hide(); a.focusActive() })
	move := func(n int) {
		sel = max(0, min(len(a.cfg.SmartFolders)-1, sel+n))
		list.Select(sel)
		list.ScrollTo(sel)
	}
	k.keys = map[fyne.KeyName]func(){
		fyne.KeyDown: func() { move(1) },
		fyne.KeyUp:   func() { move(-1) },
		fyne.KeyDelete: func() {
			if sel >= len(a.cfg.SmartFolders) {
				return
			}
			a.cfg.SmartFolders = append(a.cfg.SmartFolders[:sel:sel], a.cfg.SmartFolders[sel+1:]...)
			_ = a.cfg.Save()
			if len(a.cfg.SmartFolders) == 0 {
				d.Hide()
				a.focusActive()
				return
			}
			move(0)
			list.Refresh()
		},
	}
	edit := func() {
		if sel < len(a.cfg.SmartFolders) {
			sf := a.cfg.SmartFolders[sel]
			d.Hide()
			a.editSmartFolder(&sf)
		}
	}
	add := func() { d.Hide(); a.editSmartFolder(nil) }
	k.runes = map[rune]func(){'e': edit, 'у': edit, 'n': add, 'т': add}
	d = dialog.NewCustom(tr("Smart folders"), tr("Close"), content, a.win)
	d.SetOnClosed(a.focusActive)
	d.Resize(fyne.NewSize(720, 420))
	showDialog(a.win, d)
	list.Select(0)
	a.win.Canvas().Focus(k)
}

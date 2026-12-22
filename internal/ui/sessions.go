package ui

import (
	"fmt"
	"strings"
	"time"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/dialog"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"

	"twinfm/internal/config"
	"twinfm/internal/vfs"
)

// A session is the tabs of both panels kept under a name (Alt+S): opened,
// it puts them back, each panel's sorting and the panel that was active
// too. Tabs on servers and in archives are kept as the local folder they
// were opened from, as when TwinFM quits.

// currentSession is the panels as they are now.
func (a *App) currentSession(name string) config.Session {
	return config.Session{Name: name, Left: a.panelState(a.panels[0]), Right: a.panelState(a.panels[1]),
		Focus: a.activeIdx(), Saved: time.Now()}
}

func (a *App) activeIdx() int {
	if a.activePanel() == a.panels[1] {
		return 1
	}
	return 0
}

// sessionLine sums a session up: its folders, the active ones first.
func sessionLine(s config.Session) string {
	side := func(ps config.PanelState) string {
		if len(ps.Tabs) == 0 {
			return "—"
		}
		i := ps.Active
		if i < 0 || i >= len(ps.Tabs) {
			i = 0
		}
		out := vfs.Base(ps.Tabs[i].Path)
		if out == "" || out == "/" {
			out = ps.Tabs[i].Path
		}
		if n := len(ps.Tabs) - 1; n > 0 {
			out += fmt.Sprintf(tr(" (+%d tabs)"), n)
		}
		return out
	}
	return side(s.Left) + "  |  " + side(s.Right)
}

// openSession replaces the tabs of both panels with the session's; the
// folders no longer there are left out, and said.
func (a *App) openSession(s config.Session) {
	missing := 0
	for i, st := range []config.PanelState{s.Left, s.Right} {
		p := a.panels[i]
		if len(st.Tabs) == 0 {
			continue // a panel without a folder left keeps its tabs
		}
		p.switching = true
		for _, t := range p.tabs {
			if t.loadCancel != nil {
				t.loadCancel()
			}
			p.docTabs.Remove(t.item)
			a.releaseFS(t)
		}
		p.tabs = nil
		p.active = 0
		p.switching = false
		missing += a.restoreTabs(p, st)
	}
	a.panels[min(max(s.Focus, 0), 1)].focus()
	note := fmt.Sprintf(tr("Session \"%s\" opened"), s.Name)
	if missing > 0 {
		// a dialog: the status line is written over once the panel loads
		a.info(tr("Sessions"), note+"; "+fmt.Sprintf(tr("%d of its folder(s) are no longer there and were left out"), missing))
		return
	}
	a.setStatusNote(note)
}

// saveSession keeps the panels under a name, asking before it replaces
// a session of that name.
func (a *App) saveSession(name string, done func()) {
	name = strings.TrimSpace(name)
	if name == "" {
		return
	}
	s := a.currentSession(name)
	put := func() {
		for i, o := range a.cfg.Sessions {
			if strings.EqualFold(o.Name, name) {
				a.cfg.Sessions[i] = s
				_ = a.cfg.Save()
				done()
				return
			}
		}
		a.cfg.Sessions = append(a.cfg.Sessions, s)
		_ = a.cfg.Save()
		done()
	}
	for _, o := range a.cfg.Sessions {
		if strings.EqualFold(o.Name, name) {
			confirm(a.win, tr("Sessions"), fmt.Sprintf(tr("Replace the session \"%s\" with the panels as they are now?"), o.Name), tr("Replace"), func(yes bool) {
				if yes {
					put()
				}
			})
			return
		}
	}
	put()
}

// showSessions lists the sessions: Enter opens one, S saves the panels
// as one, Delete removes one after asking.
func (a *App) showSessions() {
	sel := 0
	var list *widget.List
	var d *dialog.CustomDialog
	var k *keyCatcher
	list = widget.NewList(func() int { return len(a.cfg.Sessions) },
		func() fyne.CanvasObject {
			name := widget.NewLabel("")
			name.TextStyle.Bold = true
			return container.NewVBox(name, widget.NewLabel(""))
		},
		func(i widget.ListItemID, o fyne.CanvasObject) {
			s := a.cfg.Sessions[i]
			box := o.(*fyne.Container)
			box.Objects[0].(*widget.Label).SetText(s.Name)
			box.Objects[1].(*widget.Label).SetText(sessionLine(s))
		})
	list.OnSelected = func(i widget.ListItemID) {
		sel = i
		if k != nil {
			a.win.Canvas().Focus(k)
		}
	}
	empty := widget.NewLabel(tr("No sessions yet. S (or Save) keeps the tabs of both panels under a name; Enter on one opens them again."))
	empty.Wrapping = fyne.TextWrapWord
	note := widget.NewLabel(tr("Enter: open   S: save the panels as a session   Delete: remove   Escape: close"))
	note.Importance = widget.LowImportance
	note.Wrapping = fyne.TextWrapWord
	refresh := func() {
		list.Refresh()
		if len(a.cfg.Sessions) == 0 {
			empty.Show()
			list.Hide()
		} else {
			empty.Hide()
			list.Show()
			sel = min(sel, len(a.cfg.Sessions)-1)
			list.Select(sel)
		}
	}
	closeAll := func() { d.Hide(); a.focusActive() }
	open := func() {
		if sel < 0 || sel >= len(a.cfg.Sessions) {
			return
		}
		s := a.cfg.Sessions[sel]
		d.Hide()
		a.openSession(s)
	}
	save := func() {
		e := newDlgEntry()
		e.SetPlaceHolder(tr("a name, e.g. project X"))
		if sel >= 0 && sel < len(a.cfg.Sessions) {
			e.SetText(a.cfg.Sessions[sel].Name)
		}
		f := dialog.NewForm(tr("Save the panels as a session"), tr("Save"), tr("Cancel"),
			[]*widget.FormItem{widget.NewFormItem(tr("Name"), e)}, func(ok bool) {
				if ok {
					name := strings.TrimSpace(e.Text)
					a.saveSession(name, func() {
						for i, s := range a.cfg.Sessions {
							if strings.EqualFold(s.Name, name) {
								sel = i
							}
						}
						refresh()
						a.setStatusNote(fmt.Sprintf(tr("Session \"%s\" saved"), name))
					})
				}
				a.win.Canvas().Focus(k)
			}, a.win)
		f.Resize(fyne.NewSize(440, 150))
		armForm(a.win, f, e, e)
		e.selectRange(0, len([]rune(e.Text)))
	}
	remove := func() {
		if sel < 0 || sel >= len(a.cfg.Sessions) {
			return
		}
		name := a.cfg.Sessions[sel].Name
		confirm(a.win, tr("Sessions"), fmt.Sprintf(tr("Remove the session \"%s\"? Only the list of its tabs is removed: no folder or file."), name), tr("Remove"), func(yes bool) {
			if yes {
				for i, s := range a.cfg.Sessions {
					if s.Name == name {
						a.cfg.Sessions = append(a.cfg.Sessions[:i], a.cfg.Sessions[i+1:]...)
						break
					}
				}
				_ = a.cfg.Save()
				refresh()
			}
			a.win.Canvas().Focus(k)
		})
	}
	move := func(by int) {
		if n := len(a.cfg.Sessions); n > 0 {
			list.Select(max(0, min(n-1, sel+by)))
		}
	}
	box := container.NewBorder(nil, note, nil, nil, container.NewStack(list, empty))
	var content fyne.CanvasObject
	content, k = withKeys(box, open, closeAll)
	k.keys = map[fyne.KeyName]func(){
		fyne.KeyUp: func() { move(-1) }, fyne.KeyDown: func() { move(1) }, fyne.KeyDelete: remove,
	}
	// the letter, not the key: answered on the key, the letter would go on
	// into the name field it opens (ы: S on a Russian layout)
	k.runes = map[rune]func(){'s': save, 'ы': save}
	d = dialog.NewCustomWithoutButtons(tr("Sessions"), content, a.win)
	d.SetButtons([]fyne.CanvasObject{
		widget.NewButtonWithIcon(tr("Close"), theme.CancelIcon(), closeAll),
		widget.NewButtonWithIcon(tr("Remove"), theme.DeleteIcon(), remove),
		widget.NewButtonWithIcon(tr("Save…"), theme.DocumentSaveIcon(), save),
		&widget.Button{Text: tr("Open"), Icon: theme.ConfirmIcon(), Importance: widget.HighImportance, OnTapped: open},
	})
	d.Resize(fyne.NewSize(560, 440))
	showDialog(a.win, d)
	refresh()
	a.win.Canvas().Focus(k)
}

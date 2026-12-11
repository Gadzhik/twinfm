package ui

import (
	"context"
	"errors"
	"fmt"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/dialog"
	"fyne.io/fyne/v2/layout"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"

	"twinfm/internal/gitstat"
)

// stashView lists the repository's stashes.
type stashView struct {
	a      *App
	root   string
	list   []gitstat.StashEntry
	frame  *docFrame
	view   *docList
	status *widget.Label
	cur    int
}

// gitStashes opens the stashes of the active folder's repository.
func (a *App) gitStashes() {
	st, _, err := a.gitTargets()
	if err != nil {
		a.showError(err)
		return
	}
	a.openStashes(st.Root)
}

func (a *App) openStashes(root string) *stashView {
	v := &stashView{a: a, root: root}
	f := newDocFrame(a)
	f.owner = v
	v.frame = f
	low := func(label string, icon fyne.Resource, fn func()) *widget.Button {
		b := widget.NewButtonWithIcon(label, icon, func() { fn(); f.Unfocus() })
		b.Importance = widget.LowImportance
		return b
	}
	header, _ := docHeader(tr("Stashes"),
		low(tr("Stash changes (N)"), theme.ContentAddIcon(), v.push),
		low(tr("Apply (A)"), theme.ContentPasteIcon(), func() { v.do("apply") }),
		low(tr("Pop (P)"), theme.DownloadIcon(), func() { v.do("pop") }),
		low("", theme.DeleteIcon(), v.drop),
		low("", theme.ViewFullScreenIcon(), func() { f.toggleMaximize() }),
		low("", theme.CancelIcon(), f.Close))
	v.view = newDocList(v.frame, func() int { return len(v.list) },
		func() fyne.CanvasObject {
			ref := widget.NewLabel("stash@{00}")
			ref.TextStyle.Monospace = true
			date := widget.NewLabel("2006-01-02 15:04")
			subj := widget.NewLabel("")
			subj.Truncation = fyne.TextTruncateEllipsis
			return container.NewBorder(nil, nil, container.NewHBox(ref, date), nil, subj)
		},
		func(i widget.ListItemID, o fyne.CanvasObject) {
			if i >= len(v.list) {
				return
			}
			s := v.list[i]
			b := o.(*fyne.Container)
			left := b.Objects[1].(*fyne.Container)
			left.Objects[0].(*widget.Label).SetText(s.Ref)
			left.Objects[1].(*widget.Label).SetText(s.Date.Format("2006-01-02 15:04"))
			b.Objects[0].(*widget.Label).SetText(s.Subject)
		})
	v.view.OnSelected = func(i widget.ListItemID) { v.cur = i; f.Unfocus() }
	v.status = widget.NewLabel("")
	v.status.Truncation = fyne.TextTruncateEllipsis
	f.SetContent(container.NewBorder(header, v.status, nil, nil, v.view))
	f.onKey = v.key
	f.onRune = func(r rune) {
		switch r {
		case 'n', 'N', 'т', 'Т':
			v.push()
		case 'a', 'A', 'ф', 'Ф':
			v.do("apply")
		case 'p', 'P', 'з', 'З':
			v.do("pop")
		}
	}
	a.activePanel().other().openDoc(f)
	f.focus()
	v.reload()
	return v
}

func (v *stashView) reload() {
	list, err := gitstat.Stashes(context.Background(), v.root)
	if err != nil {
		v.status.SetText(err.Error())
		return
	}
	v.list = list
	v.cur = min(v.cur, max(0, len(list)-1))
	v.view.Refresh()
	if len(list) > 0 {
		v.view.Select(v.cur)
	}
	s := fmt.Sprintf(tr("%d stashes"), len(list))
	if len(list) == 0 {
		s = tr("No stashes: N puts the current changes aside")
	}
	v.status.SetText(s + "   " + tr("Enter: what it holds   N: stash the changes   A: apply   P: apply and remove   Del: remove   Esc: close"))
}

func (v *stashView) key(ev *fyne.KeyEvent) {
	move := func(to int) {
		if len(v.list) > 0 {
			v.view.Select(max(0, min(len(v.list)-1, to)))
		}
	}
	switch ev.Name {
	case fyne.KeyUp:
		move(v.cur - 1)
	case fyne.KeyDown:
		move(v.cur + 1)
	case fyne.KeyHome:
		move(0)
	case fyne.KeyEnd:
		move(len(v.list) - 1)
	case fyne.KeyReturn, fyne.KeyEnter, fyne.KeyF3:
		v.show()
	case fyne.KeyDelete, fyne.KeyF8:
		v.drop()
	case fyne.KeyEscape, fyne.KeyF10:
		v.frame.Close()
	}
}

func (v *stashView) current() (gitstat.StashEntry, bool) {
	if v.cur < 0 || v.cur >= len(v.list) {
		return gitstat.StashEntry{}, false
	}
	return v.list[v.cur], true
}

// show opens what the stash holds, as a coloured patch.
func (v *stashView) show() {
	s, ok := v.current()
	if !ok {
		return
	}
	p, err := gitstat.StashPatch(context.Background(), v.root, s.Ref)
	if err != nil {
		v.a.showError(err)
		return
	}
	v.a.showTextDocAs(s.Ref+" — "+s.Subject, p, false, "stash.diff")
}

// push asks for a message and puts the changes aside.
func (v *stashView) push() {
	msg := newDlgEntry()
	msg.SetPlaceHolder(tr("What these changes are (optional)"))
	untracked := widget.NewCheck(tr("New files too (not yet in git)"), nil)
	untracked.SetChecked(true)
	var d *dialog.CustomDialog
	ok := func() {
		d.Hide()
		err := gitstat.StashPush(context.Background(), v.root, msg.Text, untracked.Checked)
		switch {
		case errors.Is(err, gitstat.ErrNothingToStash):
			v.a.info(tr("Stashes"), tr("There are no changes to put aside."))
		case err != nil:
			v.a.showError(err)
		}
		v.after()
	}
	msg.onEnter = ok
	msg.onEsc = func() { d.Hide() }
	okB := widget.NewButton(tr("Stash"), ok)
	okB.Importance = widget.HighImportance
	content := container.NewVBox(
		widget.NewLabel(tr("The changes are put aside and the files go back to the last commit.")),
		msg, untracked,
		container.NewHBox(layout.NewSpacer(), widget.NewButton(tr("Cancel"), func() { d.Hide() }), okB))
	d = dialog.NewCustomWithoutButtons(tr("Stash changes"), content, v.a.win)
	d.SetOnClosed(v.frame.focus)
	d.Resize(fyne.NewSize(520, 0))
	showDialog(v.a.win, d)
	v.a.win.Canvas().Focus(msg)
}

// do applies or pops the current stash.
func (v *stashView) do(verb string) {
	s, ok := v.current()
	if !ok {
		return
	}
	if err := gitstat.StashDo(context.Background(), v.root, verb, s.Ref); err != nil {
		v.a.showError(err) // a conflict: git says which files
	}
	v.after()
}

func (v *stashView) drop() {
	s, ok := v.current()
	if !ok {
		return
	}
	confirm(v.a.win, tr("Remove stash"), fmt.Sprintf(tr("Remove %s «%s»? The changes in it are lost."), s.Ref, s.Subject), tr("Remove"),
		func(ok bool) {
			if ok {
				if err := gitstat.StashDo(context.Background(), v.root, "drop", s.Ref); err != nil {
					v.a.showError(err)
				}
				v.after()
			}
			v.frame.focus()
		})
}

// after shows the new list and the panels' new git state.
func (v *stashView) after() {
	v.reload()
	v.a.refreshBoth()
	v.frame.focus()
}

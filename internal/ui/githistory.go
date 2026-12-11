package ui

import (
	"context"
	"fmt"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/dialog"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"

	"twinfm/internal/gitstat"
	"twinfm/internal/vfs"
)

// Git history (Ctrl+Shift+L): the commits that changed the file or folder
// under the cursor, in the other panel. Enter shows what a commit changed
// in the file (or, for a folder, the commit), C the commit itself.

const historyMax = 300

type historyView struct {
	a      *App
	frame  *docFrame
	root   string // work tree
	path   string // OS path of the file / folder
	isDir  bool
	name   string
	log    []gitstat.LogEntry
	list   *docList
	status *widget.Label
	cur    int
}

func (a *App) gitHistory() {
	p := a.activePanel()
	t := p.tab()
	st, _, err := a.gitTargets()
	if err != nil {
		a.showError(err)
		return
	}
	lp := t.fs.(*vfs.Local)
	path, name, isDir := lp.LocalPath(t.path), vfs.Base(t.path), true
	if e, ok := t.current(); ok && e.Name != ".." {
		path, name, isDir = lp.LocalPath(t.fs.Join(t.path, e.Name)), e.Name, e.IsDir
	}
	a.runQuick(tr("Reading…"), func() (func(), error) {
		log, err := gitstat.Log(context.Background(), st.Root, path, historyMax)
		if err != nil {
			return nil, err
		}
		return func() {
			if len(log) == 0 {
				a.info(tr("History"), fmt.Sprintf(tr("%s has no commits yet."), name))
				return
			}
			a.showHistory(st.Root, path, name, isDir, log)
		}, nil
	})
}

func (a *App) showHistory(root, path, name string, isDir bool, log []gitstat.LogEntry) *historyView {
	v := &historyView{a: a, root: root, path: path, name: name, isDir: isDir, log: log}
	f := newDocFrame(a)
	f.owner = v
	v.frame = f
	low := func(label string, icon fyne.Resource, fn func()) *widget.Button {
		b := widget.NewButtonWithIcon(label, icon, func() { fn(); f.Unfocus() })
		b.Importance = widget.LowImportance
		return b
	}
	header, _ := docHeader(tr("History — ")+name,
		low(tr("Changes"), theme.DocumentIcon(), v.open),
		low(tr("Commit"), theme.InfoIcon(), v.showCommit),
		low("", theme.ViewFullScreenIcon(), func() { f.toggleMaximize() }),
		low("", theme.CancelIcon(), f.Close))
	v.list = newDocList(v.frame, func() int { return len(v.log) },
		func() fyne.CanvasObject {
			hash := widget.NewLabel("0000000")
			hash.TextStyle.Monospace = true
			date := widget.NewLabel("2006-01-02 15:04")
			author := widget.NewLabel("")
			author.Truncation = fyne.TextTruncateEllipsis
			subj := widget.NewLabel("")
			subj.Truncation = fyne.TextTruncateEllipsis
			left := container.NewHBox(hash, date, container.NewGridWrap(fyne.NewSize(150, author.MinSize().Height), author))
			return container.NewBorder(nil, nil, left, nil, subj)
		},
		func(i widget.ListItemID, o fyne.CanvasObject) {
			c := v.log[i]
			b := o.(*fyne.Container)
			subj := b.Objects[0].(*widget.Label)
			left := b.Objects[1].(*fyne.Container)
			left.Objects[0].(*widget.Label).SetText(c.Short)
			left.Objects[1].(*widget.Label).SetText(c.Date.Format("2006-01-02 15:04"))
			left.Objects[2].(*fyne.Container).Objects[0].(*widget.Label).SetText(c.Author)
			subj.SetText(c.Subject)
		})
	v.list.OnSelected = func(i widget.ListItemID) { v.cur = i; v.updateStatus(); f.Unfocus() }
	v.status = widget.NewLabel("")
	v.status.Truncation = fyne.TextTruncateEllipsis
	f.SetContent(container.NewBorder(header, v.status, nil, nil, v.list))
	f.onKey = v.key
	f.onRune = v.rune
	a.activePanel().other().openDoc(f)
	f.focus()
	v.list.Select(0)
	return v
}

func (v *historyView) updateStatus() {
	s := fmt.Sprintf(tr("%d of %d commits"), v.cur+1, len(v.log))
	if len(v.log) == historyMax {
		s = fmt.Sprintf(tr("%d of the last %d commits"), v.cur+1, len(v.log))
	}
	hint := tr("Enter: what the commit changed in the file   C: the commit   Esc: close")
	if v.isDir {
		hint = tr("Enter / C: the commit   Esc: close")
	}
	v.status.SetText(s + "   ·   " + hint)
}

func (v *historyView) goRow(i int) {
	if len(v.log) == 0 {
		return
	}
	v.cur = max(0, min(len(v.log)-1, i))
	v.list.Select(v.cur)
	v.list.ScrollTo(v.cur)
}

func (v *historyView) key(ev *fyne.KeyEvent) {
	switch ev.Name {
	case fyne.KeyEscape, fyne.KeyF10:
		v.frame.Close()
	case fyne.KeyUp:
		v.goRow(v.cur - 1)
	case fyne.KeyDown:
		v.goRow(v.cur + 1)
	case fyne.KeyPageUp:
		v.goRow(v.cur - 20)
	case fyne.KeyPageDown:
		v.goRow(v.cur + 20)
	case fyne.KeyHome:
		v.goRow(0)
	case fyne.KeyEnd:
		v.goRow(len(v.log) - 1)
	case fyne.KeyReturn, fyne.KeyEnter:
		v.open()
	}
}

func (v *historyView) rune(r rune) {
	switch r {
	case 'c', 'C', 'с', 'С':
		v.showCommit()
	}
}

// open shows what the selected commit changed in the file.
func (v *historyView) open() {
	if v.isDir {
		v.showCommit()
		return
	}
	i := v.cur
	c := v.log[i]
	a := v.a
	a.runQuick(tr("Reading…"), func() (func(), error) {
		ctx := context.Background()
		relNow := gitstat.PathAt(ctx, v.root, c.Hash, v.path)
		newData, _ := gitstat.ShowRel(ctx, v.root, c.Hash, relNow)
		var oldData []byte
		// the name the file had in this commit, not today's after a rename
		oldName := v.name
		if relNow != "" {
			oldName = vfs.Base(relNow)
		}
		oldTitle := oldName + tr(" (did not exist)")
		if i+1 < len(v.log) {
			prev := v.log[i+1]
			relPrev := gitstat.PathAt(ctx, v.root, prev.Hash, v.path)
			if relPrev == "" {
				relPrev = relNow
			}
			if b, ok := gitstat.ShowRel(ctx, v.root, c.Hash+"^", relPrev); ok {
				oldData, oldTitle = b, vfs.Base(relPrev)+" @ "+prev.Short
			}
		} else if b, ok := gitstat.ShowRel(ctx, v.root, c.Hash+"^", relNow); ok {
			oldData, oldTitle = b, vfs.Base(relNow)+" @ "+c.Short+"^"
		}
		if isBinary(oldData) || isBinary(newData) {
			return nil, fmt.Errorf(tr("%s is not a text file"), v.name)
		}
		left := diffSource{title: oldTitle, data: oldData}
		right := diffSource{title: vfs.Base(relNow) + " @ " + c.Short + "  " + c.Subject, data: newData}
		return func() { a.showDiff(left, right) }, nil
	})
}

// showCommit shows the message and the changed files of the commit.
func (v *historyView) showCommit() {
	c := v.log[v.cur]
	a := v.a
	a.runQuick(tr("Reading…"), func() (func(), error) {
		txt, err := gitstat.CommitText(context.Background(), v.root, c.Hash)
		if err != nil {
			return nil, err
		}
		return func() {
			lbl := widget.NewLabel(txt)
			lbl.TextStyle.Monospace = true
			showCustom(a.win, tr("Commit")+" "+c.Short, tr("Close"), container.NewScroll(lbl), fyne.NewSize(760, 520), func() { v.frame.focus() })
		}, nil
	})
}

// ---------------------------------------------------------------- branches

// gitBranch switches to another local branch or creates one.
func (a *App) gitBranch() {
	st, _, err := a.gitTargets()
	if err != nil {
		a.showError(err)
		return
	}
	bs, cur, err := gitstat.Branches(context.Background(), st.Root)
	if err != nil {
		a.showError(err)
		return
	}
	pick := widget.NewSelect(bs, nil)
	pick.SetSelected(cur)
	newName := newDlgEntry()
	newName.SetPlaceHolder(tr("or a new branch name"))
	info := widget.NewLabel(fmt.Sprintf(tr("Current branch: %s. Git refuses to switch when local changes would be lost."), cur))
	info.Wrapping = fyne.TextWrapWord
	var d *dialog.ConfirmDialog
	content := container.NewVBox(info, widget.NewForm(widget.NewFormItem(tr("Branch"), pick), widget.NewFormItem(tr("New"), newName)))
	d = dialog.NewCustomConfirm(tr("Switch branch"), tr("Switch"), tr("Cancel"), content, func(ok bool) {
		if !ok {
			a.focusActive()
			return
		}
		if n := newName.Text; n != "" {
			a.gitRun(tr("Creating branch…"), func(ctx context.Context) (string, error) {
				return fmt.Sprintf(tr("On new branch %s"), n), gitstat.NewBranch(ctx, st.Root, n)
			})
			return
		}
		b := pick.Selected
		if b == "" || b == cur {
			a.focusActive()
			return
		}
		a.gitRun(tr("Switching…"), func(ctx context.Context) (string, error) {
			return fmt.Sprintf(tr("On branch %s"), b), gitstat.Switch(ctx, st.Root, b)
		})
	}, a.win)
	newName.onEnter = func() { d.Confirm() }
	newName.onEsc = func() { d.Dismiss() }
	d.Resize(fyne.NewSize(480, 0))
	showDialog(a.win, d)
	a.win.Canvas().Focus(newName)
}

func (a *App) gitPull() {
	st, _, err := a.gitTargets()
	if err != nil {
		a.showError(err)
		return
	}
	a.gitRun(tr("Pulling…"), func(ctx context.Context) (string, error) {
		out, err := gitstat.Pull(ctx, st.Root)
		return tr("Pull: ") + out, err
	})
}

func (a *App) gitPush() {
	st, _, err := a.gitTargets()
	if err != nil {
		a.showError(err)
		return
	}
	a.gitRun(tr("Pushing…"), func(ctx context.Context) (string, error) {
		out, err := gitstat.Push(ctx, st.Root)
		return tr("Push: ") + out, err
	})
}

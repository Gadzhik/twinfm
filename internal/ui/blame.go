package ui

import (
	"context"
	"fmt"
	"path/filepath"
	"strconv"
	"strings"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"

	"twinfm/internal/gitstat"
	"twinfm/internal/vfs"
)

// blameView shows each line of a file with the commit that last changed it.
type blameView struct {
	a      *App
	root   string
	path   string
	name   string
	lines  []gitstat.BlameLine
	frame  *docFrame
	list   *docList
	status *widget.Label
	cur    int
}

// gitBlame shows who changed each line of the file under the cursor.
func (a *App) gitBlame() {
	p := a.activePanel()
	t := p.tab()
	st, _, err := a.gitTargets()
	if err != nil {
		a.showError(err)
		return
	}
	e, ok := t.current()
	if !ok || e.Name == ".." || e.IsDir {
		a.info(tr("Blame"), tr("Put the cursor on a file."))
		return
	}
	path := t.fs.(*vfs.Local).LocalPath(t.fs.Join(t.path, e.Name))
	a.runQuick(tr("Reading…"), func() (func(), error) {
		ls, err := gitstat.Blame(context.Background(), st.Root, path)
		if err != nil {
			return nil, err
		}
		return func() { a.showBlame(st.Root, path, ls) }, nil
	})
}

func (a *App) showBlame(root, path string, ls []gitstat.BlameLine) *blameView {
	v := &blameView{a: a, root: root, path: path, name: filepath.Base(path), lines: ls}
	f := newDocFrame(a)
	f.owner = v
	v.frame = f
	low := func(label string, icon fyne.Resource, fn func()) *widget.Button {
		b := widget.NewButtonWithIcon(label, icon, func() { fn(); f.Unfocus() })
		b.Importance = widget.LowImportance
		return b
	}
	header, _ := docHeader(tr("Blame — ")+v.name,
		low(tr("Changes"), theme.DocumentIcon(), v.open),
		low("Claude", theme.QuestionIcon(), func() { v.askClaude() }),
		low("", theme.ViewFullScreenIcon(), func() { f.toggleMaximize() }),
		low("", theme.CancelIcon(), f.Close))
	width := len(strconv.Itoa(len(ls)))
	v.list = newDocList(v.frame, func() int { return len(v.lines) },
		func() fyne.CanvasObject {
			who := widget.NewLabel("00000000 2006-01-02 Somebody Long")
			who.TextStyle.Monospace = true
			who.Truncation = fyne.TextTruncateEllipsis
			num := widget.NewLabel(strings.Repeat("0", width))
			num.TextStyle.Monospace = true
			num.Importance = widget.LowImportance
			text := widget.NewLabel("")
			text.TextStyle.Monospace = true
			text.Truncation = fyne.TextTruncateEllipsis
			left := container.NewHBox(container.NewGridWrap(fyne.NewSize(330, who.MinSize().Height), who), num)
			return container.NewBorder(nil, nil, left, nil, text)
		},
		func(i widget.ListItemID, o fyne.CanvasObject) {
			if i >= len(v.lines) {
				return
			}
			l := v.lines[i]
			b := o.(*fyne.Container)
			text := b.Objects[0].(*widget.Label)
			left := b.Objects[1].(*fyne.Container)
			who := left.Objects[0].(*fyne.Container).Objects[0].(*widget.Label)
			num := left.Objects[1].(*widget.Label)
			switch {
			case l.Uncommitted():
				who.SetText(tr("not committed"))
				who.Importance = widget.WarningImportance
			case i > 0 && v.lines[i-1].Hash == l.Hash:
				who.SetText("") // the same commit as the line above
			default:
				who.SetText(l.Short() + " " + l.Date.Format("2006-01-02") + " " + l.Author)
				who.Importance = widget.MediumImportance
			}
			who.Refresh()
			num.SetText(fmt.Sprintf("%*d", width, l.Num))
			text.SetText(strings.ReplaceAll(l.Text, "\t", "    "))
		})
	v.list.OnSelected = func(i widget.ListItemID) { v.cur = i; v.updateStatus(); f.Unfocus() }
	v.status = widget.NewLabel("")
	v.status.Truncation = fyne.TextTruncateEllipsis
	f.SetContent(container.NewBorder(header, v.status, nil, nil, v.list))
	f.onKey = v.key
	f.shortcuts["Ctrl+I"] = func() { v.askClaude() }
	a.activePanel().other().openDoc(f)
	f.focus()
	if len(ls) > 0 {
		v.list.Select(0)
	}
	return v
}

func (v *blameView) updateStatus() {
	if v.cur >= len(v.lines) {
		return
	}
	l := v.lines[v.cur]
	s := tr("not committed yet")
	if !l.Uncommitted() {
		s = fmt.Sprintf("%s  %s  %s  «%s»", l.Short(), l.Date.Format("2006-01-02 15:04"), l.Author, l.Summary)
	}
	v.status.SetText(fmt.Sprintf(tr("line %d"), l.Num) + ":  " + s + "   " +
		trAI("Enter: what the commit changed   Ctrl+I: ask Claude why   Esc: close"))
}

func (v *blameView) goRow(i int) {
	if len(v.lines) == 0 {
		return
	}
	v.cur = max(0, min(len(v.lines)-1, i))
	v.list.Select(v.cur)
	v.list.ScrollTo(v.cur)
}

func (v *blameView) key(ev *fyne.KeyEvent) {
	switch ev.Name {
	case fyne.KeyEscape, fyne.KeyF10:
		v.frame.Close()
	case fyne.KeyUp:
		v.goRow(v.cur - 1)
	case fyne.KeyDown:
		v.goRow(v.cur + 1)
	case fyne.KeyPageUp:
		v.goRow(v.cur - 25)
	case fyne.KeyPageDown:
		v.goRow(v.cur + 25)
	case fyne.KeyHome:
		v.goRow(0)
	case fyne.KeyEnd:
		v.goRow(len(v.lines) - 1)
	case fyne.KeyReturn, fyne.KeyEnter:
		v.open()
	}
}

// open shows the file before and after the commit of the current line.
func (v *blameView) open() {
	if v.cur >= len(v.lines) {
		return
	}
	l := v.lines[v.cur]
	if l.Uncommitted() {
		v.a.info(tr("Blame"), tr("This line is not committed yet: Ctrl+Shift+G shows the changes."))
		return
	}
	a := v.a
	a.runQuick(tr("Reading…"), func() (func(), error) {
		ctx := context.Background()
		newData, _ := gitstat.ShowRel(ctx, v.root, l.Hash, l.OrigRel)
		oldData, ok := gitstat.ShowRel(ctx, v.root, l.Hash+"^", l.OrigRel)
		oldTitle := filepath.Base(l.OrigRel) + " @ " + l.Short() + "^"
		if !ok {
			oldTitle = filepath.Base(l.OrigRel) + tr(" (did not exist)")
		}
		left := diffSource{title: oldTitle, data: oldData}
		right := diffSource{title: filepath.Base(l.OrigRel) + " @ " + l.Short() + "  " + l.Summary, data: newData}
		return func() { a.showDiff(left, right) }, nil
	})
}

// askClaude asks why the current line was changed: Claude gets the
// commit's message and what it changed in this file, and the lines
// around the current one.
func (v *blameView) askClaude() *askView {
	if v.cur >= len(v.lines) {
		return nil
	}
	l := v.lines[v.cur]
	if l.Uncommitted() {
		v.a.info(tr("Blame"), tr("This line is not committed yet: there is no commit to explain."))
		return nil
	}
	patch, err := gitstat.FilePatch(context.Background(), v.root, l.Hash, l.OrigRel)
	if err != nil {
		v.a.showError(err)
		return nil
	}
	if len(patch) > askFileMax {
		patch = patch[:askFileMax] + "\n(the rest of the patch is cut)\n"
	}
	var around strings.Builder
	for i := max(0, v.cur-10); i < min(len(v.lines), v.cur+11); i++ {
		mark := "  "
		if i == v.cur {
			mark = "> "
		}
		fmt.Fprintf(&around, "%s%d: %s\n", mark, v.lines[i].Num, v.lines[i].Text)
	}
	material := fmt.Sprintf("<file path=%q>\n<lines current=\"%d\">\n%s</lines>\n<commit>\n%s\n</commit>\n</file>\n",
		v.name, l.Num, around.String(), patch)
	ask := v.a.showAsk(v.name+":"+strconv.Itoa(l.Num), material,
		fmt.Sprintf(tr("commit %s (its message and what it changed in %s) and the lines around line %d"), l.Short(), v.name, l.Num))
	ask.input.SetText(fmt.Sprintf(tr("Why was line %d changed in this commit, and what did the change do?"), l.Num))
	return ask
}

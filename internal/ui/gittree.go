package ui

import (
	"context"
	"fmt"
	"image/color"
	"strings"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/canvas"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"

	"twinfm/internal/gitstat"
)

// Branch tree (Git menu): the commits of all branches with their lines,
// as git log --graph draws them. Enter or C shows a commit.

const treeCol = 14 // width of a column of the tree

// laneColors tell the lines of the tree apart.
var laneColors = []color.Color{
	color.NRGBA{0x3a, 0xa0, 0xff, 0xff}, color.NRGBA{0xff, 0x8c, 0x1a, 0xff},
	color.NRGBA{0x4c, 0xc9, 0x5a, 0xff}, color.NRGBA{0xe0, 0x4f, 0xd0, 0xff},
	color.NRGBA{0xf2, 0xc9, 0x1d, 0xff}, color.NRGBA{0x2c, 0xd4, 0xc8, 0xff},
	color.NRGBA{0xf0, 0x55, 0x55, 0xff}, color.NRGBA{0x9b, 0x7b, 0xff, 0xff},
}

func laneColor(i int) color.Color { return laneColors[i%len(laneColors)] }

// treeCell draws one row of the tree.
type treeCell struct {
	widget.BaseWidget
	e     *gitstat.GraphEntry
	width int // columns, the same on every row
}

func newTreeCell(width int) *treeCell {
	c := &treeCell{width: width}
	c.ExtendBaseWidget(c)
	return c
}

func (c *treeCell) set(e *gitstat.GraphEntry) {
	c.e = e
	c.Refresh()
}

func (c *treeCell) MinSize() fyne.Size {
	return fyne.NewSize(float32(c.width*treeCol+4), 10)
}

func (c *treeCell) CreateRenderer() fyne.WidgetRenderer {
	r := &treeRenderer{c: c}
	return r
}

type treeRenderer struct {
	c    *treeCell
	objs []fyne.CanvasObject
	size fyne.Size
}

func (r *treeRenderer) build() {
	r.objs = r.objs[:0]
	e := r.c.e
	if e == nil {
		return
	}
	h := r.size.Height
	x := func(col int) float32 { return float32(col)*treeCol + treeCol/2 + 2 }
	// a little past the row, over the gap between rows of the list
	top, mid, bottom := float32(-3), h/2, h+3
	for _, l := range e.Lines {
		ln := canvas.NewLine(laneColor(l.To))
		if l.Upper {
			ln.StrokeColor = laneColor(l.From)
			ln.Position1, ln.Position2 = fyne.NewPos(x(l.From), top), fyne.NewPos(x(l.To), mid)
		} else {
			ln.Position1, ln.Position2 = fyne.NewPos(x(l.From), mid), fyne.NewPos(x(l.To), bottom)
		}
		ln.StrokeWidth = 2
		r.objs = append(r.objs, ln)
	}
	dot := canvas.NewCircle(laneColor(e.Col))
	if len(e.Parents) > 1 { // a merge: a ring
		dot.FillColor = theme.Color(theme.ColorNameBackground)
		dot.StrokeColor, dot.StrokeWidth = laneColor(e.Col), 2
	}
	const rad = 4.5
	dot.Move(fyne.NewPos(x(e.Col)-rad, mid-rad))
	dot.Resize(fyne.NewSize(2*rad, 2*rad))
	r.objs = append(r.objs, dot)
}

func (r *treeRenderer) Layout(s fyne.Size) { r.size = s; r.build() }
func (r *treeRenderer) MinSize() fyne.Size { return r.c.MinSize() }
func (r *treeRenderer) Refresh() {
	r.build()
	canvas.Refresh(r.c)
}
func (r *treeRenderer) Objects() []fyne.CanvasObject { return r.objs }
func (r *treeRenderer) Destroy()                     {}

func (a *App) gitTree() {
	st, _, err := a.gitTargets()
	if err != nil {
		a.showError(err)
		return
	}
	a.runQuick(tr("Reading…"), func() (func(), error) {
		es, err := gitstat.Graph(context.Background(), st.Root, historyMax)
		if err != nil {
			return nil, err
		}
		return func() {
			if len(es) == 0 {
				a.info(tr("Branch tree"), tr("The repository has no commits yet."))
				return
			}
			a.showTree(st.Root, es)
		}, nil
	})
}

func (a *App) showTree(root string, es []gitstat.GraphEntry) *historyView {
	v := &historyView{a: a, root: root, path: root, name: tr("all branches"), isDir: true}
	width := 1
	for i := range es {
		v.log = append(v.log, es[i].LogEntry)
		width = max(width, es[i].Width)
	}
	width = min(width, 24) // a very wide tree is cut, not the text
	f := newDocFrame(a)
	f.owner = v
	v.frame = f
	low := func(label string, icon fyne.Resource, fn func()) *widget.Button {
		b := widget.NewButtonWithIcon(label, icon, func() { fn(); f.Unfocus() })
		b.Importance = widget.LowImportance
		return b
	}
	header, _ := docHeader(tr("Branch tree"),
		low(tr("Commit"), theme.InfoIcon(), v.showCommit),
		low("", theme.ViewFullScreenIcon(), func() { f.toggleMaximize() }),
		low("", theme.CancelIcon(), f.Close))
	v.list = newDocList(v.frame, func() int { return len(es) },
		func() fyne.CanvasObject {
			cell := newTreeCell(width)
			hash := widget.NewLabel("0000000")
			hash.TextStyle.Monospace = true
			date := widget.NewLabel("2006-01-02 15:04")
			author := widget.NewLabel("")
			author.Truncation = fyne.TextTruncateEllipsis
			refs := widget.NewLabel("")
			refs.TextStyle.Bold = true
			refs.Importance = widget.HighImportance
			subj := widget.NewLabel("")
			subj.Truncation = fyne.TextTruncateEllipsis
			left := container.NewHBox(cell, hash, date, container.NewGridWrap(fyne.NewSize(130, author.MinSize().Height), author), refs)
			return container.NewBorder(nil, nil, left, nil, subj)
		},
		func(i widget.ListItemID, o fyne.CanvasObject) {
			e := &es[i]
			b := o.(*fyne.Container)
			subj := b.Objects[0].(*widget.Label)
			left := b.Objects[1].(*fyne.Container)
			left.Objects[0].(*treeCell).set(e)
			left.Objects[1].(*widget.Label).SetText(e.Short)
			left.Objects[2].(*widget.Label).SetText(e.Date.Format("2006-01-02 15:04"))
			left.Objects[3].(*fyne.Container).Objects[0].(*widget.Label).SetText(e.Author)
			refs := left.Objects[4].(*widget.Label)
			if len(e.Refs) > 0 {
				refs.SetText("[" + strings.Join(e.Refs, ", ") + "]")
				refs.Show()
			} else {
				refs.SetText("")
				refs.Hide()
			}
			subj.SetText(e.Subject)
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
	if len(es) == historyMax {
		a.setStatusNote(fmt.Sprintf(tr("Branch tree: the last %d commits"), historyMax))
	}
	return v
}

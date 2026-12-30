package ui

import (
	"context"
	"errors"
	"fmt"
	"image/color"
	"time"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/canvas"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"

	"twinfm/internal/ops"
	"twinfm/internal/vfs"
)

// showSync opens the "Synchronize directories" window for the two panels.
func (a *App) showSync() {
	lt, rt := a.panels[0].tab(), a.panels[1].tab()
	lf, lroot, rf, rroot := lt.fs, lt.path, rt.fs, rt.path
	w := newDocFrame(a)
	w.title = tr("Synchronize directories")

	mode := widget.NewSelect([]string{
		tr("Left → Right (copy new and changed)"),
		tr("Right → Left (copy new and changed)"),
		tr("Both ways (newer wins)"),
		tr("Mirror Left → Right (delete extras on the right!)"),
	}, nil)
	mode.SetSelectedIndex(0)
	byContent := widget.NewCheck(tr("Compare contents (slow)"), nil)
	subdirs := widget.NewCheck(tr("Subfolders"), nil)
	subdirs.SetChecked(true)
	showEqual := widget.NewCheck(tr("Show equal"), nil)
	mask := newDlgEntry()
	mask.onEsc = w.Close
	mask.SetText("*")
	status := widget.NewLabel(tr("Press Compare."))
	status.Truncation = fyne.TextTruncateEllipsis

	var items []ops.SyncItem
	list := widget.NewList(func() int { return len(items) },
		func() fyne.CanvasObject {
			act := canvas.NewText("", color.White)
			act.TextStyle.Bold = true
			act.TextStyle.Monospace = true
			left := widget.NewLabel("")
			left.Truncation = fyne.TextTruncateEllipsis
			right := widget.NewLabel("")
			right.Truncation = fyne.TextTruncateEllipsis
			return container.NewGridWithColumns(3, left, container.NewCenter(act), right)
		},
		func(i widget.ListItemID, o fyne.CanvasObject) {
			it := items[i]
			g := o.(*fyne.Container)
			left, right := g.Objects[0].(*widget.Label), g.Objects[2].(*widget.Label)
			act := g.Objects[1].(*fyne.Container).Objects[0].(*canvas.Text)
			desc := func(e *ops.SyncItem, left bool) string {
				en := e.Right
				if left {
					en = e.Left
				}
				if en == nil {
					return ""
				}
				name := e.Rel
				if e.IsDir {
					name += "/"
					return name
				}
				return fmt.Sprintf(tr("%s   %s  %s"), name, humanSize(en.Size), en.ModTime.Format("01-02 15:04"))
			}
			left.SetText(desc(&it, true))
			right.SetText(desc(&it, false))
			act.Text = it.Action.Symbol()
			switch it.Action {
			case ops.ActCopyRight, ops.ActCopyLeft:
				act.Color = colNewer
			case ops.ActDeleteLeft, ops.ActDeleteRight:
				act.Color = color.NRGBA{R: 0xff, G: 0x55, B: 0x55, A: 0xff}
			default:
				act.Color = colOlder
			}
			act.Refresh()
		})
	// click cycles the action of an item
	list.OnSelected = func(i widget.ListItemID) {
		items[i].Action = ops.NextAction(items[i])
		list.RefreshItem(i)
		list.Unselect(i)
	}

	summary := func() string {
		var cr, cl, del int
		var bytes int64
		for _, it := range items {
			switch it.Action {
			case ops.ActCopyRight:
				cr++
				bytes += sizeOfEntry(it.Left)
			case ops.ActCopyLeft:
				cl++
				bytes += sizeOfEntry(it.Right)
			case ops.ActDeleteLeft, ops.ActDeleteRight:
				del++
			}
		}
		return fmt.Sprintf(tr("%d differences:  → %d   ← %d   delete %d   (%s to copy). Click a row to change its action."),
			len(items), cr, cl, del, humanSize(bytes))
	}

	var cancel context.CancelFunc
	compareBtn := widget.NewButton(tr("Compare"), nil)
	compareBtn.Importance = widget.HighImportance
	syncBtn := widget.NewButton(tr("Synchronize"), nil)
	syncBtn.Disable()
	compare := func() {
		if cancel != nil {
			cancel()
		}
		var ctx context.Context
		ctx, cancel = context.WithCancel(context.Background())
		opts := ops.SyncOptions{Mode: ops.SyncMode(mode.SelectedIndex()), ByContent: byContent.Checked,
			Mask: mask.Text, Subdirs: subdirs.Checked, ShowEqual: showEqual.Checked}
		status.SetText(tr("Comparing…"))
		syncBtn.Disable()
		pr := &ops.Progress{}
		done := make(chan struct{})
		go func() { // live counter
			t := 0
			for {
				select {
				case <-done:
					return
				default:
				}
				if t%5 == 0 {
					n, cur := pr.DoneFiles.Load(), pr.Current()
					uiDo(func() {
						if ctx.Err() == nil {
							status.SetText(fmt.Sprintf(tr("Comparing… %d entries   %s"), n, cur))
						}
					})
				}
				t++
				select {
				case <-done:
					return
				case <-ctx.Done():
					return
				case <-time.After(40 * time.Millisecond):
				}
			}
		}()
		go func() {
			res, err := ops.SyncCompare(ctx, lf, lroot, rf, rroot, opts, pr)
			close(done)
			uiDo(func() {
				if ctx.Err() != nil {
					return // the window was closed meanwhile
				}
				if errors.Is(err, ops.ErrSyncNested) {
					status.SetText(tr("One folder is inside the other: a mirror would delete the inner one, its own source. Synchronize folders that sit side by side."))
					return
				}
				if err != nil {
					status.SetText(tr("Error: ") + err.Error())
					return
				}
				items = res
				list.Refresh()
				status.SetText(summary())
				if len(items) > 0 {
					syncBtn.Enable()
				}
			})
		}()
	}
	compareBtn.OnTapped = compare
	syncBtn.OnTapped = func() {
		var del int
		for _, it := range items {
			if it.Action == ops.ActDeleteLeft || it.Action == ops.ActDeleteRight {
				del++
			}
		}
		run := func() {
			chosen := append([]ops.SyncItem(nil), items...)
			a.runJob(tr("Synchronizing"), func(ctx context.Context, pr *ops.Progress) error {
				return ops.SyncRun(ctx, lf, lroot, rf, rroot, chosen, pr)
			}, func(err error) {
				a.refreshBoth()
				if err == nil {
					compare() // show what is left (normally nothing)
				}
			})
		}
		if del > 0 {
			confirm(a.win, tr("Synchronize"), fmt.Sprintf(tr("%d item(s) will be DELETED. Continue?"), del), tr("Delete and sync"), func(ok bool) {
				if ok {
					run()
				}
			})
			return
		}
		run()
	}

	setAll := func(act func(ops.SyncItem) ops.SyncAction) {
		for i := range items {
			items[i].Action = act(items[i])
		}
		list.Refresh()
		status.SetText(summary())
	}
	noneBtn := widget.NewButton(tr("Skip all"), func() { setAll(func(ops.SyncItem) ops.SyncAction { return ops.ActNone }) })

	// Long paths must not widen the window: a grid makes every column as
	// wide as the widest, and the window cannot be smaller than that.
	sideLabel := func(text string) *widget.Label {
		l := widget.NewLabelWithStyle(text, fyne.TextAlignLeading, fyne.TextStyle{Bold: true})
		l.Truncation = fyne.TextTruncateEllipsis
		return l
	}
	header := container.NewGridWithColumns(3,
		sideLabel(tr("Left: ")+lt.Display()),
		widget.NewLabelWithStyle(tr("action"), fyne.TextAlignCenter, fyne.TextStyle{Bold: true}),
		sideLabel(tr("Right: ")+rt.Display()))
	opts := container.NewVBox(
		container.NewBorder(nil, nil, widget.NewLabel(tr("Mode")), nil, mode),
		container.NewHBox(subdirs, byContent, showEqual, widget.NewLabel(tr("Files:")), container.NewGridWrap(fyne.NewSize(160, mask.MinSize().Height), mask)),
		container.NewHBox(compareBtn, syncBtn, noneBtn),
		header,
	)
	closeB := widget.NewButtonWithIcon("", theme.CancelIcon(), w.Close)
	closeB.Importance = widget.LowImportance
	top, _ := docHeader(tr("Synchronize directories"), closeB)
	w.SetContent(container.NewBorder(container.NewVBox(top, opts), status, nil, nil, list))
	w.onClosed = func() {
		if cancel != nil {
			cancel()
		}
	}
	w.onKey = func(ev *fyne.KeyEvent) {
		if ev.Name == fyne.KeyEscape {
			w.Close()
		}
	}
	w.owner = list
	a.activePanel().other().openDoc(w)
	w.toggleMaximize() // left and right side by side need the width
	compare()
}

func sizeOfEntry(e *vfs.Entry) int64 {
	if e == nil || e.IsDir {
		return 0
	}
	return e.Size
}

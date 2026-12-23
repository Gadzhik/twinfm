package ui

import (
	"fmt"
	"image/color"
	"net/url"
	"strings"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/canvas"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"

	"twinfm/internal/ops"
	"twinfm/internal/vfs"
)

// Drag and drop: files are dragged from a panel onto the other panel or a
// folder row; files dropped from other programs land in the panel or folder
// under the mouse. On release a menu asks copy / move / queue (Shift moves
// and Ctrl copies at once).

type dragState struct {
	from   *Panel
	fs     vfs.FS
	items  []ops.Item
	ghost  fyne.CanvasObject
	target *dropTarget
}

// dropTarget is where a drop would go.
type dropTarget struct {
	panel *Panel
	row   int // highlighted row (-1: the panel's folder)
	fs    vfs.FS
	dir   string
	label string
}

func dropColor() color.Color {
	c := theme.Color(theme.ColorNameSuccess)
	r, g, b, _ := c.RGBA()
	return color.NRGBA{R: uint8(r >> 8), G: uint8(g >> 8), B: uint8(b >> 8), A: 0x60}
}

// ---- drag source: rows and tiles

func (r *fileRow) Dragged(ev *fyne.DragEvent)   { r.fl.panel.app.dragMove(r.fl.panel, r.index, ev) }
func (r *fileRow) DragEnd()                     { r.fl.panel.app.dragEnd() }
func (t *thumbTile) Dragged(ev *fyne.DragEvent) { t.fl.panel.app.dragMove(t.fl.panel, t.index, ev) }
func (t *thumbTile) DragEnd()                   { t.fl.panel.app.dragEnd() }

func (a *App) dragMove(p *Panel, index int, ev *fyne.DragEvent) {
	if a.drag == nil {
		if !a.dragStart(p, index) {
			return
		}
	}
	pos := ev.AbsolutePosition
	a.drag.ghost.Move(pos.Add(fyne.NewPos(14, 10)))
	a.setDropTarget(a.targetAt(pos, a.drag))
}

func (a *App) dragStart(p *Panel, index int) bool {
	t := p.tab()
	if t == nil || index < 0 || index >= len(t.items) || t.items[index].Name == ".." {
		return false
	}
	p.focus()
	var items []ops.Item
	if t.sel[t.items[index].Name] {
		items = p.selectedItems() // dragging the selection
	} else {
		p.setCursor(index)
		e := t.items[index]
		items = []ops.Item{{Path: t.fs.Join(t.path, e.Name), Entry: e}}
		items[0].Entry.Name = flatBase(e.Name) // the flat view: without its folders
	}
	what := items[0].Entry.Name
	if len(items) > 1 {
		what = fmt.Sprintf(tr("%d items"), len(items))
	}
	icon := widget.NewIcon(theme.FileIcon())
	if len(items) == 1 && items[0].Entry.IsDir {
		icon.SetResource(theme.FolderIcon())
	} else if len(items) > 1 {
		icon.SetResource(theme.ContentCopyIcon())
	}
	lbl := widget.NewLabel(what)
	lbl.TextStyle.Bold = true
	bg := canvas.NewRectangle(theme.Color(theme.ColorNameOverlayBackground))
	bg.CornerRadius = 6
	bg.StrokeColor = theme.Color(theme.ColorNamePrimary)
	bg.StrokeWidth = 1
	ghost := container.NewStack(bg, container.NewHBox(icon, lbl))
	ghost.Resize(ghost.MinSize())
	a.drag = &dragState{from: p, fs: t.fs, items: items, ghost: ghost}
	a.dragLayer.Objects = []fyne.CanvasObject{ghost}
	a.dragLayer.Refresh()
	return true
}

// targetAt finds the panel and row under an absolute position.
func (a *App) targetAt(pos fyne.Position, d *dragState) *dropTarget {
	drv := fyne.CurrentApp().Driver()
	for _, p := range a.panels {
		if p == nil || p.doc != nil || a.qvTarget == p || !p.root.Visible() {
			continue
		}
		o := drv.AbsolutePositionForObject(p.root)
		sz := p.root.Size()
		if pos.X < o.X || pos.Y < o.Y || pos.X >= o.X+sz.Width || pos.Y >= o.Y+sz.Height {
			continue
		}
		t := p.tab()
		if t == nil {
			return nil
		}
		tg := &dropTarget{panel: p, row: -1, fs: t.fs, dir: t.path, label: t.Display()}
		// While the folder (re)loads, the rows are stale: the drop still goes
		// into the folder itself (t.fs and t.path are already current), but
		// not into a subfolder row.
		if i := p.list.indexAt(pos); !t.loading && i >= 0 && i < len(t.items) {
			e := t.items[i]
			switch {
			case e.Name == "..":
			case e.IsDir:
				tg.row = i
				tg.dir = t.fs.Join(t.path, e.Name)
				tg.label = e.Name
			}
		}
		if d != nil && t.fs.ID() == d.fs.ID() {
			// nothing to do in the same folder; a folder cannot go into itself
			if tg.row < 0 && vfs.SamePath(t.fs, tg.dir, d.from.tab().path) {
				return nil
			}
			for _, it := range d.items {
				if vfs.SamePath(t.fs, tg.dir, it.Path) || vfs.Below(t.fs, tg.dir, it.Path) {
					return nil
				}
			}
		}
		if t.fs.ReadOnly() {
			return nil
		}
		return tg
	}
	return nil
}

// indexAt returns the row/tile under an absolute position, or -1.
func (fl *FileList) indexAt(pos fyne.Position) int {
	drv := fyne.CurrentApp().Driver()
	hit := func(o fyne.CanvasObject) bool {
		if !o.Visible() {
			return false
		}
		p := drv.AbsolutePositionForObject(o)
		s := o.Size()
		return pos.X >= p.X && pos.Y >= p.Y && pos.X < p.X+s.Width && pos.Y < p.Y+s.Height
	}
	if fl.thumbMode() {
		for _, t := range fl.tiles {
			if t.index >= 0 && hit(t) {
				return t.index
			}
		}
		return -1
	}
	for _, r := range fl.rows {
		if r.index >= 0 && hit(r) {
			return r.index
		}
	}
	return -1
}

func (a *App) setDropTarget(tg *dropTarget) {
	d := a.drag
	old := d.target
	if old != nil && tg != nil && old.panel == tg.panel && old.row == tg.row {
		return
	}
	a.markDrop(old, false)
	a.markDrop(tg, true)
	d.target = tg
}

// markDrop highlights (or clears) a drop target: the row, or the panel border.
func (a *App) markDrop(tg *dropTarget, on bool) {
	if tg == nil {
		return
	}
	fl := tg.panel.list
	if tg.row >= 0 {
		if on {
			fl.dropIndex = tg.row
		} else {
			fl.dropIndex = -1
		}
		fl.refreshItem(tg.row)
		return
	}
	if on {
		fl.border.StrokeColor = theme.Color(theme.ColorNameSuccess)
	} else {
		fl.border.StrokeColor = color.Transparent
	}
	fl.border.Refresh()
}

func (a *App) dragEnd() {
	d := a.drag
	if d == nil {
		return
	}
	a.drag = nil
	a.dragLayer.Objects = nil
	a.dragLayer.Refresh()
	tg := d.target
	a.markDrop(tg, false)
	if tg == nil {
		return
	}
	pos := d.ghost.Position()
	a.askDrop(d.fs, d.items, tg, pos, currentModifiers())
}

// askDrop copies or moves items to the target: Shift moves, Ctrl copies,
// otherwise a menu asks.
func (a *App) askDrop(src vfs.FS, items []ops.Item, tg *dropTarget, pos fyne.Position, mods fyne.KeyModifier) {
	after := func() { a.refreshBoth() }
	run := func(move, queue bool) {
		a.doCopy(src, items, tg.fs, tg.dir, "", move, queue, after)
	}
	switch {
	case mods&fyne.KeyModifierShift != 0:
		run(true, false)
		return
	case mods&fyne.KeyModifierControl != 0:
		run(false, false)
		return
	}
	what := items[0].Entry.Name
	if len(items) > 1 {
		what = fmt.Sprintf(tr("%d items"), len(items))
	}
	title := fyne.NewMenuItem(shortenLeft(what, 40)+" → "+shortenLeft(tg.label, 50), nil)
	title.Disabled = true
	menu := fyne.NewMenu("",
		title,
		fyne.NewMenuItemSeparator(),
		fyne.NewMenuItem(tr("Copy here"), func() { run(false, false) }),
		fyne.NewMenuItem(tr("Move here"), func() { run(true, false) }),
		fyne.NewMenuItem(tr("Copy in the queue"), func() { run(false, true) }),
		fyne.NewMenuItem(tr("Move in the queue"), func() { run(true, true) }),
		fyne.NewMenuItemSeparator(),
		fyne.NewMenuItem(tr("Cancel"), a.focusActive),
	)
	a.dropMenu = menu
	widget.ShowPopUpMenuAtPosition(menu, a.win.Canvas(), pos)
}

// ---- files dropped from other programs

func (a *App) dropFromOutside(pos fyne.Position, uris []fyne.URI) {
	var items []ops.Item
	var skipped []string
	for _, u := range uris {
		if u.Scheme() != "file" {
			skipped = append(skipped, u.String())
			continue
		}
		path := u.Path()
		if p, err := url.PathUnescape(path); err == nil {
			path = p
		}
		vp := vfs.FromOS(path)
		e, err := a.local.Stat(vp)
		if err != nil {
			skipped = append(skipped, path)
			continue
		}
		items = append(items, ops.Item{Path: vp, Entry: e})
	}
	if len(skipped) > 0 && len(items) == 0 {
		a.showError(fmt.Errorf(tr("only local files can be dropped here: %s"), strings.Join(skipped, ", ")))
		return
	}
	if len(items) == 0 {
		return
	}
	tg := a.targetAt(pos, &dragState{from: a.activePanel(), fs: vfs.FS(a.local), items: items})
	if tg == nil {
		tg = a.targetAt(pos, nil) // e.g. dropped into the folder they come from
		if tg == nil {
			return
		}
		if tg.fs.ID() == a.local.ID() && tg.row < 0 {
			same := true
			for _, it := range items {
				if a.local.Parent(it.Path) != tg.dir {
					same = false
				}
			}
			if same {
				return
			}
		}
	}
	tg.panel.focus()
	a.askDrop(a.local, items, tg, pos, currentModifiers())
}

// shortenLeft keeps the last max characters of s, so a long path keeps the
// folder names nearest to the target (a popup menu does not truncate).
func shortenLeft(s string, max int) string {
	r := []rune(s)
	if len(r) <= max {
		return s
	}
	return "…" + string(r[len(r)-max+1:])
}

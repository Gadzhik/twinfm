package ui

import (
	"fmt"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"

	"twinfm/internal/tasks"
	"twinfm/internal/vfs"
)

// The palette (Ctrl+P) jumps to folders you use (ranked by frecency, typed
// zoxide style: "proj aur"), bookmarks, open tabs and typed paths; with ">"
// (Ctrl+Shift+P) it runs any command by name.

type palItem struct {
	icon     fyne.Resource
	title    string
	detail   string // path, keys…
	score    int
	run      func(other bool) // other: Ctrl+Enter, in the other panel
	isFolder bool
}

type palette struct {
	a     *App
	pop   *widget.PopUp
	entry *dlgEntry
	list  *widget.List
	hint  *widget.Label
	items []palItem
	sel   int

	tasks    []tasks.Task // found for tasksDir
	tasksDir string
}

const palMax = 60

func (a *App) showPalette()  { a.openPalette("") }
func (a *App) showCommands() { a.openPalette(">") }

func (a *App) openPalette(prefix string) {
	if a.pal != nil {
		a.pal.close()
	}
	pl := &palette{a: a}
	a.pal = pl
	pl.entry = newDlgEntry()
	pl.entry.SetPlaceHolder(tr("Folder, bookmark, tab or path…   > for commands   ! for project tasks"))
	pl.entry.onEsc = pl.close
	pl.entry.onEnter = func() { pl.runSel(currentModifiers()&fyne.KeyModifierControl != 0) }
	pl.entry.ctrlEnter = func() { pl.runSel(true) } // Ctrl+Enter comes as a shortcut
	pl.entry.keys = map[fyne.KeyName]func(){
		fyne.KeyUp:       func() { pl.move(-1) },
		fyne.KeyDown:     func() { pl.move(1) },
		fyne.KeyPageUp:   func() { pl.move(-10) },
		fyne.KeyPageDown: func() { pl.move(10) },
	}
	pl.entry.OnChanged = func(string) { pl.refresh() }
	pl.list = widget.NewList(
		func() int { return len(pl.items) },
		func() fyne.CanvasObject { return newPalRow(pl) },
		func(i widget.ListItemID, o fyne.CanvasObject) { o.(*palRow).set(i, pl.items[i]) },
	)
	pl.list.OnSelected = func(i widget.ListItemID) { pl.sel = i }
	pl.hint = widget.NewLabel("")
	pl.hint.Importance = widget.LowImportance
	pl.hint.Truncation = fyne.TextTruncateEllipsis
	content := container.NewBorder(pl.entry, pl.hint, nil, nil, pl.list)
	pl.pop = widget.NewPopUp(content, a.win.Canvas())
	cs := a.win.Canvas().Size()
	w := min(float32(720), cs.Width-40)
	h := min(float32(480), cs.Height-120)
	pl.pop.Resize(fyne.NewSize(w, h))
	pl.pop.ShowAtPosition(fyne.NewPos((cs.Width-w)/2, 56))
	pl.entry.SetText(prefix)
	pl.entry.CursorColumn = len([]rune(prefix))
	pl.refresh()
	a.win.Canvas().Focus(pl.entry)
}

func (pl *palette) close() {
	if pl.a.pal == pl {
		pl.a.pal = nil
	}
	pl.pop.Hide()
	pl.a.focusActive()
}

func (pl *palette) move(d int) {
	if len(pl.items) == 0 {
		return
	}
	pl.sel = max(0, min(len(pl.items)-1, pl.sel+d))
	pl.list.Select(pl.sel)
	pl.list.ScrollTo(pl.sel)
}

func (pl *palette) runSel(other bool) {
	if pl.sel < 0 || pl.sel >= len(pl.items) {
		return
	}
	it := pl.items[pl.sel]
	if it.run == nil {
		return
	}
	pl.close()
	it.run(other)
}

func (pl *palette) refresh() {
	q := pl.entry.Text
	if strings.HasPrefix(q, "!") {
		pl.items = pl.a.taskItems(strings.TrimSpace(q[1:]))
		pl.hint.SetText(tr("Enter: run, output in the other panel   Ctrl+Enter: run in the terminal   ↑/↓: choose   Esc: close"))
	} else if strings.HasPrefix(q, ">") {
		pl.items = pl.a.commandItems(strings.TrimSpace(q[1:]))
		pl.hint.SetText(tr("Enter: run   ↑/↓: choose   Esc: close   (delete > for folders)"))
	} else {
		pl.items = pl.a.placeItems(strings.TrimSpace(q))
		pl.hint.SetText(tr("Enter: open   Ctrl+Enter: open in the other panel   ↑/↓: choose   > : commands   Esc: close"))
	}
	if len(pl.items) == 0 && q != "" && q != ">" && q != "!" {
		pl.items = []palItem{{icon: theme.InfoIcon(), title: tr("No matches"), detail: tr("type a path, or > for commands")}}
	}
	pl.sel = 0
	pl.list.Refresh()
	if len(pl.items) > 0 {
		pl.list.Select(0)
		pl.list.ScrollToTop()
	} else {
		pl.list.UnselectAll()
	}
}

// ---- sources

func sortItems(items []palItem) []palItem {
	sort.SliceStable(items, func(i, j int) bool { return items[i].score > items[j].score })
	if len(items) > palMax {
		items = items[:palMax]
	}
	return items
}

// commandItems lists every action, user command and plugin command.
func (a *App) commandItems(q string) []palItem {
	var items []palItem
	add := func(id, group, title string) {
		label := title
		if group != "" {
			label = group + ": " + title
		}
		s := fuzzyScore(q, label)
		if s < 0 {
			return
		}
		items = append(items, palItem{icon: theme.MenuIcon(), title: label, detail: strings.Join(a.keysFor(id), "  "), score: s,
			run: func(bool) { a.runAction(id) }})
	}
	for _, act := range a.hotkeyActions() {
		if act.ID == "palette" || act.ID == "commands" {
			continue
		}
		add(act.ID, trGroup(act.Group), act.Title)
	}
	for _, uc := range a.cfg.UserCommands {
		add("user:"+uc.Name, tr("User command"), uc.Name)
	}
	if q == "" {
		return items // menu order
	}
	return sortItems(items)
}

// placeItems lists folders (frecency), bookmarks, tabs and a typed path.
func (a *App) placeItems(q string) []palItem {
	var items []palItem
	now := time.Now()
	open := func(dir string) func(bool) {
		return func(other bool) {
			p := a.activePanel()
			if other {
				p = p.other()
			}
			if e, err := a.local.Stat(dir); err != nil || !e.IsDir {
				a.dirs.Forget(dir)
				a.showError(fmt.Errorf(tr("%s: no longer exists"), dir))
				return
			}
			p.navigate(a.local, dir, nil, "")
			p.focus()
		}
	}
	// a path or address typed in full
	if looksLikePath(q) {
		items = append(items, palItem{icon: theme.NavigateNextIcon(), title: tr("Go to ") + q, score: 1 << 20,
			run: func(other bool) {
				p := a.activePanel()
				if other {
					p = p.other()
				}
				a.navigateAddress(p, q)
			}})
	}
	home := vfs.HomeDir()
	seen := map[string]bool{}
	ranked := a.dirs.Ranked(now)
	for i, d := range ranked {
		if q == "" && i >= 15 {
			break
		}
		s := dirScore(q, d, a.dirs.Frecency(d, now))
		if s < 0 {
			continue
		}
		seen[d] = true
		items = append(items, palItem{icon: theme.FolderIcon(), title: vfs.Base(d), detail: shortHome(d, home), score: s, run: open(d), isFolder: true})
	}
	for _, b := range a.cfg.Bookmarks {
		b := b
		where := b.Path
		if b.Conn != "" {
			where = b.Conn + ":" + b.Path
		} else {
			where = shortHome(b.Path, home)
		}
		s := fuzzyScore(q, b.Name+" "+where)
		if s < 0 || (b.Conn == "" && seen[b.Path] && q != "") {
			continue
		}
		items = append(items, palItem{icon: theme.ContentAddIcon(), title: "★ " + b.Name, detail: where, score: s + 200,
			run: func(other bool) {
				p := a.activePanel()
				if other {
					p = p.other()
				}
				a.gotoBookmark(p, b.Path, b.Conn)
			}})
	}
	for _, p := range a.panels {
		for i, t := range p.tabs {
			p, i, t := p, i, t
			side := "left panel"
			if p.side == 1 {
				side = "right panel"
			}
			label := t.Display()
			s := fuzzyScore(q, vfs.Base(t.path)+" "+label)
			if s < 0 {
				continue
			}
			items = append(items, palItem{icon: theme.ViewRestoreIcon(), title: tr("Tab: ") + vfs.Base(t.path), detail: side + " · " + shortHome(label, home), score: s + 100,
				run: func(bool) { p.switchTab(i); p.focus() }})
		}
	}
	if q == "" {
		return items // recent folders, bookmarks, tabs
	}
	return sortItems(items)
}

func looksLikePath(q string) bool {
	return strings.HasPrefix(q, "/") || strings.HasPrefix(q, "~") || strings.HasPrefix(q, `\\`) ||
		strings.Contains(q, "://") || (len(q) >= 2 && q[1] == ':' && filepath.VolumeName(q) != "")
}

func shortHome(p, home string) string {
	if home != "" && home != "/" && (p == home || strings.HasPrefix(p, home+"/")) {
		return "~" + p[len(home):]
	}
	return p
}

// ---- rows

type palRow struct {
	widget.BaseWidget
	pl     *palette
	index  int
	icon   *widget.Icon
	title  *widget.Label
	detail *widget.Label
}

func newPalRow(pl *palette) *palRow {
	r := &palRow{pl: pl, icon: widget.NewIcon(nil), title: widget.NewLabel(""), detail: widget.NewLabel("")}
	r.title.Truncation = fyne.TextTruncateEllipsis
	r.detail.Truncation = fyne.TextTruncateEllipsis
	r.ExtendBaseWidget(r)
	return r
}

func (r *palRow) CreateRenderer() fyne.WidgetRenderer {
	return widget.NewSimpleRenderer(container.NewBorder(nil, nil, r.icon, nil,
		container.NewGridWithColumns(2, r.title, r.detail)))
}

func (r *palRow) set(i int, it palItem) {
	r.index = i
	r.icon.SetResource(it.icon)
	r.title.SetText(it.title)
	r.detail.SetText(it.detail)
}

func (r *palRow) Tapped(*fyne.PointEvent) {
	r.pl.sel = r.index
	r.pl.runSel(currentModifiers()&fyne.KeyModifierControl != 0)
}

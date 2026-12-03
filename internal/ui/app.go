// Package ui implements the TwinFM graphical interface.
package ui

import (
	"image/color"
	"strings"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/app"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/dialog"
	"fyne.io/fyne/v2/driver/desktop"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"

	"twinfm/internal/config"
	"twinfm/internal/platform"
	"twinfm/internal/vfs"
)

// App is the main application.
type App struct {
	fa       fyne.App
	win      fyne.Window
	cfg      *config.Config
	local    *vfs.Local
	panels   [2]*Panel
	active   int
	split    *container.Split
	conns    map[string]vfs.FS // open remote connections by ID
	clip     clipboard
	cmdLine  *widget.Entry
	term     *termPane
	vsplit   *container.Split
	center   *fyne.Container
	qvTarget *Panel // panel showing the quick view, nil when off
}

type clipboard struct {
	fs    vfs.FS
	items []string // full paths
	cut   bool
}

// forcedTheme wraps the default theme forcing a variant.
type forcedTheme struct {
	fyne.Theme
	variant fyne.ThemeVariant
}

func (f forcedTheme) Color(n fyne.ThemeColorName, _ fyne.ThemeVariant) color.Color {
	return f.Theme.Color(n, f.variant)
}

// Run starts the application.
func Run() {
	a := newApp(app.NewWithID("io.twinfm.app"), config.Load())
	a.win.Show()
	a.panels[0].focus()
	a.fa.Run()
}

// newApp builds the window and all widgets without showing it.
func newApp(fa fyne.App, cfg *config.Config) *App {
	a := &App{
		fa:    fa,
		cfg:   cfg,
		local: vfs.NewLocal(),
		conns: map[string]vfs.FS{},
	}
	a.applyTheme()
	useSystemIcons = !a.cfg.ClassicIcons
	platform.WarmIcons(func() {
		fyne.Do(func() {
			for _, p := range a.panels {
				if p != nil {
					p.list.refreshItems()
				}
			}
		})
	})
	a.win = a.fa.NewWindow("TwinFM")
	a.win.Resize(fyne.NewSize(a.cfg.WindowW, a.cfg.WindowH))
	a.panels[0] = newPanel(a, 0)
	a.panels[1] = newPanel(a, 1)
	a.restoreTabs(a.panels[0], a.cfg.Left)
	a.restoreTabs(a.panels[1], a.cfg.Right)

	a.split = container.NewHSplit(a.panels[0].root, a.panels[1].root)
	a.split.Offset = a.cfg.Split
	if a.split.Offset <= 0.05 || a.split.Offset >= 0.95 {
		a.split.Offset = 0.5
	}

	a.cmdLine = widget.NewEntry()
	a.cmdLine.SetPlaceHolder("Command line — runs in the current local directory (Enter)")
	a.cmdLine.OnSubmitted = a.runCommandLine

	a.term = a.newTermPane()
	a.center = container.NewStack(a.split)
	content := container.NewBorder(a.buildToolbar(), container.NewVBox(a.cmdLine, a.buildFKeyBar()), nil, nil, a.center)
	a.win.SetContent(content)
	a.win.SetMainMenu(a.buildMenu())
	a.registerCanvasShortcuts()
	a.win.SetCloseIntercept(func() { a.quit() })
	a.win.Canvas().SetOnTypedKey(func(ev *fyne.KeyEvent) {
		a.handleKey(a.activePanel(), ev.Name, currentModifiers())
	})
	a.setActive(a.panels[0])
	return a
}

func (a *App) restoreTabs(p *Panel, st config.PanelState) {
	for _, ts := range st.Tabs {
		if ts.Path == "" {
			continue
		}
		if _, err := a.local.Stat(ts.Path); err != nil {
			continue
		}
		t := p.newTabAt(a.local, ts.Path, nil)
		t.sortMode, t.sortDesc = vfs.SortMode(st.SortMode), st.SortDesc
		p.docTabs.Append(t.item)
	}
	if len(p.tabs) == 0 {
		t := p.newTabAt(a.local, vfs.HomeDir(), nil)
		p.docTabs.Append(t.item)
	}
	idx := st.Active
	if idx < 0 || idx >= len(p.tabs) {
		idx = 0
	}
	p.switchTab(idx)
}

func (a *App) saveState() {
	for i, p := range a.panels {
		ps := config.PanelState{Active: p.active}
		for _, t := range p.tabs {
			// remote/archive tabs restore as their local origin, if any
			path := t.path
			if t.fs.Scheme() != "local" {
				path = ""
				for _, fr := range t.stack {
					if fr.fs.Scheme() == "local" {
						path = fr.dir
						break
					}
				}
			}
			if path != "" {
				ps.Tabs = append(ps.Tabs, config.TabState{Path: path})
			}
		}
		if t := p.tab(); t != nil {
			ps.SortMode, ps.SortDesc = int(t.sortMode), t.sortDesc
		}
		if i == 0 {
			a.cfg.Left = ps
		} else {
			a.cfg.Right = ps
		}
	}
	sz := a.win.Canvas().Size()
	a.cfg.WindowW, a.cfg.WindowH = sz.Width, sz.Height
	a.cfg.Split = a.split.Offset
	if a.term.shown && a.vsplit != nil {
		a.cfg.TermSplit = a.vsplit.Offset
	}
	_ = a.cfg.Save()
}

func (a *App) quit() {
	a.saveState()
	a.term.close()
	for _, c := range a.conns {
		c.Close()
	}
	a.fa.Quit()
}

func (a *App) applyTheme() {
	switch a.cfg.Theme {
	case "dark":
		a.fa.Settings().SetTheme(forcedTheme{theme.DefaultTheme(), theme.VariantDark})
	case "light":
		a.fa.Settings().SetTheme(forcedTheme{theme.DefaultTheme(), theme.VariantLight})
	default:
		a.fa.Settings().SetTheme(theme.DefaultTheme())
	}
}

func (a *App) toggleTheme() {
	if a.cfg.Theme == "light" {
		a.cfg.Theme = "dark"
	} else {
		a.cfg.Theme = "light"
	}
	a.applyTheme()
	for _, p := range a.panels {
		p.activeBar.FillColor = theme.Color(theme.ColorNamePrimary)
		p.list.refreshAll()
	}
}

func (a *App) toggleIcons() {
	a.cfg.ClassicIcons = !a.cfg.ClassicIcons
	useSystemIcons = !a.cfg.ClassicIcons
	for _, p := range a.panels {
		p.list.refreshItems()
	}
}

func (a *App) activePanel() *Panel { return a.panels[a.active] }

func (a *App) setActive(p *Panel) {
	if p == nil {
		return
	}
	if p == a.qvTarget { // focusing the preview side turns quick view off
		a.closeQuickView()
	}
	prev := a.active
	a.active = p.side
	for _, q := range a.panels {
		if q == nil {
			continue
		}
		if q.side == a.active {
			q.activeBar.FillColor = theme.Color(theme.ColorNamePrimary)
		} else {
			q.activeBar.FillColor = color.Transparent
		}
		q.activeBar.Refresh()
	}
	if prev != a.active && a.panels[prev] != nil {
		a.panels[prev].list.refreshItems()
		p.list.refreshItems()
	}
}

func (a *App) focusActive() { a.activePanel().focus() }

func (a *App) showError(err error) {
	if err == nil {
		return
	}
	d := dialog.NewError(err, a.win)
	d.SetOnClosed(a.focusActive)
	d.Show()
}

func (a *App) info(title, msg string) {
	d := dialog.NewInformation(title, msg, a.win)
	d.SetOnClosed(a.focusActive)
	d.Show()
}

// ---------------------------------------------------------------- toolbar & menus

func (a *App) buildToolbar() fyne.CanvasObject {
	tb := widget.NewToolbar(
		widget.NewToolbarAction(theme.NavigateBackIcon(), func() { a.activePanel().back(); a.focusActive() }),
		widget.NewToolbarAction(theme.NavigateNextIcon(), func() { a.activePanel().forward(); a.focusActive() }),
		widget.NewToolbarAction(theme.MoveUpIcon(), func() { a.activePanel().goUp(); a.focusActive() }),
		widget.NewToolbarAction(theme.ViewRefreshIcon(), func() { a.refreshBoth(); a.focusActive() }),
		widget.NewToolbarSeparator(),
		widget.NewToolbarAction(theme.ContentAddIcon(), func() { a.newTab() }),
		widget.NewToolbarAction(theme.SearchIcon(), func() { a.showSearch() }),
		widget.NewToolbarAction(theme.ComputerIcon(), func() { a.showConnect(vfs.ConnParams{Proto: "sftp"}) }),
		widget.NewToolbarAction(theme.ListIcon(), func() { a.compareDirs() }),
		widget.NewToolbarAction(theme.DocumentCreateIcon(), func() { a.batchRename() }),
		widget.NewToolbarAction(theme.MediaPlayIcon(), func() { a.term.toggleVisible() }),
		widget.NewToolbarSpacer(),
		widget.NewToolbarAction(theme.VisibilityIcon(), func() { a.toggleHidden() }),
		widget.NewToolbarAction(theme.ColorPaletteIcon(), func() { a.toggleTheme() }),
		widget.NewToolbarAction(theme.HelpIcon(), func() { a.showHelp() }),
	)
	return tb
}

func (a *App) buildFKeyBar() fyne.CanvasObject {
	mk := func(label string, f func()) *widget.Button {
		b := widget.NewButton(label, func() { f() })
		return b
	}
	return container.NewGridWithColumns(9,
		mk("F2 Rename", func() { a.rename() }),
		mk("F3 View", func() { a.view() }),
		mk("F4 Edit", func() { a.edit() }),
		mk("F5 Copy", func() { a.copyOrMove(false) }),
		mk("F6 Move", func() { a.copyOrMove(true) }),
		mk("F7 MkDir", func() { a.mkdir() }),
		mk("F8 Delete", func() { a.deleteSel(false) }),
		mk("F9 Terminal", func() { a.term.toggleVisible() }),
		mk("F10 Quit", func() { a.quit() }),
	)
}

func (a *App) buildMenu() *fyne.MainMenu {
	item := fyne.NewMenuItem
	file := fyne.NewMenu("Files",
		item("Open / Enter", func() { p := a.activePanel(); p.rowActivated(p.tab().cursor) }),
		item("Open with default app", func() { a.openDefaultCurrent() }),
		item("View  (F3)", a.view),
		item("Edit  (F4)", a.edit),
		item("New file  (Shift+F4)", a.newFile),
		fyne.NewMenuItemSeparator(),
		item("Copy  (F5)", func() { a.copyOrMove(false) }),
		item("Move  (F6)", func() { a.copyOrMove(true) }),
		item("Rename  (F2)", a.rename),
		item("Batch rename  (Ctrl+M)", a.batchRename),
		item("New folder  (F7)", a.mkdir),
		item("Delete to trash  (F8 / Del)", func() { a.deleteSel(false) }),
		item("Delete permanently  (Shift+Del)", func() { a.deleteSel(true) }),
		fyne.NewMenuItemSeparator(),
		item("Pack into archive  (Alt+F5)", a.pack),
		item("Extract archive to other panel  (Alt+F9)", a.extract),
		item("Checksums MD5/SHA  (Ctrl+K)", a.checksums),
		item("Properties / permissions  (Alt+Enter)", a.properties),
		item("Copy full path(s) to clipboard  (Ctrl+Shift+C)", a.copyPaths),
		fyne.NewMenuItemSeparator(),
		item("Quit  (F10)", a.quit),
	)
	sel := fyne.NewMenu("Select",
		item("Select all  (Ctrl+A)", func() { a.activePanel().selectAll(true) }),
		item("Deselect all  (Ctrl+Shift+A)", func() { a.activePanel().selectAll(false) }),
		item("Invert selection  (*)", func() { a.activePanel().invertSel() }),
		item("Select by mask  (+)", func() { a.askMask("Select files", true) }),
		item("Deselect by mask  (-)", func() { a.askMask("Deselect files", false) }),
		item("Calculate folder sizes  (Alt+Shift+Enter)", a.calcAllSizes),
	)
	cmds := fyne.NewMenu("Commands",
		item("Search  (Alt+F7 / Ctrl+F)", a.showSearch),
		item("Compare directories  (Ctrl+F2)", a.compareDirs),
		item("Synchronize directories…  (Ctrl+Shift+S)", a.showSync),
		item("Same directory in other panel  (Ctrl+.)", a.sameDirOther),
		item("Quick view  (Ctrl+Q)", a.toggleQuickView),
		item("Swap panels  (Ctrl+U)", a.swapPanels),
		item("Embedded terminal show / hide  (F9)", func() { a.term.toggleVisible() }),
		item("External terminal here  (Shift+F9)", a.openExternalTerminal),
		item("Focus command line  (Ctrl+E)", func() { a.win.Canvas().Focus(a.cmdLine) }),
		item("Refresh  (Ctrl+R)", a.refreshBoth),
	)
	tabs := fyne.NewMenu("Tabs",
		item("New tab  (Ctrl+T)", a.newTab),
		item("Close tab  (Ctrl+W)", func() { p := a.activePanel(); p.closeTab(p.active) }),
		item("Next tab  (Ctrl+Tab)", func() { a.activePanel().nextTab(1) }),
		item("Previous tab  (Ctrl+Shift+Tab)", func() { a.activePanel().nextTab(-1) }),
		item("Open folder in new tab  (Ctrl+Up)", a.openInNewTab),
	)
	net := fyne.NewMenu("Network",
		item("Connect…  (Ctrl+N)", func() { a.showConnect(vfs.ConnParams{Proto: "sftp"}) }),
		item("Disconnect current", a.disconnectCurrent),
	)
	view := fyne.NewMenu("View",
		item("Show hidden files  (Ctrl+H)", a.toggleHidden),
		item("Toggle dark / light theme", a.toggleTheme),
		item("Thumbnails / list  (Ctrl+G)", a.toggleThumbs),
		item("Toggle system / built-in icons", a.toggleIcons),
		item("Sort by name  (Ctrl+F3)", func() { a.activePanel().setSort(vfs.SortName) }),
		item("Sort by extension  (Ctrl+F4)", func() { a.activePanel().setSort(vfs.SortExt) }),
		item("Sort by date  (Ctrl+F5)", func() { a.activePanel().setSort(vfs.SortTime) }),
		item("Sort by size  (Ctrl+F6)", func() { a.activePanel().setSort(vfs.SortSize) }),
	)
	bm := fyne.NewMenu("Bookmarks",
		item("Bookmarks / drives…  (Ctrl+D)", func() { a.showLocationMenu(a.activePanel(), nil) }),
		item("Bookmark current folder  (Ctrl+B)", a.addBookmark),
		item("Manage bookmarks…", a.manageBookmarks),
	)
	help := fyne.NewMenu("Help", item("Keyboard shortcuts  (F1)", a.showHelp))
	return fyne.NewMainMenu(file, sel, cmds, tabs, net, view, bm, help)
}

// ---------------------------------------------------------------- keyboard

func shortcutKey(s fyne.Shortcut) string {
	switch sc := s.(type) {
	case *desktop.CustomShortcut:
		return modString(sc.Modifier) + string(sc.KeyName)
	case *fyne.ShortcutCopy:
		if sc.Secondary {
			return "Ctrl+Insert"
		}
		return "Ctrl+C"
	case *fyne.ShortcutPaste:
		if sc.Secondary {
			return "Shift+Insert"
		}
		return "Ctrl+V"
	case *fyne.ShortcutCut:
		if sc.Secondary {
			return "Shift+Delete"
		}
		return "Ctrl+X"
	case *fyne.ShortcutSelectAll:
		return "Ctrl+A"
	case *fyne.ShortcutUndo:
		return "Ctrl+Z"
	case *fyne.ShortcutRedo:
		return "Ctrl+Y"
	}
	return s.ShortcutName()
}

func modString(m fyne.KeyModifier) string {
	s := ""
	if m&fyne.KeyModifierControl != 0 {
		s += "Ctrl+"
	}
	if m&fyne.KeyModifierAlt != 0 {
		s += "Alt+"
	}
	if m&fyne.KeyModifierShift != 0 {
		s += "Shift+"
	}
	if m&fyne.KeyModifierSuper != 0 {
		s += "Super+"
	}
	return s
}

// registerCanvasShortcuts makes shortcuts work when no widget is focused.
func (a *App) registerCanvasShortcuts() {
	c := a.win.Canvas()
	for _, s := range []fyne.Shortcut{&fyne.ShortcutSelectAll{}, &fyne.ShortcutCopy{}, &fyne.ShortcutPaste{}, &fyne.ShortcutCut{}} {
		c.AddShortcut(s, a.handleShortcut)
	}
	keys := []fyne.KeyName{fyne.KeyT, fyne.KeyW, fyne.KeyR, fyne.KeyH, fyne.KeyU, fyne.KeyD, fyne.KeyB,
		fyne.KeyN, fyne.KeyM, fyne.KeyK, fyne.KeyL, fyne.KeyF, fyne.KeyE, fyne.KeyQ, fyne.KeyG, fyne.KeyTab, fyne.KeyPeriod}
	for _, k := range keys {
		c.AddShortcut(&desktop.CustomShortcut{KeyName: k, Modifier: fyne.KeyModifierControl}, a.handleShortcut)
	}
	c.AddShortcut(&desktop.CustomShortcut{KeyName: fyne.KeyS, Modifier: fyne.KeyModifierControl | fyne.KeyModifierShift}, a.handleShortcut)
	for _, k := range []fyne.KeyName{fyne.KeyF5, fyne.KeyF7, fyne.KeyF9, fyne.KeyLeft, fyne.KeyRight, fyne.KeyReturn, fyne.KeyF1, fyne.KeyF2} {
		c.AddShortcut(&desktop.CustomShortcut{KeyName: k, Modifier: fyne.KeyModifierAlt}, a.handleShortcut)
	}
}

func (a *App) handleShortcut(s fyne.Shortcut) {
	p := a.activePanel()
	switch shortcutKey(s) {
	case "Ctrl+A":
		p.selectAll(true)
	case "Ctrl+Shift+A":
		p.selectAll(false)
	case "Ctrl+C", "Ctrl+Insert":
		a.clipSet(false)
	case "Ctrl+X":
		a.clipSet(true)
	case "Ctrl+V", "Shift+Insert":
		a.clipPaste()
	case "Shift+Delete":
		a.deleteSel(true)
	case "Ctrl+Shift+C":
		a.copyPaths()
	case "Ctrl+T":
		a.newTab()
	case "Ctrl+W":
		p.closeTab(p.active)
	case "Ctrl+Tab":
		p.nextTab(1)
	case "Ctrl+Shift+Tab":
		p.nextTab(-1)
	case "Ctrl+R":
		a.refreshBoth()
	case "Ctrl+H":
		a.toggleHidden()
	case "Ctrl+U":
		a.swapPanels()
	case "Ctrl+D":
		a.showLocationMenu(p, nil)
	case "Ctrl+B":
		a.addBookmark()
	case "Ctrl+N":
		a.showConnect(vfs.ConnParams{Proto: "sftp"})
	case "Ctrl+M":
		a.batchRename()
	case "Ctrl+K":
		a.checksums()
	case "Ctrl+L":
		a.win.Canvas().Focus(p.addr)
	case "Ctrl+E":
		a.win.Canvas().Focus(a.cmdLine)
	case "Ctrl+F", "Alt+F7":
		a.showSearch()
	case "Ctrl+Q":
		a.toggleQuickView()
	case "Ctrl+G":
		a.toggleThumbs()
	case "Ctrl+Shift+S":
		a.showSync()
	case "Ctrl+.":
		a.sameDirOther()
	case "Ctrl+F2":
		a.compareDirs()
	case "Ctrl+F3":
		p.setSort(vfs.SortName)
	case "Ctrl+F4":
		p.setSort(vfs.SortExt)
	case "Ctrl+F5":
		p.setSort(vfs.SortTime)
	case "Ctrl+F6":
		p.setSort(vfs.SortSize)
	case "Ctrl+Up":
		a.openInNewTab()
	case "Ctrl+Left", "Ctrl+Right":
		a.openInOther()
	case "Alt+Left":
		p.back()
	case "Alt+Right":
		p.forward()
	case "Alt+Return", "Alt+Enter":
		a.properties()
	case "Alt+Shift+Return", "Alt+Shift+Enter":
		a.calcAllSizes()
	case "Alt+F5":
		a.pack()
	case "Alt+F9":
		a.extract()
	case "Alt+F1":
		a.showLocationMenu(a.panels[0], nil)
	case "Alt+F2":
		a.showLocationMenu(a.panels[1], nil)
	}
}

func (a *App) handleKey(p *Panel, k fyne.KeyName, mods fyne.KeyModifier) {
	if p == nil {
		return
	}
	t := p.tab()
	shift := mods&fyne.KeyModifierShift != 0
	cols := p.list.columns()
	pageRows := int(p.list.list.Size().Height/28) - 1
	if cols > 1 {
		pageRows = int(p.list.grid.Size().Height/tileH) * cols
	}
	if pageRows < 1 {
		pageRows = 10
	}
	move := func(to int) {
		if shift {
			a, b := t.cursor, to
			if a > b {
				a, b = b, a
			}
			for i := a; i <= b && i < len(t.items); i++ {
				if i >= 0 && t.items[i].Name != ".." {
					t.sel[t.items[i].Name] = true
				}
			}
			p.list.refreshItems()
			p.updateStatus()
		}
		p.setCursor(to)
	}
	switch k {
	case fyne.KeyUp:
		move(t.cursor - cols)
	case fyne.KeyDown:
		move(t.cursor + cols)
	case fyne.KeyPageUp:
		move(t.cursor - pageRows)
	case fyne.KeyPageDown:
		move(t.cursor + pageRows)
	case fyne.KeyHome:
		move(0)
	case fyne.KeyEnd:
		move(len(t.items) - 1)
	case fyne.KeyLeft:
		if cols > 1 {
			move(t.cursor - 1)
			return
		}
		if shift {
			return
		}
		p.goUp()
	case fyne.KeyRight:
		if cols > 1 {
			move(t.cursor + 1)
			return
		}
		if e, ok := t.current(); ok && (e.IsDir || vfs.IsArchive(e.Name)) {
			p.rowActivated(t.cursor)
		}
	case fyne.KeyReturn, fyne.KeyEnter:
		p.rowActivated(t.cursor)
	case fyne.KeyBackspace:
		if t.filter != "" {
			r := []rune(t.filter)
			t.filter = string(r[:len(r)-1])
			p.rebuild(t, "")
		} else {
			p.goUp()
		}
	case fyne.KeyEscape:
		if t.filter != "" {
			t.filter = ""
			p.rebuild(t, "")
		} else if t.cmp != nil || p.other().tab().cmp != nil {
			t.cmp, p.other().tab().cmp = nil, nil
			p.list.refreshItems()
			p.other().list.refreshItems()
		}
	case fyne.KeyTab:
		if mods&fyne.KeyModifierControl != 0 {
			if shift {
				p.nextTab(-1)
			} else {
				p.nextTab(1)
			}
			return
		}
		p.other().focus()
	case fyne.KeyInsert:
		p.toggleSel(t.cursor)
		p.setCursor(t.cursor + 1)
	case fyne.KeySpace:
		p.toggleSel(t.cursor)
		if e, ok := t.current(); ok && e.IsDir && e.Name != ".." {
			a.calcSize(p, e.Name)
		}
	case fyne.KeyF1:
		a.showHelp()
	case fyne.KeyF2:
		if shift {
			a.compareDirs()
		} else {
			a.rename()
		}
	case fyne.KeyF3:
		a.view()
	case fyne.KeyF4:
		if shift {
			a.newFile()
		} else {
			a.edit()
		}
	case fyne.KeyF5:
		a.copyOrMove(false)
	case fyne.KeyF6:
		if shift {
			a.rename()
		} else {
			a.copyOrMove(true)
		}
	case fyne.KeyF7:
		a.mkdir()
	case fyne.KeyF8, fyne.KeyDelete:
		a.deleteSel(shift)
	case fyne.KeyF9:
		if shift {
			a.openExternalTerminal()
		} else {
			a.openTerminal()
		}
	case fyne.KeyF10:
		a.quit()
	}
}

// ---------------------------------------------------------------- misc commands

func (a *App) refreshBoth() {
	for _, p := range a.panels {
		p.reload()
	}
}

func (a *App) toggleHidden() {
	a.cfg.ShowHidden = !a.cfg.ShowHidden
	for _, p := range a.panels {
		for _, t := range p.tabs {
			if t.all != nil {
				p.rebuild(t, "")
			}
		}
	}
}

func (a *App) newTab() {
	p := a.activePanel()
	t := p.tab()
	p.addTab(t.fs, t.path, t.stack)
	p.focus()
}

func (a *App) openInNewTab() {
	p := a.activePanel()
	t := p.tab()
	if e, ok := t.current(); ok && e.IsDir && e.Name != ".." {
		p.addTab(t.fs, t.fs.Join(t.path, e.Name), t.stack)
	}
}

func (a *App) openInOther() {
	p := a.activePanel()
	t := p.tab()
	target := t.path
	if e, ok := t.current(); ok && e.IsDir && e.Name != ".." {
		target = t.fs.Join(t.path, e.Name)
	}
	p.other().navigate(t.fs, target, t.stack, "")
}

func (a *App) sameDirOther() {
	p := a.activePanel()
	t := p.tab()
	p.other().navigate(t.fs, t.path, t.stack, "")
}

func (a *App) swapPanels() {
	a.closeQuickView()
	l, r := a.panels[0], a.panels[1]
	l.tabs, r.tabs = r.tabs, l.tabs
	l.active, r.active = r.active, l.active
	for _, p := range a.panels {
		items := make([]*container.TabItem, len(p.tabs))
		for i, t := range p.tabs {
			items[i] = t.item
		}
		p.switching = true
		p.docTabs.SetItems(items)
		p.switching = false
		p.switchTab(p.active)
	}
}

// openTerminal handles the F9 key: from a panel it shows/focuses the embedded
// terminal, from inside the terminal it hides it.
func (a *App) openTerminal() { a.term.toggle() }

func (a *App) runCommandLine(cmd string) {
	cmd = strings.TrimSpace(cmd)
	if cmd == "" {
		return
	}
	p := a.activePanel()
	if strings.HasPrefix(cmd, "cd ") {
		a.navigateAddress(p, strings.TrimSpace(cmd[3:]))
		a.cmdLine.SetText("")
		return
	}
	dir, ok := p.currentDirLocal()
	if !ok {
		a.info("Command line", "Commands run only in local folders.")
		return
	}
	a.cmdLine.SetText("")
	go func() {
		out, err := platform.RunShell(dir, cmd)
		fyne.Do(func() {
			if err != nil {
				out += "\n" + err.Error()
			}
			if strings.TrimSpace(out) != "" {
				a.showText("$ "+cmd, out)
			}
			p.reload()
		})
	}()
}

func (a *App) showText(title, text string) {
	grid := widget.NewTextGridFromString(text)
	w := a.fa.NewWindow(title)
	w.SetContent(grid)
	w.Resize(fyne.NewSize(800, 500))
	w.Show()
}

func (a *App) showHelp() {
	help := `NAVIGATION
  Enter / double-click   open folder, archive or file
  Backspace / Left       parent folder (clears quick filter first)
  Tab                    switch panel
  Alt+Left / Alt+Right   history back / forward
  Ctrl+L                 edit address (paths, sftp://user@host, ftp://host)
  Ctrl+D, Alt+F1/F2      bookmarks, drives, connections
  Ctrl+B                 bookmark current folder
  Ctrl+.                 same folder in other panel
  Ctrl+Left/Right        open folder under cursor in other panel
  Ctrl+U                 swap panels
  type letters           quick filter (Esc clears)

TABS
  Ctrl+T / Ctrl+W        new / close tab
  Ctrl+Tab               next tab
  Ctrl+Up                open folder under cursor in a new tab

SELECTION
  Insert                 select + move down
  Space                  select (and calculate folder size)
  Shift+arrows, Ctrl/Shift+click
  + / - / *              select by mask / deselect / invert
  Ctrl+A, Ctrl+Shift+A   select all / none

FILE OPERATIONS
  F2 / Shift+F6          rename          Ctrl+M  batch rename
  F3                     view (text/hex/image)
  F4 / Shift+F4          edit / new file
  F5 / F6                copy / move to other panel (works across disks, archives, SFTP, FTP)
  F7                     new folder
  F8 / Del               delete to trash     Shift+Del  delete permanently
  Ctrl+C / Ctrl+X / Ctrl+V   copy / cut / paste files
  Ctrl+Shift+C           copy full paths
  Alt+F5 / Alt+F9        pack to zip/tar.gz / extract archive
  Ctrl+K                 checksums (MD5, SHA-1, SHA-256)
  Alt+Enter              properties and permissions
  Alt+Shift+Enter        calculate all folder sizes

TOOLS
  Alt+F7 / Ctrl+F        search by name/content
  Ctrl+F2 / Shift+F2     compare directories (Esc clears marks)
  Ctrl+Shift+S           synchronize directories (left ↔ right, mirror, by content)
  Ctrl+N                 connect SFTP / FTP / FTPS
  F9                     embedded terminal under the panels (F9 again hides it)
  Shift+F9               external terminal window   Ctrl+E  command line
  Ctrl+G                 thumbnails / detailed list
  Ctrl+H                 show hidden files   Ctrl+R  refresh
  Ctrl+F3..F6            sort by name / ext / date / size
  Ctrl+Q                 quick view: preview of the file under the cursor
                         (image, text, hex, archive contents, folder sizes)
  F10                    quit`
	lbl := widget.NewLabel(help)
	lbl.TextStyle.Monospace = true
	d := dialog.NewCustom("Keyboard shortcuts", "Close", container.NewVScroll(lbl), a.win)
	d.Resize(fyne.NewSize(700, 600))
	d.SetOnClosed(a.focusActive)
	d.Show()
}

func (a *App) disconnectCurrent() {
	p := a.activePanel()
	t := p.tab()
	f := t.fs
	if len(t.stack) > 0 {
		f = t.stack[0].fs
	}
	if f.Scheme() == "local" {
		return
	}
	a.closeConn(f)
}

func (a *App) closeConn(f vfs.FS) {
	id := f.ID()
	for _, p := range a.panels {
		for _, t := range p.tabs {
			uses := t.fs.ID() == id
			for _, fr := range t.stack {
				if fr.fs.ID() == id {
					uses = true
				}
			}
			if uses {
				t.fs, t.path, t.stack, t.back, t.fwd = a.local, vfs.HomeDir(), nil, nil, nil
				p.load(t, "")
			}
		}
	}
	delete(a.conns, id)
	f.Close()
}

// releaseFS closes archive file systems that are no longer used by a closed tab.
func (a *App) releaseFS(t *Tab) {
	if t.fs.ReadOnly() && t.fs.Scheme() != "local" {
		for _, p := range a.panels {
			for _, o := range p.tabs {
				if o.fs == t.fs {
					return
				}
			}
		}
		t.fs.Close()
	}
}

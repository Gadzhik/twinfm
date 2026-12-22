// Package ui implements the TwinFM graphical interface.
package ui

import (
	"bytes"
	"context"
	"fmt"
	"fyne.io/fyne/v2/dialog"
	"image/color"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"twinfm/internal/tasks"
	"twinfm/internal/undo"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/app"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/driver/desktop"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"

	"twinfm/docs"
	"twinfm/internal/assets"
	"twinfm/internal/config"
	"twinfm/internal/decoy"
	"twinfm/internal/localsend"
	"twinfm/internal/peer"
	"twinfm/internal/platform"
	"twinfm/internal/plugins"
	"twinfm/internal/vfs"
	"twinfm/internal/webaccess"
)

// App is the main application.
type App struct {
	undo      undo.Journal // the file operations of the session, for Ctrl+Z
	lastSite  string       // the site of the last site check, for the next
	decoys    *decoy.Store
	decoyOnce sync.Once
	// quickDlg is the progress of the latest runQuick; asking (a host
	// key…) hides it and keeps it from showing over the question
	quickDlg  *dialog.CustomDialog
	prompting int

	fa           fyne.App
	win          fyne.Window
	cfg          *config.Config
	local        *vfs.Local
	panels       [2]*Panel
	active       int
	split        *container.Split
	conns        map[string]vfs.FS // open remote connections by ID
	tunnels      *tunnelSet        // running SSH tunnels
	peers        *peerHost         // sharing with other computers
	peerID       *peer.Identity    // this install's key (from the keyring)
	peerView     *peersView        // the open "Other computers" window
	web          *webaccess.Server // phone access, while on
	webMu        sync.Mutex
	webShareList []peer.Share
	webRefresh   func()        // of the open phone access window
	chron        *chronService // the chronicle of changes, while recording
	chronView    *chronView
	vers         *verService // automatic versions, while kept
	verView      *verView
	ls           *localsend.Node // LocalSend, while on
	lsView       *lsView
	lsMu         sync.Mutex
	vaults       map[string]*openVault // unlocked vaults by working folder
	cloudRemotes []string              // rclone remotes, once Cloud storage was opened
	archs        archiveSet            // open archives
	disks        diskSet               // open disk images
	jobs         jobManager            // operations and their queue
	drag         *dragState            // files being dragged between panels
	plugins      *plugins.Manager      // JavaScript plugins
	pluginsView  *pluginsView
	pal          *palette           // the Ctrl+P palette, when open
	lastTask     *tasks.Task        // the project task run last, first in the list
	dirs         *config.DirHistory // folders opened, for Ctrl+P      // the plugin manager, when open
	dropMenu     *fyne.Menu         // last copy/move menu shown after a drop
	dragLayer    *fyne.Container    // holds the drag "ghost" above everything
	tip          fyne.CanvasObject  // the button tip shown, if any
	clip         clipboard
	cmdLine      *widget.Entry
	term         *termPane
	vsplit       *container.Split
	center       *fyne.Container
	bindings     map[string]string   // normalized key -> action id
	maxSaved     []fyne.CanvasObject // center content while a document is maximized
	mainBox      *fyne.Container     // toolbar, center, command line and F-keys
	toolbar      fyne.CanvasObject
	bottomBar    *fyne.Container // the command line and the F-keys
	reading      *readingLayer   // a viewer maximized: the bars float
	qvTarget     *Panel          // panel showing the quick view, nil when off
	asking       int             // questions from running operations on screen (UI thread)
}

type clipboard struct {
	fs    vfs.FS
	items []string // full paths
	cut   bool
}

// appID is TwinFM's id: its settings' place for Fyne, and on Windows the
// AppUserModelID its notifications go with.
const appID = "io.twinfm.app"

// registerAppID puts the icon beside the cache and names the app for
// Windows' notifications ("TwinFM", not "io.twinfm.app").
func registerAppID() {
	if runtime.GOOS != "windows" {
		return
	}
	dir, err := os.UserCacheDir()
	if err != nil {
		return
	}
	icon := filepath.Join(dir, "twinfm", "twinfm.png")
	if b, err := os.ReadFile(icon); err != nil || !bytes.Equal(b, assets.Icon.Content()) {
		if os.MkdirAll(filepath.Dir(icon), 0o755) != nil || os.WriteFile(icon, assets.Icon.Content(), 0o644) != nil {
			icon = ""
		}
	}
	platform.RegisterAppID(appID, "TwinFM", icon)
}

// Run starts the application.
func Run() {
	fa := app.NewWithID(appID)
	fa.SetIcon(assets.Icon)
	go registerAppID()
	setPlacesDir()
	a := newApp(fa, config.Load())
	a.win.Show()
	a.panels[0].focus()
	if len(os.Args) > 1 {
		a.openArg(os.Args[1])
	}
	a.autoCheckUpdates()
	go a.watchOSINT()
	go a.watchRules()
	go a.watchFlows()
	go a.watchIntegrity()
	go a.watchDecoys()
	a.startPeersAtLaunch()
	a.startChronicleAtLaunch()
	a.startVersionsAtLaunch()
	a.startLocalSendAtLaunch()
	a.fa.Run()
}

// openArg shows a folder (or a file's folder, with the cursor on the file)
// given on the command line, e.g. by the desktop file or "Open with".
func (a *App) openArg(arg string) {
	if i := strings.Index(arg, "://"); i > 0 && !strings.HasPrefix(arg, "file://") {
		a.navigateAddress(a.panels[0], arg) // sftp://user@host/dir: the connect dialog, filled in
		return
	}
	if strings.HasPrefix(arg, "file://") {
		if u, err := url.Parse(arg); err == nil {
			arg = u.Path
			if len(arg) > 2 && arg[0] == '/' && arg[2] == ':' { // file:///C:/dir on Windows
				arg = arg[1:]
			}
		}
	}
	abs, err := filepath.Abs(arg)
	if err != nil {
		return
	}
	vp := vfs.FromOS(abs)
	e, err := a.local.Stat(vp)
	if err != nil {
		return
	}
	p := a.panels[0]
	if e.IsDir {
		p.navigate(a.local, vp, nil, "")
	} else {
		p.navigate(a.local, a.local.Parent(vp), nil, e.Name)
	}
}

// newApp builds the window and all widgets without showing it.
func newApp(fa fyne.App, cfg *config.Config) *App {
	a := &App{
		fa:    fa,
		cfg:   cfg,
		local: vfs.NewLocal(),
		conns: map[string]vfs.FS{},
	}
	a.jobs = jobManager{a: a}
	a.dirs = config.LoadDirHistory(cfg.DirHistoryPath())
	vfs.RclonePath = cfg.RclonePath
	setLanguage(cfg.Language)
	a.setAIName()
	if a.aiLocal() {
		go a.probeLocal(context.Background())
	}
	actions = defaultActions()
	for i := range actions {
		if actions[i].ID == "ai_settings" { // names both choices
			actions[i].Title = tr(actions[i].Title)
			continue
		}
		actions[i].Title = trAI(actions[i].Title)
	}
	a.loadPlugins()
	a.applyTheme()
	useSystemIcons = !a.cfg.ClassicIcons
	platform.WarmIcons(func() {
		uiDo(func() {
			for _, p := range a.panels {
				if p != nil {
					p.list.refreshItems()
				}
			}
		})
	})
	a.win = a.fa.NewWindow("TwinFM")
	a.win.SetIcon(assets.Icon)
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
	a.cmdLine.SetPlaceHolder(trAI("Command line — runs in the current local directory (Enter); ? and a task in plain words: Claude writes the command"))
	a.cmdLine.OnSubmitted = a.runCommandLine

	a.term = a.newTermPane()
	a.center = container.NewStack(a.split)
	a.toolbar = a.buildToolbar()
	a.bottomBar = container.NewVBox(a.cmdLine, a.buildFKeyBar())
	a.mainBox = container.NewBorder(a.toolbar, a.bottomBar, nil, nil, a.center)
	a.dragLayer = container.NewWithoutLayout()
	a.win.SetContent(container.NewStack(a.mainBox, a.dragLayer))
	a.win.SetOnDropped(a.dropFromOutside)
	a.rebuildBindings()
	a.win.SetMainMenu(a.buildMenu())
	a.win.SetCloseIntercept(func() { a.quit() })
	// Nothing has the keyboard, e.g. after a click on a button (Fyne buttons
	// drop the focus). Keys go to the viewer/editor shown in the active
	// panel, if any, else to its file list.
	a.win.Canvas().SetOnTypedKey(a.typedKey)
	a.win.Canvas().SetOnTypedRune(func(r rune) {
		if a.win.Canvas().Overlays().Top() != nil {
			return
		}
		if f := a.activeDoc(); f != nil {
			f.focus()
			if o := a.win.Canvas().Focused(); o != nil {
				o.TypedRune(r)
			}
		}
	})
	a.setActive(a.panels[0])
	return a
}

// typedKey is a key nothing has taken: a dialog's, a view's or the active
// panel's.
func (a *App) typedKey(ev *fyne.KeyEvent) {
	{
		if a.win.Canvas().Overlays().Top() != nil {
			// a dialog or menu is open: not for the panels behind it
			switch {
			case ev.Name == fyne.KeyEscape:
				dismissTop(a.win)
			case (ev.Name == fyne.KeyReturn || ev.Name == fyne.KeyEnter) && currentModifiers()&fyne.KeyModifierControl != 0:
				ctrlEnterTop(a.win)
			}
			return
		}
		if f := a.activeDoc(); f != nil {
			f.focus() // the frame or its main widget (an editor's text)
			if o := a.win.Canvas().Focused(); o != nil {
				o.TypedKey(ev)
			}
			return
		}
		a.handleKey(a.activePanel(), ev.Name, currentModifiers())
	}
}

// keyButton is a toolbar or F-key button: Fyne's buttons can take the
// focus (Tab) and then swallow every key; this one keeps only Space and
// Enter and gives the rest (Escape, F10, arrows) to the window.
type keyButton struct {
	widget.Button
	a      *App
	tip    func() string // its tip on hovering, if any
	hover  int           // counts hovers, so a late tip of an old one stays away
	inside bool
}

func (a *App) newKeyButton(label string, icon fyne.Resource, f func()) *keyButton {
	b := &keyButton{a: a}
	b.Text, b.Icon, b.OnTapped = label, icon, f
	b.ExtendBaseWidget(b)
	return b
}

func (b *keyButton) TypedKey(ev *fyne.KeyEvent) {
	switch ev.Name {
	case fyne.KeySpace, fyne.KeyReturn, fyne.KeyEnter:
		b.Button.TypedKey(ev)
		return
	}
	b.a.win.Canvas().Unfocus()
	b.a.typedKey(ev)
}

// keyAction is a toolbar item made of a keyButton, with a short tip and
// the keys of the action id (when it has one).
type keyAction struct {
	a    *App
	icon fyne.Resource
	f    func()
	tip  string
	id   string
}

func (t keyAction) ToolbarObject() fyne.CanvasObject {
	b := t.a.newKeyButton("", t.icon, t.f)
	b.Importance = widget.LowImportance
	if t.tip != "" {
		b.tip = func() string { return t.a.tipText(t.tip, t.id) }
	}
	return b
}

// restoreTabs opens a panel's saved tabs; it gives how many folders are
// no longer there.
func (a *App) restoreTabs(p *Panel, st config.PanelState) (missing int) {
	for _, ts := range st.Tabs {
		if ts.Path == "" {
			continue
		}
		if _, err := a.local.Stat(ts.Path); err != nil {
			missing++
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
	return missing
}

func (a *App) saveState() {
	_ = a.dirs.Save()
	for i, p := range a.panels {
		ps := a.panelState(p)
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

// panelState is what is kept of a panel's tabs: local folders; a tab on
// a server or in an archive as the local folder it was opened from.
func (a *App) panelState(p *Panel) config.PanelState {
	ps := config.PanelState{}
	for i, t := range p.tabs {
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
			if i == p.active {
				ps.Active = len(ps.Tabs) // counted among the tabs kept
			}
			ps.Tabs = append(ps.Tabs, config.TabState{Path: path})
		}
	}
	if t := p.tab(); t != nil {
		ps.SortMode, ps.SortDesc = int(t.sortMode), t.sortDesc
	}
	return ps
}

func (a *App) quit() {
	if r, q := a.jobs.activeCount(); r+q > 0 {
		confirm(a.win, tr("Operations in progress"), fmt.Sprintf(tr("%d running and %d queued operations will be stopped. Quit?"), r, q), tr("Quit"), func(ok bool) {
			if ok {
				for _, j := range a.jobs.list {
					a.jobs.cancelJob(j)
				}
				a.jobs.list = nil
				a.quit()
			} else {
				a.focusActive()
			}
		})
		return
	}
	if err := a.flushArchives(); err != nil {
		confirm(a.win, tr("Archives not saved"), err.Error()+tr("\n\nQuit anyway?"), tr("Quit"), func(ok bool) {
			if ok {
				a.archs.m = nil
				a.quit()
			}
		})
		return
	}
	a.saveState()
	a.term.close()
	if a.tunnels != nil {
		a.tunnels.stopAll()
	}
	a.peerStop()
	a.webStop()
	a.chronStop()
	a.verStop()
	a.lsStop()
	for _, p := range a.panels {
		p.stopWatch()
	}
	a.lockAllVaults()
	for _, c := range a.conns {
		c.Close()
	}
	vfs.StopRclone()
	a.closeDisks()
	a.fa.Quit()
}

func (a *App) toggleTheme() {
	if a.cfg.Theme == "light" {
		a.cfg.Theme = "dark"
	} else {
		a.cfg.Theme = "light"
	}
	a.applyTheme()
	a.afterThemeChange()
}

func (a *App) toggleIcons() {
	a.cfg.ClassicIcons = !a.cfg.ClassicIcons
	useSystemIcons = !a.cfg.ClassicIcons
	for _, p := range a.panels {
		p.list.refreshItems()
	}
}

func (a *App) activePanel() *Panel { return a.panels[a.active] }

// activeDoc is the viewer/editor frame shown in the active panel, if any.
func (a *App) activeDoc() *docFrame {
	if p := a.activePanel(); p != nil && p.doc != nil && !p.doc.closed {
		return p.doc
	}
	return nil
}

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
	showErrorIn(a.win, err, a.focusActive)
}

func (a *App) info(title, msg string) {
	message(a.win, title, msg, a.focusActive)
}

// ---------------------------------------------------------------- toolbar & menus

func (a *App) buildToolbar() fyne.CanvasObject {
	run := func(id string) func() { return func() { a.runAction(id) } }
	tb := widget.NewToolbar(
		keyAction{a, theme.NavigateBackIcon(), func() { a.activePanel().back(); a.focusActive() }, "Back", "back"},
		keyAction{a, theme.NavigateNextIcon(), func() { a.activePanel().forward(); a.focusActive() }, "Forward", "forward"},
		keyAction{a, theme.MoveUpIcon(), func() { a.activePanel().goUp(); a.focusActive() }, "Up one folder (Backspace)", ""},
		keyAction{a, theme.ViewRefreshIcon(), func() { a.refreshBoth(); a.focusActive() }, "Refresh", "refresh"},
		keyAction{a, theme.ContentUndoIcon(), run("undo"), "Undo the last file operation", "undo"},
		widget.NewToolbarSeparator(),
		keyAction{a, theme.ContentAddIcon(), func() { a.newTab() }, "New tab", "new_tab"},
		keyAction{a, iconSwap, run("swap"), "Swap the panels", "swap"},
		keyAction{a, theme.FolderOpenIcon(), run("same_dir"), "The same folder in the other panel", "same_dir"},
		keyAction{a, iconBookmark, run("bookmarks"), "Bookmarks and drives", "bookmarks"},
		keyAction{a, theme.HistoryIcon(), run("palette"), "Go to a recent folder, bookmark or tab", "palette"},
		keyAction{a, iconSessions, run("sessions"), "Sessions: saved sets of tabs", "sessions"},
		widget.NewToolbarSeparator(),
		keyAction{a, theme.SearchIcon(), func() { a.showSearch() }, "Search files", "search"},
		keyAction{a, theme.ListIcon(), run("flat_view"), "Flat view: all files of the subfolders", "flat_view"},
		keyAction{a, theme.DocumentIcon(), run("quick_view"), "Quick view in the other panel", "quick_view"},
		keyAction{a, iconCompare, func() { a.compareDirs() }, "Compare folders", "compare"},
		keyAction{a, theme.DocumentCreateIcon(), func() { a.batchRename() }, "Batch rename", "batch_rename"},
		keyAction{a, theme.ComputerIcon(), func() { a.showConnect(vfs.ConnParams{Proto: "sftp"}) }, "Connect to a server (SFTP, FTP…)", "connect"},
		keyAction{a, theme.MediaPlayIcon(), func() { a.term.toggleVisible() }, "Terminal", "terminal"},
	)
	// the operations indicator sits left of the right-hand tool icons
	right := widget.NewToolbar(
		keyAction{a, theme.MoreHorizontalIcon(), run("commands"), "All commands", "commands"},
		keyAction{a, theme.VisibilityIcon(), func() { a.toggleHidden() }, "Show or hide hidden files", "hidden"},
		keyAction{a, theme.ColorPaletteIcon(), func() { a.toggleTheme() }, "Light or dark theme", "theme"},
		keyAction{a, theme.HelpIcon(), func() { a.showHelp() }, "Keyboard shortcuts and help", "help"},
	)
	row := container.NewBorder(nil, nil, nil, container.NewHBox(a.jobsIndicator(), right), tb)
	a.jobs.indBox = row // refreshed when the indicator changes width
	return row
}

func (a *App) buildFKeyBar() fyne.CanvasObject {
	mk := func(label string, f func()) *keyButton {
		return a.newKeyButton(tr(label), nil, f)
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

func (a *App) handleShortcut(s fyne.Shortcut) {
	a.dispatchKey(shortcutKey(s))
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
			a.dispatchKey(modString(mods) + "Tab")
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
	default:
		a.dispatchKey(modString(mods) + string(k))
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
			if t.flat {
				p.load(t, "") // hidden folders are gone into, or not
			} else if t.all != nil {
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
	if strings.HasPrefix(cmd, "?") { // a task in plain words, for Claude
		if task := strings.TrimSpace(cmd[1:]); task != "" {
			a.cmdLine.SetText("")
			a.aiCommandLine(task)
		}
		return
	}
	p := a.activePanel()
	if strings.HasPrefix(cmd, "cd ") {
		a.navigateAddress(p, strings.TrimSpace(cmd[3:]))
		a.cmdLine.SetText("")
		return
	}
	if r, ok := p.tab().fs.(vfs.Runner); ok { // a server: the command runs there
		a.cmdLine.SetText("")
		a.showRemoteLog(r, p.tab().path, cmd, p.reload)
		return
	}
	dir, ok := p.currentDirLocal()
	if !ok {
		a.info(tr("Command line"), tr("Commands run only in local folders and on servers connected over SFTP."))
		return
	}
	a.cmdLine.SetText("")
	go func() {
		out, err := platform.RunShell(dir, cmd)
		uiDo(func() {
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

// showText shows text (command output…) in the other panel.
func (a *App) showText(title, text string) { a.showTextDoc(title, text, false) }

// showGuide opens the user guide (docs/guide*.md) in the interface's
// language.
func (a *App) showGuide() {
	a.showTextDoc(tr("User guide"), docs.Guide(curLang), true)
}

func (a *App) showHelp() {
	var sb strings.Builder
	sb.WriteString(tr(`NAVIGATION (fixed keys)
  Enter / double-click   open folder, archive or file
  Backspace / Left       parent folder (clears quick filter first)
  Tab                    switch panel
  Insert                 select + move down
  Space                  select (and calculate folder size)
  Shift+arrows, Ctrl/Shift+click   select ranges
  + / - / *              select by mask / deselect / invert
  type letters           quick filter (Esc clears)
  Esc                    clear filter / compare marks
`))
	group := ""
	for _, act := range actions {
		if act.Group != group {
			group = act.Group
			sb.WriteString("\n" + strings.ToUpper(trGroup(group)) + "\n")
		}
		keys := strings.Join(a.keysFor(act.ID), " / ")
		if keys == "" {
			keys = "—"
		}
		fmt.Fprintf(&sb, "  %-24s %s\n", keys, act.Title)
	}
	if len(a.cfg.UserCommands) > 0 {
		sb.WriteString("\n" + strings.ToUpper(tr("User commands")) + "\n")
		for _, uc := range a.cfg.UserCommands {
			k := uc.Keys
			if k == "" {
				k = "—"
			}
			fmt.Fprintf(&sb, "  %-24s %s\n", k, uc.Name)
		}
	}
	sb.WriteString(tr("\nAll keys can be changed: Commands › Configure hotkeys…"))
	lbl := widget.NewLabel(sb.String())
	lbl.TextStyle.Monospace = true
	var d *dialog.CustomDialog
	guide := widget.NewButtonWithIcon(tr("User guide"), theme.HelpIcon(), func() {
		d.Hide()
		a.showGuide()
	})
	top := container.NewHBox(guide, widget.NewLabel(tr("— every feature explained, in the panel")))
	d = showCustom(a.win, tr("Keyboard shortcuts"), tr("Close"), container.NewBorder(top, nil, nil, nil, container.NewVScroll(lbl)), fyne.NewSize(760, 640), a.focusActive)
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
	a.releaseDisk(t.fs)
	for _, fr := range t.stack {
		a.releaseDisk(fr.fs)
	}
	ar, ok := t.fs.(*vfs.Archive)
	if !ok {
		return
	}
	for _, p := range a.panels {
		for _, o := range p.tabs {
			if o.fs == t.fs {
				return
			}
		}
	}
	a.closeArchive(ar)
}

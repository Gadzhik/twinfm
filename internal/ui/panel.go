package ui

import (
	"context"
	"fmt"
	"image/color"
	"strings"
	"time"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/canvas"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"

	"twinfm/internal/config"
	"twinfm/internal/gitstat"
	"twinfm/internal/ops"
	"twinfm/internal/platform"
	"twinfm/internal/vfs"
	"twinfm/internal/vmdisk"
)

// archFrame remembers where an opened archive came from.
type archFrame struct {
	fs   vfs.FS
	dir  string // directory containing the archive
	name string // archive file name
}

type location struct {
	fs    vfs.FS
	path  string
	stack []archFrame
}

// Tab is one browsing context inside a panel.
type Tab struct {
	item     *container.TabItem
	fs       vfs.FS
	path     string
	stack    []archFrame
	all      []vfs.Entry
	allAt    location // where all was listed
	items    []vfs.Entry
	cursor   int
	sel      map[string]bool
	sizes    map[string]int64
	cmp      map[string]ops.CompareState
	filter   string
	sortMode vfs.SortMode
	sortDesc bool
	thumbs   bool // thumbnail grid instead of the detailed list
	back     []location
	fwd      []location
	loadGen  int
	loading  bool
	visited  string                   // last folder counted in the Ctrl+P history
	git      map[string]gitstat.State // git state of the entries (nil outside a work tree)
	tags     map[string][]string      // tags of the entries (folders on this computer)
	gitSt    *gitstat.Status
	gitGen   int
	err      error
	// flat: every file below the folder in one list (Alt+B); flatRes
	// tells how the last walk went
	flat       bool
	flatRes    flatResult
	smart      *config.SmartFolder // a smart folder shown (flat, filtered)
	smartErr   error
	loadCancel context.CancelFunc
}

func (t *Tab) current() (vfs.Entry, bool) {
	if t.cursor >= 0 && t.cursor < len(t.items) {
		return t.items[t.cursor], true
	}
	return vfs.Entry{}, false
}

// Display returns the human readable address of the tab.
func (t *Tab) Display() string { return locDisplay(t.fs, t.path) }

func locDisplay(f vfs.FS, p string) string {
	switch f.Scheme() {
	case "local", "proc": // a process's folder has its real path
		return p
	case "zip", "tar", "tgz", "tbz", "txz", "7z", "rar":
		id := strings.TrimPrefix(f.ID(), "local!")
		if p == "/" {
			return id + "!/"
		}
		return id + "!" + p
	default:
		return f.ID() + p
	}
}

func (t *Tab) title() string {
	if t.smart != nil {
		return "⚲ " + t.smart.Name
	}
	name := vfs.Base(t.path)
	if name == "" || t.path == "/" || strings.HasSuffix(t.path, ":/") {
		name = t.path
	}
	if t.fs.Scheme() != "local" {
		label := t.fs.Label()
		if !strings.HasSuffix(label, ":") { // rclone labels are "remote:" already
			label += ":"
		}
		name = label + name
	}
	if len([]rune(name)) > 24 {
		name = string([]rune(name)[:22]) + "…"
	}
	return name
}

// Panel is one side of the commander.
type Panel struct {
	app       *App
	side      int
	tabs      []*Tab
	active    int
	docTabs   *container.DocTabs
	list      *FileList
	addr      *addrEntry
	status    *widget.Label
	held      viewNote // a result kept in the status line through reloads (holdNote)
	free      *widget.Label
	statusRow *fyne.Container // status + free: laid out again when the texts change
	root      fyne.CanvasObject
	activeBar *canvas.Rectangle
	marks     *panelMarks // the other marks of the active panel (highlight.go)
	switching bool
	normal    *fyne.Container // header + list + status
	qv        *quickView      // preview shown instead of the list (Ctrl+Q)
	doc       *docFrame       // viewer / editor shown instead of the list
	docBox    *fyne.Container
}

type addrEntry struct {
	widget.Entry
	onEscape func()
}

func newAddrEntry() *addrEntry {
	e := &addrEntry{}
	e.ExtendBaseWidget(e)
	return e
}

func (e *addrEntry) TypedKey(ev *fyne.KeyEvent) {
	if ev.Name == fyne.KeyEscape && e.onEscape != nil {
		e.onEscape()
		return
	}
	e.Entry.TypedKey(ev)
}

func newPanel(a *App, side int) *Panel {
	p := &Panel{app: a, side: side}
	p.list = newFileList(p)
	p.addr = newAddrEntry()
	p.addr.OnSubmitted = func(s string) { a.navigateAddress(p, s) }
	p.addr.onEscape = func() {
		p.addr.SetText(p.tab().Display())
		p.focus()
	}
	p.status = widget.NewLabel("")
	p.status.Truncation = fyne.TextTruncateEllipsis
	p.free = widget.NewLabel("")
	p.docTabs = container.NewDocTabs()
	p.docTabs.CreateTab = func() *container.TabItem {
		t := p.newTabAt(p.tab().fs, p.tab().path, p.tab().stack)
		return t.item
	}
	p.docTabs.OnSelected = func(it *container.TabItem) {
		if p.switching {
			return
		}
		for i, t := range p.tabs {
			if t.item == it {
				p.switchTab(i)
				return
			}
		}
	}
	p.docTabs.CloseIntercept = func(it *container.TabItem) {
		for i, t := range p.tabs {
			if t.item == it {
				p.closeTab(i)
				return
			}
		}
	}
	locBtn := widget.NewButtonWithIcon("", theme.StorageIcon(), nil)
	locBtn.OnTapped = func() { a.showLocationMenu(p, locBtn) }
	upBtn := widget.NewButtonWithIcon("", theme.MoveUpIcon(), func() { p.goUp() })
	homeBtn := widget.NewButtonWithIcon("", theme.HomeIcon(), func() { p.navigate(a.local, vfs.HomeDir(), nil, "") })
	top := container.NewBorder(nil, nil, container.NewHBox(locBtn, homeBtn), upBtn, p.addr)
	p.activeBar = canvas.NewRectangle(theme.Color(theme.ColorNamePrimary))
	p.activeBar.SetMinSize(fyne.NewSize(0, 3))
	p.marks = newPanelMarks()
	header := container.NewStack(p.marks.headerTint, container.NewVBox(p.activeBar, top, p.docTabs))
	bottom := container.NewBorder(nil, nil, nil, p.free, p.status)
	p.statusRow = bottom
	p.normal = container.NewBorder(header, container.NewStack(p.marks.statusTint, bottom), p.marks.stripe, nil, p.list)
	p.qv = newQuickView(a)
	p.qv.box.Hide()
	p.docBox = container.NewStack()
	p.docBox.Hide()
	p.root = container.NewStack(p.normal, p.qv.box, p.docBox, p.marks.layer)
	return p
}

func (p *Panel) tab() *Tab {
	if p.active >= 0 && p.active < len(p.tabs) {
		return p.tabs[p.active]
	}
	return nil
}

func (p *Panel) other() *Panel { return p.app.panels[1-p.side] }

func (p *Panel) isActive() bool { return p.app.activePanel() == p }

func (p *Panel) focus() {
	if p.doc != nil {
		p.doc.focus()
		return
	}
	p.app.setActive(p)
	p.app.win.Canvas().Focus(p.list)
}

// ---------------------------------------------------------------- tabs

func (p *Panel) newTabAt(f vfs.FS, dir string, stack []archFrame) *Tab {
	t := &Tab{fs: f, path: dir, stack: append([]archFrame(nil), stack...),
		sel: map[string]bool{}, sizes: map[string]int64{}}
	if cur := p.tab(); cur != nil {
		t.sortMode, t.sortDesc, t.thumbs = cur.sortMode, cur.sortDesc, cur.thumbs
	}
	t.item = container.NewTabItem(t.title(), canvas.NewRectangle(color.Transparent))
	p.tabs = append(p.tabs, t)
	return t
}

// addTab creates a new tab, appends it to the bar and switches to it.
func (p *Panel) addTab(f vfs.FS, dir string, stack []archFrame) {
	t := p.newTabAt(f, dir, stack)
	p.switching = true
	p.docTabs.Append(t.item)
	p.switching = false
	p.switchTab(len(p.tabs) - 1)
}

func (p *Panel) switchTab(i int) {
	if i < 0 || i >= len(p.tabs) {
		return
	}
	p.active = i
	p.switching = true
	p.docTabs.Select(p.tabs[i].item)
	p.switching = false
	t := p.tabs[i]
	if t.all == nil && !t.loading {
		p.load(t, "")
	} else {
		p.refreshView()
		p.syncWatch()
	}
}

func (p *Panel) closeTab(i int) {
	if len(p.tabs) <= 1 {
		return
	}
	t := p.tabs[i]
	p.tabs = append(p.tabs[:i], p.tabs[i+1:]...)
	p.switching = true
	p.docTabs.Remove(t.item)
	p.switching = false
	p.app.releaseFS(t)
	if p.active >= len(p.tabs) {
		p.active = len(p.tabs) - 1
	} else if i < p.active {
		p.active--
	}
	p.switchTab(p.active)
}

func (p *Panel) nextTab(d int) {
	n := len(p.tabs)
	p.switchTab(((p.active+d)%n + n) % n)
}

// ---------------------------------------------------------------- loading

func (p *Panel) load(t *Tab, focusName string) {
	t.loadGen++
	gen := t.loadGen
	t.loading = true
	f, dir := t.fs, t.path
	if t.loadCancel != nil {
		t.loadCancel() // a flat walk still going
	}
	ctx, cancel := context.WithCancel(context.Background())
	t.loadCancel = cancel
	flat, hidden := t.flat, p.app.cfg.ShowHidden
	var query *smartQuery
	var qErr error
	if t.smart != nil {
		flat = true
		q, err := parseSmartQuery(t.smart.Query)
		query, qErr = &q, err
	}
	p.updateStatus()
	go func() {
		var entries []vfs.Entry
		var fr flatResult
		var err error
		if flat {
			fr, err = flatList(ctx, f, dir, hidden)
			entries = fr.entries
		} else {
			entries, err = f.List(dir)
		}
		var tg map[string][]string
		lp, local := f.(vfs.LocalPather)
		if query != nil && err == nil {
			if qErr != nil {
				entries = nil
			} else {
				entries, tg = smartFolderFilter(ctx, *query, lp, local, dir, entries)
			}
		} else if local && err == nil {
			tg = readTags(ctx, lp.LocalPath(dir), entries)
		}
		uiDo(func() {
			if gen != t.loadGen {
				return
			}
			t.loading = false
			t.err = err
			t.flatRes = fr
			t.smartErr = qErr
			if err != nil {
				p.app.showError(fmt.Errorf(tr("%s: %w"), locDisplay(f, dir), diskErr(err)))
				// a folder that failed to refresh keeps what it showed; one
				// that failed to open shows nothing, not the last folder's
				// files under its own name, where Enter, F5 or F8 would
				// take a name from one folder and the path of the other
				if t.all == nil || t.allAt.fs != f || t.allAt.path != dir {
					t.all = []vfs.Entry{}
				}
			} else {
				t.all, t.allAt = entries, location{fs: f, path: dir}
				t.tags = tg
				if _, local := f.(*vfs.Local); local && t.visited != dir {
					t.visited = dir // reloads of the same folder do not count
					p.app.dirs.Visit(dir)
				}
			}
			p.loadGit(t)
			p.rebuild(t, focusName)

			if t == p.tab() {
				p.syncWatch()
			}
		})
	}()
}

// rebuild applies hidden/filter/sort to t.all and refreshes the view.
func (p *Panel) rebuild(t *Tab, focusName string) {
	var cur string
	if focusName == "" {
		if e, ok := t.current(); ok {
			cur = e.Name
		}
	} else {
		cur = focusName
	}
	items := make([]vfs.Entry, 0, len(t.all)+1)
	filter := strings.ToLower(t.filter)
	for _, e := range t.all {
		name := e.Name
		if t.flat {
			name = flatBase(name)
		}
		if !p.app.cfg.ShowHidden && (vfs.Entry{Name: name, Attrs: e.Attrs}).Hidden() {
			continue
		}
		if q, ok := strings.CutPrefix(filter, "#"); ok {
			if !tagMatch(t.tags[e.Name], q) {
				continue
			}
		} else if filter != "" && !ops.MatchGlob(filter, name) {
			continue
		}
		items = append(items, e)
	}
	vfs.SortEntries(items, t.sortMode, t.sortDesc)
	if !p.atTop(t) {
		items = append([]vfs.Entry{{Name: "..", IsDir: true}}, items...)
	}
	t.items = items
	// drop stale selections
	present := map[string]bool{}
	for _, e := range items {
		present[e.Name] = true
	}
	for n := range t.sel {
		if !present[n] {
			delete(t.sel, n)
		}
	}
	t.cursor = 0
	for i, e := range items {
		if e.Name == cur {
			t.cursor = i
			break
		}
	}
	if t.cursor >= len(items) {
		t.cursor = len(items) - 1
	}
	if t == p.tab() {
		p.refreshView()
		p.list.scrollTo(t.cursor)
		p.app.cursorMoved(p)
	}
	t.item.Text = t.title()
	p.docTabs.Refresh()
}

func (p *Panel) atTop(t *Tab) bool {
	return len(t.stack) == 0 && t.fs.Root(t.path) == t.path
}

func (p *Panel) refreshView() {
	t := p.tab()
	if t == nil {
		return
	}
	if p.app.win == nil || p.app.win.Canvas().Focused() != p.addr {
		p.addr.SetText(t.Display())
	}
	p.list.refreshAll()
	p.updateStatus()
}

func (p *Panel) updateStatus() {
	t := p.tab()
	if t == nil {
		return
	}
	if t.loading {
		p.status.SetText(tr("Loading…"))
		return
	}
	var nFiles, nDirs, nSel int
	var total, selBytes int64
	for _, e := range t.items {
		if e.Name == ".." {
			continue
		}
		sz := e.Size
		if e.IsDir {
			nDirs++
			sz = t.sizes[e.Name]
		} else {
			nFiles++
		}
		total += sz
		if t.sel[e.Name] {
			nSel++
			selBytes += sz
		}
	}
	s := fmt.Sprintf(tr("%s of %s, %d of %d files/dirs selected"), humanSize(selBytes), humanSize(total), nSel, nFiles+nDirs)
	if t.filter != "" {
		s = fmt.Sprintf(tr("Filter: %q  —  %s"), t.filter, s)
	}
	if t.smart != nil {
		s = smartFolderStatus(t) + "  —  " + s
	} else if t.flat {
		s = flatStatus(t.flatRes) + "  —  " + s
	}
	if p.held.text != "" && time.Since(p.held.at) < 20*time.Second {
		s = p.held.text + "  —  " + s
	}
	p.status.SetText(gitStatusText(t.gitSt) + s)
	p.free.SetText("")
	if lp, ok := t.fs.(vfs.LocalPather); ok {
		if free, tot, ok := platform.FreeSpace(lp.LocalPath(t.path)); ok {
			p.free.SetText(fmt.Sprintf(tr("%s free of %s"), humanSize(int64(free)), humanSize(int64(tot))))
		}
	} else if ar, ok := t.fs.(*vfs.Archive); ok {
		kind := map[string]string{"tgz": "TAR.GZ", "tbz": "TAR.BZ2", "txz": "TAR.XZ"}[ar.Scheme()]
		if kind == "" {
			kind = strings.ToUpper(ar.Scheme())
		}
		if ar.ReadOnly() {
			p.free.SetText(kind + tr(" archive, read-only"))
		} else {
			p.free.SetText(kind + tr(" archive, editable"))
		}
	} else if t.fs.ReadOnly() {
		p.free.SetText(tr("read-only"))
	}
	// the free-space text changes width: without a new layout it would
	// spill over the status text or the other panel
	p.statusRow.Refresh()
}

// ---------------------------------------------------------------- navigation

func (p *Panel) pushHistory(t *Tab) {
	t.back = append(t.back, location{t.fs, t.path, append([]archFrame(nil), t.stack...)})
	if len(t.back) > 100 {
		t.back = t.back[1:]
	}
	t.fwd = nil
}

// navigate changes the active tab location.
func (p *Panel) navigate(f vfs.FS, dir string, stack []archFrame, focusName string) {
	t := p.tab()
	if t.fs == f && t.path == dir && focusName == "" {
		p.load(t, "")
		return
	}
	p.pushHistory(t)
	p.setLocation(t, f, dir, stack, focusName)
}

func (p *Panel) setLocation(t *Tab, f vfs.FS, dir string, stack []archFrame, focusName string) {
	if t.fs != f {
		t.cmp = nil
	}
	t.fs, t.path, t.stack = f, dir, stack
	t.flat = false
	t.smart = nil
	t.filter = ""
	t.sel = map[string]bool{}
	t.sizes = map[string]int64{}
	t.cmp = nil
	p.load(t, focusName)
}

func (p *Panel) back() {
	t := p.tab()
	if len(t.back) == 0 {
		return
	}
	l := t.back[len(t.back)-1]
	t.back = t.back[:len(t.back)-1]
	t.fwd = append(t.fwd, location{t.fs, t.path, t.stack})
	p.setLocation(t, l.fs, l.path, l.stack, "")
}

func (p *Panel) forward() {
	t := p.tab()
	if len(t.fwd) == 0 {
		return
	}
	l := t.fwd[len(t.fwd)-1]
	t.fwd = t.fwd[:len(t.fwd)-1]
	t.back = append(t.back, location{t.fs, t.path, t.stack})
	p.setLocation(t, l.fs, l.path, l.stack, "")
}

func (p *Panel) goUp() {
	t := p.tab()
	if t.fs.Root(t.path) == t.path {
		if len(t.stack) > 0 { // leave archive
			fr := t.stack[len(t.stack)-1]
			p.pushHistory(t)
			p.setLocation(t, fr.fs, fr.dir, t.stack[:len(t.stack)-1], fr.name)
		}
		return
	}
	name := vfs.Base(t.path)
	p.pushHistory(t)
	p.setLocation(t, t.fs, t.fs.Parent(t.path), t.stack, name)
}

func (p *Panel) reload() { p.load(p.tab(), "") }

// zipDocs are documents that are zip files: Enter opens them in their
// program, → (rowInside) looks inside like an archive.
var zipDocs = []string{".docx", ".xlsx", ".odt", ".epub"}

func isZipDoc(name string) bool {
	n := strings.ToLower(name)
	for _, x := range zipDocs {
		if strings.HasSuffix(n, x) {
			return true
		}
	}
	return false
}

// rowInside is → on the entry at index i: into a folder or an archive,
// a .docx too, which Enter opens in its program.
func (p *Panel) rowInside(i int) {
	p.activate(i, true)
}

// activate opens the entry at index i.
func (p *Panel) rowActivated(i int) { p.activate(i, false) }

func (p *Panel) activate(i int, inside bool) {
	t := p.tab()
	if i < 0 || i >= len(t.items) {
		return
	}
	t.cursor = i
	e := t.items[i]
	if e.Name == ".." {
		p.goUp()
		return
	}
	full := t.fs.Join(t.path, e.Name)
	if e.IsDir {
		p.navigate(t.fs, full, t.stack, "")
		return
	}
	if vmdisk.IsImage(e.Name) {
		if _, local := t.fs.(vfs.LocalPather); local {
			p.app.runQuick(tr("Opening the disk image…"), func() (func(), error) {
				d, err := p.app.openDisk(t.fs, full)
				if err != nil {
					return nil, err
				}
				return func() {
					stack := append(append([]archFrame(nil), t.stack...), archFrame{fs: t.fs, dir: t.path, name: e.Name})
					p.navigate(d, "/", stack, "")
				}, nil
			})
			return
		}
	}
	if vfs.IsArchive(e.Name) && (inside || !isZipDoc(e.Name)) {
		p.app.runQuick(tr("Opening archive…"), func() (func(), error) {
			a, err := p.app.openArchive(t.fs, full)
			if err != nil {
				return nil, err
			}
			return func() {
				stack := append(append([]archFrame(nil), t.stack...), archFrame{fs: t.fs, dir: t.path, name: e.Name})
				p.navigate(a, "/", stack, "")
			}, nil
		})
		return
	}
	p.app.openExternal(t.fs, full)
}

// ---------------------------------------------------------------- selection & cursor

func (p *Panel) setCursor(i int) {
	t := p.tab()
	if len(t.items) == 0 {
		return
	}
	if i < 0 {
		i = 0
	}
	if i >= len(t.items) {
		i = len(t.items) - 1
	}
	old := t.cursor
	t.cursor = i
	p.list.refreshItem(old)
	p.list.refreshItem(i)
	p.list.scrollTo(i)
	p.app.cursorMoved(p)
}

func (p *Panel) toggleSel(i int) {
	t := p.tab()
	if i < 0 || i >= len(t.items) || t.items[i].Name == ".." {
		return
	}
	n := t.items[i].Name
	if t.sel[n] {
		delete(t.sel, n)
	} else {
		t.sel[n] = true
	}
	p.list.refreshItem(i)
	p.updateStatus()
}

func (p *Panel) rowTapped(i int, mods fyne.KeyModifier) {
	p.focus()
	t := p.tab()
	switch {
	case mods&fyne.KeyModifierControl != 0:
		p.toggleSel(i)
	case mods&fyne.KeyModifierShift != 0:
		a, b := t.cursor, i
		if a > b {
			a, b = b, a
		}
		for k := a; k <= b && k < len(t.items); k++ {
			if t.items[k].Name != ".." {
				t.sel[t.items[k].Name] = true
			}
		}
		p.list.refreshItems()
		p.updateStatus()
	}
	p.setCursor(i)
}

func (p *Panel) selectAll(on bool) {
	t := p.tab()
	t.sel = map[string]bool{}
	if on {
		for _, e := range t.items {
			if e.Name != ".." {
				t.sel[e.Name] = true
			}
		}
	}
	p.list.refreshItems()
	p.updateStatus()
}

func (p *Panel) invertSel() {
	t := p.tab()
	for _, e := range t.items {
		if e.Name == ".." {
			continue
		}
		if t.sel[e.Name] {
			delete(t.sel, e.Name)
		} else {
			t.sel[e.Name] = true
		}
	}
	p.list.refreshItems()
	p.updateStatus()
}

func (p *Panel) selectMask(mask string, on bool) {
	t := p.tab()
	for _, e := range t.items {
		if e.Name == ".." || !ops.MatchGlob(mask, e.Name) {
			continue
		}
		if on {
			t.sel[e.Name] = true
		} else {
			delete(t.sel, e.Name)
		}
	}
	p.list.refreshItems()
	p.updateStatus()
}

// selectedItems returns the selection or, if empty, the entry under the cursor.
func (p *Panel) selectedItems() []ops.Item {
	t := p.tab()
	var out []ops.Item
	for _, e := range t.items {
		if t.sel[e.Name] {
			out = append(out, ops.Item{Path: t.fs.Join(t.path, e.Name), Entry: e})
		}
	}
	if len(out) == 0 {
		if e, ok := t.current(); ok && e.Name != ".." {
			out = append(out, ops.Item{Path: t.fs.Join(t.path, e.Name), Entry: e})
		}
	}
	if t.flat {
		// copied or packed by their own names, without the folders above
		for i := range out {
			out[i].Entry.Name = flatBase(out[i].Entry.Name)
		}
	}
	return out
}

func (p *Panel) setSort(mode vfs.SortMode) {
	t := p.tab()
	if t.sortMode == mode {
		t.sortDesc = !t.sortDesc
	} else {
		t.sortMode, t.sortDesc = mode, false
	}
	p.rebuild(t, "")
	p.focus()
}

// typedRune implements quick filter and +/-/* selection keys.
func (p *Panel) typedRune(r rune) {
	t := p.tab()
	if r == ' ' {
		return // handled as KeySpace
	}
	if t.filter == "" {
		switch r {
		case '+':
			p.app.askMask(tr("Select files"), true)
			return
		case '-':
			p.app.askMask(tr("Deselect files"), false)
			return
		case '*':
			p.invertSel()
			return
		}
	}
	t.filter += string(r)
	p.rebuild(t, "")
	// letters are typed to find a file: the cursor leaves ".." for the first
	// match, or F3, Enter or a command would act on the folder above
	if t.cursor == 0 && len(t.items) > 1 && t.items[0].Name == ".." {
		p.setCursor(1)
	}
}

func (p *Panel) rowContextMenu(i int, pos fyne.Position) {
	p.focus()
	t := p.tab()
	if i >= 0 && i < len(t.items) {
		p.setCursor(i)
	}
	p.app.showContextMenu(p, pos)
}

// currentDirLocal returns the OS path of the current dir if local.
func (p *Panel) currentDirLocal() (string, bool) {
	t := p.tab()
	if lp, ok := t.fs.(vfs.LocalPather); ok {
		return lp.LocalPath(t.path), true
	}
	return "", false
}

// holdNote shows a result in the status line for a while, above the
// folder's counts: the reloads that follow a new file keep it.
func (p *Panel) holdNote(s string) {
	p.held = viewNote{text: s, at: time.Now()}
	p.updateStatus()
}

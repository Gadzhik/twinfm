package ui

import (
	"bytes"
	"fmt"
	"io"
	"strings"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"
	"github.com/fyne-io/terminal"

	"twinfm/internal/platform"
	"twinfm/internal/vfs"
)

// f9Seq is what the terminal widget writes to the shell when F9 is pressed.
var f9Seq = []byte{0x1b, '[', '2', '0', '~'}

// termSession is one shell in a terminal tab.
type termSession struct {
	tp      *termPane
	term    *terminal.Terminal
	pty     *platform.Pty
	shell   platform.Shell
	item    *container.TabItem
	running bool
	lastDir string // last directory we cd'ed the shell into
	pwd     string // shell's working dir (OSC 7 or /proc)
	title   string
	cols    int
	rows    int
}

// termPane is the embedded terminal docked under the panels (toggled by F9).
// It holds several shell sessions in tabs.
type termPane struct {
	app      *App
	box      fyne.CanvasObject
	title    *widget.Label
	tabs     *container.DocTabs
	sessions []*termSession
	shown    bool
	shellSel *widget.Select
}

// keyFilter intercepts F9 so it toggles the pane instead of reaching the shell.
type keyFilter struct {
	w      io.WriteCloser
	toggle func()
}

func (k *keyFilter) Write(b []byte) (int, error) {
	if bytes.Equal(b, f9Seq) {
		uiDo(k.toggle)
		return len(b), nil
	}
	return k.w.Write(b)
}

func (k *keyFilter) Close() error { return k.w.Close() }

func (a *App) newTermPane() *termPane {
	tp := &termPane{app: a, title: widget.NewLabel(tr("Terminal"))}
	tp.title.TextStyle.Bold = true
	tp.title.Truncation = fyne.TextTruncateEllipsis
	var names []string
	for _, sh := range platform.Shells() {
		names = append(names, sh.Name)
	}
	tp.shellSel = widget.NewSelect(names, func(n string) {
		if a.cfg.TermShell != n {
			a.cfg.TermShell = n
		}
	})
	tp.shellSel.SetSelected(platform.FindShell(a.cfg.TermShell).Name)
	newBtn := widget.NewButtonWithIcon("", theme.ContentAddIcon(), func() { tp.newSession(tp.shellSel.Selected) })
	syncBtn := widget.NewButtonWithIcon(tr("Go to panel folder"), theme.MailForwardIcon(), func() {
		if s := tp.current(); s != nil {
			s.cdToPanel(true)
		}
	})
	toPanelBtn := widget.NewButtonWithIcon(tr("Open in panel"), theme.FolderOpenIcon(), func() {
		if s := tp.current(); s != nil {
			if d := s.dir(); d != "" {
				a.navigateAddress(a.activePanel(), d)
			}
		}
	})
	extBtn := widget.NewButtonWithIcon("", theme.ComputerIcon(), func() { a.openExternalTerminal() })
	closeBtn := widget.NewButtonWithIcon("", theme.CancelIcon(), func() { tp.hide() })
	for _, b := range []*widget.Button{newBtn, syncBtn, toPanelBtn, extBtn, closeBtn} {
		b.Importance = widget.LowImportance
	}
	header := container.NewBorder(nil, nil, widget.NewIcon(theme.ComputerIcon()),
		container.NewHBox(tp.shellSel, newBtn, syncBtn, toPanelBtn, extBtn, closeBtn), tp.title)
	tp.tabs = container.NewDocTabs()
	tp.tabs.CreateTab = func() *container.TabItem {
		s := tp.makeSession(tp.shellSel.Selected)
		return s.item
	}
	tp.tabs.OnSelected = func(it *container.TabItem) {
		if s := tp.byItem(it); s != nil {
			tp.updateTitle()
			a.win.Canvas().Focus(s.term)
		}
	}
	tp.tabs.OnClosed = func(it *container.TabItem) {
		if s := tp.byItem(it); s != nil {
			tp.removeSession(s, false)
		}
	}
	holder := container.New(&smallLayout{}, tp.tabs)
	tp.box = container.NewBorder(container.NewVBox(widget.NewSeparator(), header), nil, nil, nil, holder)
	return tp
}

func (tp *termPane) byItem(it *container.TabItem) *termSession {
	for _, s := range tp.sessions {
		if s.item == it {
			return s
		}
	}
	return nil
}

// current returns the session in the selected tab.
func (tp *termPane) current() *termSession {
	return tp.byItem(tp.tabs.Selected())
}

func (tp *termPane) updateTitle() {
	s := tp.current()
	if s == nil {
		tp.title.SetText(tr("Terminal"))
		return
	}
	t := s.title
	if t == "" {
		t = s.dir()
	}
	tp.title.SetText(s.shell.Name + " — " + t)
}

// newSession opens a tab with a new shell and focuses it.
func (tp *termPane) newSession(shell string) *termSession {
	s := tp.makeSession(shell)
	tp.tabs.Append(s.item)
	tp.tabs.Select(s.item)
	if !tp.shown {
		tp.show()
	}
	tp.app.win.Canvas().Focus(s.term)
	return s
}

// makeSession creates a session and starts its shell in the active panel's folder.
func (tp *termPane) makeSession(shellName string) *termSession {
	a := tp.app
	s := &termSession{tp: tp, shell: platform.FindShell(shellName), cols: 80, rows: 24}
	t := terminal.New()
	s.term = t
	s.item = container.NewTabItem(s.shell.Name, t)
	tp.sessions = append(tp.sessions, s)
	dir, ok := a.activePanel().currentDirLocal()
	if !ok {
		dir = vfs.HomeDir()
	}
	s.lastDir = dir
	t.SetStartDir(dir)
	t.SetReadWriter(terminal.ReadWriterConfiguratorFunc(func(r io.Reader, w io.WriteCloser) (io.Reader, io.WriteCloser) {
		return r, &keyFilter{w: w, toggle: tp.toggle}
	}))
	cfg := make(chan terminal.Config, 8)
	t.AddListener(cfg)
	go func() {
		for c := range cfg {
			c := c
			uiDo(func() {
				if c.PWD != "" {
					s.pwd = c.PWD
				}
				s.title = c.Title
				if c.Columns > 0 && c.Rows > 0 && (int(c.Columns) != s.cols || int(c.Rows) != s.rows) {
					s.cols, s.rows = int(c.Columns), int(c.Rows)
					if s.pty != nil {
						s.pty.Resize(s.cols, s.rows)
					}
				}
				label := s.shell.Name
				if d := s.dir(); d != "" {
					label += " · " + vfs.Base(strings.ReplaceAll(d, `\`, "/"))
				}
				if s.item.Text != label {
					s.item.Text = label
					tp.tabs.Refresh()
				}
				if tp.current() == s {
					tp.updateTitle()
				}
			})
		}
	}()
	s.running = true
	go s.run(dir, cfg)
	return s
}

func (s *termSession) run(dir string, cfg chan terminal.Config) {
	// wait until the widget is laid out so the shell starts with the right size
	for i := 0; i < 100; i++ {
		var ok bool
		uiDoWait(func() { ok = s.term.Size().Width > 0 })
		if ok {
			break
		}
		timeSleep(30)
	}
	var cols, rows int
	uiDoWait(func() { cols, rows = s.cols, s.rows })
	p, err := platform.StartShell(s.shell, dir, cols, rows)
	if err == nil {
		uiDoWait(func() { s.pty = p })
		err = s.term.RunWithConnection(p, p)
		p.Close()
	}
	uiDo(func() {
		s.term.RemoveListener(cfg)
		s.running = false
		if err != nil {
			s.tp.app.showError(fmt.Errorf(tr("%s: %w"), s.shell.Name, err))
		}
		// the shell exited (e.g. "exit"): close its tab
		s.tp.removeSession(s, true)
	})
}

// removeSession forgets a session; fromShell means its tab is still shown.
func (tp *termPane) removeSession(s *termSession, fromShell bool) {
	for i, o := range tp.sessions {
		if o == s {
			tp.sessions = append(tp.sessions[:i], tp.sessions[i+1:]...)
			break
		}
	}
	if s.running {
		s.running = false
		s.term.Close()
		if s.pty != nil {
			s.pty.Close()
		}
	}
	if fromShell {
		for _, it := range tp.tabs.Items {
			if it == s.item {
				tp.tabs.Remove(it)
				break
			}
		}
	}
	if len(tp.sessions) == 0 {
		tp.hide()
		return
	}
	tp.updateTitle()
	if tp.shown {
		if c := tp.current(); c != nil {
			tp.app.win.Canvas().Focus(c.term)
		}
	}
}

// dir returns the shell's working directory as best known.
func (s *termSession) dir() string {
	if s.pty != nil {
		if d := s.pty.Dir(); d != "" {
			return d
		}
	}
	if s.pwd != "" {
		return s.pwd
	}
	return s.lastDir
}

// send types a command line into the shell.
func (s *termSession) send(line string) {
	if !s.running || s.pty == nil {
		return
	}
	clear := s.shell.ClearLine()
	if strings.HasPrefix(clear, "\x1b") {
		// The Windows console reads Escape and the character right after it
		// as Alt+that key: "\x1bdocker …" reached PowerShell as "ocker …".
		// Escape goes first, the line a moment later.
		p := s.pty
		_, _ = p.Write([]byte(clear))
		go func() {
			timeSleep(150)
			_, _ = p.Write([]byte(line + "\r"))
		}()
		return
	}
	_, _ = s.pty.Write([]byte(clear + line + "\r"))
}

// cdToPanel makes the shell follow the active panel's folder.
func (s *termSession) cdToPanel(force bool) {
	dir, ok := s.tp.app.activePanel().currentDirLocal()
	if !ok || (!force && (dir == s.lastDir || dir == s.dir())) {
		return
	}
	s.lastDir = dir
	s.send(s.shell.CdCommand(dir))
}

func (tp *termPane) show() {
	a := tp.app
	a.unmaximizeDocs()
	if !tp.shown {
		tp.shown = true
		offset := a.cfg.TermSplit
		if offset < 0.2 || offset > 0.9 {
			offset = 0.70
		}
		a.vsplit = container.NewVSplit(a.split, tp.box)
		a.vsplit.Offset = offset
		a.center.Objects = []fyne.CanvasObject{a.vsplit}
		a.center.Refresh()
	}
	s := tp.current()
	if s == nil {
		s = tp.makeSession(tp.shellSel.Selected)
		tp.tabs.Append(s.item)
		tp.tabs.Select(s.item)
	} else {
		s.cdToPanel(false)
	}
	tp.updateTitle()
	a.win.Canvas().Focus(s.term)
}

func (tp *termPane) hide() {
	a := tp.app
	a.unmaximizeDocs()
	if tp.shown {
		if a.vsplit != nil {
			a.cfg.TermSplit = a.vsplit.Offset
		}
		tp.shown = false
		a.center.Objects = []fyne.CanvasObject{a.split}
		a.center.Refresh()
	}
	a.focusActive()
}

// termFocused reports whether a terminal of this pane has keyboard focus.
func (tp *termPane) termFocused() bool {
	f := tp.app.win.Canvas().Focused()
	for _, s := range tp.sessions {
		if f == s.term {
			return true
		}
	}
	return false
}

func (tp *termPane) toggle() {
	if tp.shown && (tp.termFocused() || len(tp.sessions) == 0) {
		tp.hide()
		return
	}
	tp.show()
}

// toggleVisible is used by mouse actions (buttons, menus): clicking moves
// focus away from the terminal, so the decision is based on visibility only.
func (tp *termPane) toggleVisible() {
	if tp.shown {
		tp.hide()
		return
	}
	tp.show()
}

// close stops all shells (on quit).
func (tp *termPane) close() {
	for _, s := range append([]*termSession(nil), tp.sessions...) {
		if s.running {
			s.running = false
			s.term.Close()
			if s.pty != nil {
				s.pty.Close()
			}
		}
	}
}

// runCommand types a command into the current shell, opening one if needed.
func (tp *termPane) runCommand(cmd string) {
	tp.show()
	s := tp.current()
	if s == nil {
		return
	}
	if s.pty != nil {
		s.cdToPanel(false)
		s.send(cmd)
		return
	}
	go func() { // the shell is starting
		for i := 0; i < 200; i++ {
			var ready bool
			uiDoWait(func() { ready = s.pty != nil })
			if ready {
				timeSleep(300)
				uiDo(func() { s.send(cmd) })
				return
			}
			timeSleep(50)
		}
	}()
}

// openExternalTerminal opens the system terminal emulator in the active folder.
func (a *App) openExternalTerminal() {
	if dir, ok := a.activePanel().currentDirLocal(); ok {
		if err := platform.OpenTerminal(dir); err != nil {
			a.showError(err)
		}
		return
	}
	a.info(tr("Terminal"), tr("A terminal can only be opened in a local folder."))
}

// smallLayout stretches its children but reports a small minimum size, so the
// terminal does not force the split to give it half of the window.
type smallLayout struct{}

func (smallLayout) MinSize([]fyne.CanvasObject) fyne.Size { return fyne.NewSize(100, 60) }
func (smallLayout) Layout(objs []fyne.CanvasObject, size fyne.Size) {
	for _, o := range objs {
		o.Move(fyne.NewPos(0, 0))
		o.Resize(size)
	}
}

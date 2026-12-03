package ui

import (
	"bytes"
	"io"
	"runtime"
	"strings"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"
	"github.com/fyne-io/terminal"

	"twinfm/internal/platform"
)

// f9Seq is what the terminal widget writes to the shell when F9 is pressed.
var f9Seq = []byte{0x1b, '[', '2', '0', '~'}

// termPane is the embedded terminal docked under the panels (toggled by F9).
type termPane struct {
	app     *App
	term    *terminal.Terminal
	box     fyne.CanvasObject
	title   *widget.Label
	shown   bool
	running bool
	lastDir string // last directory we cd'ed the shell into
	pwd     string // shell's working dir as reported by OSC 7, if supported
	holder  *fyne.Container
}

// keyFilter intercepts F9 so it toggles the pane instead of reaching the shell.
type keyFilter struct {
	w      io.WriteCloser
	toggle func()
}

func (k *keyFilter) Write(b []byte) (int, error) {
	if bytes.Equal(b, f9Seq) {
		fyne.Do(k.toggle)
		return len(b), nil
	}
	return k.w.Write(b)
}

func (k *keyFilter) Close() error { return k.w.Close() }

func (a *App) newTermPane() *termPane {
	tp := &termPane{app: a, title: widget.NewLabel("Terminal")}
	tp.title.TextStyle.Bold = true
	tp.title.Truncation = fyne.TextTruncateEllipsis
	syncBtn := widget.NewButtonWithIcon("Go to panel folder", theme.MailForwardIcon(), func() { tp.cdToPanel(true) })
	toPanelBtn := widget.NewButtonWithIcon("Open in panel", theme.FolderOpenIcon(), func() {
		if tp.pwd != "" {
			a.navigateAddress(a.activePanel(), tp.pwd)
		}
	})
	extBtn := widget.NewButtonWithIcon("", theme.ComputerIcon(), func() { a.openExternalTerminal() })
	closeBtn := widget.NewButtonWithIcon("", theme.CancelIcon(), func() { tp.hide() })
	for _, b := range []*widget.Button{syncBtn, toPanelBtn, extBtn, closeBtn} {
		b.Importance = widget.LowImportance
	}
	header := container.NewBorder(nil, nil, widget.NewIcon(theme.ComputerIcon()),
		container.NewHBox(syncBtn, toPanelBtn, extBtn, closeBtn), tp.title)
	holder := container.New(&smallLayout{})
	tp.box = container.NewBorder(container.NewVBox(widget.NewSeparator(), header), nil, nil, nil, holder)
	tp.holder = holder
	return tp
}

// start launches a new shell in the active panel's local folder.
func (tp *termPane) start() {
	t := terminal.New()
	tp.term = t
	tp.holder.Objects = []fyne.CanvasObject{t}
	tp.holder.Refresh()
	dir, ok := tp.app.activePanel().currentDirLocal()
	if !ok {
		dir = ""
	}
	if dir != "" {
		t.SetStartDir(dir)
		tp.lastDir = dir
	}
	t.SetReadWriter(terminal.ReadWriterConfiguratorFunc(func(r io.Reader, w io.WriteCloser) (io.Reader, io.WriteCloser) {
		return r, &keyFilter{w: w, toggle: tp.toggle}
	}))
	cfg := make(chan terminal.Config, 4)
	t.AddListener(cfg)
	go func() {
		for c := range cfg {
			c := c
			fyne.Do(func() {
				if c.PWD != "" {
					tp.pwd = c.PWD
				}
				if c.Title != "" {
					tp.title.SetText("Terminal — " + c.Title)
				} else if c.PWD != "" {
					tp.title.SetText("Terminal — " + c.PWD)
				}
			})
		}
	}()
	tp.running = true
	tp.title.SetText("Terminal — " + dir)
	go func() {
		err := t.RunLocalShell()
		fyne.Do(func() {
			t.RemoveListener(cfg)
			if tp.term != t {
				return
			}
			tp.running = false
			if err != nil {
				tp.app.showError(err)
			}
			// shell exited (e.g. "exit"): close the pane, a new shell starts next time
			tp.hide()
		})
	}()
}

func shellQuote(dir string) string {
	if runtime.GOOS == "windows" {
		return "Set-Location -LiteralPath '" + strings.ReplaceAll(dir, "'", "''") + "'"
	}
	return " cd -- '" + strings.ReplaceAll(dir, "'", `'\''`) + "'"
}

// cdToPanel makes the shell follow the active panel's folder.
func (tp *termPane) cdToPanel(force bool) {
	if !tp.running || tp.term == nil {
		return
	}
	dir, ok := tp.app.activePanel().currentDirLocal()
	if !ok || (!force && dir == tp.lastDir) {
		return
	}
	tp.lastDir = dir
	prefix := "\x15" // Ctrl+U: clear whatever is typed on the line
	if runtime.GOOS == "windows" {
		prefix = "\x1b" // Esc clears the line in PowerShell
	}
	_, _ = tp.term.Write([]byte(prefix + shellQuote(dir) + "\r"))
}

func (tp *termPane) show() {
	a := tp.app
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
	if !tp.running {
		tp.start()
	} else {
		tp.cdToPanel(false)
	}
	a.win.Canvas().Focus(tp.term)
}

func (tp *termPane) hide() {
	a := tp.app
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

func (tp *termPane) toggle() {
	if tp.shown && (tp.app.win.Canvas().Focused() == tp.term || !tp.running) {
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

func (tp *termPane) close() {
	if tp.term != nil && tp.running {
		tp.term.Close()
	}
}

// openExternalTerminal opens the system terminal emulator in the active folder.
func (a *App) openExternalTerminal() {
	if dir, ok := a.activePanel().currentDirLocal(); ok {
		if err := platform.OpenTerminal(dir); err != nil {
			a.showError(err)
		}
		return
	}
	a.info("Terminal", "A terminal can only be opened in a local folder.")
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

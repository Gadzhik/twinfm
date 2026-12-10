package ui

import (
	"errors"
	"fmt"
	"io"
	"os/exec"
	"path/filepath"
	"strings"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/dialog"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"
	"github.com/fyne-io/terminal"

	"twinfm/internal/platform"
)

// knownEditors are offered in the settings when installed. GUI editors open
// their own window; the others run in a terminal inside the panel.
var knownEditors = []struct {
	cmd string
	gui bool
}{
	{"nvim", false}, {"vim", false}, {"hx", false}, {"helix", false}, {"micro", false},
	{"nano", false}, {"emacs -nw", false}, {"kak", false},
	{"code", true}, {"codium", true}, {"zed", true}, {"subl", true}, {"gnome-text-editor", true},
	{"gedit", true}, {"kate", true}, {"mousepad", true}, {"xed", true}, {"notepad++", true}, {"notepad", true},
}

// splitCommand splits a command line into words; "..." and '...' group words.
func splitCommand(s string) []string {
	var out []string
	var cur strings.Builder
	var quote rune
	in := false
	for _, r := range s {
		switch {
		case quote != 0:
			if r == quote {
				quote = 0
			} else {
				cur.WriteRune(r)
			}
		case r == '"' || r == '\'':
			quote, in = r, true
		case r == ' ' || r == '\t':
			if in {
				out = append(out, cur.String())
				cur.Reset()
				in = false
			}
		default:
			cur.WriteRune(r)
			in = true
		}
	}
	if in {
		out = append(out, cur.String())
	}
	return out
}

// editorArgv builds the program and arguments for editing file: %f is
// replaced by the path, otherwise the path is appended.
func editorArgv(cmd, file string) (string, []string, error) {
	words := splitCommand(cmd)
	if len(words) == 0 {
		return "", nil, errors.New(tr("no editor command"))
	}
	path, err := exec.LookPath(words[0])
	if err != nil {
		return "", nil, fmt.Errorf(tr("editor %q not found"), words[0])
	}
	var args []string
	used := false
	for _, w := range words[1:] {
		if strings.Contains(w, "%f") {
			w = strings.ReplaceAll(w, "%f", file)
			used = true
		}
		args = append(args, w)
	}
	if !used {
		args = append(args, file)
	}
	return path, args, nil
}

// isGUIEditor guesses whether cmd opens its own window.
func isGUIEditor(cmd string) bool {
	words := splitCommand(cmd)
	if len(words) == 0 {
		return false
	}
	base := strings.ToLower(strings.TrimSuffix(filepath.Base(words[0]), ".exe"))
	base = strings.TrimSuffix(base, ".cmd")
	for _, k := range knownEditors {
		if strings.Fields(k.cmd)[0] == base {
			return k.gui && !strings.Contains(cmd, "-nw")
		}
	}
	return false
}

func (a *App) editorInWindow() bool {
	switch a.cfg.EditorMode {
	case "panel":
		return false
	case "window":
		return true
	}
	return isGUIEditor(a.cfg.Editor)
}

// openExternalEditor edits a local file with the configured editor.
func (a *App) openExternalEditor(file string) {
	prog, args, err := editorArgv(a.cfg.Editor, file)
	if err != nil {
		a.showError(err)
		return
	}
	if a.editorInWindow() {
		c := exec.Command(prog, args...)
		c.Dir = filepath.Dir(file)
		if err := c.Start(); err != nil {
			a.showError(err)
			return
		}
		go func() { _ = c.Wait() }()
		return
	}
	a.editInPanelTerminal(platform.Shell{Name: filepath.Base(prog), Path: prog, Args: args}, file)
}

// editInPanelTerminal runs a console editor in a terminal shown in the active
// panel; the frame closes when the editor exits.
func (a *App) editInPanelTerminal(sh platform.Shell, file string) {
	w := newDocFrame(a)
	t := terminal.New()
	var pty *platform.Pty
	cols, rows := 80, 24
	closeBtn := widget.NewButtonWithIcon("", theme.CancelIcon(), nil)
	maxBtn := widget.NewButtonWithIcon("", theme.ViewFullScreenIcon(), w.toggleMaximize)
	closeBtn.Importance, maxBtn.Importance = widget.LowImportance, widget.LowImportance
	header, _ := docHeader(sh.Name+" — "+filepath.Base(file), maxBtn, closeBtn)
	w.SetContent(container.NewBorder(header, nil, nil, nil, t))
	w.focusObj = t
	kill := func() {
		if pty != nil {
			pty.Close()
		}
	}
	closeBtn.OnTapped = func() {
		confirm(a.win, tr("Close editor"), tr("Stop ")+sh.Name+tr("? Unsaved changes in it are lost."), tr("Stop"), func(ok bool) {
			if ok {
				kill()
				w.forceClose()
			} else {
				w.focus()
			}
		})
	}
	w.closeIntercept = closeBtn.OnTapped
	w.onClosed = func() {
		kill()
		a.refreshBoth()
	}
	// the editor has all keys; F11 maximizes (editors rarely use it)
	t.SetReadWriter(terminal.ReadWriterConfiguratorFunc(func(r io.Reader, wr io.WriteCloser) (io.Reader, io.WriteCloser) {
		return r, &seqFilter{w: wr, seqs: map[string]func(){"\x1b[23~": w.toggleMaximize}}
	}))
	cfg := make(chan terminal.Config, 8)
	t.AddListener(cfg)
	go func() {
		for c := range cfg {
			c := c
			uiDo(func() {
				if c.Columns > 0 && c.Rows > 0 && (int(c.Columns) != cols || int(c.Rows) != rows) {
					cols, rows = int(c.Columns), int(c.Rows)
					if pty != nil {
						pty.Resize(cols, rows)
					}
				}
			})
		}
	}()
	a.activePanel().openDoc(w)
	w.focus()
	go func() {
		for i := 0; i < 100; i++ { // wait for the layout so the editor starts at the right size
			var ok bool
			uiDoWait(func() { ok = t.Size().Width > 0 })
			if ok {
				break
			}
			timeSleep(30)
		}
		timeSleep(60)
		var c, r int
		uiDoWait(func() { c, r = cols, rows })
		p, err := platform.StartShell(sh, filepath.Dir(file), c, r)
		if err == nil {
			uiDoWait(func() { pty = p })
			err = t.RunWithConnection(p, p)
			p.Close()
		}
		uiDo(func() {
			t.RemoveListener(cfg)
			if err != nil {
				a.showError(fmt.Errorf(tr("%s: %w"), sh.Name, err))
			}
			w.forceClose()
		})
	}()
}

// seqFilter intercepts whole key sequences written by the terminal widget.
type seqFilter struct {
	w    io.WriteCloser
	seqs map[string]func()
}

func (f *seqFilter) Write(b []byte) (int, error) {
	if fn, ok := f.seqs[string(b)]; ok {
		uiDo(fn)
		return len(b), nil
	}
	return f.w.Write(b)
}

func (f *seqFilter) Close() error { return f.w.Close() }

// showEditorSettings chooses what F4 opens.
func (a *App) showEditorSettings() {
	builtin := tr("Built-in (TwinFM)")
	opts := []string{builtin}
	for _, k := range knownEditors {
		if _, err := exec.LookPath(strings.Fields(k.cmd)[0]); err == nil {
			opts = append(opts, k.cmd)
		}
	}
	cmd := newDlgEntry()
	cmd.SetPlaceHolder(tr("e.g. nvim, code --wait, hx %f"))
	cmd.SetText(a.cfg.Editor)
	pick := widget.NewSelect(opts, func(s string) {
		if s == builtin {
			cmd.SetText("")
		} else {
			cmd.SetText(s)
		}
	})
	if a.cfg.Editor == "" {
		pick.Selected = builtin
	} else {
		for _, o := range opts {
			if o == a.cfg.Editor {
				pick.Selected = o
			}
		}
	}
	modes := []string{tr("Auto"), tr("In the panel (terminal)"), tr("Separate window")}
	modeKeys := []string{"auto", "panel", "window"}
	mode := widget.NewSelect(modes, nil)
	mode.SetSelectedIndex(0)
	for i, k := range modeKeys {
		if k == a.cfg.EditorMode {
			mode.SetSelectedIndex(i)
		}
	}
	note := widget.NewLabel(tr("F4 uses this editor for local files; Ctrl+Shift+F4 always opens the built-in one ") +
		tr("(Markdown preview included). Console editors (nvim, hx, nano…) run inside the panel, ") +
		tr("GUI editors (VS Code…) in their own window. %f in the command is the file path."))
	note.Wrapping = fyne.TextWrapWord
	d := dialog.NewForm(tr("Editor"), tr("Save"), tr("Cancel"), []*widget.FormItem{
		widget.NewFormItem(tr("Editor"), pick),
		widget.NewFormItem(tr("Command"), cmd),
		widget.NewFormItem(tr("Open"), mode),
		widget.NewFormItem("", note),
	}, func(ok bool) {
		if ok {
			c := strings.TrimSpace(cmd.Text)
			if c != "" {
				if _, _, err := editorArgv(c, "x"); err != nil {
					showErrorIn(a.win, err, a.focusActive)
					return
				}
			}
			a.cfg.Editor = c
			a.cfg.EditorMode = modeKeys[mode.SelectedIndex()]
			if a.cfg.EditorMode == "auto" {
				a.cfg.EditorMode = ""
			}
			_ = a.cfg.Save()
		}
		a.focusActive()
	}, a.win)
	d.Resize(fyne.NewSize(560, 340))
	armForm(a.win, d, cmd, cmd)
}

package ui

import (
	"errors"
	"fmt"
	"runtime"
	"sort"
	"strings"
	"time"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/dialog"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"

	"twinfm/internal/config"
	"twinfm/internal/platform"
	"twinfm/internal/vfs"
)

// ---------------------------------------------------------------- key capture

// keyCapture is a focusable widget that records the next key combination.
type keyCapture struct {
	widget.Label
	onKey func(string)
}

func newKeyCapture(onKey func(string)) *keyCapture {
	k := &keyCapture{onKey: onKey}
	k.Text = tr("Press a key combination…")
	k.Alignment = fyne.TextAlignCenter
	k.TextStyle.Bold = true
	k.ExtendBaseWidget(k)
	return k
}

func (k *keyCapture) FocusGained()     {}
func (k *keyCapture) FocusLost()       {}
func (k *keyCapture) TypedRune(rune)   {}
func (k *keyCapture) AcceptsTab() bool { return true }
func (k *keyCapture) TypedKey(ev *fyne.KeyEvent) {
	switch ev.Name {
	case "LeftShift", "RightShift", "LeftControl", "RightControl", "LeftAlt", "RightAlt", "LeftSuper", "RightSuper":
		return
	}
	k.set(modString(currentModifiers()) + string(ev.Name))
}
func (k *keyCapture) TypedShortcut(s fyne.Shortcut) { k.set(shortcutKey(s)) }
func (k *keyCapture) Tapped(*fyne.PointEvent) {
	if c := fyne.CurrentApp().Driver().CanvasForObject(k); c != nil {
		c.Focus(k)
	}
}

func (k *keyCapture) set(key string) {
	key = normalizeKey(key)
	k.SetText(key)
	if k.onKey != nil {
		k.onKey(key)
	}
}

// askKey shows a dialog that captures one key combination.
func (a *App) askKey(parent fyne.Window, title string, done func(string)) {
	var got string
	conflict := widget.NewLabel("")
	conflict.Wrapping = fyne.TextWrapWord
	kc := newKeyCapture(func(k string) {
		got = k
		conflict.SetText("")
		if id, ok := a.bindings[k]; ok {
			name := id
			if act := actionByID(id); act != nil {
				name = act.Title
			}
			conflict.SetText(fmt.Sprintf(tr("Currently used by “%s” — it will be reassigned."), name))
		}
	})
	content := container.NewVBox(widget.NewLabel(title), kc, conflict)
	d := dialog.NewCustomConfirm(tr("Set key"), tr("OK"), tr("Cancel"), content, func(ok bool) {
		if ok && got != "" {
			done(got)
		}
	}, parent)
	d.Resize(fyne.NewSize(420, 200))
	d.Show()
	parent.Canvas().Focus(kc)
}

// ---------------------------------------------------------------- hotkeys window

// setKeys stores keys for an action, removing them from any other action.
func (a *App) setKeys(id string, keys []string) {
	if a.cfg.Hotkeys == nil {
		a.cfg.Hotkeys = map[string]string{}
	}
	for _, k := range keys {
		if other, ok := a.bindings[k]; ok && other != id {
			if strings.HasPrefix(other, "user:") {
				for i, uc := range a.cfg.UserCommands {
					if "user:"+uc.Name == other {
						a.cfg.UserCommands[i].Keys = strings.Join(remove(splitKeys(uc.Keys), k), ", ")
					}
				}
			} else {
				a.cfg.Hotkeys[other] = strings.Join(remove(a.keysFor(other), k), ", ")
			}
		}
	}
	if strings.HasPrefix(id, "user:") {
		for i, uc := range a.cfg.UserCommands {
			if "user:"+uc.Name == id {
				a.cfg.UserCommands[i].Keys = strings.Join(keys, ", ")
			}
		}
	} else {
		a.cfg.Hotkeys[id] = strings.Join(keys, ", ")
		if act := actionByID(id); act != nil && strings.Join(act.Defaults, ", ") == a.cfg.Hotkeys[id] {
			delete(a.cfg.Hotkeys, id) // back to default
		}
	}
	a.applyKeyChanges()
}

func remove(list []string, x string) []string {
	var out []string
	for _, v := range list {
		if v != x {
			out = append(out, v)
		}
	}
	return out
}

func (a *App) applyKeyChanges() {
	a.rebuildBindings()
	a.setMainMenu()
	_ = a.cfg.Save()
}

func (a *App) showHotkeys() {
	w := newDocFrame(a)
	w.title = tr("Hotkeys")
	filter := newDlgEntry()
	filter.onEsc = w.Close
	filter.SetPlaceHolder(tr("filter…"))
	var shown []Action
	refilter := func() {
		shown = nil
		q := strings.ToLower(filter.Text)
		for _, act := range a.hotkeyActions() {
			keys := strings.ToLower(strings.Join(a.keysFor(act.ID), " "))
			if q == "" || strings.Contains(strings.ToLower(act.Title), q) || strings.Contains(keys, q) || strings.Contains(strings.ToLower(trGroup(act.Group)), q) {
				shown = append(shown, act)
			}
		}
	}
	refilter()
	sel := -1
	list := widget.NewList(func() int { return len(shown) },
		func() fyne.CanvasObject {
			keys := widget.NewLabel("")
			keys.TextStyle.Monospace = true
			return container.NewBorder(nil, nil, nil, keys, widget.NewLabel(""))
		},
		func(i widget.ListItemID, o fyne.CanvasObject) {
			c := o.(*fyne.Container)
			act := shown[i]
			c.Objects[0].(*widget.Label).SetText(trGroup(act.Group) + " › " + act.Title)
			ks := a.keysFor(act.ID)
			txt := strings.Join(ks, "  ")
			if txt == "" {
				txt = "—"
			}
			if _, custom := a.cfg.Hotkeys[act.ID]; custom {
				txt += "  *"
			}
			c.Objects[1].(*widget.Label).SetText(txt)
		})
	list.OnSelected = func(i widget.ListItemID) { sel = i }
	filter.OnChanged = func(string) { refilter(); sel = -1; list.UnselectAll(); list.Refresh() }

	current := func() *Action {
		if sel < 0 || sel >= len(shown) {
			return nil
		}
		return &shown[sel]
	}
	setBtn := widget.NewButton(tr("Set key…"), func() {
		act := current()
		if act == nil {
			return
		}
		a.askKey(a.win, tr("New key for “")+act.Title+"”", func(k string) {
			a.setKeys(act.ID, []string{k})
			list.Refresh()
		})
	})
	addBtn := widget.NewButton(tr("Add key…"), func() {
		act := current()
		if act == nil {
			return
		}
		a.askKey(a.win, tr("Additional key for “")+act.Title+"”", func(k string) {
			a.setKeys(act.ID, append(a.keysFor(act.ID), k))
			list.Refresh()
		})
	})
	clearBtn := widget.NewButton(tr("Clear"), func() {
		if act := current(); act != nil {
			a.setKeys(act.ID, nil)
			list.Refresh()
		}
	})
	defBtn := widget.NewButton(tr("Default"), func() {
		if act := current(); act != nil {
			delete(a.cfg.Hotkeys, act.ID)
			a.applyKeyChanges()
			list.Refresh()
		}
	})
	resetAll := widget.NewButton(tr("Reset all"), func() {
		confirm(a.win, tr("Hotkeys"), tr("Reset all hotkeys to defaults?"), tr("Reset"), func(ok bool) {
			if ok {
				a.cfg.Hotkeys = nil
				a.applyKeyChanges()
				list.Refresh()
			}
		})
	})
	note := widget.NewLabel(tr("Navigation keys (arrows, Enter, Backspace, Tab, Insert, Space, Esc) are fixed. * = changed."))
	note.Wrapping = fyne.TextWrapWord
	bottom := container.NewVBox(note, container.NewHBox(setBtn, addBtn, clearBtn, defBtn, resetAll))
	w.SetContent(container.NewBorder(filter, bottom, nil, nil, list))
	docEsc(w)
	w.owner = list
	w.focusObj = filter // typing filters right away, Esc closes
	a.activePanel().other().openDoc(w)
	w.focus()
}

// docEsc closes a tool shown in a panel on Esc when no widget took the
// key (after a click on a button).
func docEsc(w *docFrame) {
	w.onKey = func(ev *fyne.KeyEvent) {
		if ev.Name == fyne.KeyEscape {
			w.Close()
		}
	}
}

// ---------------------------------------------------------------- user commands

func shellQuoteArg(s string) string {
	if runtime.GOOS == "windows" {
		return `"` + strings.ReplaceAll(s, `"`, `\"`) + `"`
	}
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

// expandCommand substitutes placeholders with the panels' state.
func (a *App) expandCommand(cmd string) (string, string, error) {
	return a.expandCommandIn(a.activePanel(), cmd)
}

// expandCommandIn takes the files from p and its other panel.
func (a *App) expandCommandIn(p *Panel, cmd string) (string, string, error) {
	dir, ok := p.currentDirLocal()
	if !ok {
		return "", "", errors.New(tr("user commands run only in local folders"))
	}
	t := p.tab()
	lp := t.fs.(vfs.LocalPather)
	var name, full string
	if e, ok := t.current(); ok && e.Name != ".." {
		name, full = e.Name, lp.LocalPath(t.fs.Join(t.path, e.Name))
	}
	var sel []string
	for _, it := range p.selectedItems() {
		sel = append(sel, shellQuoteArg(lp.LocalPath(it.Path)))
	}
	otherDir, otherCur := "", ""
	if od, ok := p.other().currentDirLocal(); ok {
		otherDir = od
		ot := p.other().tab()
		if e, ok := ot.current(); ok && e.Name != ".." {
			otherCur = ot.fs.(vfs.LocalPather).LocalPath(ot.fs.Join(ot.path, e.Name))
		}
	}
	r := strings.NewReplacer(
		"%%", "%",
		"%p", shellQuoteArg(dir),
		"%n", shellQuoteArg(name),
		"%f", shellQuoteArg(full),
		"%s", strings.Join(sel, " "),
		"%o", shellQuoteArg(otherDir),
		"%O", shellQuoteArg(otherCur),
	)
	return r.Replace(cmd), dir, nil
}

func (a *App) runUserCommand(uc config.UserCommand) {
	a.runUserCommandIn(a.activePanel(), uc)
}

// runUserCommandIn runs uc on the files of p (User commands' Run: the
// panel it was opened from, not the one it is shown in).
func (a *App) runUserCommandIn(p *Panel, uc config.UserCommand) {
	cmd, dir, err := a.expandCommandIn(p, uc.Command)
	if err != nil {
		a.showError(err)
		return
	}
	switch uc.Mode {
	case "terminal":
		a.term.runCommand(cmd)
	case "background":
		go func() {
			out, err := platform.RunShell(dir, cmd)
			if err != nil {
				uiDo(func() { a.showError(fmt.Errorf(tr("%s: %v\n%s"), uc.Name, err, out)) })
			}
			uiDo(a.refreshBoth)
		}()
	default: // output
		go func() {
			out, err := platform.RunShell(dir, cmd)
			uiDo(func() {
				if err != nil {
					out += "\n" + err.Error()
				}
				a.showText(uc.Name+" — "+cmd, out)
				a.refreshBoth()
			})
		}()
	}
}

func (a *App) showUserCommands() {
	w := newDocFrame(a)
	w.title = tr("User commands")
	cmds := a.cfg.UserCommands
	sel := -1
	name := widget.NewEntry()
	command := widget.NewMultiLineEntry()
	command.SetMinRowsVisible(3)
	command.TextStyle.Monospace = true
	keys := widget.NewEntry()
	keys.SetPlaceHolder(tr("e.g. Ctrl+Alt+G (optional)"))
	mode := widget.NewSelect([]string{"output", "terminal", "background"}, nil)
	mode.SetSelected("output")
	var list *widget.List
	list = widget.NewList(func() int { return len(cmds) },
		func() fyne.CanvasObject { return widget.NewLabel("") },
		func(i widget.ListItemID, o fyne.CanvasObject) {
			txt := cmds[i].Name
			if cmds[i].Keys != "" {
				txt += "   (" + cmds[i].Keys + ")"
			}
			o.(*widget.Label).SetText(txt)
		})
	list.OnSelected = func(i widget.ListItemID) {
		sel = i
		name.SetText(cmds[i].Name)
		command.SetText(cmds[i].Command)
		keys.SetText(cmds[i].Keys)
		if cmds[i].Mode == "" {
			mode.SetSelected("output")
		} else {
			mode.SetSelected(cmds[i].Mode)
		}
	}
	keyBtn := widget.NewButton(tr("Capture…"), func() {
		a.askKey(a.win, tr("Key for this command"), func(k string) { keys.SetText(k) })
	})
	commit := func() {
		a.cfg.UserCommands = cmds
		a.rebuildBindings()
		a.setMainMenu()
		_ = a.cfg.Save()
		list.Refresh()
	}
	save := widget.NewButton(tr("Save"), func() {
		n := strings.TrimSpace(name.Text)
		if n == "" || strings.TrimSpace(command.Text) == "" {
			showErrorIn(a.win, errors.New(tr("name and command are required")), nil)
			return
		}
		uc := config.UserCommand{Name: n, Command: command.Text, Keys: strings.Join(splitKeys(keys.Text), ", "), Mode: mode.Selected}
		// keys taken from other actions are reassigned
		for _, k := range splitKeys(uc.Keys) {
			if other, ok := a.bindings[k]; ok && other != "user:"+n && !strings.HasPrefix(other, "user:") {
				if a.cfg.Hotkeys == nil {
					a.cfg.Hotkeys = map[string]string{}
				}
				a.cfg.Hotkeys[other] = strings.Join(remove(a.keysFor(other), k), ", ")
			}
		}
		if sel >= 0 && sel < len(cmds) {
			cmds[sel] = uc
		} else {
			for _, c := range cmds {
				if c.Name == n {
					showErrorIn(a.win, fmt.Errorf(tr("a command named %q exists"), n), nil)
					return
				}
			}
			cmds = append(cmds, uc)
			sel = len(cmds) - 1
		}
		sort.SliceStable(cmds, func(i, j int) bool { return cmds[i].Name < cmds[j].Name })
		commit()
	})
	save.Importance = widget.HighImportance
	newBtn := widget.NewButton(tr("New"), func() {
		sel = -1
		list.UnselectAll()
		name.SetText("")
		command.SetText("")
		keys.SetText("")
		mode.SetSelected("output")
	})
	del := widget.NewButton(tr("Delete"), func() {
		if sel < 0 || sel >= len(cmds) {
			return
		}
		cmds = append(cmds[:sel], cmds[sel+1:]...)
		sel = -1
		list.UnselectAll()
		commit()
	})
	run := widget.NewButton(tr("Run"), func() {
		uc := config.UserCommand{Name: name.Text, Command: command.Text, Mode: mode.Selected}
		from := w.from
		if from == nil || from == w.panel {
			from = a.activePanel()
		}
		a.runUserCommandIn(from, uc)
	})
	help := widget.NewLabel(tr("%p folder   %n name   %f full path   %s selected (quoted)   %o other folder   %O other cursor path   %% percent\n") +
		tr("Example: git -C %p log --oneline -20      ffmpeg -i %f %f.mp3      code %s"))
	help.Wrapping = fyne.TextWrapWord
	help.TextStyle.Monospace = true
	form := widget.NewForm(
		widget.NewFormItem(tr("Name"), name),
		widget.NewFormItem(tr("Command"), command),
		widget.NewFormItem(tr("Keys"), container.NewBorder(nil, nil, nil, keyBtn, keys)),
		widget.NewFormItem(tr("Run in"), mode),
	)
	right := container.NewBorder(nil, container.NewHBox(newBtn, save, del, run), nil, nil, container.NewVBox(form, help))
	split := container.NewHSplit(list, right)
	split.Offset = 0.3
	closeB := widget.NewButtonWithIcon("", theme.CancelIcon(), w.Close)
	closeB.Importance = widget.LowImportance
	top, _ := docHeader(tr("User commands"), closeB)
	w.SetContent(container.NewBorder(top, nil, nil, nil, split))
	docEsc(w)
	w.owner = list
	a.activePanel().other().openDoc(w)
	w.toggleMaximize() // the list and the form side by side need the width
}

func timeSleep(ms int) { time.Sleep(time.Duration(ms) * time.Millisecond) }

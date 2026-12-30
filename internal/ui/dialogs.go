package ui

import (
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strings"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/dialog"
	"fyne.io/fyne/v2/driver/desktop"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"

	"twinfm/internal/vfs"
)

// Dialogs in Fyne do not react to Enter / Escape on their own and the plain
// Entry swallows both keys. The helpers here make every dialog usable from
// the keyboard: it receives focus when shown, Enter confirms, Escape cancels.

// dlgEntry is an Entry that reports Enter and Escape to its dialog.
type dlgEntry struct {
	widget.Entry
	onEnter func()
	onEsc   func()
	keys    map[fyne.KeyName]func() // extra keys (e.g. F2 in the copy dialog)
	// ctrlEnter, when set, runs on Ctrl+Enter (a multi-line entry keeps
	// plain Enter for new lines)
	ctrlEnter func()
	ctrlKeys  map[fyne.KeyName]func() // other Ctrl+key commands of the dialog
	altKeys   map[fyne.KeyName]func() // Alt+key commands of the dialog (the OSINT panel's Alt+Left: back)
	// tabTo, when set, is what Tab does (in a panel's view: to the other
	// panel), instead of Fyne moving the focus to the next widget, which
	// may be a toolbar button that then takes Escape and F10 for nothing
	tabTo func()
}

func (e *dlgEntry) AcceptsTab() bool {
	_, own := e.keys[fyne.KeyTab]
	return own || e.tabTo != nil || e.Entry.AcceptsTab()
}

func (e *dlgEntry) TypedShortcut(s fyne.Shortcut) {
	if cs, ok := s.(*desktop.CustomShortcut); ok && e.ctrlEnter != nil && cs.Modifier == fyne.KeyModifierControl &&
		(cs.KeyName == fyne.KeyReturn || cs.KeyName == fyne.KeyEnter) {
		e.ctrlEnter()
		return
	}
	if cs, ok := s.(*desktop.CustomShortcut); ok && cs.Modifier == fyne.KeyModifierControl {
		if f, ok := e.ctrlKeys[cs.KeyName]; ok {
			f()
			return
		}
	}
	if cs, ok := s.(*desktop.CustomShortcut); ok && cs.Modifier == fyne.KeyModifierAlt {
		if f, ok := e.altKeys[cs.KeyName]; ok {
			f()
			return
		}
	}
	// an entry does nothing with Alt: the window's Alt+Shift+… commands
	// (OSINT, My data, switching the AI) work while typing too
	if cs, ok := s.(*desktop.CustomShortcut); ok && cs.Modifier&fyne.KeyModifierAlt != 0 && altShortcut != nil && altShortcut(s) {
		return
	}
	e.Entry.TypedShortcut(s)
}

// altShortcut runs a bound window command with Alt from an entry; false
// when nothing is bound to it. The App sets it.
var altShortcut func(fyne.Shortcut) bool

func newDlgEntry() *dlgEntry {
	e := &dlgEntry{}
	e.ExtendBaseWidget(e)
	return e
}

// dlgSelectEntry is a SelectEntry (text with a list to pick from) that gives
// Escape and Enter to its dialog: a plain one keeps them, so Escape did not
// close the dialog while the cursor was in it.
type dlgSelectEntry struct {
	widget.SelectEntry
	onEnter, onEsc func()
}

func newDlgSelectEntry(options []string) *dlgSelectEntry {
	e := &dlgSelectEntry{}
	e.ExtendBaseWidget(e)
	e.SetOptions(options)
	return e
}

func (e *dlgSelectEntry) TypedKey(ev *fyne.KeyEvent) {
	switch {
	case ev.Name == fyne.KeyEscape && e.onEsc != nil:
		e.onEsc()
	case (ev.Name == fyne.KeyReturn || ev.Name == fyne.KeyEnter) && e.onEnter != nil:
		e.onEnter()
	default:
		e.SelectEntry.TypedKey(ev)
	}
}

func newDlgPassword() *dlgEntry {
	e := newDlgEntry()
	e.Password = true
	return e
}

func (e *dlgEntry) TypedKey(ev *fyne.KeyEvent) {
	if f, ok := e.keys[ev.Name]; ok {
		f()
		return
	}
	switch ev.Name {
	case fyne.KeyTab:
		if e.tabTo != nil && !e.MultiLine {
			e.tabTo()
			return
		}
	case fyne.KeyEscape:
		if e.onEsc != nil {
			e.onEsc()
			return
		}
	case fyne.KeyReturn, fyne.KeyEnter:
		if !e.MultiLine && e.onEnter != nil {
			e.onEnter()
			return
		}
	}
	e.Entry.TypedKey(ev)
}

// selectRange selects runes [from, to) as if the user had used Shift+arrows.
func (e *dlgEntry) selectRange(from, to int) {
	n := len([]rune(e.Text))
	from, to = max(0, min(from, n)), max(0, min(to, n))
	e.CursorRow, e.CursorColumn = 0, from
	e.Refresh()
	if to == from {
		return
	}
	e.KeyDown(&fyne.KeyEvent{Name: desktop.KeyShiftLeft})
	for i := from; i < to; i++ {
		e.Entry.TypedKey(&fyne.KeyEvent{Name: fyne.KeyRight})
	}
	e.KeyUp(&fyne.KeyEvent{Name: desktop.KeyShiftLeft})
}

// keyCatcher is an invisible focusable widget for dialogs without text
// fields, so that Enter and Escape still work.
type keyCatcher struct {
	widget.BaseWidget
	onEnter func()
	onEsc   func()
	runes   map[rune]func()         // extra single-letter answers (lower case)
	keys    map[fyne.KeyName]func() // other keys (the theme list's Up and Down)
	// other, when set, gets every typed character runes does not take, and
	// Y / N mean nothing: a dialog that must not be answered by typing
	other func(r rune)
}

func newKeyCatcher() *keyCatcher {
	k := &keyCatcher{}
	k.ExtendBaseWidget(k)
	return k
}

func (k *keyCatcher) CreateRenderer() fyne.WidgetRenderer {
	return widget.NewSimpleRenderer(container.NewWithoutLayout())
}
func (k *keyCatcher) MinSize() fyne.Size { return fyne.NewSize(0, 0) }
func (k *keyCatcher) FocusGained()       {}
func (k *keyCatcher) FocusLost()         {}
func (k *keyCatcher) TypedRune(r rune) {
	if k.runes != nil {
		if f, ok := k.runes[[]rune(strings.ToLower(string(r)))[0]]; ok {
			f()
			return
		}
	}
	if k.other != nil {
		k.other(r)
		return
	}
	switch r {
	case 'y', 'Y', 'д', 'Д':
		if k.onEnter != nil {
			k.onEnter()
		}
	case 'n', 'N', 'н', 'Н':
		if k.onEsc != nil {
			k.onEsc()
		}
	}
}
func (k *keyCatcher) TypedKey(ev *fyne.KeyEvent) {
	if f, ok := k.keys[ev.Name]; ok {
		f()
		return
	}
	switch ev.Name {
	case fyne.KeyReturn, fyne.KeyEnter:
		if k.onEnter != nil {
			k.onEnter()
		}
	case fyne.KeyEscape:
		if k.onEsc != nil {
			k.onEsc()
		}
	}
}

// armForm wires all dlgEntries of a form dialog (Enter submits, Escape
// cancels), shows it and focuses the first field.
func armForm(win fyne.Window, d *dialog.FormDialog, first fyne.Focusable, entries ...*dlgEntry) {
	for _, e := range entries {
		e.onEnter = d.Submit
		e.onEsc = d.Dismiss
	}
	showDialog(win, d)
	if first != nil {
		win.Canvas().Focus(first)
	}
}

// withKeys adds a key catcher to custom dialog content. Call focus() after Show.
func withKeys(content fyne.CanvasObject, onEnter, onEsc func()) (fyne.CanvasObject, *keyCatcher) {
	k := newKeyCatcher()
	k.onEnter, k.onEsc = onEnter, onEsc
	return container.NewStack(k, content), k
}

// keysBack: a radio button clicked keeps the keys, and it does not take
// Enter, so after a choice they go back to the field whose Enter does the
// dialog (to(), nil for none). Set it after rg.OnChanged.
func keysBack(win fyne.Window, rg *widget.RadioGroup, to func() fyne.Focusable) {
	prev := rg.OnChanged
	rg.OnChanged = func(s string) {
		if prev != nil {
			prev(s)
		}
		if f := to(); f != nil && win.Canvas().Focused() != f {
			win.Canvas().Focus(f)
		}
	}
}

// confirm shows a Yes/No dialog that answers to Enter / Escape / Y / N.
func confirm(win fyne.Window, title, msg, okText string, cb func(bool)) *dialog.ConfirmDialog {
	lbl := widget.NewLabel(msg)
	lbl.Wrapping = fyne.TextWrapWord
	var d *dialog.ConfirmDialog
	content, k := withKeys(lbl, func() { d.Confirm() }, func() { d.Dismiss() })
	if okText == "" {
		okText = tr("Yes")
	}
	d = dialog.NewCustomConfirm(title, okText, tr("No"), content, cb, win)
	// a wrapping label asks for one word's width: size the dialog by the text
	d.Resize(fyne.NewSize(min(messageWidth(msg), 520), 0))
	showDialog(win, d)
	win.Canvas().Focus(k)
	return d
}

// message shows an information/error dialog closed by Enter or Escape.
func message(win fyne.Window, title, msg string, onClosed func()) {
	lbl := widget.NewLabel(msg)
	lbl.Wrapping = fyne.TextWrapWord
	var d *dialog.CustomDialog
	content, k := withKeys(lbl, func() { d.Hide() }, func() { d.Hide() })
	d = dialog.NewCustom(title, tr("OK"), content, win)
	// a wrapping label asks for almost no width: size the dialog by the text
	d.Resize(fyne.NewSize(messageWidth(msg), 0))
	if onClosed != nil {
		d.SetOnClosed(onClosed)
	}
	showDialog(win, d)
	win.Canvas().Focus(k)
}

func showErrorIn(win fyne.Window, err error, onClosed func()) {
	if err == nil {
		return
	}
	msg := err.Error()
	switch {
	case errors.Is(err, vfs.ErrNeedPassword):
		msg = tr("The archive is protected by a password: open it again (go up and Enter) to give the password.")
	case errors.Is(err, vfs.ErrBadPassword):
		msg = tr("The password of the archive is wrong.")
	}
	message(win, tr("Error"), msg, onClosed)
}

// showCustom shows a dialog with a single close button that Escape closes.
func showCustom(win fyne.Window, title, dismiss string, content fyne.CanvasObject, size fyne.Size, onClosed func()) *dialog.CustomDialog {
	var d *dialog.CustomDialog
	c, k := withKeys(content, func() { d.Hide() }, func() { d.Hide() })
	d = dialog.NewCustom(title, dismiss, c, win)
	if size.Width > 0 {
		d.Resize(size)
	}
	if onClosed != nil {
		d.SetOnClosed(onClosed)
	}
	showDialog(win, d)
	win.Canvas().Focus(k)
	return d
}

// escDialogs maps the overlay of each shown dialog to what Escape does to
// it. Escape normally reaches the dialog through its focused dlgEntry or
// keyCatcher; when nothing has the focus (nothing was focused yet, or a
// click dropped it) the window gets the key and closes the top dialog with
// dismissTop.
var escDialogs = map[fyne.CanvasObject]func(){}

// showDialog shows d and lets Escape dismiss it even without focus.
func showDialog(win fyne.Window, d dialog.Dialog) {
	d.Show()
	ov := win.Canvas().Overlays()
	for o := range escDialogs { // forget closed ones
		if !slices.Contains(ov.List(), o) {
			delete(escDialogs, o)
		}
	}
	if top := ov.Top(); top != nil {
		escDialogs[top] = d.Dismiss
		keysFree(win.Canvas(), top)
	}
}

// keysFree: Fyne's buttons, check boxes, lists to choose from and radio buttons
// keep the focus once clicked and take every key, Escape too, so a dialog
// whose check box was clicked no longer closed on Escape. Below o, after a
// change each lets the focus go (unless the change moved it on, as
// keysBack does): Escape then reaches the window, which closes the top
// dialog (dismissTop).
func keysFree(c fyne.Canvas, o fyne.CanvasObject) { keysHome(c, o, c.Unfocus) }

// keysHome is keysFree with the place the focus goes: a view shown in a
// panel takes it back itself, so that its Escape still closes it.
func keysHome(c fyne.Canvas, o fyne.CanvasObject, home func()) {
	free := func(mine func(fyne.Focusable) bool) {
		if f := c.Focused(); f != nil && mine(f) {
			home()
		}
	}
	switch w := o.(type) {
	case *widget.Check:
		prev := w.OnChanged
		w.OnChanged = func(b bool) {
			if prev != nil {
				prev(b)
			}
			free(func(f fyne.Focusable) bool { return f == w })
		}
	case *widget.Button:
		// in a view shown in a panel (Run, Compare) the window stays
		prev := w.OnTapped
		w.OnTapped = func() {
			if prev != nil {
				prev()
			}
			free(func(f fyne.Focusable) bool { return f == w })
		}
	case *widget.Select:
		prev := w.OnChanged
		w.OnChanged = func(s string) {
			if prev != nil {
				prev(s)
			}
			free(func(f fyne.Focusable) bool { return f == w })
		}
	case *widget.RadioGroup:
		prev := w.OnChanged
		w.OnChanged = func(s string) {
			if prev != nil {
				prev(s)
			}
			// its buttons are Fyne's own, not exported
			free(func(f fyne.Focusable) bool { return fmt.Sprintf("%T", f) == "*widget.radioItem" })
		}
	case *widget.PopUp:
		keysHome(c, w.Content, home)
	case *fyne.Container:
		for _, x := range w.Objects {
			keysHome(c, x, home)
		}
	case *container.Scroll:
		keysHome(c, w.Content, home)
	case *container.Split:
		keysHome(c, w.Leading, home)
		keysHome(c, w.Trailing, home)
	case *container.AppTabs:
		for _, t := range w.Items {
			keysHome(c, t.Content, home)
		}
	case *widget.Form:
		for _, it := range w.Items {
			keysHome(c, it.Widget, home)
		}
	default:
		// Fyne's own wrappers (the overlay a dialog is shown in is in an
		// internal package) keep what they wrap in a Content field
		if v := reflect.ValueOf(o); v.Kind() == reflect.Pointer && v.Elem().Kind() == reflect.Struct {
			if f := v.Elem().FieldByName("Content"); f.IsValid() && f.CanInterface() {
				if x, ok := f.Interface().(fyne.CanvasObject); ok && x != nil {
					keysHome(c, x, home)
				}
			}
		}
	}
}

// ctrlEnterDialogs are the main actions of dialogs without a focused
// entry: Ctrl+Enter does it while the dialog is on top.
var ctrlEnterDialogs = map[fyne.CanvasObject]func(){}

// onCtrlEnter gives the dialog just shown (the top overlay) a main action
// for Ctrl+Enter.
func onCtrlEnter(win fyne.Window, f func()) {
	ov := win.Canvas().Overlays()
	for o := range ctrlEnterDialogs {
		if !slices.Contains(ov.List(), o) {
			delete(ctrlEnterDialogs, o)
		}
	}
	if top := ov.Top(); top != nil {
		ctrlEnterDialogs[top] = f
	}
}

// ctrlEnterTop does the top dialog's main action, if it has one.
func ctrlEnterTop(win fyne.Window) bool {
	f, ok := ctrlEnterDialogs[win.Canvas().Overlays().Top()]
	if ok {
		f()
	}
	return ok
}

// dismissTop closes the top overlay if it is a dialog shown by showDialog.
func dismissTop(win fyne.Window) bool {
	top := win.Canvas().Overlays().Top()
	f, ok := escDialogs[top]
	if !ok || top == nil {
		return false
	}
	delete(escDialogs, top)
	f()
	return true
}

// messageWidth picks a dialog width that fits msg's longest line, within limits.
func messageWidth(msg string) float32 {
	var w float32
	for _, line := range strings.Split(msg, "\n") {
		w = max(w, fyne.MeasureText(line, theme.TextSize(), fyne.TextStyle{}).Width)
	}
	return min(max(w+4*theme.Padding()+16, 320), 640)
}

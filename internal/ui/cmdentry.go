package ui

import (
	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/driver/desktop"
	"fyne.io/fyne/v2/widget"
)

// cmdEntry is the command line under the panels. Escape goes back to the
// panel (what was typed stays), and the window's shortcuts with Ctrl or
// Alt (the command palette, Ctrl+J…) work from it as from the panel, but
// for the keys that edit text.
type cmdEntry struct {
	widget.Entry
	app *App
}

func newCmdEntry(a *App) *cmdEntry {
	e := &cmdEntry{app: a}
	e.ExtendBaseWidget(e)
	return e
}

func (e *cmdEntry) TypedKey(ev *fyne.KeyEvent) {
	if ev.Name == fyne.KeyEscape {
		e.app.focusActive()
		return
	}
	e.Entry.TypedKey(ev)
}

// editKeys are what the entry itself does with Ctrl: moving by words,
// deleting them, select all, the clipboard and undo.
var editKeys = map[fyne.KeyName]bool{fyne.KeyLeft: true, fyne.KeyRight: true, fyne.KeyUp: true, fyne.KeyDown: true,
	fyne.KeyHome: true, fyne.KeyEnd: true, fyne.KeyBackspace: true, fyne.KeyDelete: true,
	fyne.KeyA: true, fyne.KeyC: true, fyne.KeyV: true, fyne.KeyX: true, fyne.KeyZ: true, fyne.KeyY: true, fyne.KeyInsert: true}

func (e *cmdEntry) TypedShortcut(s fyne.Shortcut) {
	if cs, ok := s.(*desktop.CustomShortcut); ok && cs.Modifier&(fyne.KeyModifierControl|fyne.KeyModifierAlt|fyne.KeyModifierSuper) != 0 && !editKeys[cs.KeyName] {
		if _, bound := e.app.bindings[normalizeKey(shortcutKey(s))]; bound {
			e.app.canvasShortcut(s)
			return
		}
	}
	e.Entry.TypedShortcut(s)
}

package ui

import (
	"image/color"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/dialog"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"
)

// colorTheme is a color theme of its own: the colors it sets, on top of
// Fyne's dark or light one for the rest.
type colorTheme struct {
	id, name string // id is kept in the settings; name is shown
	variant  fyne.ThemeVariant
	colors   map[fyne.ThemeColorName]color.Color
}

func rgb(v uint32) color.Color {
	return color.NRGBA{R: uint8(v >> 16), G: uint8(v >> 8), B: uint8(v), A: 0xff}
}

func rgba(v uint32, a uint8) color.Color {
	return color.NRGBA{R: uint8(v >> 16), G: uint8(v >> 8), B: uint8(v), A: a}
}

// palettes are the themes besides the system's, dark and light.
var palettes = []colorTheme{
	{"neon", "Neon", theme.VariantDark, map[fyne.ThemeColorName]color.Color{
		theme.ColorNameBackground:          rgb(0x0d0221),
		theme.ColorNameForeground:          rgb(0xf4f0ff),
		theme.ColorNamePrimary:             rgb(0xff2bd6),
		theme.ColorNameForegroundOnPrimary: rgb(0x0d0221),
		theme.ColorNameButton:              rgb(0x1c0b42),
		theme.ColorNameInputBackground:     rgb(0x160a33),
		theme.ColorNameInputBorder:         rgb(0x4a2394),
		theme.ColorNameHeaderBackground:    rgb(0x12062b),
		theme.ColorNameMenuBackground:      rgb(0x180b3a),
		theme.ColorNameOverlayBackground:   rgb(0x12062b),
		theme.ColorNameSeparator:           rgb(0x34186e),
		theme.ColorNameSelection:           rgba(0xff2bd6, 0x55),
		theme.ColorNameHover:               rgba(0x05d9e8, 0x30),
		theme.ColorNameFocus:               rgba(0x05d9e8, 0x80),
		theme.ColorNameScrollBar:           rgba(0xff2bd6, 0x70),
		theme.ColorNameHyperlink:           rgb(0x05d9e8),
		theme.ColorNamePlaceHolder:         rgb(0x8a7fb8),
		theme.ColorNameDisabled:            rgb(0x5c5288),
		theme.ColorNameSuccess:             rgb(0x39ff14),
		theme.ColorNameWarning:             rgb(0xffd319),
		theme.ColorNameError:               rgb(0xff3864),
	}},
	{"ocean", "Ocean", theme.VariantDark, map[fyne.ThemeColorName]color.Color{
		theme.ColorNameBackground:        rgb(0x0f1b2a),
		theme.ColorNameForeground:        rgb(0xdbe7f3),
		theme.ColorNamePrimary:           rgb(0x3aa0ff),
		theme.ColorNameButton:            rgb(0x1a2b40),
		theme.ColorNameInputBackground:   rgb(0x142334),
		theme.ColorNameInputBorder:       rgb(0x2a4058),
		theme.ColorNameHeaderBackground:  rgb(0x122030),
		theme.ColorNameMenuBackground:    rgb(0x16283b),
		theme.ColorNameOverlayBackground: rgb(0x122030),
		theme.ColorNameSeparator:         rgb(0x223650),
		theme.ColorNameSelection:         rgba(0x3aa0ff, 0x55),
		theme.ColorNameScrollBar:         rgba(0x3aa0ff, 0x66),
		theme.ColorNameHyperlink:         rgb(0x6cc0ff),
		theme.ColorNamePlaceHolder:       rgb(0x7f93a8),
	}},
	{"forest", "Forest", theme.VariantDark, map[fyne.ThemeColorName]color.Color{
		theme.ColorNameBackground:        rgb(0x141c16),
		theme.ColorNameForeground:        rgb(0xe2ebdf),
		theme.ColorNamePrimary:           rgb(0x5fbf6a),
		theme.ColorNameButton:            rgb(0x1f2b22),
		theme.ColorNameInputBackground:   rgb(0x19231b),
		theme.ColorNameInputBorder:       rgb(0x2f4033),
		theme.ColorNameHeaderBackground:  rgb(0x172019),
		theme.ColorNameMenuBackground:    rgb(0x1b261e),
		theme.ColorNameOverlayBackground: rgb(0x172019),
		theme.ColorNameSeparator:         rgb(0x28362b),
		theme.ColorNameSelection:         rgba(0x5fbf6a, 0x55),
		theme.ColorNameScrollBar:         rgba(0x5fbf6a, 0x66),
		theme.ColorNameHyperlink:         rgb(0x8fd694),
		theme.ColorNamePlaceHolder:       rgb(0x87998a),
	}},
	{"sand", "Sand (light)", theme.VariantLight, map[fyne.ThemeColorName]color.Color{
		theme.ColorNameBackground:        rgb(0xf6f0e4),
		theme.ColorNameForeground:        rgb(0x3b3226),
		theme.ColorNamePrimary:           rgb(0xb5651d),
		theme.ColorNameButton:            rgb(0xebe1cf),
		theme.ColorNameInputBackground:   rgb(0xfbf7ef),
		theme.ColorNameInputBorder:       rgb(0xd3c4a8),
		theme.ColorNameHeaderBackground:  rgb(0xefe6d4),
		theme.ColorNameMenuBackground:    rgb(0xf9f4ea),
		theme.ColorNameOverlayBackground: rgb(0xf3ecdd),
		theme.ColorNameSeparator:         rgb(0xdccfb6),
		theme.ColorNameSelection:         rgba(0xb5651d, 0x40),
		theme.ColorNameScrollBar:         rgba(0xb5651d, 0x60),
		theme.ColorNameHyperlink:         rgb(0x8a4a12),
		theme.ColorNamePlaceHolder:       rgb(0x8f8270),
	}},
	{"contrast", "High contrast", theme.VariantDark, map[fyne.ThemeColorName]color.Color{
		theme.ColorNameBackground:          rgb(0x000000),
		theme.ColorNameForeground:          rgb(0xffffff),
		theme.ColorNamePrimary:             rgb(0xffd400),
		theme.ColorNameForegroundOnPrimary: rgb(0x000000),
		theme.ColorNameButton:              rgb(0x1a1a1a),
		theme.ColorNameInputBackground:     rgb(0x000000),
		theme.ColorNameInputBorder:         rgb(0xffffff),
		theme.ColorNameHeaderBackground:    rgb(0x000000),
		theme.ColorNameMenuBackground:      rgb(0x0a0a0a),
		theme.ColorNameOverlayBackground:   rgb(0x0a0a0a),
		theme.ColorNameSeparator:           rgba(0xffffff, 0x80),
		theme.ColorNameSelection:           rgba(0xffd400, 0x66),
		theme.ColorNameHover:               rgba(0xffffff, 0x33),
		theme.ColorNameFocus:               rgb(0xffd400),
		theme.ColorNameScrollBar:           rgba(0xffffff, 0x99),
		theme.ColorNameHyperlink:           rgb(0x4dd2ff),
		theme.ColorNamePlaceHolder:         rgb(0xbfbfbf),
	}},
}

func findPalette(id string) *colorTheme {
	for i := range palettes {
		if palettes[i].id == id {
			return &palettes[i]
		}
	}
	return nil
}

// showThemes lists the themes; the one under the cursor is shown at once,
// Escape or Cancel brings back the one there was.
func (a *App) showThemes() {
	ids := []string{"", "dark", "light"}
	names := []string{tr("System (dark or light, as the system is)"), tr("Dark"), tr("Light")}
	for _, p := range palettes {
		ids = append(ids, p.id)
		names = append(names, tr(p.name))
	}
	was := a.cfg.Theme
	sel := 0
	for i, id := range ids {
		if id == was {
			sel = i
		}
	}
	show := func(id string) {
		a.cfg.Theme = id
		a.applyTheme()
		a.afterThemeChange()
	}
	var k *keyCatcher
	list := widget.NewList(func() int { return len(names) },
		func() fyne.CanvasObject { return widget.NewLabel("") },
		func(i widget.ListItemID, o fyne.CanvasObject) { o.(*widget.Label).SetText(names[i]) })
	list.OnSelected = func(i widget.ListItemID) {
		sel = i
		show(ids[i])
		if k != nil {
			a.win.Canvas().Focus(k) // a click must not leave Escape to the list
		}
	}
	note := widget.NewLabel(tr("Up / Down: the theme is shown at once. Enter keeps it, Escape brings back the one there was."))
	note.Wrapping = fyne.TextWrapWord
	var d *dialog.CustomDialog
	finish := func(keep bool) {
		if keep {
			show(ids[sel])
			_ = a.cfg.Save()
		} else {
			show(was)
		}
		d.Hide()
		a.focusActive()
	}
	move := func(by int) {
		list.Select(max(0, min(len(ids)-1, sel+by)))
	}
	box := container.NewBorder(nil, note, nil, nil, list)
	var content fyne.CanvasObject
	content, k = withKeys(box, func() { finish(true) }, func() { finish(false) })
	k.keys = map[fyne.KeyName]func(){fyne.KeyUp: func() { move(-1) }, fyne.KeyDown: func() { move(1) }}
	d = dialog.NewCustomWithoutButtons(tr("Theme"), content, a.win)
	d.SetButtons([]fyne.CanvasObject{
		widget.NewButtonWithIcon(tr("Cancel"), theme.CancelIcon(), func() { finish(false) }),
		&widget.Button{Text: tr("Keep"), Icon: theme.ConfirmIcon(), Importance: widget.HighImportance, OnTapped: func() { finish(true) }},
	})
	d.Resize(fyne.NewSize(460, 420))
	showDialog(a.win, d)
	list.Select(sel)
	a.win.Canvas().Focus(k)
}

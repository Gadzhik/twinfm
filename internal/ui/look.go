package ui

import (
	"fmt"
	"image/color"
	"os"
	"path/filepath"
	"strings"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/canvas"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/dialog"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"

	"twinfm/internal/assets"
)

// Text sizes the interface and the editor can take (points).
const (
	defaultTextSize = 14
	minTextSize     = 9
	maxTextSize     = 32
)

// appTheme is Fyne's theme with TwinFM's look: a solid font (Noto Sans
// Medium unless the user chose another), the user's text size, rounder
// menus and a hover that can be seen.
type appTheme struct {
	base    fyne.Theme
	variant fyne.ThemeVariant
	forced  bool                                // the variant above, not the system's
	font    fyne.Resource                       // nil: Fyne's
	text    float32                             // 0: Fyne's
	colors  map[fyne.ThemeColorName]color.Color // a palette's own; nil: Fyne's
}

func (t appTheme) Color(n fyne.ThemeColorName, v fyne.ThemeVariant) color.Color {
	if t.forced {
		v = t.variant
	}
	if c, ok := t.colors[n]; ok {
		return c
	}
	switch n {
	case theme.ColorNameHover:
		// Fyne's 6 % white is hardly seen on a menu
		if v == theme.VariantDark {
			return color.NRGBA{R: 0xff, G: 0xff, B: 0xff, A: 0x1c}
		}
		return color.NRGBA{A: 0x14}
	case theme.ColorNameMenuBackground:
		if v == theme.VariantDark {
			return color.NRGBA{R: 0x24, G: 0x25, B: 0x2a, A: 0xff}
		}
	case theme.ColorNameSeparator:
		if v == theme.VariantDark {
			return color.NRGBA{R: 0x33, G: 0x34, B: 0x3a, A: 0xff}
		}
	}
	return t.base.Color(n, v)
}

func (t appTheme) Font(s fyne.TextStyle) fyne.Resource {
	if t.font != nil && !s.Monospace && !s.Symbol && !s.Bold && !s.Italic {
		return t.font
	}
	return t.base.Font(s)
}

func (t appTheme) Icon(n fyne.ThemeIconName) fyne.Resource { return t.base.Icon(n) }

func (t appTheme) Size(n fyne.ThemeSizeName) float32 {
	switch n {
	case theme.SizeNameText:
		if t.text > 0 {
			return t.text
		}
	case theme.SizeNameMenuRadius:
		return 8
	case theme.SizeNameSelectionRadius:
		return 5
	}
	return t.base.Size(n)
}

// textSizeTheme changes only the text size and the line spacing of what
// it covers (the editor's text with Ctrl+= / Ctrl+-, Ctrl+Alt+= / Ctrl+Alt+-).
type textSizeTheme struct {
	fyne.Theme
	size    float32
	spacing float32 // between lines; Fyne's is 4
}

// Font gives the fonts room between wrapped lines too (see withLineGap):
// the spacing beyond Fyne's own, as a share of the text's size.
func (t textSizeTheme) Font(s fyne.TextStyle) fyne.Resource {
	f := t.Theme.Font(s)
	if s.Symbol || t.size <= 0 {
		return f
	}
	return withLineGap(f, (t.spacing-fyneLineSpacing)/t.size)
}

func (t textSizeTheme) Size(n fyne.ThemeSizeName) float32 {
	switch n {
	case theme.SizeNameText:
		return t.size
	case theme.SizeNameLineSpacing:
		return t.spacing
	}
	return t.Theme.Size(n)
}

// Line spacing the editor and the viewer can take (points).
const (
	fyneLineSpacing    = 4 // Fyne's own: lines too close for reading
	defaultLineSpacing = 8
	maxLineSpacing     = 24
	lineSpacingStep    = 2
)

// editorLineSpacing is the space between the lines of the editor's and the
// viewer's text.
func (a *App) editorLineSpacing() float32 {
	if a.cfg.EditorLineSpacing > 0 {
		return a.cfg.EditorLineSpacing - 1 // stored +1: 0 means unset
	}
	return defaultLineSpacing
}

// uiFont is the font the settings name: built in, Fyne's, or a file.
func uiFont(name string) fyne.Resource {
	switch name {
	case "":
		return assets.NotoSansMedium
	case "thin":
		return nil
	}
	b, err := os.ReadFile(name)
	if err != nil || len(b) < 12 {
		return assets.NotoSansMedium
	}
	return fyne.NewStaticResource(filepath.Base(name), b)
}

func clampTextSize(s float32) float32 {
	return min(max(s, minTextSize), maxTextSize)
}

func (a *App) applyTheme() {
	t := appTheme{base: theme.DefaultTheme(), font: uiFont(a.cfg.UIFont), text: a.cfg.TextSize}
	if p := findPalette(a.cfg.Theme); p != nil {
		t.forced, t.variant, t.colors = true, p.variant, p.colors
	}
	switch a.cfg.Theme {
	case "dark":
		t.forced, t.variant = true, theme.VariantDark
	case "light":
		t.forced, t.variant = true, theme.VariantLight
	}
	a.fa.Settings().SetTheme(t)
}

// editorTextSize is the size of the editor's and the viewer's text.
func (a *App) editorTextSize() float32 {
	if a.cfg.EditorTextSize > 0 {
		return a.cfg.EditorTextSize
	}
	if a.cfg.TextSize > 0 {
		return a.cfg.TextSize
	}
	return defaultTextSize
}

// zoomable is the text size of an editor or a viewer: Ctrl+= / Ctrl+- /
// Ctrl+0 (and its A− A+ buttons) change it; the size is kept for the next
// files.
type zoomable struct {
	a        *App
	size     float32
	spacing  float32
	boxes    []*container.ThemeOverride
	hooks    []func(float32) // views that size their text themselves
	gapHooks []func(float32) // views that space their lines themselves
	note     func(float32)   // shows the size, may be nil
}

func (a *App) newZoomable() *zoomable {
	return &zoomable{a: a, size: a.editorTextSize(), spacing: a.editorLineSpacing()}
}

// wrap gives o the zoomable's text size.
func (z *zoomable) wrap(o fyne.CanvasObject) fyne.CanvasObject {
	b := container.NewThemeOverride(o, textSizeTheme{fyne.CurrentApp().Settings().Theme(), z.size, z.spacing})
	z.boxes = append(z.boxes, b)
	return b
}

// refresh gives the theme again to what the wrapped views made since.
func (z *zoomable) refresh() {
	for _, b := range z.boxes {
		b.Refresh()
	}
}

// onSpacing tells f the line spacing (beyond Fyne's) now and at each change.
func (z *zoomable) onSpacing(f func(float32)) {
	g := func(s float32) { f(max(s-fyneLineSpacing, 0)) }
	z.gapHooks = append(z.gapHooks, g)
	g(z.spacing)
}

// onSize tells f the size now and at each change.
func (z *zoomable) onSize(f func(float32)) {
	z.hooks = append(z.hooks, f)
	f(z.size)
}

func (z *zoomable) set(s float32) {
	z.size = clampTextSize(s)
	z.apply()
}

// setSpacing changes the space between lines.
func (z *zoomable) setSpacing(s float32) {
	z.spacing = min(max(s, 0), maxLineSpacing)
	z.apply()
}

func (z *zoomable) apply() {
	for _, b := range z.boxes {
		b.Theme = textSizeTheme{fyne.CurrentApp().Settings().Theme(), z.size, z.spacing}
		b.Refresh()
	}
	for _, f := range z.hooks {
		f(z.size)
	}
	for _, f := range z.gapHooks {
		f(z.spacing)
	}
	z.a.cfg.EditorTextSize = z.size
	z.a.cfg.EditorLineSpacing = z.spacing + 1
	_ = z.a.cfg.Save()
	if z.note != nil {
		z.note(z.size)
	}
}

// keys registers the zoom keys in add (a frame's or an entry's shortcuts).
func (z *zoomable) keys(add func(key string, fn func())) {
	for k, d := range zoomKeys {
		switch d {
		case 1:
			add(k, z.bigger)
		case -1:
			add(k, z.smaller)
		case 2:
			add(k, z.wider)
		case -2:
			add(k, z.narrower)
		default:
			add(k, z.reset)
		}
	}
}

func (z *zoomable) bigger()  { z.set(z.size + 1) }
func (z *zoomable) smaller() { z.set(z.size - 1) }
func (z *zoomable) reset() {
	s := z.a.cfg.TextSize
	if s <= 0 {
		s = defaultTextSize
	}
	z.spacing = defaultLineSpacing
	z.set(s)
}
func (z *zoomable) wider()    { z.setSpacing(z.spacing + lineSpacingStep) }
func (z *zoomable) narrower() { z.setSpacing(z.spacing - lineSpacingStep) }

// zoomKeys are the keys of zoomable: with Shift too, and the keypad's.
var zoomKeys = map[string]int{
	"Ctrl+=": 1, "Ctrl+Shift+=": 1, "Ctrl++": 1, "Ctrl+Shift++": 1,
	"Ctrl+-": -1, "Ctrl+Shift+-": -1,
	"Ctrl+0": 0,
	// line spacing
	"Ctrl+Alt+=": 2, "Ctrl+Alt+Shift+=": 2, "Ctrl+Alt++": 2,
	"Ctrl+Alt+-": -2, "Ctrl+Alt+Shift+-": -2,
}

// buttons are A− A+ (text size) and ↕− ↕+ (line spacing) for a header.
func (z *zoomable) buttons() []fyne.CanvasObject {
	bs := []*widget.Button{
		widget.NewButton("A−", z.smaller), widget.NewButton("A+", z.bigger),
		widget.NewButton("↕−", z.narrower), widget.NewButton("↕+", z.wider),
	}
	out := make([]fyne.CanvasObject, len(bs))
	for i, b := range bs {
		b.Importance = widget.LowImportance
		out[i] = b
	}
	return out
}

// showLook sets the interface's font and text size.
func (a *App) showLook() {
	fonts := []string{tr("Noto Sans Medium (clear, built in)"), tr("Noto Sans Regular (thin, Fyne's)"), tr("A font file…")}
	sel := widget.NewSelect(fonts, nil)
	file := widget.NewLabel("")
	file.Truncation = fyne.TextTruncateEllipsis
	file.Hide() // the chosen font file, when there is one
	chosen := a.cfg.UIFont
	switch chosen {
	case "":
		sel.SetSelectedIndex(0)
	case "thin":
		sel.SetSelectedIndex(1)
	default:
		sel.SetSelectedIndex(2)
		file.SetText(chosen)
		file.Show()
	}
	sel.OnChanged = func(string) {
		switch sel.SelectedIndex() {
		case 0:
			chosen = ""
			file.Hide()
		case 1:
			chosen = "thin"
			file.Hide()
		case 2:
			d := dialog.NewFileOpen(func(r fyne.URIReadCloser, err error) {
				if r == nil {
					return
				}
				r.Close()
				p := r.URI().Path()
				if ext := strings.ToLower(filepath.Ext(p)); ext != ".ttf" && ext != ".otf" {
					showErrorIn(a.win, fmt.Errorf(tr("%s is not a TrueType or OpenType font (.ttf, .otf)"), filepath.Base(p)), nil)
					return
				}
				chosen = p
				file.SetText(p)
				file.Show()
			}, a.win)
			d.Show()
		}
	}
	size := a.cfg.TextSize
	if size <= 0 {
		size = defaultTextSize
	}
	sizeLbl := widget.NewLabel("")
	slider := widget.NewSlider(minTextSize, 22)
	slider.Step = 1
	slider.Value = float64(size)
	show := func(v float64) { sizeLbl.SetText(fmt.Sprintf(tr("%d pt"), int(v))) }
	slider.OnChanged = show
	show(slider.Value)
	form := widget.NewForm(
		widget.NewFormItem(tr("Font"), container.NewVBox(sel, file)),
		widget.NewFormItem(tr("Text size"), container.NewBorder(nil, nil, nil, sizeLbl, slider)),
	)
	note := widget.NewLabel(tr("The editor's and the viewer's text have their own size: Ctrl+= and Ctrl+- in them."))
	note.Wrapping = fyne.TextWrapWord
	wide := canvas.NewRectangle(color.Transparent)
	wide.SetMinSize(fyne.NewSize(520, 0)) // the font's name and the slider are seen whole
	d := dialog.NewCustomConfirm(tr("Text"), tr("Apply"), tr("Cancel"), container.NewVBox(wide, form, note), func(ok bool) {
		if !ok {
			return
		}
		a.cfg.UIFont = chosen
		a.cfg.TextSize = float32(slider.Value)
		if a.cfg.TextSize == defaultTextSize {
			a.cfg.TextSize = 0
		}
		_ = a.cfg.Save()
		a.applyTheme()
		a.afterThemeChange()
	}, a.win)
	showDialog(a.win, d) // Escape closes it
}

// afterThemeChange redraws what keeps the theme's colors itself.
func (a *App) afterThemeChange() {
	for _, p := range a.panels {
		p.activeBar.FillColor = theme.Color(theme.ColorNamePrimary)
		p.list.refreshAll()
	}
}

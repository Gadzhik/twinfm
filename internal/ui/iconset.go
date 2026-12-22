package ui

import (
	"fmt"
	"runtime"
	"strings"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/dialog"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"

	"twinfm/internal/platform"
	"twinfm/internal/vfs"
	"twinfm/internal/vmdisk"
)

// Icon sets of the panels: the system's icon theme (on Linux any installed
// one can be chosen), TwinFM's own coloured icons, or plain ones in the
// theme's colour.

// iconSet is the set in use: "" system, "colour", "mono".
var iconSet = ""

// page is a sheet with a folded corner; its body takes the kind's colour.
const pagePath = "M6 2h8l6 6v12a2 2 0 0 1-2 2H6a2 2 0 0 1-2-2V4a2 2 0 0 1 2-2z"

// colourIcon draws a page (or a folder) in fill with a mark on it.
func colourIcon(name, fill, mark string) fyne.Resource {
	svg := `<svg xmlns="http://www.w3.org/2000/svg" width="24" height="24" viewBox="0 0 24 24">`
	if name == "folder" || strings.HasPrefix(name, "folder-") {
		svg += `<path fill="` + fill + `" d="M2 6a2 2 0 0 1 2-2h5.2l2 2H20a2 2 0 0 1 2 2v1H2z" opacity="0.75"/>` +
			`<path fill="` + fill + `" d="M2 9h20v9a2 2 0 0 1-2 2H4a2 2 0 0 1-2-2z"/>` + mark
	} else {
		svg += `<path fill="` + fill + `" d="` + pagePath + `"/>` +
			`<path fill="#ffffff" opacity="0.45" d="M14 2v4a2 2 0 0 0 2 2h4z"/>` + mark
	}
	return fyne.NewStaticResource("colour-"+name+".svg", []byte(svg+`</svg>`))
}

// marks drawn in white on the page
const (
	markLines = `<path fill="#ffffff" d="M8 12h8v1.5H8zm0 3h8v1.5H8zm0 3h5v1.5H8z"/>`
	markImage = `<circle cx="9.5" cy="12" r="1.6" fill="#ffffff"/><path fill="#ffffff" d="M6.5 19l3.5-4 2.5 2.5 2-2 3 3.5z"/>`
	markPlay  = `<path fill="#ffffff" d="M10 11.5v7l5.5-3.5z"/>`
	markNote  = `<path fill="#ffffff" d="M14.5 10.5v6.2a2 2 0 1 1-1.5-1.9v-3.5l-3 .8v4.6a2 2 0 1 1-1.5-1.9v-4.9z"/>`
	markCode  = `<path fill="none" stroke="#ffffff" stroke-width="1.6" stroke-linecap="round" stroke-linejoin="round" d="M10 12l-2.5 2.5L10 17m4-5l2.5 2.5L14 17"/>`
	markZip   = `<path fill="#ffffff" d="M11 3h2v1.5h-2zm0 3h2v1.5h-2zm0 3h2v1.5h-2zm-.5 3h3v4h-3z"/>`
	markGear  = `<circle cx="12" cy="15" r="3.2" fill="none" stroke="#ffffff" stroke-width="1.6"/><path fill="#ffffff" d="M11.2 10h1.6v1.6h-1.6zm0 6.8h1.6v1.6h-1.6zM7 14.2h1.6v1.6H7zm8.4 0H17v1.6h-1.6z"/>`
	markGrid  = `<path fill="none" stroke="#ffffff" stroke-width="1.3" d="M7.5 11.5h9v7h-9zm0 3.5h9M12 11.5v7"/>`
	markSlide = `<path fill="#ffffff" d="M7.5 11.5h9v5.5h-9z" opacity="0.9"/><path fill="#ffffff" d="M11.3 17h1.4v2h-1.4z"/>`
	markPDF   = `<path fill="#ffffff" d="M7.5 17.5c2-1 4-4.5 4.5-7 .5 2.5 2.5 5.5 4.5 6.5-2.5-.3-6.5 0-9 .5z"/>`
	markDisk  = `<rect x="7" y="12" width="10" height="6" rx="1.2" fill="#ffffff"/><circle cx="14.6" cy="15" r="1" fill="#000000" opacity="0.35"/>`
	markLock  = `<path fill="#ffffff" d="M9 14h6v4.5H9z"/><path fill="none" stroke="#ffffff" stroke-width="1.4" d="M10.2 14v-1.5a1.8 1.8 0 0 1 3.6 0V14"/>`
)

var colourIcons = map[string]fyne.Resource{
	"folder":  colourIcon("folder", "#f2b632", ""),
	"file":    colourIcon("file", "#8a94a6", ""),
	"text":    colourIcon("text", "#6b7c93", markLines),
	"image":   colourIcon("image", "#a259ff", markImage),
	"video":   colourIcon("video", "#ff5a5f", markPlay),
	"audio":   colourIcon("audio", "#ff8a00", markNote),
	"code":    colourIcon("code", "#1e9bf0", markCode),
	"archive": colourIcon("archive", "#b07d48", markZip),
	"app":     colourIcon("app", "#4a5568", markGear),
	"doc":     colourIcon("doc", "#2b6fdb", markLines),
	"sheet":   colourIcon("sheet", "#1f9d55", markGrid),
	"slides":  colourIcon("slides", "#e8590c", markSlide),
	"pdf":     colourIcon("pdf", "#e03131", markPDF),
	"disk":    colourIcon("disk", "#5c6b7a", markDisk),
	"secret":  colourIcon("secret", "#c92a2a", markLock),
}

// kindOf sorts a file into one of the kinds icons are drawn for.
func kindOf(e vfs.Entry) string {
	if e.IsDir {
		return "folder"
	}
	if vmdisk.IsImage(e.Name) {
		return "disk"
	}
	switch strings.ToLower(e.Ext()) {
	case "png", "jpg", "jpeg", "gif", "bmp", "webp", "svg", "ico", "tif", "tiff", "heic", "avif":
		return "image"
	case "mp4", "mkv", "avi", "mov", "webm", "wmv", "m4v":
		return "video"
	case "mp3", "flac", "ogg", "wav", "m4a", "opus", "aac":
		return "audio"
	case "go", "py", "js", "ts", "c", "h", "cpp", "rs", "java", "kt", "rb", "php", "cs", "sh", "ps1",
		"html", "css", "xml", "json", "yaml", "yml", "toml", "sql", "lua", "swift":
		return "code"
	case "txt", "md", "log", "ini", "conf", "cfg", "rst":
		return "text"
	case "doc", "docx", "docm", "odt", "rtf":
		return "doc"
	case "xls", "xlsx", "xlsm", "ods", "csv", "tsv":
		return "sheet"
	case "ppt", "pptx", "pptm", "odp":
		return "slides"
	case "pdf":
		return "pdf"
	case "exe", "msi", "bat", "cmd", "appimage", "deb", "rpm", "apk", "dll", "so":
		return "app"
	case "key", "pem", "kdbx", "gpg", "age", "p12", "pfx":
		return "secret"
	}
	if vfs.IsArchive(e.Name) { // after the documents: a .docx is a zip too
		return "archive"
	}
	return "file"
}

// iconSetFor is the icon of the chosen set, nil for the system's.
func iconSetFor(e vfs.Entry) fyne.Resource {
	switch iconSet {
	case "colour":
		return colourIcons[kindOf(e)]
	case "mono":
		return monoIcon(e)
	}
	return nil
}

// monoIcon: Fyne's own icons, in the theme's colour.
func monoIcon(e vfs.Entry) fyne.Resource {
	switch kindOf(e) {
	case "folder":
		return theme.FolderIcon()
	case "archive", "disk":
		return theme.StorageIcon()
	case "image":
		return theme.FileImageIcon()
	case "video":
		return theme.FileVideoIcon()
	case "audio":
		return theme.FileAudioIcon()
	case "code", "text", "doc", "sheet":
		return theme.FileTextIcon()
	case "app":
		return theme.FileApplicationIcon()
	}
	return theme.FileIcon()
}

// applyIcons puts the set of the settings in use and redraws the panels.
func (a *App) applyIcons(reload bool) {
	iconSet = a.cfg.IconSet
	if iconSet == "" && a.cfg.ClassicIcons {
		iconSet = "mono" // the setting of earlier versions
	}
	useSystemIcons = iconSet == ""
	redraw := func() {
		for _, p := range a.panels {
			if p != nil {
				p.list.refreshItems()
			}
		}
	}
	if reload {
		platform.SetIconTheme(a.cfg.IconTheme)
		sysIconCache = map[string]fyne.Resource{}
		platform.ReloadIcons(func() { uiDo(redraw) })
	}
	redraw()
}

// showIcons picks the icon set (and on Linux the icon theme); Up / Down
// shows each at once.
func (a *App) showIcons() {
	type choice struct{ set, theme, name string }
	system := tr("The system's icon theme")
	if runtime.GOOS != "linux" {
		system = tr("The system's icons") // Windows and macOS have no icon themes
	}
	choices := []choice{
		{"", "", system},
		{"colour", "", tr("TwinFM's own, in colour")},
		{"mono", "", tr("Plain, in the theme's colour")},
	}
	for _, t := range platform.IconThemes() {
		choices = append(choices, choice{"", t, fmt.Sprintf(tr("Icon theme: %s"), t)})
	}
	wasSet, wasTheme, wasClassic := a.cfg.IconSet, a.cfg.IconTheme, a.cfg.ClassicIcons
	sel := 0
	cur := wasSet
	if cur == "" && wasClassic {
		cur = "mono"
	}
	for i, c := range choices {
		if c.set == cur && (cur != "" || c.theme == wasTheme) {
			sel = i
		}
	}
	use := func(c choice) {
		themeChanged := c.theme != a.cfg.IconTheme
		a.cfg.IconSet, a.cfg.IconTheme, a.cfg.ClassicIcons = c.set, c.theme, false
		a.applyIcons(themeChanged)
	}
	var k *keyCatcher
	list := widget.NewList(func() int { return len(choices) },
		func() fyne.CanvasObject { return widget.NewLabel("") },
		func(i widget.ListItemID, o fyne.CanvasObject) { o.(*widget.Label).SetText(choices[i].name) })
	list.OnSelected = func(i widget.ListItemID) {
		sel = i
		use(choices[i])
		if k != nil {
			a.win.Canvas().Focus(k)
		}
	}
	text := tr("Up / Down: the panels show the icons at once. Enter keeps them, Escape brings back what there was.")
	if runtime.GOOS == "linux" {
		text += " " + tr("More icon themes (Papirus, for one) come from the system's packages.")
	}
	note := widget.NewLabel(text)
	note.Wrapping = fyne.TextWrapWord
	var d *dialog.CustomDialog
	finish := func(keep bool) {
		if keep {
			_ = a.cfg.Save()
		} else {
			reload := a.cfg.IconTheme != wasTheme
			a.cfg.IconSet, a.cfg.IconTheme, a.cfg.ClassicIcons = wasSet, wasTheme, wasClassic
			a.applyIcons(reload)
		}
		d.Hide()
		a.focusActive()
	}
	var content fyne.CanvasObject
	content, k = withKeys(container.NewBorder(nil, note, nil, nil, list), func() { finish(true) }, func() { finish(false) })
	k.keys = map[fyne.KeyName]func(){
		fyne.KeyUp:   func() { list.Select(max(0, sel-1)) },
		fyne.KeyDown: func() { list.Select(min(len(choices)-1, sel+1)) },
	}
	d = dialog.NewCustomWithoutButtons(tr("Icons"), content, a.win)
	d.SetButtons([]fyne.CanvasObject{
		widget.NewButtonWithIcon(tr("Cancel"), theme.CancelIcon(), func() { finish(false) }),
		&widget.Button{Text: tr("Keep"), Icon: theme.ConfirmIcon(), Importance: widget.HighImportance, OnTapped: func() { finish(true) }},
	})
	d.Resize(fyne.NewSize(500, 440))
	showDialog(a.win, d)
	list.Select(sel)
	a.win.Canvas().Focus(k)
}

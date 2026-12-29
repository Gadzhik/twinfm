package ui

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"image"
	"io"
	"net/url"
	"strings"
	"twinfm/internal/agecrypt"
	"twinfm/internal/fontview"
	"twinfm/internal/media"
	"twinfm/internal/pics"
	"twinfm/internal/plugins"
	"twinfm/internal/sqlitedb"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/canvas"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"

	"twinfm/internal/vfs"
)

// viewer is the F3 window: text with syntax colours, hex, rendered
// Markdown and images (with next/previous in the same folder).
type viewer struct {
	fontInfo  string // a font's sample is shown: what it is (no stepping, tags or delete)
	a         *App
	w         *docFrame
	zoom      *zoomable
	reading   *readingLayer     // maximized: the header floats
	header    *fyne.Container   // title, modes, find: floats in reading mode
	bodyBox   fyne.CanvasObject // the body at the zoom's text size
	fs        vfs.FS
	path      string
	entry     vfs.Entry
	data      []byte
	truncated bool
	mode      string // text, hex, md, image, tree

	showStop chan struct{} // the slideshow runs while set
	pace     int           // index in showPaces

	title   *widget.Label
	status  *widget.Label
	modeSel *widget.RadioGroup
	wrapChk *widget.Check
	body    *fyne.Container

	cv *codeView
	md *mdView

	// find bar
	findBar *fyne.Container
	find    *dlgEntry
	icase   *widget.Check
	findLbl *widget.Label

	// images
	img    *canvas.Image
	imgBox *container.Scroll
	fit    bool
	images []vfs.Entry
	imgIdx int
	lang   string

	// PDF / audio / video
	med     *mediaPane
	medText string // extracted PDF text for the Text mode

	// JSON / YAML / TOML as a tree
	treeRoot *tnode
	tree     *treeView
	treeErr  error

	// a plugin's preview of the file
	plug     *plugins.Preview
	plugPath string
}

func (a *App) openViewer(f vfs.FS, p string, e vfs.Entry) {
	a.noteRecent(f, p, "view")
	a.runQuick(tr("Loading…"), func() (func(), error) {
		data, trunc, err := readHead(f, p, e)
		if err != nil {
			return nil, err
		}
		if k := agecrypt.KindOf(data); k != agecrypt.NotAge && strings.HasSuffix(strings.ToLower(e.Name), agecrypt.Ext) {
			if trunc {
				return nil, errors.New(tr("This encrypted file is too large to view: decrypt it to a file (Alt+Shift+E)."))
			}
			return func() { a.viewAge(f, p, e, data, k) }, nil
		}
		if lp, ok := f.(vfs.LocalPather); ok && bytes.HasPrefix(data, []byte(sqlitedb.Magic)) {
			if db, err := sqlitedb.Open(lp.LocalPath(p)); err == nil {
				objs, err := db.Objects(context.Background())
				if err == nil {
					return func() { a.showSQLite(db, objs, e.Name) }, nil
				}
				db.Close() // unreadable: the hex view
			}
		}
		plug, ok, perr := a.pluginPreview(context.Background(), f, p, e)
		if !ok || perr != nil {
			plug = nil // plugin errors: the normal viewer, error in the log
		}
		var m *mediaPane
		if media.Kind(e.Name) != "" {
			if m, err = prepareMedia(context.Background(), a, f, p, e); err != nil {
				m = nil // fall back to text/hex
			}
		}
		return func() { a.showViewerFull(f, p, e, data, trunc, m, plug) }, nil
	})
}

func readHead(f vfs.FS, p string, e vfs.Entry) ([]byte, bool, error) {
	r, err := f.Open(p)
	if err != nil {
		return nil, false, err
	}
	defer r.Close()
	data, err := io.ReadAll(io.LimitReader(r, viewerLimit))
	if err != nil {
		return nil, false, err
	}
	return data, e.Size > int64(len(data)), nil
}

func (a *App) showViewer(f vfs.FS, p string, e vfs.Entry, data []byte, truncated bool, m ...*mediaPane) *viewer {
	var mp *mediaPane
	if len(m) > 0 {
		mp = m[0]
	}
	return a.showViewerFull(f, p, e, data, truncated, mp, nil)
}

// showViewerFull opens the viewer with an optional media pane and plugin preview.
func (a *App) showViewerFull(f vfs.FS, p string, e vfs.Entry, data []byte, truncated bool, m *mediaPane, plug *plugins.Preview) *viewer {
	v := &viewer{a: a, fs: f, fit: true, plug: plug, plugPath: p}
	v.w = newDocFrame(a)
	v.w.owner = v
	v.title = widget.NewLabel("")
	v.title.TextStyle.Bold = true
	v.title.Truncation = fyne.TextTruncateEllipsis
	v.status = widget.NewLabel("")
	v.status.Truncation = fyne.TextTruncateEllipsis
	v.cv = newCodeView()
	v.md = newMDView(f, f.Parent(p))
	v.md.onLink = v.followLink
	// A radio takes the keyboard when clicked: give it back to the viewer.
	// Clicking the current mode clears the group: select it again (not
	// Required, as then that click would keep the keyboard on the radio).
	v.modeSel = widget.NewRadioGroup(nil, func(s string) {
		if s == "" {
			v.modeSel.SetSelected(v.labelFor(v.mode)) // comes back here
			return
		}
		v.setMode(modeKey(s))
		v.w.Unfocus()
	})
	v.modeSel.Horizontal = true
	v.wrapChk = widget.NewCheck(tr("Wrap"), func(on bool) { v.cv.SetWrap(on); v.w.Unfocus() })
	v.wrapChk.SetChecked(true)

	v.find = newDlgEntry()
	v.find.SetPlaceHolder(tr("find… (Enter = next, Shift+Enter = previous)"))
	v.find.onEnter = func() {
		dir := 1
		if currentModifiers()&fyne.KeyModifierShift != 0 {
			dir = -1
		}
		v.cv.Next(dir)
		v.updateFind()
	}
	v.find.onEsc = v.hideFind
	v.findLbl = widget.NewLabel("")
	v.icase = widget.NewCheck(tr("Ignore case"), nil)
	v.icase.SetChecked(true)
	v.icase.OnChanged = func(bool) { v.runFind(); v.w.Canvas().Focus(v.find) }
	v.find.OnChanged = func(string) { v.runFind() }
	closeFind := widget.NewButtonWithIcon("", theme.CancelIcon(), v.hideFind)
	closeFind.Importance = widget.LowImportance
	v.findBar = container.NewBorder(nil, nil, widget.NewIcon(theme.SearchIcon()),
		container.NewHBox(v.icase, v.findLbl, closeFind), v.find)
	v.findBar.Hide()

	editBtn := widget.NewButtonWithIcon(tr("Edit"), theme.DocumentCreateIcon(), v.edit)
	findBtn := widget.NewButtonWithIcon("", theme.SearchIcon(), v.showFind)
	closeBtn := widget.NewButtonWithIcon("", theme.CancelIcon(), v.w.Close)
	maxBtn := widget.NewButtonWithIcon("", theme.ViewFullScreenIcon(), func() { v.w.toggleMaximize() })
	maxBtn.Importance = widget.LowImportance
	for _, b := range []*widget.Button{editBtn, findBtn, closeBtn} {
		b.Importance = widget.LowImportance
	}
	v.body = container.NewStack()
	v.zoom = a.newZoomable()
	v.zoom.onSize(v.cv.SetTextSize)
	v.zoom.onSpacing(v.cv.SetLineGap)
	v.md.onRendered = v.zoom.refresh
	v.zoom.keys(func(k string, fn func()) { v.w.shortcuts[normalizeKey(k)] = fn })
	// two rows, so the header fits a half-screen tiled window
	titleRow := container.NewBorder(nil, nil, nil, container.NewHBox(append(v.zoom.buttons(), findBtn, editBtn, maxBtn, closeBtn)...), v.title)
	modeRow := container.NewHBox(v.modeSel, v.wrapChk)
	v.header = container.NewVBox(titleRow, modeRow, v.findBar)
	v.bodyBox = v.zoom.wrap(v.body)
	v.w.SetContent(container.NewBorder(v.header, v.status, nil, nil, v.bodyBox))

	v.w.onKey = v.typedKey
	v.w.onRune = v.typedRune
	v.w.shortcuts["Ctrl+F"] = v.showFind
	v.w.shortcuts["Ctrl+C"] = v.copyText
	v.cv.onTap = v.w.Unfocus
	v.pace = 2
	v.cullKeys()
	v.w.onClosed = func() {
		v.stopShow()
		if v.med != nil {
			v.med.close()
		}
	}
	v.med = m
	v.load(p, e, data, truncated)
	// shown next to the file list: in the other panel
	a.activePanel().other().openDoc(v.w)
	v.w.focus()
	return v
}

func modeKey(label string) string {
	switch {
	case strings.HasPrefix(label, tr("Reading")):
		return "md"
	case strings.HasPrefix(label, tr("Tree")):
		return "tree"
	case strings.HasPrefix(label, tr("Hex")):
		return "hex"
	case strings.HasPrefix(label, tr("Image")):
		return "image"
	case strings.HasPrefix(label, tr("Pages")), strings.HasPrefix(label, tr("Media")):
		return "media"
	case strings.HasPrefix(label, tr("Plugin")):
		return "plugin"
	}
	return "text"
}

// load shows a (new) file in the window.
func (v *viewer) load(p string, e vfs.Entry, data []byte, truncated bool) {
	v.path, v.entry, v.data, v.truncated = p, e, data, truncated
	v.w.SetTitle(tr("View — ") + vfs.Base(p))
	v.md.fs, v.md.dir = v.fs, v.fs.Parent(p)
	v.lang = ""
	v.medText = ""
	v.treeRoot, v.tree, v.treeErr = nil, nil, nil
	v.w.focusObj = nil
	if v.med != nil && v.med.entry.Name != e.Name {
		v.med.close()
		v.med = nil
	}
	if v.plug != nil && v.plugPath != p {
		v.plug = nil
	}
	if v.plug != nil && v.med == nil {
		v.modeSel.Options = []string{tr("Plugin: ") + v.plug.Plugin, tr("Text"), tr("Hex")}
		v.modeSel.Show()
		v.modeSel.Refresh()
		v.mode = ""
		v.setMode("plugin")
		return
	}
	if v.med != nil {
		opts := []string{tr("Media"), tr("Hex")}
		if v.med.kind == "pdf" {
			opts = []string{tr("Pages"), tr("Text"), tr("Hex")}
		}
		v.modeSel.Options = opts
		v.modeSel.Show()
		v.modeSel.Refresh()
		v.mode = ""
		v.setMode("media")
		return
	}
	if fontview.Is(e.Name) && !truncated {
		if im, info, err := fontview.Render(data, 1200); err == nil {
			v.fontInfo = fontStatus(info)
			v.showImage(im)
			return
		}
	}
	if im, _, err := pics.DecodeShown(data); err == nil {
		v.showImage(im)
		return
	}
	opts := []string{tr("Text"), tr("Hex")}
	mode := "text"
	if isBinary(data) {
		mode = "hex"
	}
	if isMarkdownName(e.Name) && mode == "text" {
		opts = append([]string{tr("Reading")}, opts...)
		mode = "md"
	}
	if kind := structuredKind(e.Name); kind != "" && mode == "text" && !truncated {
		if root, err := parseStructured(kind, data); err == nil {
			v.treeRoot = root
			opts = append([]string{tr("Tree")}, opts...)
			mode = "tree"
		} else {
			v.treeErr = err // shown in the status line of the text
		}
	}
	v.modeSel.Options = opts
	v.modeSel.Show()
	v.modeSel.Refresh()
	v.mode = ""
	v.setMode(mode)
}

func (v *viewer) labelFor(mode string) string {
	for _, o := range v.modeSel.Options {
		if modeKey(o) == mode {
			return o
		}
	}
	return ""
}

func (v *viewer) setMode(mode string) {
	if mode == v.mode || mode == "" || mode == "image" {
		return
	}
	if v.labelFor(mode) == "" {
		return // not available for this file (e.g. Reading for non-Markdown)
	}
	v.mode = mode
	v.modeSel.SetSelected(v.labelFor(mode))
	v.w.focusObj = nil
	switch mode {
	case "tree":
		v.hideFind()
		if v.tree == nil {
			v.makeTree()
		}
		v.body.Objects = []fyne.CanvasObject{v.tree}
		v.wrapChk.Hide()
		v.w.focusObj = v.tree
	case "media":
		v.hideFind()
		v.body.Objects = []fyne.CanvasObject{v.med.make()}
		v.wrapChk.Hide()
	case "plugin":
		v.hideFind()
		v.body.Objects = []fyne.CanvasObject{pluginObject(v.plug, v.fs, v.fs.Parent(v.path))}
		v.wrapChk.Hide()
	case "md":
		v.hideFind()
		v.md.SetText(string(v.data), false)
		v.body.Objects = []fyne.CanvasObject{v.md.scroll}
		v.wrapChk.Hide()
	case "hex":
		v.cv.SetWrap(false)
		v.cv.SetText("", hexDump(v.data), false)
		v.body.Objects = []fyne.CanvasObject{v.cv}
		v.wrapChk.Hide()
	default:
		v.cv.SetWrap(v.wrapChk.Checked)
		if v.med != nil && v.med.kind == "pdf" {
			if v.medText == "" {
				v.medText = v.med.pdfText(2000)
			}
			v.cv.SetText("", v.medText, false)
		} else {
			v.lang = v.cv.SetText(v.entry.Name, string(v.data), true)
		}
		v.body.Objects = []fyne.CanvasObject{v.cv}
		v.wrapChk.Show()
	}
	v.body.Refresh()
	if !v.findBar.Hidden {
		v.runFind()
	}
	v.updateTitle()
	if v.w.focusObj != nil {
		v.w.focus()
	} else {
		v.w.Unfocus()
	}
}

// makeTree builds the tree view of the parsed document.
func (v *viewer) makeTree() {
	t := newTreeView(v.treeRoot)
	t.onKey = v.typedKey
	t.onRune = v.typedRune
	t.onShortcut = v.w.TypedShortcut
	t.onMove = func(*tnode) { v.updateTitle() }
	t.onCopy = func() {
		n := t.byID[t.cur]
		if n == nil {
			return
		}
		p := n.path
		if p == "" {
			p = "."
		}
		v.w.Clipboard().SetContent(p)
		v.status.SetText(fmt.Sprintf(tr("Copied the path %s"), p))
	}
	v.tree = t
}

func (v *viewer) updateTitle() {
	title := locDisplay(v.fs, v.path)
	if v.mode == "image" && v.fontInfo != "" {
		v.title.SetText(title)
		v.status.SetText(v.fontInfo + tr("   Z: zoom   F: full screen   Esc: close"))
		return
	}
	if v.mode == "image" {
		b := v.img.Image.Bounds()
		title = fmt.Sprintf(tr("%s   %d×%d"), vfs.Base(v.path), b.Dx(), b.Dy())
		if len(v.images) > 1 {
			title += fmt.Sprintf(tr("   %d / %d"), v.imgIdx+1, len(v.images))
		}
		v.title.SetText(title + v.tagsText() + v.showText())
		zoom := tr("fit to window")
		if !v.fit {
			zoom = "100%"
		}
		v.status.SetText(fmt.Sprintf(tr("%s   %s   ←/→ Space: previous/next   Z: zoom (%s)   F: full screen   I: EXIF   P: keep (green)   X: reject (red)   Del: to the trash   S: slideshow (+/−: pace)   Esc: close"),
			humanSize(v.entry.Size), v.entry.ModTime.Format("2006-01-02 15:04"), zoom))
		return
	}
	v.title.SetText(title)
	if v.mode == "media" {
		v.status.SetText(v.med.info + "   " + v.med.help() + tr("   Esc: close"))
		return
	}
	if v.mode == "plugin" {
		if v.plug.Title != "" {
			v.title.SetText(title + " — " + v.plug.Title)
		}
		v.status.SetText(fmt.Sprintf(tr("%s   preview by the %q plugin   T: text   H: hex   F4: edit   Esc: close"),
			humanSize(v.entry.Size), v.plug.Plugin))
		return
	}
	info := fmt.Sprintf(tr("%s   %d lines"), humanSize(v.entry.Size), len(v.cv.lines))
	if v.lang != "" && v.mode == "text" {
		info += "   " + v.lang
	}
	if v.truncated {
		info += fmt.Sprintf(tr("   (first %s shown)"), humanSize(int64(len(v.data))))
	}
	if v.treeErr != nil && v.mode == "text" {
		info += "   " + v.treeErr.Error()
	}
	if v.treeRoot != nil && v.mode == "text" {
		info += tr("   R: tree")
	}
	switch v.mode {
	case "tree":
		path := ""
		if n := v.tree.byID[v.tree.cur]; n != nil {
			path = n.path
			if path == "" {
				path = "."
			}
		}
		info = fmt.Sprintf(tr("%s   %d values   %s   ←/→: close / open   E / C: expand / collapse all   Ctrl+C: copy the path   T: text   Esc: close"),
			humanSize(v.entry.Size), v.tree.count, path)
	case "md":
		info = humanSize(v.entry.Size) + tr("   T: source  H: hex   Ctrl+F: find in source   F4: edit   Esc: close")
	default:
		info += "   Ctrl+F or /: find   N / Shift+N: next / previous   W: wrap   F4: edit   Esc: close"
	}
	v.status.SetText(info)
}

// ---------------------------------------------------------------- find

func (v *viewer) showFind() {
	if v.mode == "image" {
		return
	}
	if v.mode == "md" || v.mode == "tree" {
		v.setMode("text")
	}
	v.findBar.Show()
	if v.reading != nil {
		v.reading.setPinned(true)
	}
	v.w.Canvas().Focus(v.find)
	v.find.selectRange(0, len([]rune(v.find.Text)))
	v.runFind()
}

func (v *viewer) hideFind() {
	if v.findBar.Hidden {
		return
	}
	v.findBar.Hide()
	if v.reading != nil {
		v.reading.setPinned(false)
		v.reading.hide(v.reading.top)
	}
	v.w.Unfocus()
}

func (v *viewer) runFind() {
	v.cv.Find(v.find.Text, v.icase.Checked)
	if v.find.Text != "" {
		v.cv.Next(1)
	}
	v.updateFind()
}

func (v *viewer) updateFind() {
	cur, total := v.cv.MatchInfo()
	switch {
	case v.find.Text == "":
		v.findLbl.SetText("")
	case total == 0:
		v.findLbl.SetText(tr("not found"))
	default:
		v.findLbl.SetText(fmt.Sprintf(tr("%d of %d"), cur, total))
	}
}

// ---------------------------------------------------------------- keys

func (v *viewer) typedKey(ev *fyne.KeyEvent) {
	shift := currentModifiers()&fyne.KeyModifierShift != 0
	if v.mode == "image" && v.fontInfo != "" {
		switch ev.Name {
		case fyne.KeyEscape:
			if v.w.FullScreen() {
				v.w.SetFullScreen(false)
				return
			}
			v.w.Close()
		case fyne.KeyF3, fyne.KeyF10:
			v.w.Close()
		}
		return
	}
	if v.mode == "image" {
		switch ev.Name {
		case fyne.KeyRight, fyne.KeySpace, fyne.KeyPageDown, fyne.KeyDown:
			v.stepImage(1)
		case fyne.KeyLeft, fyne.KeyBackspace, fyne.KeyPageUp, fyne.KeyUp:
			v.stepImage(-1)
		case fyne.KeyHome:
			v.gotoImage(0)
		case fyne.KeyEnd:
			v.gotoImage(len(v.images) - 1)
		case fyne.KeyEscape:
			if v.w.FullScreen() {
				v.w.SetFullScreen(false)
				return
			}
			v.w.Close()
		case fyne.KeyF3, fyne.KeyF10:
			v.w.Close()
		case fyne.KeyF4:
			v.edit()
		case fyne.KeyDelete:
			v.stopShow()
			v.deleteImage()
		}
		return
	}
	if v.mode == "media" {
		if v.med.key(ev) {
			return
		}
		switch ev.Name {
		case fyne.KeyEscape:
			if v.w.FullScreen() {
				v.w.SetFullScreen(false)
				return
			}
			v.w.Close()
		case fyne.KeyF3, fyne.KeyF10:
			v.w.Close()
		}
		return
	}
	md := v.mode == "md"
	switch ev.Name {
	case fyne.KeyEscape:
		if v.w.FullScreen() {
			v.w.SetFullScreen(false) // out of reading first
			return
		}
		v.w.Close()
	case fyne.KeyF3, fyne.KeyF10:
		v.w.Close()
	case fyne.KeyF4:
		v.edit()
	case fyne.KeyF7:
		v.showFind()
	case fyne.KeyUp:
		if md {
			v.md.Scroll(-40)
		} else {
			v.cv.Scroll(-1)
		}
	case fyne.KeyDown:
		if md {
			v.md.Scroll(40)
		} else {
			v.cv.Scroll(1)
		}
	case fyne.KeyPageUp:
		if md {
			v.md.Page(-1)
		} else {
			v.cv.Page(-1)
		}
	case fyne.KeyPageDown, fyne.KeySpace:
		dir := 1
		if shift && ev.Name == fyne.KeySpace {
			dir = -1
		}
		if md {
			v.md.Page(dir)
		} else {
			v.cv.Page(dir)
		}
	case fyne.KeyHome:
		if md {
			v.md.ScrollToRatio(0)
		} else {
			v.cv.Home()
		}
	case fyne.KeyEnd:
		if md {
			v.md.ScrollToRatio(1)
		} else {
			v.cv.End()
		}
	case fyne.KeyLeft:
		v.cv.ScrollH(-8)
	case fyne.KeyRight:
		v.cv.ScrollH(8)
	case fyne.KeyReturn, fyne.KeyEnter:
		if v.find.Text != "" {
			v.cv.Next(1)
			v.updateFind()
		}
	}
}

func (v *viewer) typedRune(r rune) {
	if v.mode == "image" && v.fontInfo != "" {
		switch r {
		case 'z', 'Z', 'я', 'Я', '1':
			v.fit = !v.fit
			v.applyZoom()
		case 'f', 'F', 'а', 'А':
			v.w.SetFullScreen(!v.w.FullScreen())
		}
		return
	}
	if v.mode == "image" {
		switch r {
		case 'z', 'Z', 'я', 'Я', '1':
			v.fit = !v.fit
			v.applyZoom()
		case 'f', 'F', 'а', 'А':
			v.w.SetFullScreen(!v.w.FullScreen())
		case 'i', 'I', 'ш', 'Ш':
			v.showExif()
		case 'p', 'P', 'з', 'З':
			v.toggleImageTag("green")
		case 'x', 'X', 'ч', 'Ч':
			v.toggleImageTag("red")
		case 's', 'S', 'ы', 'Ы':
			v.toggleShow()
		case '+', '=':
			v.changePace(-1) // faster
		case '-', '_':
			v.changePace(1)
		}
		return
	}
	if v.mode == "media" {
		if v.med.rune(r) {
			return
		}
		switch r {
		case 't', 'T', 'е', 'Е':
			v.setMode("text")
		case 'h', 'H', 'р', 'Р':
			v.setMode("hex")
		case 'p', 'P', 'з', 'З':
			v.setMode("media")
		}
		return
	}
	switch r {
	case '/':
		v.showFind()
	case 'n', 'т':
		v.cv.Next(1)
		v.updateFind()
	case 'N', 'Т':
		v.cv.Next(-1)
		v.updateFind()
	case 'r', 'R', 'к', 'К':
		v.setMode("tree")
	case 'e', 'E', 'у', 'У':
		if v.mode == "tree" {
			v.tree.openAll()
		}
	case 'c', 'C', 'с', 'С':
		if v.mode == "tree" {
			v.tree.CloseAllBranches()
			v.tree.OpenBranch("#" + v.treeRoot.path)
			v.tree.moveTo("#" + v.treeRoot.path)
		}
	case 'w', 'W', 'ц', 'Ц':
		if v.mode == "text" {
			v.wrapChk.SetChecked(!v.wrapChk.Checked)
		}
	case 't', 'T', 'е', 'Е':
		v.setMode("text")
	case 'h', 'H', 'р', 'Р':
		v.setMode("hex")
	case 'm', 'M', 'ь', 'Ь':
		v.setMode("md")
	case 'p', 'P', 'з', 'З':
		v.setMode("media")
		v.setMode("plugin")
	}
}

func (v *viewer) copyText() {
	if v.mode == "text" || v.mode == "md" {
		v.w.Clipboard().SetContent(string(v.data))
		v.status.SetText(tr("Copied the whole text to the clipboard"))
	}
}

func (v *viewer) edit() {
	f, p := v.fs, v.path
	v.w.Close()
	v.a.editPath(f, p)
}

// followLink opens a relative link from a Markdown document.
func (v *viewer) followLink(target string) {
	p := v.md.resolveLink(target)
	e, err := v.fs.Stat(p)
	if err != nil {
		showErrorIn(v.a.win, err, nil)
		return
	}
	if e.IsDir {
		if lp, ok := v.fs.(vfs.LocalPather); ok {
			v.a.navigateAddress(v.a.activePanel(), lp.LocalPath(p))
		}
		return
	}
	if !isMarkdownName(e.Name) && !isImageName(e.Name) {
		if lp, ok := v.fs.(vfs.LocalPather); ok {
			u := &url.URL{Scheme: "file", Path: lp.LocalPath(p)}
			_ = fyne.CurrentApp().OpenURL(u)
			return
		}
	}
	go func() {
		data, trunc, err := readHead(v.fs, p, e)
		uiDo(func() {
			if err != nil {
				showErrorIn(v.a.win, err, nil)
				return
			}
			v.images = nil
			v.load(p, e, data, trunc)
		})
	}()
}

// ---------------------------------------------------------------- images

func (v *viewer) showImage(im image.Image) {
	v.mode = "image"
	v.hideFind()
	v.modeSel.Hide()
	v.wrapChk.Hide()
	if v.img == nil {
		v.img = canvas.NewImageFromImage(im)
		v.img.ScaleMode = canvas.ImageScaleSmooth
		v.imgBox = container.NewScroll(v.img)
	} else {
		v.img.Image = im
	}
	v.applyZoom()
	if v.images == nil && v.fontInfo == "" {
		v.listImages()
	}
	v.updateTitle()
}

func (v *viewer) applyZoom() {
	if v.img == nil {
		return
	}
	if v.fit {
		v.img.FillMode = canvas.ImageFillContain
		v.img.SetMinSize(fyne.NewSize(1, 1))
		v.body.Objects = []fyne.CanvasObject{v.img}
	} else {
		v.img.FillMode = canvas.ImageFillOriginal
		b := v.img.Image.Bounds()
		scale := float32(1)
		if c := fyne.CurrentApp().Driver().CanvasForObject(v.body); c != nil && c.Scale() > 0 {
			scale = c.Scale()
		}
		v.img.SetMinSize(fyne.NewSize(float32(b.Dx())/scale, float32(b.Dy())/scale))
		v.imgBox.Content = v.img
		v.body.Objects = []fyne.CanvasObject{v.imgBox}
	}
	v.img.Refresh()
	v.body.Refresh()
	v.updateTitle()
}

// isViewedPicture: the pictures the viewer steps through, HEIC and AVIF
// too (shown through a program, see pics.DecodeShown).
func isViewedPicture(n string) bool {
	switch (vfs.Entry{Name: n}).Ext() {
	case "heic", "heif", "avif":
		return true
	}
	return isImageName(n)
}

// listImages finds the pictures in the same folder for next/previous.
func (v *viewer) listImages() {
	f, dir, name := v.fs, v.fs.Parent(v.path), v.entry.Name
	v.images = []vfs.Entry{v.entry}
	v.imgIdx = 0
	go func() {
		es, err := f.List(dir)
		if err != nil {
			return
		}
		var imgs []vfs.Entry
		for _, e := range es {
			if !e.IsDir && isViewedPicture(e.Name) {
				imgs = append(imgs, e)
			}
		}
		vfs.SortEntries(imgs, vfs.SortName, false)
		uiDo(func() {
			if v.mode != "image" || v.fs.Parent(v.path) != dir {
				return
			}
			for i, e := range imgs {
				if e.Name == name {
					v.images, v.imgIdx = imgs, i
				}
			}
			v.updateTitle()
		})
	}()
}

func (v *viewer) stepImage(d int) {
	if len(v.images) < 2 {
		return
	}
	v.gotoImage((v.imgIdx + d + len(v.images)) % len(v.images))
}

func (v *viewer) gotoImage(i int) {
	if i < 0 || i >= len(v.images) || i == v.imgIdx {
		return
	}
	v.imgIdx = i
	e := v.images[i]
	p := v.fs.Join(v.fs.Parent(v.path), e.Name)
	f := v.fs
	go func() {
		data, trunc, err := readHead(f, p, e)
		var im image.Image
		if err == nil {
			im, _, err = pics.DecodeShown(data)
		}
		uiDo(func() {
			if v.imgIdx != i {
				return // the user moved on
			}
			if err != nil {
				v.status.SetText(e.Name + ": " + err.Error())
				return
			}
			v.path, v.entry, v.data, v.truncated = p, e, data, trunc
			v.w.SetTitle(tr("View — ") + e.Name)
			v.img.Image = im
			v.applyZoom()
		})
	}()
}

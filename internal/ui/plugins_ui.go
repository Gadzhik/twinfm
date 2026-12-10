package ui

import (
	"bytes"
	"context"
	"fmt"
	"image/color"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/canvas"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/dialog"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"

	"twinfm/internal/plugins"
	"twinfm/internal/vfs"
)

const pluginPrefix = "plugin:"

// ---------------------------------------------------------------- loading

func (a *App) loadPlugins() {
	a.plugins = &plugins.Manager{Dir: a.cfg.PluginDir(), Host: &pluginHost{a: a}}
	_ = a.plugins.Load(a.pluginsOff())
}

func (a *App) pluginsOff() map[string]bool {
	off := map[string]bool{}
	for _, k := range a.cfg.PluginsOff {
		off[k] = true
	}
	return off
}

// reloadPlugins rereads the plugin folder (after editing a plugin).
func (a *App) reloadPlugins() {
	_ = a.plugins.Load(a.pluginsOff())
	a.rebuildBindings()
	a.win.SetMainMenu(a.buildMenu())
	if a.pluginsView != nil {
		a.pluginsView.rebuild()
	}
	ok, bad := 0, 0
	for _, p := range a.plugins.Plugins {
		switch {
		case p.Disabled:
		case p.Err != nil:
			bad++
		default:
			ok++
		}
	}
	note := fmt.Sprintf(tr("Plugins reloaded: %d running"), ok)
	if bad > 0 {
		note += fmt.Sprintf(tr(", %d with errors (Plugins → Manage plugins)"), bad)
	}
	a.setStatusNote(note)
}

func (a *App) pluginCommand(id string) *plugins.Command {
	if a.plugins == nil || !strings.HasPrefix(id, pluginPrefix) {
		return nil
	}
	return a.plugins.Command(strings.TrimPrefix(id, pluginPrefix))
}

// hotkeyActions is every action whose keys can be set: built-ins and plugin commands.
func (a *App) hotkeyActions() []Action {
	out := append([]Action(nil), actions...)
	if a.plugins != nil {
		for _, c := range a.plugins.Commands() {
			out = append(out, Action{ID: pluginPrefix + c.ID, Title: c.Title, Group: "Plugins"})
		}
	}
	return out
}

// runPlugin runs a command off the UI thread: plugins may wait for dialogs.
func (a *App) runPlugin(c *plugins.Command) {
	a.setStatusNote(c.Title + "…")
	go func() {
		err := a.plugins.Run(c)
		uiDo(func() {
			if err != nil {
				a.showError(err)
			} else if p := a.activePanel(); p.status.Text == c.Title+"…" {
				p.updateStatus()
			}
		})
	}()
}

// pluginMenu lists the plugin commands and the plugin tools.
func (a *App) pluginMenu() *fyne.Menu {
	var items []*fyne.MenuItem
	if a.plugins != nil {
		cmds := a.plugins.Commands()
		sort.SliceStable(cmds, func(i, j int) bool { return cmds[i].Title < cmds[j].Title })
		for _, c := range cmds {
			c := c
			label := c.Title
			if ks := a.keysFor(pluginPrefix + c.ID); len(ks) > 0 {
				label += "  (" + strings.Join(ks, " / ") + ")"
			}
			items = append(items, fyne.NewMenuItem(label, func() { a.runPlugin(c) }))
		}
	}
	if len(items) > 0 {
		items = append(items, fyne.NewMenuItemSeparator())
	}
	m := a.groupMenu("Plugins", "Plugins")
	m.Items = append(items, m.Items...)
	return m
}

// ---------------------------------------------------------------- host

// pluginHost gives plugins access to the panels and dialogs. Its methods run
// on plugin goroutines and hop to the UI thread.
type pluginHost struct{ a *App }

func (h *pluginHost) Panel(other bool) plugins.PanelInfo {
	var info plugins.PanelInfo
	uiDoWait(func() {
		p := h.a.activePanel()
		if other {
			p = p.other()
		}
		info = h.a.panelInfo(p)
	})
	return info
}

func (a *App) panelInfo(p *Panel) plugins.PanelInfo {
	t := p.tab()
	lp, local := t.fs.(vfs.LocalPather)
	conv := func(vp string) string {
		if local {
			return lp.LocalPath(vp)
		}
		return locDisplay(t.fs, vp)
	}
	info := plugins.PanelInfo{Dir: conv(t.path), Local: local, Selected: []string{}, Files: []plugins.EntryInfo{}}
	for _, e := range t.items {
		if e.Name == ".." {
			continue
		}
		full := t.fs.Join(t.path, e.Name)
		info.Files = append(info.Files, plugins.EntryInfo{Name: e.Name, Path: conv(full), Size: e.Size, IsDir: e.IsDir, ModTime: e.ModTime.UnixMilli()})
	}
	if t.cursor >= 0 && t.cursor < len(t.items) && t.items[t.cursor].Name != ".." {
		info.Cursor = conv(t.fs.Join(t.path, t.items[t.cursor].Name))
	}
	for _, it := range p.selectedItems() {
		info.Selected = append(info.Selected, conv(it.Path))
	}
	return info
}

func (h *pluginHost) Message(title, text string) {
	done := make(chan struct{})
	uiDo(func() { message(h.a.win, title, text, func() { h.a.focusActive(); close(done) }) })
	<-done
}

func (h *pluginHost) ShowText(title, text string, markdown bool) {
	uiDo(func() { h.a.showTextDoc(title, text, markdown) })
}

func (h *pluginHost) Prompt(title, label, def string) (string, bool) {
	type answer struct {
		s  string
		ok bool
	}
	ch := make(chan answer, 1)
	uiDo(func() {
		entry := newDlgEntry()
		entry.SetText(def)
		d := dialog.NewForm(title, tr("OK"), tr("Cancel"), []*widget.FormItem{widget.NewFormItem(label, entry)}, func(ok bool) {
			h.a.focusActive()
			ch <- answer{entry.Text, ok}
		}, h.a.win)
		d.Resize(fyne.NewSize(460, 150))
		armForm(h.a.win, d, entry, entry)
		entry.selectRange(0, len([]rune(def)))
	})
	r := <-ch
	return r.s, r.ok
}

func (h *pluginHost) Confirm(title, text string) bool {
	ch := make(chan bool, 1)
	uiDo(func() {
		confirm(h.a.win, title, text, tr("OK"), func(ok bool) { h.a.focusActive(); ch <- ok })
	})
	return <-ch
}

// Refresh reloads both panels and waits until they are listed again, so a
// following Select sees new files.
func (h *pluginHost) Refresh() {
	uiDoWait(func() {
		for _, p := range h.a.panels {
			p.reload()
		}
	})
	h.waitLoaded()
}

func (h *pluginHost) waitLoaded() {
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		busy := false
		uiDoWait(func() {
			for _, p := range h.a.panels {
				if p.tab().loading {
					busy = true
				}
			}
		})
		if !busy {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func (h *pluginHost) Navigate(path string) error {
	vp := vfs.FromOS(path)
	e, err := h.a.local.Stat(vp)
	if err != nil {
		return err
	}
	uiDoWait(func() {
		p := h.a.activePanel()
		if e.IsDir {
			p.navigate(h.a.local, vp, nil, "")
		} else {
			p.navigate(h.a.local, h.a.local.Parent(vp), nil, e.Name)
		}
	})
	h.waitLoaded()
	return nil
}

func (h *pluginHost) Select(names []string) {
	uiDoWait(func() {
		p := h.a.activePanel()
		t := p.tab()
		want := map[string]bool{}
		for _, n := range names {
			want[filepath.Base(n)] = true
		}
		first := -1
		for i, e := range t.items {
			if want[e.Name] && e.Name != ".." {
				t.sel[e.Name] = true
				if first < 0 {
					first = i
				}
			}
		}
		if first >= 0 {
			p.setCursor(first)
		}
		p.list.refreshItems()
		p.updateStatus()
	})
}

func (h *pluginHost) Status(text string) { uiDo(func() { h.a.setStatusNote(text) }) }

func (h *pluginHost) SetClipboard(text string) {
	uiDo(func() { h.a.win.Clipboard().SetContent(text) })
}

// ---------------------------------------------------------------- previews

// pluginPreview asks a plugin to preview the file. ok is false when no
// plugin handles it (or the plugin declined), so the usual preview is used.
func (a *App) pluginPreview(ctx context.Context, f vfs.FS, full string, e vfs.Entry) (*plugins.Preview, bool, error) {
	if a.plugins == nil || e.IsDir || !a.plugins.HasPreviewer(e.Name) {
		return nil, false, nil
	}
	if _, local := f.(vfs.LocalPather); !local && e.Size > remoteMediaLimit {
		return nil, false, nil
	}
	lp, err := a.localCopy(f, full)
	if err != nil {
		return nil, true, err
	}
	res, ok, err := a.plugins.Preview(ctx, lp)
	if !ok && err == nil {
		return nil, false, nil
	}
	return &res, true, err
}

// pluginObject shows a plugin's preview result.
func pluginObject(res *plugins.Preview, f vfs.FS, dir string) fyne.CanvasObject {
	var text fyne.CanvasObject
	switch {
	case res.Markdown != "":
		md := newMDView(f, dir)
		md.SetText(res.Markdown, false)
		text = md.scroll
	case res.Text != "":
		cv := newCodeView()
		cv.SetWrap(false)
		cv.SetText("", res.Text, false)
		text = cv
	}
	var img fyne.CanvasObject
	if len(res.Image) > 0 {
		ci := canvas.NewImageFromReader(bytes.NewReader(res.Image), "plugin-preview")
		ci.FillMode = canvas.ImageFillContain
		ci.ScaleMode = canvas.ImageScaleSmooth
		ci.SetMinSize(fyne.NewSize(120, 120))
		img = ci
	}
	switch {
	case img != nil && text != nil:
		s := container.NewVSplit(img, text)
		s.Offset = 0.6
		return s
	case img != nil:
		return img
	case text != nil:
		return text
	}
	return centered(tr("(the plugin returned nothing to show)"))
}

// ---------------------------------------------------------------- text in a panel

// showTextDoc shows text or Markdown (command output, plugin results) in
// the other panel.
func (a *App) showTextDoc(title, text string, markdown bool) *docFrame {
	return a.showTextDocAs(title, text, markdown, "")
}

// showTextDocAs is showTextDoc coloured as the file name says
// ("x.diff", "x.json"); "" leaves it plain.
func (a *App) showTextDocAs(title, text string, markdown bool, name string) *docFrame {
	f := newDocFrame(a)
	f.title = title
	var body fyne.CanvasObject
	var scroll func(lines int)
	var page func(dir int)
	var home func(end bool)
	if markdown {
		md := newMDView(a.local, vfs.HomeDir())
		md.SetText(text, false)
		body = md.scroll
		scroll = func(n int) { md.Scroll(float32(n) * 40) }
		page = md.Page
		home = func(end bool) {
			if end {
				md.ScrollToRatio(1)
			} else {
				md.ScrollToRatio(0)
			}
		}
	} else {
		cv := newCodeView()
		cv.SetWrap(true)
		cv.SetText(name, text, name != "")
		cv.onTap = f.Unfocus
		body = cv
		scroll, page = cv.Scroll, cv.Page
		home = func(end bool) {
			if end {
				cv.End()
			} else {
				cv.Home()
			}
		}
	}
	copyBtn := widget.NewButtonWithIcon(tr("Copy"), theme.ContentCopyIcon(), func() {
		a.win.Clipboard().SetContent(text)
		a.setStatusNote(tr("Copied to the clipboard"))
	})
	maxBtn := widget.NewButtonWithIcon("", theme.ViewFullScreenIcon(), func() { f.toggleMaximize() })
	closeBtn := widget.NewButtonWithIcon("", theme.CancelIcon(), f.Close)
	for _, b := range []*widget.Button{copyBtn, maxBtn, closeBtn} {
		b.Importance = widget.LowImportance
	}
	header, _ := docHeader(title, copyBtn, maxBtn, closeBtn)
	help := widget.NewLabel(tr("↑/↓ PgUp/PgDn Home/End: scroll   F11: both panels   Esc: close"))
	help.Importance = widget.LowImportance
	help.Truncation = fyne.TextTruncateEllipsis
	f.SetContent(container.NewBorder(header, help, nil, nil, body))
	f.onKey = func(ev *fyne.KeyEvent) {
		switch ev.Name {
		case fyne.KeyEscape, fyne.KeyF3, fyne.KeyF10:
			f.Close()
		case fyne.KeyUp:
			scroll(-1)
		case fyne.KeyDown:
			scroll(1)
		case fyne.KeyPageUp:
			page(-1)
		case fyne.KeyPageDown, fyne.KeySpace:
			page(1)
		case fyne.KeyHome:
			home(false)
		case fyne.KeyEnd:
			home(true)
		}
	}
	f.shortcuts["Ctrl+C"] = func() { a.win.Clipboard().SetContent(text) }
	a.activePanel().other().openDoc(f)
	f.focus()
	return f
}

func (a *App) showPluginAPI() {
	a.showTextDoc(tr("Plugin API"), plugins.APIDoc(a.cfg.PluginDir()), true)
}

// ---------------------------------------------------------------- manager

type pluginsView struct {
	a     *App
	frame *docFrame
	box   *fyne.Container
}

func (a *App) showPlugins() {
	if a.pluginsView != nil {
		a.pluginsView.frame.focus()
		return
	}
	v := &pluginsView{a: a, box: container.NewVBox()}
	f := newDocFrame(a)
	f.owner = v
	v.frame = f
	btn := func(label string, icon fyne.Resource, fn func()) *widget.Button {
		b := widget.NewButtonWithIcon(label, icon, fn)
		b.Importance = widget.LowImportance
		return b
	}
	header, _ := docHeader(tr("Plugins"),
		btn(tr("Reload"), theme.ViewRefreshIcon(), a.reloadPlugins),
		btn(tr("Folder"), theme.FolderOpenIcon(), v.openFolder),
		btn(tr("Examples"), theme.ContentAddIcon(), v.installExamples),
		btn("API", theme.HelpIcon(), a.showPluginAPI),
		btn("", theme.CancelIcon(), f.Close))
	help := widget.NewLabel(tr("R: reload   O: open the folder   Esc: close"))
	help.Importance = widget.LowImportance
	f.SetContent(container.NewBorder(header, help, nil, nil, container.NewVScroll(container.NewPadded(v.box))))
	f.onKey = func(ev *fyne.KeyEvent) {
		if ev.Name == fyne.KeyEscape {
			f.Close()
		}
	}
	f.onRune = func(r rune) {
		switch r {
		case 'r', 'R':
			a.reloadPlugins()
		case 'o', 'O':
			v.openFolder()
		}
	}
	f.onClosed = func() { a.pluginsView = nil }
	a.pluginsView = v
	v.rebuild()
	a.activePanel().other().openDoc(f)
	f.focus()
}

func (v *pluginsView) openFolder() {
	a := v.a
	dir := a.cfg.PluginDir()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		a.showError(err)
		return
	}
	// open it in the panel next to the list
	p := v.frame.panel.other()
	p.navigate(a.local, vfs.FromOS(dir), nil, "")
	p.focus()
}

func (v *pluginsView) installExamples() {
	added, err := plugins.InstallExamples(v.a.cfg.PluginDir())
	if err != nil {
		v.a.showError(err)
		return
	}
	v.a.reloadPlugins()
	if len(added) == 0 {
		v.a.setStatusNote(tr("The examples are already in the plugin folder"))
	} else {
		v.a.setStatusNote(tr("Added ") + strings.Join(added, ", "))
	}
}

func (v *pluginsView) rebuild() {
	a := v.a
	v.box.Objects = nil
	dir := a.cfg.PluginDir()
	if len(a.plugins.Plugins) == 0 {
		l := widget.NewLabel(tr("No plugins yet. Plugins are JavaScript files (*.js) in\n") + dir +
			tr("\n\nThey add commands (the Plugins menu, hotkeys) and previews of file types in Ctrl+Q and F3. ") +
			tr("\"Examples\" adds a few to start from: a CSV table preview, a JSON formatter, line counting and git status. ") +
			tr("\"API\" describes everything a plugin can do."))
		l.Wrapping = fyne.TextWrapWord
		v.box.Add(l)
		v.box.Refresh()
		return
	}
	for _, p := range a.plugins.Plugins {
		v.box.Add(v.card(p))
	}
	v.box.Refresh()
}

func (v *pluginsView) card(p *plugins.Plugin) fyne.CanvasObject {
	a := v.a
	key := p.Key()
	title := widget.NewLabel(p.Name)
	title.TextStyle.Bold = true
	if p.Version != "" {
		title.SetText(p.Name + "  " + p.Version)
	}
	on := widget.NewCheck("", nil)
	on.SetChecked(!p.Disabled)
	on.OnChanged = func(enabled bool) {
		var off []string
		for _, k := range a.cfg.PluginsOff {
			if k != key {
				off = append(off, k)
			}
		}
		if !enabled {
			off = append(off, key)
		}
		a.cfg.PluginsOff = off
		_ = a.cfg.Save()
		a.reloadPlugins()
	}
	var lines []fyne.CanvasObject
	if p.Description != "" {
		d := widget.NewLabel(p.Description)
		d.Wrapping = fyne.TextWrapWord
		lines = append(lines, d)
	}
	status := ""
	switch {
	case p.Disabled:
		status = tr("Disabled")
	case p.Err != nil:
	default:
		var parts []string
		if n := len(p.Commands); n > 0 {
			var names []string
			for _, c := range p.Commands {
				n := c.Title
				if ks := a.keysFor(pluginPrefix + c.ID); len(ks) > 0 {
					n += " (" + strings.Join(ks, ", ") + ")"
				}
				names = append(names, n)
			}
			parts = append(parts, tr("Commands: ")+strings.Join(names, ", "))
		}
		for _, pv := range p.Previewers {
			parts = append(parts, tr("Preview: .")+strings.Join(pv.Exts, ", ."))
		}
		if len(parts) == 0 {
			parts = append(parts, tr("Adds nothing yet"))
		}
		status = strings.Join(parts, "\n")
	}
	if status != "" {
		s := widget.NewLabel(status)
		s.Wrapping = fyne.TextWrapWord
		lines = append(lines, s)
	}
	if p.Err != nil {
		el := widget.NewLabel(p.Err.Error())
		el.Wrapping = fyne.TextWrapWord
		el.Importance = widget.DangerImportance
		lines = append(lines, el)
	}
	file := widget.NewLabel(p.File)
	file.Importance = widget.LowImportance
	file.Truncation = fyne.TextTruncateEllipsis
	lines = append(lines, file)

	edit := widget.NewButtonWithIcon(tr("Edit"), theme.DocumentCreateIcon(), func() {
		v.frame.panel.other().focus()
		a.editPath(a.local, vfs.FromOS(p.File))
	})
	logBtn := widget.NewButtonWithIcon(tr("Log"), theme.ListIcon(), func() {
		l := p.Log()
		text := strings.Join(l, "\n")
		if len(l) == 0 {
			text = tr("(nothing logged yet — console.log() in the plugin writes here)")
		}
		a.showTextDoc(tr("Log — ")+p.Name, text, false)
	})
	edit.Importance, logBtn.Importance = widget.LowImportance, widget.LowImportance
	head := container.NewBorder(nil, nil, on, container.NewHBox(logBtn, edit), title)
	bg := canvas.NewRectangle(theme.Color(theme.ColorNameInputBackground))
	bg.CornerRadius = 6
	if p.Err != nil {
		bg.StrokeColor = theme.Color(theme.ColorNameError)
		bg.StrokeWidth = 1
	} else {
		bg.StrokeColor = color.Transparent
	}
	return container.NewPadded(container.NewStack(bg, container.NewPadded(container.NewVBox(append([]fyne.CanvasObject{head}, lines...)...))))
}

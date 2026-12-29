package ui

import (
	"context"
	"errors"
	"fmt"
	"image/color"
	"path/filepath"
	"runtime"
	"strings"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/canvas"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/dialog"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"

	"twinfm/internal/tags"
	"twinfm/internal/vfs"
)

// Tags: words and colours kept on the files themselves (internal/tags).
// A panel reads them with the listing of a folder on this computer; "#"
// in the quick filter shows the files with a tag (#red, #work), and with
// the flat view (Alt+B) all such files below the folder.

// colourNames are the colour tags as the user reads them.
var colourNames = map[string]string{
	"red": "red", "orange": "orange", "yellow": "yellow", "green": "green",
	"blue": "blue", "purple": "purple", "gray": "gray",
}

func tagLabel(t string) string {
	if n, ok := colourNames[strings.ToLower(t)]; ok {
		return tr(n)
	}
	return t
}

// readTags reads the tags of a listing; a drive that keeps none stops it
// at the first file.
func readTags(ctx context.Context, dir string, entries []vfs.Entry) map[string][]string {
	out := map[string][]string{}
	for _, e := range entries {
		if ctx.Err() != nil {
			return out
		}
		l, err := tags.Get(filepath.Join(dir, filepath.FromSlash(e.Name)))
		if errors.Is(err, tags.ErrUnsupported) {
			return out
		}
		if len(l) > 0 {
			out[e.Name] = l
		}
	}
	return out
}

// tagMatch: q "" matches any tagged file; else a tag (or a colour's name
// in the user's language) starting with q.
func tagMatch(list []string, q string) bool {
	if q == "" {
		return len(list) > 0
	}
	for _, t := range list {
		if strings.HasPrefix(strings.ToLower(t), q) || strings.HasPrefix(strings.ToLower(tagLabel(t)), q) {
			return true
		}
	}
	return false
}

// tagMarks shows a row's tags: a dot for each colour, the words dim.
type tagMarks struct {
	dots []*canvas.Circle
	text *canvas.Text
	box  *fyne.Container
}

const dotSize = 9

type marksLayoutT struct{ m *tagMarks }

func (l marksLayoutT) MinSize([]fyne.CanvasObject) fyne.Size {
	w, h := float32(0), float32(dotSize)
	for _, d := range l.m.dots {
		if d.Visible() {
			w += dotSize + 3
		}
	}
	if l.m.text.Visible() && l.m.text.Text != "" {
		ts := l.m.text.MinSize()
		w += ts.Width + 2
		h = max(h, ts.Height)
	}
	return fyne.NewSize(w, h)
}

func (l marksLayoutT) Layout(_ []fyne.CanvasObject, size fyne.Size) {
	x := float32(0)
	for _, d := range l.m.dots {
		if d.Visible() {
			d.Resize(fyne.NewSize(dotSize, dotSize))
			d.Move(fyne.NewPos(x, (size.Height-dotSize)/2))
			x += dotSize + 3
		}
	}
	if l.m.text.Visible() {
		ts := l.m.text.MinSize()
		l.m.text.Resize(ts)
		l.m.text.Move(fyne.NewPos(x+2, (size.Height-ts.Height)/2))
	}
}

func newTagMarks() *tagMarks {
	m := &tagMarks{text: canvas.NewText("", theme.Color(theme.ColorNamePlaceHolder))}
	m.text.TextSize = theme.TextSize() - 2
	objs := []fyne.CanvasObject{}
	for range tags.Colours {
		d := canvas.NewCircle(color.Transparent)
		d.Hide()
		m.dots = append(m.dots, d)
		objs = append(objs, d)
	}
	objs = append(objs, m.text)
	m.box = container.New(marksLayoutT{m}, objs...)
	m.box.Hide()
	return m
}

// set shows list; it says whether anything is shown.
func (m *tagMarks) set(list []string) bool {
	i := 0
	var words []string
	for _, t := range tags.Sorted(list) {
		if c, ok := tags.Colour(t); ok {
			if i < len(m.dots) {
				m.dots[i].FillColor = c
				m.dots[i].Show()
				i++
			}
			continue
		}
		words = append(words, t)
	}
	for ; i < len(m.dots); i++ {
		m.dots[i].Hide()
	}
	s := strings.Join(words, ", ")
	if r := []rune(s); len(r) > 24 {
		s = string(r[:23]) + "…"
	}
	m.text.Text = s
	m.text.Color = theme.Color(theme.ColorNamePlaceHolder)
	m.text.TextSize = theme.TextSize() - 2
	if len(list) == 0 {
		m.box.Hide()
		return false
	}
	m.box.Show()
	return true
}

// tagTargets: the OS paths of the selection (or the file under the
// cursor), with their names in the panel.
func (a *App) tagTargets() (p *Panel, paths, names []string, err error) {
	p = a.activePanel()
	t := p.tab()
	lp, ok := t.fs.(vfs.LocalPather)
	if !ok || len(t.stack) > 0 {
		return p, nil, nil, errors.New(tr("Tags are kept on files on this computer's drives, not on servers or in archives."))
	}
	add := func(e vfs.Entry) {
		paths = append(paths, filepath.Join(lp.LocalPath(t.path), filepath.FromSlash(e.Name)))
		names = append(names, e.Name)
	}
	for _, e := range t.items {
		if t.sel[e.Name] {
			add(e)
		}
	}
	if len(paths) == 0 {
		if e, ok := t.current(); ok && e.Name != ".." {
			add(e)
		}
	}
	if len(paths) == 0 {
		return p, nil, nil, errors.New(tr("Put the cursor on a file or select some first."))
	}
	return p, paths, names, nil
}

// applyTags writes change(old) to each target and shows the result.
func (a *App) applyTags(p *Panel, paths, names []string, change func([]string) []string) {
	t := p.tab()
	var failed []string
	var firstErr error
	for i, path := range paths {
		old, err := tags.Get(path)
		if err == nil {
			err = tags.Set(path, change(old))
		}
		if err != nil {
			failed = append(failed, filepath.Base(path))
			if firstErr == nil {
				firstErr = err
			}
			continue
		}
		now, _ := tags.Get(path)
		if t.tags == nil {
			t.tags = map[string][]string{}
		}
		if len(now) == 0 {
			delete(t.tags, names[i])
		} else {
			t.tags[names[i]] = now
		}
	}
	p.list.refreshItems()
	// the other panel may show the same folder
	if o := a.panels[1-a.active]; o != p && o.tab().fs == t.fs && o.tab().path == t.path {
		o.reload()
	}
	if firstErr != nil {
		msg := firstErr.Error()
		if errors.Is(firstErr, tags.ErrUnsupported) {
			msg = tr("This drive cannot keep tags (FAT, exFAT, some network shares): copy the files to another drive to tag them.")
		}
		a.showError(fmt.Errorf(tr("Tags not changed for %s: %s"), strings.Join(failed, ", "), msg))
	}
}

// toggleColour puts a colour on the targets, or takes it off when all of
// them have it (Ctrl+Alt+1…7).
func (a *App) toggleColour(colour string) {
	p, paths, names, err := a.tagTargets()
	if err != nil {
		a.showError(err)
		return
	}
	all := true
	for _, path := range paths {
		if l, _ := tags.Get(path); !tags.Has(l, colour) {
			all = false
			break
		}
	}
	a.applyTags(p, paths, names, func(l []string) []string {
		if all {
			return tags.Without(l, colour)
		}
		return tags.With(l, colour)
	})
}

// showTags: colours and words for the selected files, each one ticked
// when every file has it; only what is changed here is changed on them.
func (a *App) showTags() {
	p, paths, names, err := a.tagTargets()
	if err != nil {
		a.showError(err)
		return
	}
	count := map[string]int{} // lower case → files having it
	spell := map[string]string{}
	var words []string
	addWord := func(w string) {
		k := strings.ToLower(w)
		if _, ok := spell[k]; ok {
			return
		}
		spell[k] = w
		if _, colour := tags.Colour(w); !colour {
			words = append(words, w)
		}
	}
	for _, c := range tags.Colours {
		addWord(c)
	}
	for _, w := range a.cfg.TagWords {
		addWord(w)
	}
	for _, path := range paths {
		l, err := tags.Get(path)
		if err != nil && errors.Is(err, tags.ErrUnsupported) {
			a.showError(errors.New(tr("This drive cannot keep tags (FAT, exFAT, some network shares): copy the files to another drive to tag them.")))
			return
		}
		for _, t := range l {
			addWord(t)
			count[strings.ToLower(t)]++
		}
	}
	words = tags.Sorted(words)
	n := len(paths)

	type tick struct {
		key     string
		check   *widget.Check
		touched bool
	}
	var ticks []*tick
	mk := func(w string, dot fyne.CanvasObject) fyne.CanvasObject {
		k := strings.ToLower(w)
		label := tagLabel(w)
		if c := count[k]; c > 0 && c < n {
			label += fmt.Sprintf(tr(" (%d of %d)"), c, n)
		}
		tk := &tick{key: k}
		tk.check = widget.NewCheck(label, func(bool) { tk.touched = true })
		tk.check.Checked = count[k] == n
		ticks = append(ticks, tk)
		if dot == nil {
			return tk.check
		}
		return container.NewHBox(dot, tk.check)
	}
	colourRow := container.NewGridWrap(fyne.NewSize(150, 36))
	for _, c := range tags.Colours {
		rgb, _ := tags.Colour(c)
		d := canvas.NewCircle(rgb)
		d.Resize(fyne.NewSize(12, 12))
		box := container.NewWithoutLayout(d)
		d.Move(fyne.NewPos(4, 12))
		box.Resize(fyne.NewSize(18, 36))
		holder := container.New(&fixedSize{w: 18, h: 36}, box)
		colourRow.Add(container.NewHBox(holder, mk(c, nil)))
	}
	wordBox := container.NewGridWrap(fyne.NewSize(200, 36))
	for _, w := range words {
		wordBox.Add(mk(w, nil))
	}
	entry := newDlgEntry()
	entry.SetPlaceHolder(tr("A new tag: type it, Enter"))
	var d *dialog.ConfirmDialog
	save := func() {
		on, off := []string{}, []string{}
		for _, tk := range ticks {
			if !tk.touched {
				continue
			}
			if tk.check.Checked {
				on = append(on, spell[tk.key])
			} else {
				off = append(off, spell[tk.key])
			}
		}
		for _, w := range on {
			if _, colour := tags.Colour(w); !colour && !tags.Has(a.cfg.TagWords, w) {
				a.cfg.TagWords = append(a.cfg.TagWords, w)
			}
		}
		if len(a.cfg.TagWords) > 60 {
			a.cfg.TagWords = a.cfg.TagWords[len(a.cfg.TagWords)-60:]
		}
		_ = a.cfg.Save()
		d.Hide()
		if len(on)+len(off) > 0 {
			a.applyTags(p, paths, names, func(l []string) []string {
				for _, w := range off {
					l = tags.Without(l, w)
				}
				for _, w := range on {
					l = tags.With(l, w)
				}
				return l
			})
		}
		a.focusActive()
	}
	entry.onEnter = func() {
		w := tags.Clean(entry.Text)
		if w == "" {
			save()
			return
		}
		entry.SetText("")
		k := strings.ToLower(w)
		for _, tk := range ticks {
			if tk.key == k {
				tk.check.SetChecked(true)
				return
			}
		}
		spell[k] = w
		wordBox.Add(mk(w, nil))
		ticks[len(ticks)-1].check.SetChecked(true)
	}
	entry.onEsc = func() { d.Hide(); a.focusActive() }
	what := filepath.Base(paths[0])
	if n > 1 {
		what = plural(n, "file")
	}
	help := tr("Tags stay on the files when they are renamed, moved or copied, and Dolphin shows them too. In a panel, # in the quick filter shows the tagged files (#red, #work); with the flat view (Alt+B), all of them below the folder. Ctrl+Alt+1…7 put a colour on or off.")
	if runtime.GOOS != "linux" { // Dolphin is KDE's file manager: nothing to see it with here
		help = tr("Tags stay on the files when they are renamed, moved or copied. In a panel, # in the quick filter shows the tagged files (#red, #work); with the flat view (Alt+B), all of them below the folder. Ctrl+Alt+1…7 put a colour on or off.")
	}
	note := widget.NewLabel(help)
	note.Wrapping = fyne.TextWrapWord
	body := container.NewVBox(widget.NewLabel(tr("Colours")), colourRow, widget.NewLabel(tr("Words")), wordBox, entry, note)
	content, _ := withKeys(body, save, func() { d.Hide(); a.focusActive() })
	d = dialog.NewCustomConfirm(fmt.Sprintf(tr("Tags: %s"), what), tr("Save"), tr("Cancel"), content, func(ok bool) {
		if ok {
			save()
		} else {
			a.focusActive()
		}
	}, a.win)
	d.Resize(fyne.NewSize(660, 0))
	showDialog(a.win, d)
	a.win.Canvas().Focus(entry)
}

// fixedSize gives its one object a fixed size.
type fixedSize struct{ w, h float32 }

func (f *fixedSize) MinSize([]fyne.CanvasObject) fyne.Size { return fyne.NewSize(f.w, f.h) }
func (f *fixedSize) Layout(objs []fyne.CanvasObject, s fyne.Size) {
	for _, o := range objs {
		o.Resize(s)
	}
}

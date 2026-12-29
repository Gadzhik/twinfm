package ui

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/dialog"
	"fyne.io/fyne/v2/widget"

	"twinfm/internal/musictags"
	"twinfm/internal/ops"
	"twinfm/internal/vfs"
)

// Music tags (Alt+M): edit title, artist, album… of the selected music
// files; rename them by the tags, or read the tags out of their names.

func init() { musictags.Tr = func(s string) string { return tr(s) } }

const defaultMusicPattern = "[track] [artist] - [title]"

var musicFieldNames = map[string]string{
	musictags.Title: "Title", musictags.Artist: "Artist", musictags.Album: "Album",
	musictags.AlbumArtist: "Album artist", musictags.Year: "Year", musictags.Track: "Track", musictags.Genre: "Genre",
}

const (
	namesKeep = iota
	namesFromTags
	tagsFromNames
)

var musicNameModes = []string{"Keep the file names", "Rename the files by the pattern", "Read the tags from the names by the pattern"}

type musicFile struct {
	path string
	tags musictags.Tags
}

// musicPlan is what saving does to one file.
type musicPlan struct {
	set     musictags.Tags // fields to write
	newName string         // "" keeps the name
	note    string         // why it is skipped, or what is missing
}

func (a *App) musicFiles() (*Panel, []musicFile, error) {
	p := a.activePanel()
	t := p.tab()
	lp, ok := t.fs.(vfs.LocalPather)
	if !ok || len(t.stack) > 0 || t.fs.ReadOnly() {
		return p, nil, errors.New(tr("Music tags work on files on this computer's drives: copy the files here first."))
	}
	var out []musicFile
	for _, it := range p.selectedItems() {
		if it.Entry.IsDir || !musictags.Music(it.Entry.Name) {
			continue
		}
		path := lp.LocalPath(it.Path)
		tg, err := musictags.Read(path)
		if err != nil {
			tg = musictags.Tags{}
		}
		out = append(out, musicFile{path: path, tags: tg})
	}
	if len(out) == 0 {
		return p, nil, errors.New(tr("Put the cursor on a music file (MP3, FLAC, Ogg, Opus, M4A…) or select some."))
	}
	return p, out, nil
}

// planMusic works out each file's changes: the tags from its name (when
// read from names), then the edited fields over them; the new name from
// the tags the file will have.
func planMusic(files []musicFile, edits musictags.Tags, mode int, pattern string) ([]musicPlan, error) {
	if mode != namesKeep {
		if err := musictags.CheckPattern(pattern); err != nil {
			return nil, err
		}
	}
	plans := make([]musicPlan, len(files))
	seen := map[string]int{}
	for i, f := range files {
		after := musictags.Tags{}
		for k, v := range f.tags {
			after[k] = v
		}
		set := musictags.Tags{}
		base := strings.TrimSuffix(filepath.Base(f.path), filepath.Ext(f.path))
		if mode == tagsFromNames {
			got, ok := musictags.Parse(pattern, base)
			if !ok {
				plans[i].note = tr("the name does not fit the pattern: its tags are kept")
			}
			for k, v := range got {
				set[k] = v
			}
		}
		for k, v := range edits {
			set[k] = v
		}
		for k, v := range set {
			if f.tags[k] == v {
				delete(set, k)
				continue
			}
			after[k] = v
		}
		plans[i].set = set
		if mode == namesFromTags {
			name, missing := musictags.Name(pattern, after)
			switch {
			case name == "":
				plans[i].note = tr("no tags for the pattern: the name is kept")
				continue
			case len(missing) > 0:
				var ws []string
				for _, m := range missing {
					ws = append(ws, tr(musicFieldNames[m]))
				}
				plans[i].note = fmt.Sprintf(tr("no %s: the name is kept"), strings.Join(ws, ", "))
				continue
			}
			name += filepath.Ext(f.path)
			if name != filepath.Base(f.path) {
				key := strings.ToLower(filepath.Join(filepath.Dir(f.path), name))
				if j, dup := seen[key]; dup {
					return nil, fmt.Errorf(tr("%s and %s would both be named %q: add [track] or [album] to the pattern"),
						filepath.Base(files[j].path), filepath.Base(f.path), name)
				}
				seen[key] = i
				plans[i].newName = name
			}
		}
	}
	return plans, nil
}

func (p musicPlan) describe(f musicFile) string {
	var parts []string
	keys := make([]string, 0, len(p.set))
	for k := range p.set {
		keys = append(keys, k)
	}
	sort.Slice(keys, func(i, j int) bool { return fieldIndex(keys[i]) < fieldIndex(keys[j]) })
	for _, k := range keys {
		v := p.set[k]
		if v == "" {
			v = tr("(removed)")
		}
		parts = append(parts, tr(musicFieldNames[k])+": "+v)
	}
	s := filepath.Base(f.path)
	if p.newName != "" {
		s += "  →  " + p.newName
	}
	if len(parts) > 0 {
		s += "   ·   " + strings.Join(parts, " · ")
	}
	if p.note != "" {
		s += "   (" + p.note + ")"
	}
	if p.newName == "" && len(parts) == 0 && p.note == "" {
		s += "   " + tr("(no change)")
	}
	return s
}

func fieldIndex(k string) int {
	for i, f := range musictags.Fields {
		if f == k {
			return i
		}
	}
	return len(musictags.Fields)
}

func (a *App) showMusicTags() {
	p, files, err := a.musicFiles()
	if err != nil {
		a.showError(err)
		return
	}
	type field struct {
		key   string
		entry *dlgEntry
		start string
	}
	var fields []*field
	form := widget.NewForm()
	for _, k := range musictags.Fields {
		e := newDlgEntry()
		common, same := files[0].tags[k], true
		for _, f := range files[1:] {
			if f.tags[k] != common {
				same = false
			}
		}
		if same {
			e.SetText(common)
		} else {
			e.SetPlaceHolder(tr("(different in the files: kept)"))
		}
		fields = append(fields, &field{key: k, entry: e, start: e.Text})
		form.Append(tr(musicFieldNames[k]), e)
	}
	pattern := newDlgEntry()
	pattern.SetText(a.cfg.MusicPattern)
	if pattern.Text == "" {
		pattern.SetText(defaultMusicPattern)
	}
	var modes []string
	for _, m := range musicNameModes {
		modes = append(modes, tr(m))
	}
	mode := widget.NewSelect(modes, nil)
	mode.SetSelectedIndex(namesKeep)
	help := widget.NewLabel(tr("Pattern words: [artist] [title] [album] [albumartist] [year] [track] [genre]"))
	help.Importance = widget.LowImportance
	errLbl := widget.NewLabel("")
	errLbl.Wrapping = fyne.TextWrapWord
	errLbl.Importance = widget.DangerImportance
	var plans []musicPlan
	preview := widget.NewList(func() int { return len(plans) },
		func() fyne.CanvasObject {
			l := widget.NewLabel("")
			l.Truncation = fyne.TextTruncateEllipsis
			return l
		},
		func(i widget.ListItemID, o fyne.CanvasObject) { o.(*widget.Label).SetText(plans[i].describe(files[i])) })
	edits := func() musictags.Tags {
		m := musictags.Tags{}
		for _, f := range fields {
			if v := strings.TrimSpace(f.entry.Text); v != strings.TrimSpace(f.start) {
				m[f.key] = v
			}
		}
		return m
	}
	update := func() {
		var err error
		plans, err = planMusic(files, edits(), mode.SelectedIndex(), pattern.Text)
		if err != nil {
			plans = nil
			errLbl.SetText(err.Error())
			errLbl.Show()
		} else {
			errLbl.SetText("")
			errLbl.Hide()
		}
		preview.Refresh()
	}
	for _, f := range fields {
		f.entry.OnChanged = func(string) { update() }
	}
	pattern.OnChanged = func(string) { update() }
	mode.OnChanged = func(string) { update() }
	update()

	var d *dialog.ConfirmDialog
	run := func() {
		if plans == nil {
			return
		}
		if mode.SelectedIndex() != namesKeep && strings.TrimSpace(pattern.Text) != "" {
			a.cfg.MusicPattern = strings.TrimSpace(pattern.Text)
			_ = a.cfg.Save()
		}
		d.Hide()
		a.runMusic(p, files, plans)
	}
	all := append([]*dlgEntry{pattern}, func() (l []*dlgEntry) {
		for _, f := range fields {
			l = append(l, f.entry)
		}
		return
	}()...)
	for _, e := range all {
		e.onEnter = run
		e.onEsc = func() { d.Hide(); a.focusActive() }
	}
	names := container.NewBorder(nil, nil, mode, nil, pattern)
	top := container.NewVBox(form, widget.NewSeparator(), names, help, errLbl)
	content := container.NewBorder(top, nil, nil, nil, preview)
	title := tr("Music tags")
	if len(files) > 1 {
		title = fmt.Sprintf(tr("Music tags — %d files"), len(files))
	}
	d = dialog.NewCustomConfirm(title, tr("Save"), tr("Cancel"), content, func(ok bool) {
		if ok {
			run()
		}
	}, a.win)
	d.Resize(fyne.NewSize(760, 640))
	showDialog(a.win, d)
	a.win.Canvas().Focus(fields[0].entry)
}

func (a *App) runMusic(p *Panel, files []musicFile, plans []musicPlan) {
	title := tr("Music tags")
	var done, renamed int
	focus := ""
	var problems []string
	a.runJob(title, func(ctx context.Context, pr *ops.Progress) error {
		pr.TotalFiles.Store(int64(len(files)))
		for i, f := range files {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			pl := plans[i]
			pr.SetCurrent(f.path)
			path := f.path
			if len(pl.set) > 0 {
				if err := musictags.Write(ctx, path, pl.set); err != nil {
					problems = append(problems, filepath.Base(path)+": "+err.Error())
					pr.DoneFiles.Add(1)
					continue
				}
				done++
			}
			if pl.newName != "" {
				to := filepath.Join(filepath.Dir(path), pl.newName)
				if _, err := os.Lstat(to); err == nil && !strings.EqualFold(to, path) {
					problems = append(problems, fmt.Sprintf(tr("%s: %s is already there"), filepath.Base(path), pl.newName))
				} else if err := os.Rename(path, to); err != nil {
					problems = append(problems, filepath.Base(path)+": "+err.Error())
				} else {
					renamed++
					path = to
				}
			}
			if focus == "" {
				focus = filepath.Base(path)
			}
			pr.DoneFiles.Add(1)
		}
		if len(problems) > 0 {
			return errors.New(strings.Join(problems, "\n"))
		}
		return nil
	}, func(err error) {
		msg := fmt.Sprintf(tr("Music tags: %d files tagged, %d renamed"), done, renamed)
		p.load(p.tab(), focus)
		p.holdNote(msg)
	})
}

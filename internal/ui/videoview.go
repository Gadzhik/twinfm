package ui

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"time"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/dialog"
	"fyne.io/fyne/v2/widget"

	"twinfm/internal/media"
	"twinfm/internal/ops"
	"twinfm/internal/vfs"
	"twinfm/internal/videotools"
)

// Video tools (Alt+V), with ffmpeg: cut a piece, the sound alone, a GIF,
// smaller for a messenger, join, a sheet of frames.

func init() { videotools.Tr = func(s string) string { return tr(s) } }

type videoOp struct {
	id, name string
	times    bool // asks from / to
}

var videoOps = []videoOp{
	{"cut", "Cut a piece out (no re-encoding: fast, as good as it was)", true},
	{"sound", "The sound alone (as it is, or MP3)", false},
	{"gif", "A GIF of a piece", true},
	{"smaller", "Smaller for a messenger (H.264, 720p)", false},
	{"join", "Join the videos into one (no re-encoding)", false},
	{"sheet", "A sheet of frames (4 × 4 in one picture)", false},
	{"subs_out", "Subtitles: take them out of the video (.srt)", false},
	{"subs_burn", "Subtitles: burn them into the picture (re-encodes it)", false},
	{"subs_add", "Subtitles: add the .srt files next to it as tracks (.mkv, nothing re-encoded)", false},
}

// subFor chooses the subtitle file to burn in: the one in the interface's
// language ("film.ru.srt") when there are several.
func subFor(files []string) string {
	for _, f := range files {
		if videotools.SubLang(f) == curLang {
			return f
		}
	}
	if len(files) > 0 {
		return files[0]
	}
	return ""
}

func (a *App) videoFiles() (*Panel, []string, error) {
	p := a.activePanel()
	t := p.tab()
	lp, ok := t.fs.(vfs.LocalPather)
	if !ok || len(t.stack) > 0 {
		return p, nil, errors.New(tr("The video tools work on files on this computer's drives: copy the file here first."))
	}
	var files []string
	for _, it := range p.selectedItems() {
		if !it.Entry.IsDir && media.Kind(it.Entry.Name) == "video" {
			files = append(files, lp.LocalPath(it.Path))
		}
	}
	if len(files) == 0 {
		return p, nil, errors.New(tr("Put the cursor on a video or select some first."))
	}
	if !videotools.Have() {
		return p, nil, errors.New(tr(videotools.ErrNoFFmpeg.Error()))
	}
	return p, files, nil
}

func (a *App) showVideoTools() {
	if subs := a.subFiles(); len(subs) > 0 {
		if _, _, err := a.videoFiles(); err != nil { // subtitle files and no video
			a.showSubTools(subs)
			return
		}
	}
	p, files, err := a.videoFiles()
	if err != nil {
		a.showError(err)
		return
	}
	var choices []videoOp
	for _, o := range videoOps {
		if o.id != "join" || len(files) > 1 {
			choices = append(choices, o)
		}
	}
	if len(files) > 1 { // several selected: joining is what they are for, most likely
		for i, o := range choices {
			if o.id == "join" {
				choices[0], choices[i] = choices[i], choices[0]
			}
		}
	}
	from, to := newDlgEntry(), newDlgEntry()
	from.SetPlaceHolder(tr("from, e.g. 1:30"))
	to.SetPlaceHolder(tr("to, e.g. 2:05"))
	times := container.NewGridWithColumns(2, from, to)
	info := widget.NewLabel("")
	info.Wrapping = fyne.TextWrapWord
	sel := 0
	show := func(i int) {
		sel = i
		o := choices[i]
		times.Hidden = !o.times
		switch {
		case o.id == "join":
			info.SetText(fmt.Sprintf(tr("%d videos, in the panel's order; the result goes next to the first. They must be alike (as from one camera)."), len(files)))
		case len(files) > 1:
			info.SetText(fmt.Sprintf(tr("Each of the %d videos selected; the results go next to them."), len(files)))
		default:
			info.SetText(fmt.Sprintf(tr("%s; the result goes next to it, the video itself is not changed."), filepath.Base(files[0])))
		}
		if len(files) == 1 && (o.id == "subs_burn" || o.id == "subs_add") {
			subs := videotools.SubFiles(files[0])
			var names []string
			for _, s := range subs {
				names = append(names, filepath.Base(s))
			}
			switch {
			case o.id == "subs_add" && len(subs) == 0:
				info.SetText(tr("There is no subtitle file named like the video next to it (film.srt, film.en.srt, film.ass)."))
			case o.id == "subs_add":
				info.SetText(fmt.Sprintf(tr("Adds %s; the result is a new .mkv next to the video."), strings.Join(names, ", ")))
			case len(subs) > 0:
				info.SetText(fmt.Sprintf(tr("Burns in %s; the result is a new video next to it. Re-encoding takes about as long as the video plays, or less."), filepath.Base(subFor(subs))))
			default:
				info.SetText(tr("No subtitle file next to it: burns in the video's own first subtitle track, if it has one. Re-encoding takes about as long as the video plays, or less."))
			}
		}
	}
	list := widget.NewList(func() int { return len(choices) },
		func() fyne.CanvasObject { return widget.NewLabel("") },
		func(i widget.ListItemID, o fyne.CanvasObject) { o.(*widget.Label).SetText(tr(choices[i].name)) })
	var d *dialog.ConfirmDialog
	var k *keyCatcher
	run := func() {
		o := choices[sel]
		var f, t time.Duration
		if o.times {
			var err error
			if f, err = videotools.ParseTime(from.Text); err != nil {
				a.showError(err)
				return
			}
			if t, err = videotools.ParseTime(to.Text); err != nil {
				a.showError(err)
				return
			}
			if t <= f {
				a.showError(errors.New(tr("the end must be after the start")))
				return
			}
		}
		d.Hide()
		a.runVideo(p, o, files, f, t)
	}
	list.OnSelected = func(i widget.ListItemID) {
		show(i)
		if choices[i].times {
			a.win.Canvas().Focus(from)
		} else if k != nil {
			a.win.Canvas().Focus(k)
		}
	}
	note := widget.NewLabel(tr("Up / Down choose, Enter does it. Each result is a new file; nothing is written over."))
	note.Wrapping = fyne.TextWrapWord
	body := container.NewBorder(nil, container.NewVBox(times, info, note), nil, nil, list)
	var content fyne.CanvasObject
	content, k = withKeys(body, run, func() { d.Hide(); a.focusActive() })
	move := func(n int) {
		i := min(max(sel+n, 0), len(choices)-1)
		list.Select(i)
		list.ScrollTo(i)
	}
	k.keys = map[fyne.KeyName]func(){fyne.KeyDown: func() { move(1) }, fyne.KeyUp: func() { move(-1) }}
	for _, e := range []*dlgEntry{from, to} {
		e.onEnter = run
		e.onEsc = func() { d.Hide(); a.focusActive() }
	}
	from.keys = map[fyne.KeyName]func(){fyne.KeyDown: func() { move(1) }, fyne.KeyUp: func() { move(-1) }}
	d = dialog.NewCustomConfirm(tr("Video tools"), tr("Do it"), tr("Cancel"), content, func(ok bool) {
		if ok {
			run()
		}
	}, a.win)
	d.Resize(fyne.NewSize(620, 480))
	showDialog(a.win, d)
	list.Select(0)
	if !choices[0].times {
		a.win.Canvas().Focus(k)
	}
}

func (a *App) runVideo(p *Panel, o videoOp, files []string, from, to time.Duration) {
	var results []string
	title := tr(o.name)
	if i := strings.Index(title, " ("); i > 0 {
		title = title[:i]
	}
	a.runJob(title, func(ctx context.Context, pr *ops.Progress) error {
		const scale = 1000
		pr.TotalBytes.Store(int64(len(files)) * scale)
		var vs []videotools.Video
		for _, f := range files {
			v, err := videotools.Probe(ctx, f)
			if err != nil {
				return err
			}
			vs = append(vs, v)
		}
		if o.id == "join" {
			pr.TotalBytes.Store(scale)
			r, err := videotools.Join(ctx, files, vs, func(x float64) { pr.DoneBytes.Store(int64(x * scale)) })
			results = append(results, r)
			return err
		}
		for i, f := range files {
			pr.SetCurrent(f)
			done := int64(i) * scale
			tell := func(x float64) { pr.DoneBytes.Store(done + int64(x*scale)) }
			var r string
			var err error
			switch o.id {
			case "cut":
				r, err = videotools.Cut(ctx, f, from, min(to, max(vs[i].Duration, from+time.Second)), tell)
			case "sound":
				r, err = videotools.Sound(ctx, f, vs[i], tell)
			case "gif":
				r, err = videotools.GIF(ctx, f, from, to, 480, tell)
			case "smaller":
				r, err = videotools.Smaller(ctx, f, vs[i], 720, tell)
			case "sheet":
				r, err = videotools.Sheet(ctx, f, vs[i], 4, 4, tell)
			case "subs_out":
				if len(vs[i].Subs) == 0 {
					err = errors.New(tr("the video has no subtitle tracks"))
				}
				for _, s := range vs[i].Subs {
					if !s.Text() {
						continue
					}
					var one string
					if one, err = videotools.TakeSub(ctx, f, s, nil); err != nil {
						break
					}
					results = append(results, one)
				}
				if err == nil && len(vs[i].Subs) > 0 && len(results) == 0 {
					_, err = videotools.TakeSub(ctx, f, vs[i].Subs[0], nil) // says they are pictures
				}
				tell(1)
				if err == nil {
					continue
				}
			case "subs_burn":
				if s := subFor(videotools.SubFiles(f)); s != "" {
					r, err = videotools.Burn(ctx, f, s, videotools.Sub{}, vs[i], tell)
				} else if len(vs[i].Subs) > 0 {
					s := vs[i].Subs[0]
					for _, t := range vs[i].Subs {
						if t.Text() {
							s = t
							break
						}
					}
					r, err = videotools.Burn(ctx, f, "", s, vs[i], tell)
				} else {
					err = errors.New(tr("no subtitles: neither a .srt named like the video next to it nor a track in it"))
				}
			case "subs_add":
				if subs := videotools.SubFiles(f); len(subs) > 0 {
					r, err = videotools.AddSub(ctx, f, subs, vs[i], tell)
				} else {
					err = errors.New(tr("there is no subtitle file named like the video next to it (film.srt, film.en.srt)"))
				}
			}
			if err != nil {
				return fmt.Errorf("%s: %w", filepath.Base(f), err)
			}
			results = append(results, r)
		}
		return nil
	}, func(err error) {
		if err != nil || len(results) == 0 || results[0] == "" {
			return
		}
		focus := ""
		if lp, ok := p.tab().fs.(vfs.LocalPather); ok && samePath(filepath.Dir(results[0]), lp.LocalPath(p.tab().path)) {
			focus = filepath.Base(results[0])
		}
		msg := fmt.Sprintf(tr("%s: %s"), title, filepath.Base(results[0]))
		if len(results) > 1 {
			msg = fmt.Sprintf(tr("%s: %s"), title, plural(len(results), "file"))
		}
		p.load(p.tab(), focus)
		p.holdNote(msg)
	})
}

package ui

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/dialog"
	"fyne.io/fyne/v2/widget"

	"twinfm/internal/subtitles"
	"twinfm/internal/vfs"
	"twinfm/internal/videotools"
)

// Alt+V on subtitle files (.srt, .vtt): shift their time, or turn one
// kind into the other; no ffmpeg needed.

func init() { subtitles.Tr = func(s string) string { return tr(s) } }

// subFiles are the selected subtitle files (or the one under the cursor).
func (a *App) subFiles() []string {
	p := a.activePanel()
	t := p.tab()
	lp, ok := t.fs.(vfs.LocalPather)
	if !ok || len(t.stack) > 0 {
		return nil
	}
	var out []string
	for _, it := range p.selectedItems() {
		if !it.Entry.IsDir && subtitles.Is(it.Entry.Name) {
			out = append(out, lp.LocalPath(it.Path))
		}
	}
	return out
}

func (a *App) showSubTools(files []string) {
	p := a.activePanel()
	shift := newDlgEntry()
	shift.SetPlaceHolder(tr("+2.5 shows them 2.5 s later, -1.2 earlier, -0:01:30"))
	what := tr("Make WebVTT (.vtt) of it")
	if strings.EqualFold(filepath.Ext(files[0]), ".vtt") {
		what = tr("Make SubRip (.srt) of it")
	}
	ops := widget.NewRadioGroup([]string{tr("Shift the time"), what}, nil)
	ops.Required = true
	ops.SetSelected(tr("Shift the time"))
	var k *keyCatcher
	ops.OnChanged = func(s string) {
		// Enter does it either way: with the field off, the keys go to
		// the dialog, not to a radio button that does not take Enter
		if s == what {
			shift.Disable()
			if k != nil {
				a.win.Canvas().Focus(k)
			}
		} else {
			shift.Enable()
			a.win.Canvas().Focus(shift)
		}
	}
	other := func() { // Up / Down switch between the two
		if ops.Selected == what {
			ops.SetSelected(tr("Shift the time"))
		} else {
			ops.SetSelected(what)
		}
	}
	name := filepath.Base(files[0])
	if len(files) > 1 {
		name = plural(len(files), "file")
	}
	note := widget.NewLabel(fmt.Sprintf(tr("%s. Each result is a new file next to it, in UTF-8 (an old file in Windows-1251 is read right); the file itself is not changed."), name))
	note.Wrapping = fyne.TextWrapWord
	var d *dialog.ConfirmDialog
	run := func() {
		var shiftBy string
		if ops.Selected != what {
			shiftBy = shift.Text
			if _, err := subtitles.ParseShift(shiftBy); err != nil {
				a.showError(err) // the dialog stays, to write it again
				return
			}
		}
		made, note, err := subsJob(files, shiftBy, ops.Selected == what)
		d.Hide()
		if err != nil {
			a.showError(err)
		}
		if len(made) > 0 {
			p.load(p.tab(), filepath.Base(made[0]))
			p.holdNote(note)
		}
	}
	shift.onEnter = run
	shift.onEsc = func() { d.Hide(); a.focusActive() }
	shift.keys = map[fyne.KeyName]func(){fyne.KeyDown: other, fyne.KeyUp: other}
	var content fyne.CanvasObject
	content, k = withKeys(container.NewVBox(ops, shift, note), run, func() { d.Hide(); a.focusActive() })
	k.keys = map[fyne.KeyName]func(){fyne.KeyDown: other, fyne.KeyUp: other}
	d = dialog.NewCustomConfirm(tr("Subtitles"), tr("Do it"), tr("Cancel"), content, func(ok bool) {
		if ok {
			run()
		} else {
			a.focusActive()
		}
	}, a.win)
	d.Resize(fyne.NewSize(560, 300))
	showDialog(a.win, d)
	a.win.Canvas().Focus(shift)
}

// subsJob shifts the files by shiftBy, or converts them; it gives the
// files written and a note on what was done.
func subsJob(files []string, shiftBy string, convert bool) ([]string, string, error) {
	var by time.Duration
	if !convert {
		d, err := subtitles.ParseShift(shiftBy)
		if err != nil {
			return nil, "", err
		}
		by = d
	}
	var made []string
	dropped := 0
	for _, f := range files {
		b, err := os.ReadFile(f)
		if err != nil {
			return made, "", err
		}
		text, _ := subtitles.Text(b)
		cues, err := subtitles.Parse(text)
		if err != nil {
			return made, "", fmt.Errorf("%s: %w", filepath.Base(f), err)
		}
		ext := strings.ToLower(filepath.Ext(f))
		stem := strings.TrimSuffix(f, filepath.Ext(f))
		out := stem + " (" + shiftLabel(by) + ")" + ext
		if convert {
			ext = map[string]string{".srt": ".vtt", ".vtt": ".srt"}[ext]
			out = stem + ext
		} else {
			var n int
			cues, n = subtitles.Shift(cues, by)
			dropped += n
		}
		data := subtitles.SRT(cues)
		if ext == ".vtt" {
			data = subtitles.VTT(cues)
		}
		out = videotools.Free(out)
		w, err := os.OpenFile(out, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
		if err != nil {
			return made, "", err
		}
		_, err = w.Write(data)
		if cerr := w.Close(); err == nil {
			err = cerr
		}
		if err != nil {
			os.Remove(out)
			return made, "", err
		}
		made = append(made, out)
	}
	note := fmt.Sprintf(tr("Subtitles: %s written"), plural(len(made), "file"))
	if dropped > 0 {
		note += "; " + fmt.Sprintf(tr("%d subtitles left out: they would end before the video starts"), dropped)
	}
	return made, note, nil
}

func shiftLabel(d time.Duration) string {
	s := fmt.Sprintf("%+.3f", d.Seconds())
	s = strings.TrimRight(strings.TrimRight(s, "0"), ".")
	return s + " s"
}

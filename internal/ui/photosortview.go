package ui

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/dialog"
	"fyne.io/fyne/v2/widget"

	"twinfm/internal/ops"
	"twinfm/internal/photosort"
	"twinfm/internal/undo"
	"twinfm/internal/vfs"
)

// Sort photos and videos into folders by date (Files menu): the selected
// ones, or all of the panel's folder, into 2025/2025-07 and the like,
// with the town when asked; moved (Ctrl+Z takes it back) or copied.

var photoLayoutNames = []string{"Year / month: 2025/2025-07", "Year / day: 2025/2025-07-14", "Day: 2025-07-14", "Month: 2025-07"}

var photoSourceNames = map[photosort.Source]string{
	photosort.FromExif: "camera", photosort.FromName: "name", photosort.FromFile: "file time",
}

func (a *App) photoFiles() (*Panel, string, []string, error) {
	p := a.activePanel()
	t := p.tab()
	lp, ok := t.fs.(vfs.LocalPather)
	if !ok || len(t.stack) > 0 || t.fs.ReadOnly() || t.flat {
		return p, "", nil, errors.New(tr("Sorting by date works in a folder on this computer's drives (not in the flat view or a smart folder)."))
	}
	dir := lp.LocalPath(t.path)
	var files []string
	if len(t.sel) > 0 {
		for _, it := range p.selectedItems() {
			if !it.Entry.IsDir && photosort.Media(it.Entry.Name) {
				files = append(files, lp.LocalPath(it.Path))
			}
		}
	} else {
		for _, e := range t.all {
			if !e.IsDir && photosort.Media(e.Name) {
				files = append(files, filepath.Join(dir, e.Name))
			}
		}
	}
	if len(files) == 0 {
		return p, dir, nil, errors.New(tr("No photos or videos here: select some, or open the folder they are in."))
	}
	return p, dir, files, nil
}

func (a *App) showPhotoSort() {
	p, dir, files, err := a.photoFiles()
	if err != nil {
		a.showError(err)
		return
	}
	a.runQuick(tr("Reading the dates…"), func() (func(), error) {
		infos := make([]photosort.Info, 0, len(files))
		for _, f := range files {
			if in, err := photosort.Read(f); err == nil {
				infos = append(infos, in)
			}
		}
		return func() { a.photoSortDialog(p, dir, infos) }, nil
	})
}

func (a *App) photoSortDialog(p *Panel, dir string, infos []photosort.Info) {
	other := ""
	if t := p.other().tab(); t != nil && len(t.stack) == 0 && !t.flat {
		if lp, ok := t.fs.(vfs.LocalPather); ok {
			other = lp.LocalPath(t.path)
		}
	}
	var layouts []string
	for _, l := range photoLayoutNames {
		layouts = append(layouts, tr(l))
	}
	layout := widget.NewSelect(layouts, nil)
	layout.SetSelectedIndex(0)
	place := widget.NewCheck(tr("Add the town the photos were taken in (from their GPS)"), nil)
	toOther := widget.NewCheck(fmt.Sprintf(tr("Into the other panel's folder: %s"), other), nil)
	if other == "" || samePath(other, dir) {
		toOther.Disable()
	}
	copyChk := widget.NewCheck(tr("Copy, keep the files where they are"), nil)
	var moves []photosort.Move
	preview := widget.NewList(func() int { return len(moves) },
		func() fyne.CanvasObject {
			l := widget.NewLabel("")
			l.Truncation = fyne.TextTruncateEllipsis
			return l
		},
		func(i widget.ListItemID, o fyne.CanvasObject) {
			m := moves[i]
			o.(*widget.Label).SetText(fmt.Sprintf("%s  →  %s%c   (%s, %s)", filepath.Base(m.Path), m.Dir, filepath.Separator,
				m.Taken.Format("2006-01-02 15:04"), tr(photoSourceNames[m.Source])))
		})
	summary := widget.NewLabel("")
	summary.Wrapping = fyne.TextWrapWord
	update := func() {
		moves = photosort.Plan(infos, photosort.Layouts[layout.SelectedIndex()], place.Checked)
		dirs := map[string]bool{}
		guessed := 0
		for _, m := range moves {
			dirs[m.Dir] = true
			if m.Source == photosort.FromFile {
				guessed++
			}
		}
		s := fmt.Sprintf(tr("%d files into %d folders."), len(moves), len(dirs))
		if guessed > 0 {
			s += " " + fmt.Sprintf(tr("%d have no date of their own (no EXIF, none in the name): the time the file was last changed is used, which may be when it was copied."), guessed)
		}
		summary.SetText(s)
		preview.Refresh()
	}
	layout.OnChanged = func(string) { update() }
	place.OnChanged = func(bool) { update() }
	update()
	top := container.NewVBox(layout, place, toOther, copyChk, summary)
	var d *dialog.ConfirmDialog
	d = dialog.NewCustomConfirm(tr("Sort photos and videos by date"), tr("Sort"), tr("Cancel"), container.NewBorder(top, nil, nil, nil, preview), func(ok bool) {
		if !ok {
			a.focusActive()
			return
		}
		target := dir
		if toOther.Checked {
			target = other
		}
		a.runPhotoSort(p, target, moves, copyChk.Checked)
	}, a.win)
	d.Resize(fyne.NewSize(760, 620))
	showDialog(a.win, d)
}

// runPhotoSort makes the folders and moves (or copies) the files into
// them, never over a file: a name taken gets " (2)".
func (a *App) runPhotoSort(p *Panel, target string, moves []photosort.Move, copying bool) {
	rec := undo.Record{Kind: undo.KindMove, Where: target}
	if copying {
		rec.Kind = undo.KindCopy
	}
	var done int
	var problems []string
	title := tr("Sorting by date")
	a.runJob(title, func(ctx context.Context, pr *ops.Progress) error {
		pr.TotalFiles.Store(int64(len(moves)))
		made := map[string]bool{}
		for _, m := range moves {
			if ctx.Err() != nil {
				break
			}
			pr.SetCurrent(m.Path)
			to := filepath.Join(target, m.Dir)
			// each new folder on the way, for undo to take away
			var mk []string
			for d := to; !made[d] && !samePath(d, target); d = filepath.Dir(d) {
				if _, err := os.Stat(d); err == nil {
					break
				}
				mk = append([]string{d}, mk...)
			}
			if err := os.MkdirAll(to, 0o755); err != nil {
				problems = append(problems, err.Error())
				continue
			}
			for _, d := range mk {
				made[d] = true
				rec.Steps = append(rec.Steps, undo.Step{Op: undo.Made, To: d})
			}
			dst := freeName(filepath.Join(to, filepath.Base(m.Path)))
			var err error
			if copying {
				err = copyFileKeep(m.Path, dst)
				if err == nil {
					st, _ := os.Stat(dst)
					rec.Steps = append(rec.Steps, undo.Step{Op: undo.Copied, From: m.Path, To: dst, Size: st.Size(), Mod: st.ModTime()})
				}
			} else {
				err = moveFile(m.Path, dst)
				if err == nil {
					rec.Steps = append(rec.Steps, undo.Step{Op: undo.Moved, From: m.Path, To: dst})
				}
			}
			if err != nil {
				problems = append(problems, filepath.Base(m.Path)+": "+err.Error())
			} else {
				done++
			}
			pr.DoneFiles.Add(1)
		}
		if len(problems) > 0 {
			return errors.New(strings.Join(problems, "\n"))
		}
		return ctx.Err()
	}, func(err error) {
		rec.Items = done
		if done > 0 {
			a.undo.Add(rec)
		}
		a.refreshBoth()
		msg := fmt.Sprintf(tr("Sorted by date: %d files moved (Ctrl+Z takes it back)"), done)
		if copying {
			msg = fmt.Sprintf(tr("Sorted by date: %d files copied"), done)
		}
		p.holdNote(msg)
	})
}

func freeName(want string) string {
	if _, err := os.Lstat(want); errors.Is(err, os.ErrNotExist) {
		return want
	}
	ext := filepath.Ext(want)
	b := strings.TrimSuffix(want, ext)
	for i := 2; ; i++ {
		p := fmt.Sprintf("%s (%d)%s", b, i, ext)
		if _, err := os.Lstat(p); errors.Is(err, os.ErrNotExist) {
			return p
		}
	}
}

// moveFile renames; across drives it copies and then removes the
// original, only once the copy is whole.
func moveFile(from, to string) error {
	err := os.Rename(from, to)
	if err == nil || !errors.Is(err, syscall.EXDEV) && !isCrossDevice(err) {
		return err
	}
	if err := copyFileKeep(from, to); err != nil {
		return err
	}
	return os.Remove(from)
}

// isCrossDevice: Windows says ERROR_NOT_SAME_DEVICE (17), in the
// system's own language.
func isCrossDevice(err error) bool {
	var errno syscall.Errno
	return runtime.GOOS == "windows" && errors.As(err, &errno) && errno == 17
}

// copyFileKeep copies with the file's time kept; a copy that fails is
// removed.
func copyFileKeep(from, to string) error {
	in, err := os.Open(from)
	if err != nil {
		return err
	}
	defer in.Close()
	st, err := in.Stat()
	if err != nil {
		return err
	}
	out, err := os.OpenFile(to, os.O_WRONLY|os.O_CREATE|os.O_EXCL, st.Mode().Perm())
	if err != nil {
		return err
	}
	_, err = io.Copy(out, in)
	if cerr := out.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		os.Remove(to)
		return err
	}
	return os.Chtimes(to, st.ModTime(), st.ModTime())
}

package ui

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/dialog"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"

	"twinfm/internal/ops"
	"twinfm/internal/vfs"
	"twinfm/internal/wipe"
)

// wipePlace joins what lies under several paths: a warning holds when it
// holds for one of them; encrypted only when all are.
func wipePlace(paths []string) wipe.Place {
	var out wipe.Place
	names := map[string]bool{}
	out.Flash, out.Encrypted = wipe.No, wipe.Yes
	for _, p := range paths {
		pl := wipe.Assess(p)
		if pl.FS != "" {
			names[pl.FS] = true
		}
		out.CopyOnW = out.CopyOnW || pl.CopyOnW
		out.Network = out.Network || pl.Network
		out.Memory = out.Memory || pl.Memory
		switch {
		case pl.Flash == wipe.Yes:
			out.Flash = wipe.Yes
		case pl.Flash == wipe.Unknown && out.Flash == wipe.No:
			out.Flash = wipe.Unknown
		}
		if pl.Encrypted != wipe.Yes {
			out.Encrypted = pl.Encrypted
		}
	}
	var fs []string
	for n := range names {
		fs = append(fs, n)
	}
	sort.Strings(fs)
	out.FS = strings.Join(fs, ", ")
	return out
}

// wipeWarnings says plainly how much the overwriting does where the files are.
func wipeWarnings(pl wipe.Place) []string {
	var w []string
	if pl.CopyOnW {
		w = append(w, fmt.Sprintf(tr("%s writes changes to new places on the disk (copy-on-write): the old content stays where it was until the space is used again, and snapshots keep it too. Here overwriting helps little."), pl.FS))
	}
	if pl.Network {
		w = append(w, tr("A network folder: the server and its backups keep their own copies; only the file there is overwritten."))
	}
	if pl.Memory {
		w = append(w, tr("The files are in memory only (tmpfs): they are gone at the latest with a restart."))
	}
	if !pl.Network && !pl.Memory {
		switch pl.Flash {
		case wipe.Yes:
			w = append(w, tr("The disk is an SSD: it writes new bytes where it chooses and may keep the old ones in blocks it has set aside."))
		case wipe.Unknown:
			w = append(w, tr("Whether the disk is an SSD could not be found out: on an SSD the old bytes may stay."))
		}
	}
	risky := pl.CopyOnW || pl.Flash != wipe.No
	if pl.Encrypted == wipe.Yes {
		w = append(w, tr("The disk is encrypted (LUKS): whatever is left cannot be read without its key. That, not the overwriting, is the real protection here."))
	} else if risky && !pl.Memory && !pl.Network {
		w = append(w, tr("What really protects such data is full-disk encryption (LUKS, BitLocker, FileVault); on an unencrypted SSD only the drive's own secure erase of the whole drive reaches everything."))
	}
	w = append(w, tr("Copies elsewhere are not reached: backups, the trash, cloud folders, versions programs kept. This cannot be undone."))
	return w
}

// wipeSel overwrites the selected files with random bytes and deletes
// them, after saying what that does where they lie.
func (a *App) wipeSel() {
	p := a.activePanel()
	t := p.tab()
	items := p.selectedItems()
	if len(items) == 0 {
		return
	}
	lp, ok := t.fs.(vfs.LocalPather)
	if !ok || t.fs.ReadOnly() {
		a.showError(errors.New(tr("Secure delete works on this computer's own folders only: not inside archives, on servers or in read-only places.")))
		return
	}
	var paths []string
	for _, it := range items {
		paths = append(paths, lp.LocalPath(it.Path))
	}
	a.runQuick(tr("Looking at the files and the disk…"), func() (func(), error) {
		n, size := wipe.Size(paths)
		pl := wipePlace(paths)
		return func() { a.wipeAsk(p, items, paths, n, size, pl) }, nil
	})
}

func (a *App) wipeAsk(p *Panel, items []ops.Item, paths []string, n int, size int64, pl wipe.Place) {
	what := fmt.Sprintf(tr("%d items"), len(items))
	if len(items) == 1 {
		what = "\"" + items[0].Entry.Name + "\""
	}
	head := widget.NewLabel(fmt.Sprintf(tr("%s: %d files, %s, are overwritten with random bytes, written out to the disk, renamed and deleted. Links are deleted, not followed; a file with other names (hard links) is left as it is."), what, n, humanSize(size)))
	head.Wrapping = fyne.TextWrapWord
	box := container.NewVBox(head)
	if pl.FS != "" {
		fsl := widget.NewLabel(fmt.Sprintf(tr("File system: %s"), pl.FS))
		fsl.Importance = widget.LowImportance
		box.Add(fsl)
	}
	for _, w := range wipeWarnings(pl) {
		l := widget.NewLabel("• " + w)
		l.Wrapping = fyne.TextWrapWord
		l.Importance = widget.WarningImportance
		box.Add(l)
	}
	var d *dialog.CustomDialog
	run := widget.NewButtonWithIcon(tr("Delete securely"), theme.DeleteIcon(), nil)
	run.Importance = widget.DangerImportance
	run.Disable()
	sure := widget.NewCheck(tr("I understand: it cannot be undone, and copies elsewhere stay"), func(on bool) {
		if on {
			run.Enable()
		} else {
			run.Disable()
		}
	})
	box.Add(sure)
	cancel := widget.NewButton(tr("Cancel"), nil)
	// Enter answers only once the box is ticked; Space ticks it
	content, k := withKeys(box, func() {
		if sure.Checked {
			run.OnTapped()
		}
	}, func() { cancel.OnTapped() })
	// Letters typed here were meant for another place (a palette that
	// closed, a field): they untick the box, so a phrase with a space in
	// it followed by Enter cannot delete anything.
	// A space just after a letter is one of such a phrase too ("ok " and
	// Enter): it unticks; only a space on its own ticks.
	var lastLetter time.Time
	k.other = func(r rune) {
		if r != ' ' {
			lastLetter = time.Now()
			sure.SetChecked(false)
		}
	}
	k.keys = map[fyne.KeyName]func(){fyne.KeySpace: func() {
		if time.Since(lastLetter) < wipeTyping {
			sure.SetChecked(false)
			return
		}
		sure.SetChecked(!sure.Checked)
	}}
	cancel.OnTapped = func() {
		d.Hide()
		a.focusActive()
	}
	run.OnTapped = func() {
		d.Hide()
		a.wipeRun(p, paths, size)
	}
	d = dialog.NewCustomWithoutButtons(fmt.Sprintf(tr("Securely delete %s"), what), content, a.win)
	d.SetButtons([]fyne.CanvasObject{cancel, run})
	d.Resize(fyne.NewSize(640, 0))
	showDialog(a.win, d)
	a.win.Canvas().Focus(k)
}

func (a *App) wipeRun(p *Panel, paths []string, size int64) {
	var res wipe.Result
	a.runJob(tr("Deleting securely"), func(ctx context.Context, pr *ops.Progress) error {
		pr.TotalBytes.Store(size)
		var err error
		res, err = wipe.Paths(ctx, paths, func(n int64) { pr.DoneBytes.Add(n) })
		return err
	}, func(err error) {
		p.reload()
		msg := fmt.Sprintf(tr("Files overwritten and deleted: %d (%s)."), res.Files, humanSize(res.Bytes))
		if res.Links > 0 {
			msg += " " + fmt.Sprintf(tr("Links deleted: %d."), res.Links)
		}
		if res.Folders > 0 {
			msg += " " + fmt.Sprintf(tr("Folders deleted: %d."), res.Folders)
		}
		if errors.Is(err, context.Canceled) {
			msg = tr("Stopped. The file being overwritten when it stopped is left, partly overwritten.") + "\n" + msg
		} else if err != nil {
			msg = err.Error() + "\n" + msg
		}
		if len(res.Skipped) > 0 {
			msg += "\n\n" + fmt.Sprintf(tr("Left as they are: %d"), len(res.Skipped))
			for i, s := range res.Skipped {
				if i == 10 {
					msg += "\n…"
					break
				}
				why := s.Err.Error()
				if errors.Is(s.Err, wipe.ErrLinked) {
					why = tr("it has other names (hard links)")
				}
				msg += "\n" + s.Path + ": " + why
			}
		}
		a.info(tr("Secure delete"), msg)
	})
}

// wipeTyping: a space this soon after a letter in the secure delete
// dialog is taken as typing, not as ticking the box.
var wipeTyping = 1500 * time.Millisecond

package ui

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/dialog"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"

	"twinfm/internal/backup"
)

// Backups made with restic: the repository's snapshots, and each one
// opened read-only in a panel, to look at the files of that day and copy
// them back with F5. The password is kept in memory only.

// resticBin is the restic program: the one set in the settings, or on
// PATH. Overridable in tests.
var resticBin = func(a *App) string {
	if a.cfg.ResticPath != "" {
		return a.cfg.ResticPath
	}
	return backup.Find()
}

// looksLikeRestic tells a folder that is a restic repository.
func looksLikeRestic(dir string) bool {
	for _, n := range []string{"config", "keys", "snapshots", "data"} {
		if _, err := os.Stat(filepath.Join(dir, n)); err != nil {
			return false
		}
	}
	return true
}

func (a *App) showBackups() {
	bin := resticBin(a)
	if bin == "" {
		a.showError(errors.New(tr("restic is not installed. Install it (Linux: the restic package of the distribution; Windows: from restic.net) or set its path in the settings file (restic_path).")))
		return
	}
	repo := newDlgSelectEntry(a.cfg.ResticRepos)
	repo.SetPlaceHolder(tr("a folder, or sftp:user@host:/path, s3:…, rest:…"))
	if dir, ok := a.activePanel().currentDirLocal(); ok && looksLikeRestic(dir) {
		repo.SetText(dir)
	} else if len(a.cfg.ResticRepos) > 0 {
		repo.SetText(a.cfg.ResticRepos[0])
	}
	pw := newDlgPassword()
	note := widget.NewLabel(tr("The password is not saved: TwinFM asks for it each time. Only the repository's address is remembered."))
	note.Wrapping = fyne.TextWrapWord
	d := dialog.NewForm(tr("Open a restic repository"), tr("Open"), tr("Cancel"), []*widget.FormItem{
		widget.NewFormItem(tr("Repository"), repo), widget.NewFormItem(tr("Password"), pw), widget.NewFormItem("", note),
	}, func(ok bool) {
		if !ok {
			a.focusActive()
			return
		}
		r := &backup.Restic{Bin: bin, Repo: strings.TrimSpace(repo.Text), Password: pw.Text}
		if r.Repo == "" {
			a.showError(errors.New(tr("Give the repository.")))
			return
		}
		a.runQuick(tr("Reading the snapshots…"), func() (func(), error) {
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
			defer cancel()
			ss, err := r.Snapshots(ctx)
			if err != nil {
				return nil, resticError(err)
			}
			return func() {
				a.rememberRepo(r.Repo)
				a.showSnapshots(r, ss)
			}, nil
		})
	}, a.win)
	d.Resize(fyne.NewSize(640, 0))
	repo.onEnter, repo.onEsc = d.Submit, d.Dismiss
	armForm(a.win, d, pw, pw)
}

func resticError(err error) error {
	switch {
	case errors.Is(err, backup.ErrWrongPassword):
		return errors.New(tr("Wrong password for this repository."))
	case errors.Is(err, backup.ErrNoRepo):
		return errors.New(tr("There is no restic repository there."))
	}
	return err
}

// rememberRepo puts a repository first in the list of known ones.
func (a *App) rememberRepo(repo string) {
	list := []string{repo}
	for _, r := range a.cfg.ResticRepos {
		if r != repo && len(list) < 10 {
			list = append(list, r)
		}
	}
	a.cfg.ResticRepos = list
	_ = a.cfg.Save()
}

type snapshotsView struct {
	a      *App
	r      *backup.Restic
	frame  *docFrame
	list   *docList
	snaps  []backup.Snapshot
	sel    int
	opened map[string]*backup.SnapshotFS
}

func (a *App) showSnapshots(r *backup.Restic, ss []backup.Snapshot) {
	p := a.activePanel()
	v := &snapshotsView{a: a, r: r, snaps: ss, opened: map[string]*backup.SnapshotFS{}}
	f := newDocFrame(a)
	f.owner = v
	v.frame = f
	low := func(b *widget.Button) *widget.Button { b.Importance = widget.LowImportance; return b }
	header, _ := docHeader(tr("Backups — ")+r.Repo,
		low(widget.NewButtonWithIcon(tr("Open in the panel"), theme.FolderOpenIcon(), v.open)),
		low(widget.NewButtonWithIcon("", theme.ViewFullScreenIcon(), func() { f.toggleMaximize() })),
		low(widget.NewButtonWithIcon("", theme.CancelIcon(), f.Close)))
	status := widget.NewLabel(fmt.Sprintf(tr("%d snapshots, newest first. Enter: open the snapshot in the panel, read-only; copy files back from it with F5."), len(ss)))
	status.Wrapping = fyne.TextWrapWord
	v.list = newDocList(f,
		func() int { return len(v.snaps) },
		func() fyne.CanvasObject {
			l := widget.NewLabel("")
			l.Truncation = fyne.TextTruncateEllipsis
			return l
		},
		func(i widget.ListItemID, o fyne.CanvasObject) { o.(*widget.Label).SetText(snapshotText(v.snaps[i])) },
	)
	v.list.OnSelected = func(i widget.ListItemID) { v.sel = i; f.Unfocus() }
	body := fyne.CanvasObject(v.list)
	if len(ss) == 0 {
		body = centered(tr("The repository has no snapshots yet."))
	}
	f.SetContent(container.NewBorder(header, status, nil, nil, body))
	f.onKey = func(ev *fyne.KeyEvent) {
		switch ev.Name {
		case fyne.KeyEscape:
			f.Close()
		case fyne.KeyUp:
			v.move(-1)
		case fyne.KeyDown:
			v.move(1)
		case fyne.KeyReturn, fyne.KeyEnter:
			v.open()
		}
	}
	p.other().openDoc(f)
	f.focus()
	if len(ss) > 0 {
		v.list.Select(0)
	}
}

func snapshotText(s backup.Snapshot) string {
	t := s.Time.Local().Format("2006-01-02 15:04") + "   " + s.Short + "   " + s.Host + "   " + strings.Join(s.Paths, ", ")
	if len(s.Tags) > 0 {
		t += "   [" + strings.Join(s.Tags, ", ") + "]"
	}
	return t
}

func (v *snapshotsView) move(d int) {
	if len(v.snaps) == 0 {
		return
	}
	v.sel = max(0, min(len(v.snaps)-1, v.sel+d))
	v.list.Select(v.sel)
	v.list.ScrollTo(v.sel)
}

// open shows the selected snapshot in the other panel.
func (v *snapshotsView) open() {
	if v.sel < 0 || v.sel >= len(v.snaps) {
		return
	}
	s := v.snaps[v.sel]
	show := func(f *backup.SnapshotFS) {
		pn := v.frame.panel.other()
		pn.showFiles()
		pn.navigate(f, f.Start(), nil, "")
		v.a.setActive(pn)
		pn.focus()
	}
	if f, ok := v.opened[s.ID]; ok {
		show(f)
		return
	}
	v.a.runQuick(tr("Reading the snapshot…"), func() (func(), error) {
		f, err := v.r.Open(context.Background(), s)
		if err != nil {
			return nil, resticError(err)
		}
		return func() {
			v.opened[s.ID] = f
			show(f)
		}, nil
	})
}

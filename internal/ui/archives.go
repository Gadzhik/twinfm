package ui

import (
	"errors"
	"fmt"
	"strings"
	"sync"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/dialog"
	"fyne.io/fyne/v2/widget"

	"twinfm/internal/vfs"
)

// archiveSet keeps one open instance per archive file, so two panels in
// the same archive see (and save) the same changes.
type archiveSet struct {
	mu sync.Mutex
	m  map[string]*vfs.Archive
	pw map[string]string // passwords that opened archives, this session only
}

// openArchiveAsk opens an archive, asking for its password when it has
// one; off the UI thread. Cancelled for an archive whose names are
// readable, it opens without one (its files then do not open).
func (a *App) openArchiveAsk(f vfs.FS, full string) (*vfs.Archive, error) {
	id := f.ID() + "!" + full
	a.archs.mu.Lock()
	pw := a.archs.pw[id]
	a.archs.mu.Unlock()
	ar, err := vfs.OpenArchivePassword(f, full, pw)
	for {
		wrong := errors.Is(err, vfs.ErrBadPassword)
		if !wrong && !errors.Is(err, vfs.ErrNeedPassword) && (err != nil || !ar.NeedsPassword()) {
			break
		}
		var ok bool
		pw, ok = a.askArchivePassword(vfs.Base(full), wrong)
		if !ok {
			if err == nil {
				return ar, nil // the names only
			}
			return nil, err
		}
		if ar != nil {
			ar.Close()
		}
		ar, err = vfs.OpenArchivePassword(f, full, pw)
	}
	if err != nil {
		return nil, err
	}
	if pw != "" {
		a.archs.mu.Lock()
		if a.archs.pw == nil {
			a.archs.pw = map[string]string{}
		}
		a.archs.pw[id] = pw
		a.archs.mu.Unlock()
	}
	return ar, nil
}

// askArchivePassword asks for an archive's password; off the UI thread.
func (a *App) askArchivePassword(name string, wrong bool) (string, bool) {
	ch := make(chan string, 1)
	uiDo(func() {
		a.prompting++ // a progress must not cover the question
		if a.quickDlg != nil {
			a.quickDlg.Hide()
		}
		pw := newDlgPassword()
		msg := fmt.Sprintf(tr("%s is protected by a password."), name)
		if wrong {
			msg = tr("The password is wrong. Try again:")
		}
		answered := false
		d := dialog.NewForm(tr("Archive password"), tr("Open"), tr("Cancel"),
			[]*widget.FormItem{widget.NewFormItem("", widget.NewLabel(msg)), widget.NewFormItem(tr("Password"), pw)},
			func(ok bool) {
				if answered {
					return
				}
				answered = true
				a.prompting--
				if ok && pw.Text != "" {
					ch <- pw.Text
				} else {
					ch <- "\x00"
				}
			}, a.win)
		d.Resize(fyne.NewSize(420, 0))
		armForm(a.win, d, pw, pw)
	})
	s := <-ch
	if s == "\x00" {
		return "", false
	}
	return s, true
}

// openArchive opens (or reuses) the archive at full; safe off the UI thread.
func (a *App) openArchive(f vfs.FS, full string) (*vfs.Archive, error) {
	id := f.ID() + "!" + full
	a.archs.mu.Lock()
	if ar, ok := a.archs.m[id]; ok {
		a.archs.mu.Unlock()
		return ar, nil
	}
	a.archs.mu.Unlock()
	ar, err := a.openArchiveAsk(f, full)
	if err != nil {
		return nil, err
	}
	ar.OnFlush = func(err error) { uiDo(func() { a.archiveSaved(ar, err) }) }
	a.archs.mu.Lock()
	defer a.archs.mu.Unlock()
	if a.archs.m == nil {
		a.archs.m = map[string]*vfs.Archive{}
	}
	if old, ok := a.archs.m[id]; ok { // opened meanwhile by someone else
		ar.Close()
		return old, nil
	}
	a.archs.m[id] = ar
	return ar, nil
}

// archiveSaved refreshes the panels after an archive was rewritten.
func (a *App) archiveSaved(ar *vfs.Archive, err error) {
	if err != nil {
		a.showError(fmt.Errorf(tr("saving %s: %w"), ar.Label(), err))
	}
	for _, p := range a.panels {
		if p != nil && p.tab() != nil {
			p.reload()
		}
	}
}

// flushArchives saves pending archive changes (end of an operation, quit).
func (a *App) flushArchives() error {
	a.archs.mu.Lock()
	list := make([]*vfs.Archive, 0, len(a.archs.m))
	for _, ar := range a.archs.m {
		list = append(list, ar)
	}
	a.archs.mu.Unlock()
	var errs []string
	for _, ar := range list {
		if ar.Dirty() {
			if err := ar.Flush(); err != nil {
				errs = append(errs, ar.Label()+": "+err.Error())
			}
		}
	}
	if len(errs) > 0 {
		return fmt.Errorf(tr("saving archives: %s"), strings.Join(errs, "; "))
	}
	return nil
}

// closeArchive saves and forgets an archive no tab uses any more.
func (a *App) closeArchive(ar *vfs.Archive) {
	a.archs.mu.Lock()
	for id, o := range a.archs.m {
		if o == ar {
			delete(a.archs.m, id)
		}
	}
	a.archs.mu.Unlock()
	if err := ar.Close(); err != nil {
		a.showError(fmt.Errorf(tr("saving %s: %w"), ar.Label(), err))
	}
}

package ui

import (
	"fmt"
	"strings"
	"sync"

	"fyne.io/fyne/v2"

	"twinfm/internal/vfs"
)

// archiveSet keeps one open instance per archive file, so two panels in
// the same archive see (and save) the same changes.
type archiveSet struct {
	mu sync.Mutex
	m  map[string]*vfs.Archive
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
	ar, err := vfs.OpenArchive(f, full)
	if err != nil {
		return nil, err
	}
	ar.OnFlush = func(err error) { fyne.Do(func() { a.archiveSaved(ar, err) }) }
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
		a.showError(fmt.Errorf("saving %s: %w", ar.Label(), err))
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
		return fmt.Errorf("saving archives: %s", strings.Join(errs, "; "))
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
		a.showError(fmt.Errorf("saving %s: %w", ar.Label(), err))
	}
}

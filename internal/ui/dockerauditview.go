package ui

import (
	"errors"
	"fmt"
	"path/filepath"

	"twinfm/internal/dockeraudit"
)

// Dockerfiles and compose files checked; only read.

func (a *App) showDockerAudit() {
	p := a.activePanel()
	t := p.tab()
	if t == nil {
		return
	}
	dir, ok := p.currentDirLocal()
	if !ok {
		a.showError(errors.New(tr("Open a folder on this computer.")))
		return
	}
	target := dir
	if e, has := t.current(); has && e.Name != ".." {
		target = filepath.Join(dir, e.Name)
	}
	a.runQuick(fmt.Sprintf(tr("Looking into %s…"), filepath.Base(target)), func() (func(), error) {
		reps, n, err := maldocScan(target, dockeraudit.Scan)
		if err != nil {
			return nil, err
		}
		if n == 0 {
			return nil, errors.New(tr("No Dockerfiles or compose files here."))
		}
		return func() {
			a.maldocDoc(p, target, reps, n, docLook{
				title:   tr("Docker files — "),
				summary: tr("Dockerfiles and compose files read: %d. With dangerous settings: %d. With settings to look at: %d."),
				help:    tr("Read only: nothing is built or started. Each sign says why it matters and what to write instead. Enter shows the file at its place."),
				empty:   tr("Nothing unsafe found: no root without need, no privileged containers, no host folders or Docker socket given, no secrets written in."),
			})
		}, nil
	})
}

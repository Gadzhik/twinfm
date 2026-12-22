package ui

import (
	"errors"
	"fmt"
	"path/filepath"

	"twinfm/internal/progcap"
)

// What programs can do, from what they import and hold; never run.

func (a *App) showProgCap() {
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
		reps, n, err := maldocScan(target, progcap.Scan)
		if err != nil {
			return nil, err
		}
		if n == 0 {
			return nil, errors.New(tr("No programs here (ELF, PE or Mach-O)."))
		}
		return func() {
			a.maldocDoc(p, target, reps, n, docLook{
				title:   tr("What programs can do — "),
				summary: tr("Programs read: %d. Can do dangerous things: %d. Have abilities to look at: %d."),
				help:    tr("Read from what each program imports and holds; nothing is run. An ability is a possibility, not intent: a debugger reads other programs' memory too. Enter shows the file, Q moves it into quarantine."),
				empty:   tr("No programs here (ELF, PE or Mach-O)."),
			})
		}, nil
	})
}

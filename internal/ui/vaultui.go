package ui

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"strings"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/dialog"
	"fyne.io/fyne/v2/widget"

	"twinfm/internal/agecrypt"
	"twinfm/internal/vault"
	"twinfm/internal/vfs"
)

// Vaults: a folder whose files are kept encrypted with age. One command
// (Alt+Shift+Z) unlocks the vault under the cursor into a private working
// folder, locks the open vault the panel is in, or makes a new vault.
// Open vaults are locked when TwinFM quits.

// openVault is an unlocked vault and its working folder (OS paths).
type openVault struct {
	v    *vault.Vault
	work string
}

func (a *App) vaultCommand() {
	p := a.activePanel()
	t := p.tab()
	if t == nil {
		return
	}
	dir, ok := p.currentDirLocal()
	if !ok {
		a.showError(errors.New(tr("Vaults are on this computer's disks only.")))
		return
	}
	// in an unlocked vault's working folder: lock it
	for _, ov := range a.vaults {
		if dir == ov.work || strings.HasPrefix(dir, ov.work+string(filepath.Separator)) {
			a.lockVault(ov)
			return
		}
	}
	if e, ok := t.current(); ok && e.IsDir && e.Name != ".." && vault.IsVault(filepath.Join(dir, e.Name)) {
		a.unlockVault(filepath.Join(dir, e.Name))
		return
	}
	if vault.IsVault(dir) {
		a.unlockVault(dir)
		return
	}
	a.newVault(dir)
}

func (a *App) newVault(parent string) {
	name := newDlgEntry()
	name.SetText(tr("Vault"))
	pw, pw2 := newDlgPassword(), newDlgPassword()
	note := widget.NewLabel(fmt.Sprintf(tr("At least %d characters. Without the password nobody can open the vault, TwinFM neither: keep it. The files' contents are encrypted, their names are not."), agecrypt.MinPassword))
	note.Wrapping = fyne.TextWrapWord
	d := dialog.NewForm(tr("Make a vault"), tr("Make"), tr("Cancel"), []*widget.FormItem{
		widget.NewFormItem(tr("Folder name"), name), widget.NewFormItem(tr("Password"), pw),
		widget.NewFormItem(tr("Again"), pw2), widget.NewFormItem("", note),
	}, func(ok bool) {
		if !ok {
			a.focusActive()
			return
		}
		n := strings.TrimSpace(name.Text)
		if n == "" || strings.ContainsAny(n, `/\`) {
			a.showError(errors.New(tr("Give a folder name.")))
			return
		}
		if pw.Text != pw2.Text {
			a.showError(errors.New(tr("The passwords differ.")))
			return
		}
		dir := filepath.Join(parent, n)
		a.runQuick(tr("Making the vault…"), func() (func(), error) {
			if err := vault.Create(dir, pw.Text); err != nil {
				return nil, err
			}
			return func() {
				p := a.activePanel()
				p.navigate(p.tab().fs, vfs.FromOS(parent), nil, n)
				a.setStatusNote(fmt.Sprintf(tr("Vault %s made: Alt+Shift+Z on it unlocks it"), n))
			}, nil
		})
	}, a.win)
	d.Resize(fyne.NewSize(560, 0))
	armForm(a.win, d, name, name, pw, pw2)
}

func (a *App) unlockVault(dir string) {
	pw := newDlgPassword()
	d := dialog.NewForm(fmt.Sprintf(tr("Unlock %s"), filepath.Base(dir)), tr("Unlock"), tr("Cancel"), []*widget.FormItem{
		widget.NewFormItem(tr("Password"), pw),
	}, func(ok bool) {
		if !ok {
			a.focusActive()
			return
		}
		a.runQuick(tr("Unlocking…"), func() (func(), error) {
			v, err := vault.Open(dir, pw.Text)
			if errors.Is(err, vault.ErrWrongPassword) {
				return nil, errors.New(tr("Wrong password for this vault."))
			}
			if err != nil {
				return nil, err
			}
			work, err := v.Unlock(context.Background())
			var lo *vault.ErrLeftOpen
			if errors.As(err, &lo) {
				return func() { a.leftOpen(&openVault{v: v, work: lo.Work}) }, nil
			}
			if err != nil {
				return nil, err
			}
			return func() { a.showUnlocked(&openVault{v: v, work: work}) }, nil
		})
	}, a.win)
	d.Resize(fyne.NewSize(480, 0))
	armForm(a.win, d, pw, pw)
}

func (a *App) showUnlocked(ov *openVault) {
	if a.vaults == nil {
		a.vaults = map[string]*openVault{}
	}
	a.vaults[ov.work] = ov
	p := a.activePanel()
	p.navigate(a.local, vfs.FromOS(ov.work), nil, "")
	a.setStatusNote(fmt.Sprintf(tr("%s is unlocked here. Alt+Shift+Z in this folder locks it again; TwinFM locks it when it quits."), filepath.Base(ov.v.Dir)))
}

// leftOpen: the vault was not locked last time (TwinFM closed, crashed);
// its working folder may hold changes.
func (a *App) leftOpen(ov *openVault) {
	msg := fmt.Sprintf(tr("%s was left unlocked, in %s: TwinFM was closed before locking it. Lock it now, keeping the changes made there? (Or open that folder first to look.)"), filepath.Base(ov.v.Dir), ov.work)
	d := dialog.NewCustomConfirm(tr("The vault is still unlocked"), tr("Lock it"), tr("Open the folder"), widget.NewLabel(msg), func(lock bool) {
		if lock {
			a.lockVault(ov)
		} else {
			a.showUnlocked(ov)
		}
	}, a.win)
	showDialog(a.win, d)
}

func (a *App) lockVault(ov *openVault) {
	// panels in the working folder go to the vault first: a folder shown
	// (and watched) cannot be removed on Windows
	inWork := func(dir string) bool {
		return dir == ov.work || strings.HasPrefix(dir, ov.work+string(filepath.Separator))
	}
	for _, p := range a.panels {
		if dir, ok := p.currentDirLocal(); ok && inWork(dir) {
			p.navigate(a.local, vfs.FromOS(filepath.Dir(ov.v.Dir)), nil, filepath.Base(ov.v.Dir))
		}
	}
	a.runQuick(tr("Locking…"), func() (func(), error) {
		ch, err := ov.v.Lock(context.Background(), ov.work)
		if err != nil {
			return nil, fmt.Errorf(tr("The vault was not locked, its working folder is kept: %w"), err)
		}
		return func() {
			delete(a.vaults, ov.work)
			msg := fmt.Sprintf(tr("%s locked: %d added, %d changed, %d removed"), filepath.Base(ov.v.Dir), len(ch.Added), len(ch.Changed), len(ch.Removed))
			if len(ch.Skipped) > 0 {
				msg += fmt.Sprintf(tr("; not kept (links and the like): %s"), strings.Join(ch.Skipped, ", "))
			}
			a.setStatusNote(msg)
		}, nil
	})
}

// lockAllVaults locks the open vaults when TwinFM quits. One that fails
// keeps its working folder: the next unlock finds it and offers to lock
// it.
func (a *App) lockAllVaults() {
	for _, ov := range a.vaults {
		_, _ = ov.v.Lock(context.Background(), ov.work)
	}
	a.vaults = nil
}

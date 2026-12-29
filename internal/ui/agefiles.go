package ui

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"filippo.io/age"
	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/dialog"
	"fyne.io/fyne/v2/widget"

	"twinfm/internal/agecrypt"
	"twinfm/internal/ops"
	"twinfm/internal/vfs"
)

// Encrypt and decrypt files with age: a password, or public keys (age's
// own, or SSH ones from .pub files); the result opens with the age
// programs too. One command does both: selected .age files are
// decrypted, others encrypted. F3 on an .age file shows it decrypted
// without writing the plain text anywhere.

// ageKeyFiles are the private keys offered for decrypting, first found
// first. A variable: tests never look at the user's keys.
var ageKeyFiles = func() []string {
	home, err := os.UserHomeDir()
	if err != nil {
		return nil
	}
	cfg, _ := os.UserConfigDir()
	var out []string
	for _, p := range []string{
		filepath.Join(cfg, "age", "keys.txt"),
		filepath.Join(cfg, "sops", "age", "keys.txt"),
		filepath.Join(home, ".ssh", "id_ed25519"),
		filepath.Join(home, ".ssh", "id_rsa"),
	} {
		if fi, err := os.Stat(p); err == nil && !fi.IsDir() {
			out = append(out, p)
		}
	}
	return out
}

// ageSSHPublic is the user's SSH public keys, offered to encrypt for
// oneself. A variable for the same reason.
var ageSSHPublic = func() string {
	home, err := os.UserHomeDir()
	if err != nil {
		return ""
	}
	var keys []string
	for _, n := range []string{"id_ed25519.pub", "id_rsa.pub"} {
		if b, err := os.ReadFile(filepath.Join(home, ".ssh", n)); err == nil {
			keys = append(keys, strings.TrimSpace(string(b)))
		}
	}
	return strings.Join(keys, "\n")
}

func (a *App) ageFiles() {
	p := a.activePanel()
	t := p.tab()
	if t == nil {
		return
	}
	var files []ops.Item
	for _, it := range p.selectedItems() {
		if it.Entry.Name != ".." && !it.Entry.IsDir {
			files = append(files, it)
		}
	}
	if len(files) == 0 {
		a.showError(errors.New(tr("Select files: folders are not encrypted (pack them to an archive first).")))
		return
	}
	if t.fs.ReadOnly() {
		a.showError(vfs.ErrReadOnly)
		return
	}
	kinds := map[agecrypt.Kind]int{}
	for _, it := range files {
		k, err := agecrypt.ReadKind(t.fs, it.Path)
		if err != nil {
			a.showError(err)
			return
		}
		kinds[k]++
	}
	switch {
	case kinds[agecrypt.NotAge] == len(files):
		a.ageEncrypt(t.fs, files)
	case kinds[agecrypt.NotAge] == 0:
		a.ageAsk(kinds[agecrypt.Password] > 0, kinds[agecrypt.Keys] > 0, func(ids []age.Identity) { a.ageDecrypt(t.fs, files, ids) })
	default:
		a.showError(errors.New(tr("Some of the selected files are encrypted and some are not: select one kind.")))
	}
}

func (a *App) ageEncrypt(f vfs.FS, files []ops.Item) {
	pw, pw2 := newDlgPassword(), newDlgPassword()
	pw2.SetPlaceHolder(tr("the same again"))
	keys := newDlgEntry()
	keys.MultiLine = true
	keys.SetPlaceHolder(tr("age1… or ssh-ed25519 … / ssh-rsa …, one a line"))
	keys.SetMinRowsVisible(4)
	mine := widget.NewButton(tr("Add my SSH key"), func() {
		if k := ageSSHPublic(); k != "" {
			keys.SetText(strings.TrimSpace(keys.Text + "\n" + k))
		} else {
			a.showError(errors.New(tr("No SSH public key (id_ed25519.pub, id_rsa.pub) in the .ssh folder.")))
		}
	})
	note := widget.NewLabel("")
	note.Wrapping = fyne.TextWrapWord
	var d *dialog.FormDialog
	how := widget.NewRadioGroup([]string{tr("Password"), tr("Public keys")}, nil)
	how.Horizontal = true
	how.OnChanged = func(s string) {
		if s == tr("Password") {
			pw.Enable()
			pw2.Enable()
			keys.Disable()
			mine.Disable()
			note.SetText(fmt.Sprintf(tr("At least %d characters. Without the password nobody can open the files, TwinFM neither: keep it."), agecrypt.MinPassword))
		} else {
			pw.Disable()
			pw2.Disable()
			keys.Enable()
			mine.Enable()
			note.SetText(tr("Each key's owner opens the files with their private key; you need none to encrypt. An SSH key is the line of its .pub file."))
		}
		if d != nil {
			d.Refresh() // the form greys the labels of disabled fields only when refreshed
		}
	}
	how.SetSelected(tr("Password"))
	keysBack(a.win, how, func() fyne.Focusable {
		if how.Selected == tr("Password") {
			return pw
		}
		return keys
	})
	name := files[0].Entry.Name + agecrypt.Ext
	if len(files) > 1 {
		name = fmt.Sprintf(tr("%d files, each to name.age"), len(files))
	}
	d = dialog.NewForm(tr("Encrypt (age): ")+name, tr("Encrypt"), tr("Cancel"),
		[]*widget.FormItem{widget.NewFormItem(tr("With"), how), widget.NewFormItem(tr("Password"), pw), widget.NewFormItem(tr("Repeat"), pw2),
			widget.NewFormItem(tr("Public keys"), keys), widget.NewFormItem("", mine), widget.NewFormItem("", note)},
		func(ok bool) {
			if !ok {
				a.focusActive()
				return
			}
			var rs []age.Recipient
			if how.Selected == tr("Password") {
				if pw.Text != pw2.Text {
					a.showError(errors.New(tr("The two passwords differ: nothing was encrypted.")))
					return
				}
				r, err := agecrypt.PasswordRecipient(pw.Text)
				if err != nil {
					a.showError(fmt.Errorf(tr("The password is shorter than %d characters: nothing was encrypted."), agecrypt.MinPassword))
					return
				}
				rs = []age.Recipient{r}
			} else {
				var err error
				if rs, err = agecrypt.ParseRecipients(keys.Text); err != nil {
					a.showError(errors.New(tr("Public keys: ") + err.Error()))
					return
				}
			}
			a.ageRun(tr("Encrypting"), f, files, func(ctx context.Context, src string, pr *ops.Progress) error {
				return agecrypt.EncryptFile(ctx, f, src, src+agecrypt.Ext, rs, pr)
			}, tr("The originals stay: delete them when you have checked that the .age files open."))
		}, a.win)
	d.Resize(fyne.NewSize(620, 0))
	armForm(a.win, d, pw, pw, pw2)
}

// ageAsk asks for what opens the files: a password, a key file (with its
// passphrase when it is an encrypted SSH key), or both.
func (a *App) ageAsk(password, keys bool, then func([]age.Identity)) {
	pw := newDlgPassword()
	keyFile := newDlgEntry()
	pass := newDlgPassword()
	pass.SetPlaceHolder(tr("only for a protected SSH key"))
	if c := ageKeyFiles(); len(c) > 0 {
		keyFile.SetText(c[0])
	}
	var items []*widget.FormItem
	var entries []*dlgEntry
	if password {
		items = append(items, widget.NewFormItem(tr("Password"), pw))
		entries = append(entries, pw)
	}
	if keys {
		items = append(items, widget.NewFormItem(tr("Private key file"), keyFile), widget.NewFormItem(tr("Its passphrase"), pass))
		entries = append(entries, keyFile, pass)
	}
	var d *dialog.FormDialog
	d = dialog.NewForm(tr("Decrypt (age)"), tr("Decrypt"), tr("Cancel"), items, func(ok bool) {
		if !ok {
			a.focusActive()
			return
		}
		var ids []age.Identity
		if password {
			id, err := age.NewScryptIdentity(pw.Text)
			if err != nil {
				a.showError(err)
				return
			}
			ids = append(ids, id)
		}
		if keys && strings.TrimSpace(keyFile.Text) != "" {
			data, err := os.ReadFile(strings.TrimSpace(keyFile.Text))
			if err != nil {
				a.showError(err)
				return
			}
			kids, err := agecrypt.ParseIdentities(data, func() ([]byte, error) { return []byte(pass.Text), nil })
			if err != nil {
				a.showError(errors.New(tr("Private key: ") + err.Error()))
				return
			}
			ids = append(ids, kids...)
		}
		if len(ids) == 0 {
			a.showError(errors.New(tr("Give the password or a private key file.")))
			return
		}
		then(ids)
	}, a.win)
	d.Resize(fyne.NewSize(620, 0))
	armForm(a.win, d, entries[0], entries...)
}

func (a *App) ageDecrypt(f vfs.FS, files []ops.Item, ids []age.Identity) {
	a.ageRun(tr("Decrypting"), f, files, func(ctx context.Context, src string, pr *ops.Progress) error {
		dst := f.Join(f.Parent(src), agecrypt.PlainName(vfs.Base(src)))
		err := agecrypt.DecryptFile(ctx, f, src, dst, ids, pr)
		if errors.Is(err, agecrypt.ErrWrongKey) {
			return fmt.Errorf("%s: %s", vfs.Base(src), tr("the password or key does not open this file"))
		}
		return err
	}, "")
}

// ageRun runs one operation on every file as a job with progress.
func (a *App) ageRun(title string, f vfs.FS, files []ops.Item, one func(ctx context.Context, src string, pr *ops.Progress) error, after string) {
	a.runJob(title, func(ctx context.Context, pr *ops.Progress) error {
		for _, it := range files {
			pr.TotalBytes.Add(it.Entry.Size)
		}
		pr.TotalFiles.Store(int64(len(files)))
		pr.Start()
		var errs []error
		for _, it := range files {
			if err := ctx.Err(); err != nil {
				return err
			}
			if err := one(ctx, it.Path, pr); err != nil {
				if errors.Is(err, agecrypt.ErrExists) {
					err = fmt.Errorf(tr("%s is there already: left as it is"), strings.TrimSuffix(err.Error(), " "+agecrypt.ErrExists.Error()))
				}
				errs = append(errs, err)
			}
		}
		return errors.Join(errs...)
	}, func(err error) {
		a.refreshBoth()
		if err == nil && after != "" {
			a.setStatusNote(after)
		}
	})
}

// viewAge shows an .age file decrypted in the viewer: in memory only.
func (a *App) viewAge(f vfs.FS, p string, e vfs.Entry, data []byte, kind agecrypt.Kind) {
	a.ageAsk(kind == agecrypt.Password, kind == agecrypt.Keys, func(ids []age.Identity) {
		plain, err := agecrypt.DecryptBytes(data, ids)
		if errors.Is(err, agecrypt.ErrWrongKey) {
			a.showError(errors.New(tr("the password or key does not open this file")))
			return
		}
		if err != nil {
			a.showError(err)
			return
		}
		inner := e
		inner.Name = agecrypt.PlainName(e.Name)
		inner.Size = int64(len(plain))
		a.showViewer(f, p, inner, plain, false)
	})
}

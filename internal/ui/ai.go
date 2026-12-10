package ui

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/dialog"
	"fyne.io/fyne/v2/widget"
	"github.com/zalando/go-keyring"

	"twinfm/internal/ai"
)

// The API key, if the user gives one here, lives in the system keyring
// (Secret Service, Windows Credential Manager, macOS Keychain), never in
// the config file.
const (
	keyringService = "TwinFM"
	keyringUser    = "anthropic-api-key"
)

// aiStoredKey returns the key kept in the keyring, or "".
func aiStoredKey() string {
	k, err := keyring.Get(keyringService, keyringUser)
	if err != nil {
		return ""
	}
	return k
}

// aiCredentials tells whether some credential is there: a stored key, the
// environment, or a profile of `ant auth login`.
func aiCredentials() bool {
	if os.Getenv("ANTHROPIC_API_KEY") != "" || os.Getenv("ANTHROPIC_AUTH_TOKEN") != "" || aiStoredKey() != "" {
		return true
	}
	var dirs []string
	if d, err := os.UserConfigDir(); err == nil {
		dirs = append(dirs, filepath.Join(d, "anthropic"))
	}
	if h, err := os.UserHomeDir(); err == nil {
		dirs = append(dirs, filepath.Join(h, ".config", "anthropic"))
	}
	for _, d := range dirs {
		if st, err := os.Stat(d); err == nil && st.IsDir() {
			return true
		}
	}
	return false
}

// aiClient makes a client with the settings' model and credentials. The
// environment's key wins over the stored one, as the SDK would have it.
func (a *App) aiClient() *ai.Client {
	key := ""
	if os.Getenv("ANTHROPIC_API_KEY") == "" {
		key = aiStoredKey()
	}
	return ai.New(key, a.cfg.AIModel)
}

// withAI runs fn with a client once there are credentials and the user
// agreed to send what (e.g. "the changes to commit", size in bytes) to
// Anthropic. It asks for the settings first if there are no credentials.
// cancelled (may be nil) runs if the user backs out instead.
func (a *App) withAI(what string, size int, fn func(c *ai.Client), cancelled func()) {
	if cancelled == nil {
		cancelled = func() {}
	}
	if !aiCredentials() {
		a.showAISettings(func() { a.withAI(what, size, fn, cancelled) }, cancelled)
		return
	}
	if a.cfg.AISendOK {
		fn(a.aiClient())
		return
	}
	lbl := widget.NewLabel(fmt.Sprintf(tr("This sends %s (%s) to Claude through the Anthropic API, model %s."), what, humanSize(int64(size)), a.aiModel()) +
		"\n\n" + tr("Anthropic's terms for the API apply to the data. Send it?"))
	lbl.Wrapping = fyne.TextWrapWord
	always := widget.NewCheck(tr("Do not ask again"), nil)
	var d *dialog.ConfirmDialog
	content, k := withKeys(container.NewVBox(lbl, always), func() { d.Confirm() }, func() { d.Dismiss() })
	d = dialog.NewCustomConfirm(tr("Send to Claude"), tr("Send"), tr("Cancel"), content, func(ok bool) {
		if !ok {
			cancelled()
			return
		}
		if always.Checked {
			a.cfg.AISendOK = true
			_ = a.cfg.Save()
		}
		fn(a.aiClient())
	}, a.win)
	d.Resize(fyne.NewSize(520, 0))
	showDialog(a.win, d)
	a.win.Canvas().Focus(k)
}

func (a *App) aiModel() string {
	if a.cfg.AIModel != "" {
		return a.cfg.AIModel
	}
	return ai.DefaultModel
}

// aiError shows an AI failure in words; missing credentials open the settings.
func (a *App) aiError(err error) {
	switch {
	case err == nil || errors.Is(err, context.Canceled):
	case errors.Is(err, ai.ErrAuth):
		a.showAISettings(nil, nil)
		a.info(tr("Claude"), tr("The Anthropic API did not accept the credentials. Sign in again or enter another API key."))
	case errors.Is(err, ai.ErrRefused):
		a.info(tr("Claude"), tr("Claude declined this request."))
	case errors.Is(err, ai.ErrLimit):
		a.info(tr("Claude"), tr("A rate or spend limit of your Anthropic account was reached. Try again later."))
	case errors.Is(err, ai.ErrBusy):
		a.info(tr("Claude"), tr("The Anthropic API is overloaded. Try again in a moment."))
	default:
		a.showError(err)
	}
}

// showAISettings asks for the model and, if wanted, an API key. then (may
// be nil) runs after a save that leaves credentials in place, cancelled
// (may be nil) otherwise.
func (a *App) showAISettings(then, cancelled func()) {
	if cancelled == nil {
		cancelled = a.focusActive
	}
	info := widget.NewLabel(tr("TwinFM uses Claude through the Anthropic API (a Claude Console account, not a claude.ai subscription).\n\n" +
		"Either sign in once in a terminal with  ant auth login  (the Anthropic CLI), or set ANTHROPIC_API_KEY, " +
		"or paste an API key from platform.claude.com here: it is kept in the system keyring."))
	info.Wrapping = fyne.TextWrapWord
	model := widget.NewSelectEntry(ai.Models)
	model.SetText(a.aiModel())
	key := newDlgPassword()
	stored := aiStoredKey() != ""
	switch {
	case os.Getenv("ANTHROPIC_API_KEY") != "":
		key.SetPlaceHolder(tr("ANTHROPIC_API_KEY is set: it is used"))
	case stored:
		key.SetPlaceHolder(tr("a key is stored; type a new one to replace it"))
	default:
		key.SetPlaceHolder("sk-ant-…")
	}
	forget := widget.NewCheck(tr("Remove the stored key"), nil)
	if !stored {
		forget.Hide()
	}
	form := widget.NewForm(widget.NewFormItem(tr("Model"), model), widget.NewFormItem(tr("API key"), key))
	var d *dialog.ConfirmDialog
	d = dialog.NewCustomConfirm(tr("Claude (AI) settings"), tr("Save"), tr("Cancel"), container.NewVBox(info, form, forget), func(ok bool) {
		if !ok {
			cancelled()
			return
		}
		m := strings.TrimSpace(model.Text)
		if m == ai.DefaultModel {
			m = ""
		}
		a.cfg.AIModel = m
		_ = a.cfg.Save()
		if k := strings.TrimSpace(key.Text); k != "" {
			if err := keyring.Set(keyringService, keyringUser, k); err != nil {
				cancelled()
				a.showError(errors.New(tr("The system keyring is not available, so the key cannot be stored. Set ANTHROPIC_API_KEY instead.") + "\n\n" + err.Error()))
				return
			}
		} else if forget.Checked {
			_ = keyring.Delete(keyringService, keyringUser)
		}
		if then != nil && aiCredentials() {
			then()
			return
		}
		cancelled()
	}, a.win)
	key.onEnter = func() { d.Confirm() }
	key.onEsc = func() { d.Dismiss() }
	d.Resize(fyne.NewSize(600, 0))
	showDialog(a.win, d)
	a.win.Canvas().Focus(key)
}

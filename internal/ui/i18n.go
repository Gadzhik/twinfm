package ui

import (
	"embed"
	"encoding/json"
	"fmt"
	"os"
	"strings"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/dialog"
	"fyne.io/fyne/v2/lang"
	"fyne.io/fyne/v2/widget"
)

// Translations: the interface is written in English; tr looks a string up
// in the catalog of the chosen language (i18n/<lang>.json, English → text)
// and returns it unchanged when there is no entry. Plural forms of nouns
// used with plural() are in the catalog as "plural:<noun>" with the forms
// for 1, 2–4 and 5+ separated by "|".

//go:embed i18n/*.json
var catalogs embed.FS

// Fyne's own Russian lacks these (a Select with nothing chosen, the file
// dialog's parent folder): without them it logs a failure each time.
func init() {
	lang.AddTranslationsForLocale([]byte(`{"(Select one)": "(выберите)", "(Parent)": "(наверх)"}`), fyne.Locale("ru"))
}

// Languages offered in the settings: code → own name.
var Languages = []struct{ Code, Name string }{
	{"en", "English"}, {"ru", "Русский"}, {"system", "System"},
}

var (
	curLang = "en"
	catalog map[string]string
)

// setLanguage picks the catalog: "" is English, "system" follows the
// system language ($TWINFM_LANG overrides both, for tests and screenshots).
func setLanguage(code string) {
	if env := os.Getenv("TWINFM_LANG"); env != "" {
		code = env
	}
	if code == "system" {
		code = systemLanguage()
	}
	curLang, catalog = "en", nil
	b, err := catalogs.ReadFile("i18n/" + code + ".json")
	if err != nil {
		return
	}
	m := map[string]string{}
	if json.Unmarshal(b, &m) == nil {
		curLang, catalog = code, m
	}
}

func systemLanguage() string {
	l := strings.ToLower(lang.SystemLocale().LanguageString())
	l, _, _ = strings.Cut(l, "-")
	return l
}

// tr translates s.
func tr(s string) string {
	if t, ok := catalog[s]; ok && t != "" {
		return t
	}
	return s
}

// aiName is what the AI is called in the interface: Claude, or the local
// model's name.
var aiName = "Claude"

// trAI translates s and names the AI in use where it says Claude.
func trAI(s string) string {
	t := tr(s)
	if aiName == "Claude" {
		return t
	}
	return strings.ReplaceAll(t, "Claude", aiName)
}

// trGroup translates the name of a command group (a menu): "View" the
// menu and "View" the command (F3) are different words in Russian.
func trGroup(g string) string {
	if t, ok := catalog["group:"+g]; ok && t != "" {
		return t
	}
	return tr(g)
}

// plural spells "n noun(s)" in the current language.
func plural[N int | int64](n N, word string) string {
	if forms, ok := catalog["plural:"+word]; ok {
		f := strings.Split(forms, "|")
		if len(f) == 3 {
			m10, m100 := n%10, n%100
			i := 2
			switch {
			case m10 == 1 && m100 != 11:
				i = 0
			case m10 >= 2 && m10 <= 4 && (m100 < 12 || m100 > 14):
				i = 1
			}
			return fmt.Sprintf("%d %s", n, f[i])
		}
	}
	if n == 1 {
		return "1 " + word
	}
	return fmt.Sprintf("%d %ss", n, word)
}

// showLanguage lets the user pick the interface language (applied at the
// next start: menus and panels are built once).
func (a *App) showLanguage() {
	names := make([]string, len(Languages))
	sel := 0
	for i, l := range Languages {
		names[i] = l.Name
		if l.Code == "system" {
			names[i] = tr("System") + " (" + systemLanguage() + ")"
		}
		if l.Code == a.cfg.Language || l.Code == "en" && a.cfg.Language == "" {
			sel = i
		}
	}
	choice := widget.NewRadioGroup(names, nil)
	choice.SetSelected(names[sel])
	note := widget.NewLabel(tr("The new language is used after TwinFM is restarted."))
	note.Wrapping = fyne.TextWrapWord
	d := dialog.NewCustomConfirm(tr("Language"), tr("Save"), tr("Cancel"), container.NewVBox(choice, note), func(ok bool) {
		if !ok {
			a.focusActive()
			return
		}
		for i, n := range names {
			if n == choice.Selected {
				a.cfg.Language = Languages[i].Code
			}
		}
		_ = a.cfg.Save()
		a.setStatusNote(tr("Language saved: restart TwinFM to apply it"))
		a.focusActive()
	}, a.win)
	showDialog(a.win, d) // Escape closes it
}

package ui

import (
	"path/filepath"
	"testing"

	"twinfm/internal/config"
)

// A fresh install speaks English, whatever the system's language: Russian
// (or the system's) only when chosen in the settings.
func TestDefaultLanguageEnglish(t *testing.T) {
	t.Setenv("TWINFM_LANG", "")
	t.Setenv("LANG", "ru_RU.UTF-8")
	t.Setenv("LC_ALL", "ru_RU.UTF-8")
	cfg := config.LoadFrom(filepath.Join(t.TempDir(), "config.json")) // no file yet
	defer setLanguage("")
	setLanguage(cfg.Language)
	if curLang != "en" || catalog != nil {
		t.Errorf("a new config speaks %q", curLang)
	}
	setLanguage("ru")
	if curLang != "ru" {
		t.Errorf("Russian when chosen: %q", curLang)
	}
}

package ui

import (
	"strings"
	"testing"

	"fyne.io/fyne/v2"
)

// Every command named in a section exists; a hidden section leaves the
// menus (a menu of nothing but it goes) and keeps its keys; a first start
// hides administration, security and OSINT, a settings file from before
// the sections shows everything.
func TestSections(t *testing.T) {
	for id, s := range sectionOf {
		if actionByID(id) == nil {
			t.Errorf("%s: no such command", id)
		}
		found := false
		for _, o := range sections {
			found = found || o.id == s
		}
		if !found {
			t.Errorf("%s: no section %q", id, s)
		}
	}
	a := duApp(t, t.TempDir())
	var walk func(b *strings.Builder, items []*fyne.MenuItem)
	walk = func(b *strings.Builder, items []*fyne.MenuItem) {
		for _, it := range items {
			b.WriteString(it.Label + "|")
			if it.ChildMenu != nil {
				walk(b, it.ChildMenu.Items)
			}
		}
	}
	titles := func() string {
		var b strings.Builder
		for _, m := range a.buildMenu().Items {
			b.WriteString("[" + m.Label + "]")
			walk(&b, m.Items)
		}
		return b.String()
	}
	a.cfg.Sections = nil // from before the sections: all
	all := titles()
	if !strings.Contains(all, "Containers") || !strings.Contains(all, "Find secrets") {
		t.Fatal("not all shown:", all[:200])
	}
	a.cfg.Sections = map[string]bool{"admin": false, "git": false, "security": true}
	some := titles()
	if strings.Contains(some, "Containers") || strings.Contains(some, "[Git]") || strings.Contains(some, "[Admin]") {
		t.Fatal("hidden ones shown")
	}
	if !strings.Contains(some, "Find secrets") || !strings.Contains(some, "Copy to other panel") {
		t.Fatal("shown ones hidden")
	}
	// in a menu with the file manager's own commands, a section is a submenu
	for _, m := range a.buildMenu().Items {
		if m.Label != "Commands" {
			continue
		}
		var sub *fyne.MenuItem
		for _, it := range m.Items {
			if it.Label == "Security" {
				sub = it
			}
			if strings.HasPrefix(it.Label, "Find secrets") {
				t.Fatal("a section's command at the top of the menu")
			}
		}
		if sub == nil || sub.ChildMenu == nil || len(sub.ChildMenu.Items) == 0 {
			t.Fatal("no Security submenu")
		}
	}
	if len(a.keysFor("containers")) == 0 {
		t.Fatal("a hidden command lost its keys")
	}
	found := false
	for _, it := range a.commandItems("containers") {
		found = found || strings.Contains(it.title, "Containers")
	}
	if !found {
		t.Fatal("Ctrl+Shift+P does not find a hidden command")
	}
	a.cfg.Sections, a.cfg.Fresh = nil, true
	a.firstSections()
	first := titles()
	if strings.Contains(first, "Containers") || strings.Contains(first, "Find secrets") || strings.Contains(first, "OSINT: what open sources") || !strings.Contains(first, "[Git]") {
		t.Fatal("first start:", a.cfg.Sections)
	}
	uiDoWait(func() { a.runAction("sections") })
	waitFor(t, func() bool { return strings.Contains(overlayText(a), "Ctrl+Shift+P still finds them") })
}

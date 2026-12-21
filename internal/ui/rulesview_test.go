package ui

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"twinfm/internal/rules"
)

// A rule added in the form starts with the panel's folder; the preview
// lists the files and Run moves them; an automatic rule runs by itself.
func TestFolderRules(t *testing.T) {
	dir := t.TempDir()
	put(t, filepath.Join(dir, "a.pdf"), []byte("a"))
	put(t, filepath.Join(dir, "b.txt"), []byte("b"))
	put(t, filepath.Join(dir, "c.pdf.crdownload"), []byte("c"))
	year := time.Now().Format("2006")
	app := duApp(t, dir)
	uiDoWait(func() { app.runAction("rules") })
	uiDoWait(func() { app.panels[1].doc.owner.(*rulesView).edit(-1) })
	var es []*dlgEntry
	waitFor(t, func() bool { es = overlayEntries(app); return len(es) == 5 })
	uiDoWait(func() {
		if es[1].Text != dir {
			t.Errorf("folder %q, want the panel's %q", es[1].Text, dir)
		}
		es[0].SetText("PDFs")
		es[2].SetText("*.pdf")
		es[4].SetText("Docs/{year}")
	})
	tapButton(t, app, "Add")
	var v *rulesView
	uiDoWait(func() {
		v = app.panels[1].doc.owner.(*rulesView)
		if len(app.cfg.Rules) != 1 {
			t.Fatalf("rules %+v", app.cfg.Rules)
		}
		r := app.cfg.Rules[0]
		if r.Name != "PDFs" || r.Folder != dir || r.Match != "*.pdf" || r.Action != rules.Move || r.Target != "Docs/{year}" || r.Auto {
			t.Errorf("%+v", r)
		}
		v.preview()
	})
	waitFor(t, func() bool {
		return strings.Contains(overlayText(app), "a.pdf  →  "+filepath.Join("Docs", year, "a.pdf"))
	})
	if s := overlayText(app); strings.Contains(s, "b.txt") || strings.Contains(s, "crdownload") {
		t.Errorf("preview lists more: %q", s)
	}
	tapButton(t, app, "Run")
	waitFor(t, func() bool {
		_, err := os.Stat(filepath.Join(dir, "Docs", year, "a.pdf"))
		return err == nil
	})
	for _, n := range []string{"b.txt", "c.pdf.crdownload"} {
		if _, err := os.Stat(filepath.Join(dir, n)); err != nil {
			t.Errorf("%s moved", n)
		}
	}
	// automatic: a new PDF is moved by the next run, with a free name
	put(t, filepath.Join(dir, "a.pdf"), []byte("a2"))
	uiDoWait(func() { app.cfg.Rules[0].Auto = true })
	app.runAutoRules()
	if b, err := os.ReadFile(filepath.Join(dir, "Docs", year, "a (2).pdf")); err != nil || string(b) != "a2" {
		t.Errorf("automatic run: %q %v", b, err)
	}
	// a turned-off rule does not run
	put(t, filepath.Join(dir, "d.pdf"), []byte("d"))
	uiDoWait(func() { app.cfg.Rules[0].Off = true })
	app.runAutoRules()
	if _, err := os.Stat(filepath.Join(dir, "d.pdf")); err != nil {
		t.Error("a turned-off rule ran")
	}
}

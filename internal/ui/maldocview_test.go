package ui

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/widget"
)

func TestMaldocView(t *testing.T) {
	dir := t.TempDir()
	ods, err := os.ReadFile("../maldoc/testdata/macro.ods")
	if err != nil {
		t.Fatal(err)
	}
	put(t, filepath.Join(dir, "in", "budget.ods"), ods)
	put(t, filepath.Join(dir, "in", "notes.txt"), []byte("plain"))
	put(t, filepath.Join(dir, "in", "invoice.pdf.exe"), []byte("MZ not a program"))
	app := duApp(t, dir)
	cursorOn(t, app.panels[0], "in")
	uiDoWait(func() { app.runAction("maldoc") })
	var text string
	waitFor(t, func() bool { text = docText(app); return strings.Contains(text, "Files read") })
	if !strings.Contains(text, "Files read: 3. With dangerous content: 2. To look at: 0.") {
		t.Errorf("%s", text)
	}
	var lines []string
	uiDoWait(func() {
		l := app.panels[1].doc.owner.(*docList)
		for i := 0; i < l.Length(); i++ {
			o := l.CreateItem()
			l.UpdateItem(i, o)
			lines = append(lines, o.(*widget.Label).Text)
		}
	})
	all := strings.Join(lines, "\n")
	for _, w := range []string{"✗  budget.ods — OpenDocument  · 1 macro modules (M shows them)", "!  macros (LibreOffice Basic)  · Basic/Standard/Module1.xml", "✗  invoice.pdf.exe — Windows program",
		"✗  a double ending: it looks like .pdf but is .exe"} {
		if !strings.Contains(all, w) {
			t.Errorf("no %q in\n%s", w, all)
		}
	}
	if strings.Contains(all, "notes.txt") {
		t.Error(all)
	}
	// M on the ods: its macro as text
	uiDoWait(func() {
		for i, l := range lines {
			if strings.Contains(l, "budget.ods") {
				app.panels[1].doc.owner.(*docList).Select(i)
			}
		}
		app.panels[1].doc.onRune('m')
	})
	waitFor(t, func() bool { return strings.Contains(docText(app), `Shell("calc.exe")`) })
	// Escape goes back to the list, not out of both
	uiDoWait(func() { app.panels[1].doc.onKey(&fyne.KeyEvent{Name: fyne.KeyEscape}) })
	waitFor(t, func() bool { return app.panels[1].doc != nil && strings.Contains(docText(app), "Files read") })
}

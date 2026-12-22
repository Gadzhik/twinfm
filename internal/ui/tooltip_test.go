package ui

import (
	"encoding/json"
	"os"
	"strings"
	"testing"

	"fyne.io/fyne/v2/canvas"
	"fyne.io/fyne/v2/test"
)

func TestToolbarTips(t *testing.T) {
	app := duApp(t, t.TempDir())
	var buttons []*keyButton
	uiDoWait(func() {
		for _, o := range test.LaidOutObjects(app.win.Content()) {
			if b, ok := o.(*keyButton); ok && b.tip != nil {
				buttons = append(buttons, b)
			}
		}
	})
	if len(buttons) < 20 {
		t.Fatalf("%d buttons with tips", len(buttons))
	}
	tips := map[string]bool{}
	for _, b := range buttons {
		tips[b.tip()] = true
	}
	for _, want := range []string{"Undo the last file operation (Ctrl+Z)", "Swap the panels (Ctrl+U)", "Show or hide hidden files (Ctrl+H)", "Up one folder (Backspace)", "Search files (Ctrl+F, Alt+F7)"} {
		if !tips[want] {
			t.Error("no tip", want, tips)
		}
	}
	// every tip has its Russian
	var ru map[string]string
	raw, _ := os.ReadFile("i18n/ru.json")
	json.Unmarshal(raw, &ru)
	for _, b := range buttons {
		tip := b.tip()
		if i := strings.LastIndex(tip, " ("); i > 0 && !strings.HasPrefix(tip, "Up one") {
			tip = tip[:i]
		}
		if ru[tip] == "" {
			t.Error("no Russian for", tip)
		}
	}
	// the tip shows on hovering, above everything, and goes on leaving
	b := buttons[0]
	uiDoWait(func() { app.showTip(b, b.tip()) })
	found := ""
	uiDoWait(func() {
		for _, o := range test.LaidOutObjects(app.dragLayer) {
			if tx, ok := o.(*canvas.Text); ok {
				found = tx.Text
			}
		}
	})
	if found != b.tip() {
		t.Error(found)
	}
	uiDoWait(func() { b.MouseOut() })
	uiDoWait(func() {
		if app.tip != nil || len(app.dragLayer.Objects) != 0 {
			t.Error("the tip stayed")
		}
	})
}

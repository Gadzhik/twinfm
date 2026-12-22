package ui

import (
	"strings"
	"testing"

	"fyne.io/fyne/v2/test"
	"fyne.io/fyne/v2/widget"
)

// A confirm with one long paragraph is not squeezed to a narrow column.
func TestConfirmWidth(t *testing.T) {
	app := duApp(t, t.TempDir())
	msg := "Read the firewall rules of this computer? Only root may read them, so the system asks for your password. They are only read: nothing is changed."
	uiDoWait(func() { confirm(app.win, "Firewall rules", msg, "Read", func(bool) {}) })
	var w float32
	uiDoWait(func() {
		for _, o := range test.LaidOutObjects(app.win.Canvas().Overlays().Top()) {
			if l, ok := o.(*widget.Label); ok && strings.HasPrefix(l.Text, "Read the firewall") {
				w = l.Size().Width
			}
		}
	})
	if w < 380 {
		t.Errorf("the text is %v wide", w)
	}
}

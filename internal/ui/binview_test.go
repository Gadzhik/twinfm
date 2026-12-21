package ui

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/widget"
)

// The test binary itself: a Go program.
func TestBinInfoView(t *testing.T) {
	self, _ := os.Executable()
	dir := t.TempDir()
	data, _ := os.ReadFile(self)
	put(t, filepath.Join(dir, "prog"), data)
	put(t, filepath.Join(dir, "text.txt"), []byte("not a program"))
	app := duApp(t, dir)
	cursorOn(t, app.panels[0], "prog")
	uiDoWait(func() { app.runAction("binfo") })
	var text string
	waitFor(t, func() bool {
		uiDoWait(func() {
			text = ""
			if d := app.panels[1].doc; d != nil {
				if box, ok := d.owner.(*fyne.Container); ok {
					for _, o := range box.Objects {
						text += o.(*widget.Label).Text + "\n"
					}
				}
			}
		})
		return strings.Contains(text, "Built with Go "+runtime.Version())
	})
	if !strings.Contains(text, "Go programs do not use C canaries") && runtime.GOOS != "windows" {
		t.Errorf("%s", text)
	}
}

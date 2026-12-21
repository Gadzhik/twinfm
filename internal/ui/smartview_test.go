package ui

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/widget"
)

func docLabels(app *App) string {
	var text string
	uiDoWait(func() {
		if d := app.panels[1].doc; d != nil {
			if box, ok := d.owner.(*fyne.Container); ok {
				for _, o := range box.Objects {
					if l, ok := o.(*widget.Label); ok {
						text += l.Text + "\n"
					}
				}
			}
		}
	})
	return text
}

// A saved smartctl report under the cursor is shown.
func TestSmartFile(t *testing.T) {
	data, err := os.ReadFile("../smart/testdata/nvme-failing.json")
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	put(t, filepath.Join(dir, "disk.json"), data)
	app := duApp(t, dir)
	cursorOn(t, app.panels[0], "disk.json")
	uiDoWait(func() { app.runAction("smart") })
	text := docLabels(app)
	for _, want := range []string{"/dev/nvme0 — Example NVMe 1TB", "the drive reports itself FAILING", "2 media errors", "life used 93%", "serial TEST0000000001"} {
		if !strings.Contains(text, want) {
			t.Errorf("no %q in\n%s", want, text)
		}
	}
}

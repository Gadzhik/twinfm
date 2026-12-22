package ui

import (
	"context"
	"strings"
	"testing"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/widget"

	"twinfm/internal/harden"
)

func TestHardenView(t *testing.T) {
	old := hardenRun
	hardenRun = func(context.Context) *harden.Report {
		return &harden.Report{Checks: []harden.Check{
			{Area: "Kernel", Title: "Address space randomization (ASLR)", Status: harden.Good, Detail: "full: programs are loaded at random addresses"},
			{Area: "Kernel", Title: "Kernel addresses hidden (kptr_restrict)", Status: harden.Warn, Detail: "shown to every user in /proc: they help kernel exploits", Fix: "kernel.kptr_restrict = 1", Sysctl: true},
			{Area: "Disks", Title: "System disk encrypted", Status: harden.Bad, Detail: "not encrypted (%s): a lost or stolen computer gives the files away", Args: []any{"/dev/sda2"}},
		}}
	}
	t.Cleanup(func() { hardenRun = old })
	app := duApp(t, t.TempDir())
	uiDoWait(func() { app.runAction("harden") })
	var l *widget.List
	waitFor(t, func() bool {
		if d := app.panels[1].doc; d != nil {
			if dl, ok := d.owner.(*docList); ok {
				l = &dl.List
			}
		}
		return l != nil
	})
	var first string
	uiDoWait(func() {
		_, first = hardenLine(harden.Check{Area: "Disks", Title: "System disk encrypted", Status: harden.Bad, Detail: "not encrypted (%s): a lost or stolen computer gives the files away", Args: []any{"/dev/sda2"}})
	})
	if !strings.HasPrefix(first, "✗  Disks · System disk encrypted: not encrypted (/dev/sda2)") {
		t.Errorf("%q", first)
	}
	if txt := docText(app); !strings.Contains(txt, "1 of 3 checks are good; 1 serious, 1 to look at") {
		t.Errorf("%s", txt)
	}
}

// docText gathers the labels of the right panel's document.
func docText(app *App) string {
	var b strings.Builder
	var walk func(o fyne.CanvasObject)
	walk = func(o fyne.CanvasObject) {
		switch x := o.(type) {
		case *widget.Label:
			b.WriteString(x.Text + "\n")
		case *fyne.Container:
			for _, c := range x.Objects {
				walk(c)
			}
		case *container.Scroll:
			walk(x.Content)
		}
	}
	uiDoWait(func() {
		if d := app.panels[1].doc; d != nil {
			walk(d.body)
		}
	})
	return b.String()
}

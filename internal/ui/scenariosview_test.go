package ui

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"twinfm/internal/flows"
	"twinfm/internal/pics/picstest"
)

func TestScenarios(t *testing.T) {
	dir := t.TempDir()
	taken := time.Date(2026, 7, 14, 9, 30, 5, 0, time.Local)
	put(t, filepath.Join(dir, "IMG_0001.jpg"), picstest.JPEG(nil, picstest.Photo{Taken: taken}))
	put(t, filepath.Join(dir, "readme.txt"), []byte("text"))
	a := duApp(t, dir)
	p := a.panels[0]
	uiDoWait(func() { a.setActive(p) })
	waitLoaded(t, p)

	// no scenario yet
	uiDoWait(func() { a.runFlowNo(1) })
	waitFor(t, func() bool { return strings.Contains(overlayText(a), "There is no scenario 1") })
	uiDoWait(func() { a.closeDialogs() })

	uiDoWait(func() { a.runAction("scenarios") })
	var v *flowsView
	waitFor(t, func() bool {
		uiDoWait(func() {
			if d := a.panels[1].doc; d != nil {
				v, _ = d.owner.(*flowsView)
			}
		})
		return v != nil
	})
	// a scenario from an example, saved
	ex := flowExamples()[1] // photos named by the date taken
	ex.ID = "test"
	uiDoWait(func() { v.editFlow(ex, -1) })
	waitFor(t, func() bool { return v.editor != nil })
	tapButton(t, a, "Save")
	waitFor(t, func() bool { return len(a.cfg.Flows) == 1 })
	// a wrong one stays in the editor
	bad := flows.Flow{ID: "bad", Name: "bad", Steps: []flows.Step{{Kind: flows.Rename}}}
	uiDoWait(func() { v.editFlow(bad, -1) })
	tapButton(t, a, "Save")
	waitFor(t, func() bool { return strings.Contains(overlayText(a), "name pattern") })
	if len(a.cfg.Flows) != 1 {
		t.Fatal("a wrong scenario was saved")
	}
	uiDoWait(func() { a.closeDialogs() })

	// run by its key's action on the folder (cursor on ".."): the plan first
	uiDoWait(func() { p.setCursor(0); a.setActive(p); a.runAction("scenario_1") })
	waitFor(t, func() bool { return strings.Contains(overlayText(a), "Nothing is done yet") })
	if !strings.Contains(overlayText(a), "2026-07-14 09.30.05.jpg") {
		t.Fatal(overlayText(a))
	}
	if _, err := os.Stat(filepath.Join(dir, "IMG_0001.jpg")); err != nil {
		t.Fatal("the plan did something")
	}
	tapButton(t, a, "Run")
	waitFor(t, func() bool {
		_, err := os.Stat(filepath.Join(dir, "2026-07-14 09.30.05.jpg"))
		return err == nil
	})
	if _, err := os.Stat(filepath.Join(dir, "readme.txt")); err != nil {
		t.Fatal("the text file was touched")
	}
	waitFor(t, func() bool { return strings.Contains(overlayText(a), "done: 1 files") })
	uiDoWait(func() { a.closeDialogs() })

	// by itself, on the new files of a folder: each once
	watch := t.TempDir()
	put(t, filepath.Join(watch, "a.pdf"), []byte("A"))
	oldSettle := flows.Settle
	flows.Settle = 0
	defer func() { flows.Settle = oldSettle }()
	a.cfg.Flows = append(a.cfg.Flows, flows.Flow{ID: "auto", Name: "backup", Watch: watch, Auto: true,
		Steps: []flows.Step{{Kind: flows.Copy, Pattern: "copies"}}})
	a.runAutoFlows()
	a.runAutoFlows()
	es, _ := os.ReadDir(filepath.Join(watch, "copies"))
	if len(es) != 1 {
		t.Fatal("copied", len(es))
	}
	// a changed file is taken again
	time.Sleep(10 * time.Millisecond)
	put(t, filepath.Join(watch, "a.pdf"), []byte("A2"))
	a.runAutoFlows()
	es, _ = os.ReadDir(filepath.Join(watch, "copies"))
	if len(es) != 2 {
		t.Fatal("changed file not taken again", len(es))
	}
}

func (a *App) closeDialogs() {
	ov := a.win.Canvas().Overlays()
	for i := 0; i < 10 && ov.Top() != nil; i++ {
		top := ov.Top()
		top.Hide()
		ov.Remove(top)
	}
}

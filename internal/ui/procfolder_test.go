package ui

import (
	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/driver/desktop"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"

	"twinfm/internal/vfs"
)

// Ctrl+O shows a process's /proc folder read-only; its open files lead
// to the file itself (Ctrl+Shift+J); F3 lists them.
func TestProcFolder(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("/proc is Linux's")
	}
	dir := t.TempDir()
	held := filepath.Join(dir, "held.txt")
	os.WriteFile(held, []byte("held"), 0o644)
	h, _ := os.Open(held)
	defer h.Close()
	a := duApp(t, t.TempDir())
	var v *procView
	uiDoWait(func() { v = a.openProcesses() })
	me := int32(os.Getpid())
	waitFor(t, func() bool {
		ok := false
		uiDoWait(func() {
			for i, p := range v.items {
				if p.PID == me {
					v.cur, ok = i, true
				}
			}
		})
		return ok
	})
	var text string
	uiDoWait(func() { p, _ := v.current(); text = v.describe(p) })
	if !strings.Contains(text, held) {
		t.Errorf("the open file is not in the details:\n%s", text)
	}
	uiDoWait(func() {
		v.frame.TypedShortcut(&desktop.CustomShortcut{KeyName: fyne.KeyO, Modifier: fyne.KeyModifierControl})
	})
	pn := v.frame.panel.other()
	procDir := vfs.ProcDir(int(me))
	waitFor(t, func() bool {
		ok := false
		uiDoWait(func() { ok = pn.tab().fs.Scheme() == "proc" && pn.tab().path == procDir && len(pn.tab().items) > 5 })
		return ok
	})
	uiDoWait(func() {
		if a.win.Canvas().Focused() != pn.list {
			t.Errorf("the folder has no focus: %T", a.win.Canvas().Focused())
		}
		// the list's refresh choosing a row keeps the keys in the folder
		v.list.UnselectAll()
		v.list.Select(len(v.items) / 2)
		if a.win.Canvas().Focused() != pn.list {
			t.Errorf("a refresh took the focus: %T", a.win.Canvas().Focused())
		}
	})
	uiDoWait(func() { pn.navigate(pn.tab().fs, procDir+"/fd", nil, "") })
	fd := strconv.Itoa(int(h.Fd()))
	waitFor(t, func() bool {
		ok := false
		uiDoWait(func() {
			for _, e := range pn.tab().items {
				ok = ok || e.Name == fd
			}
		})
		return ok
	})
	cursorOn(t, pn, fd)
	uiDoWait(func() { a.setActive(pn); a.goToLinkTarget() })
	waitFor(t, func() bool {
		ok := false
		uiDoWait(func() {
			e, has := pn.tab().current()
			ok = pn.tab().fs.Scheme() == "local" && pn.tab().path == vfs.FromOS(dir) && has && e.Name == "held.txt"
		})
		return ok
	})
	if _, err := vfs.NewProcFS(int(me), "x").Create(procDir + "/oom_score_adj"); err == nil {
		t.Error("a /proc file could be written")
	}
}

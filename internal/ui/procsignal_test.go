package ui

import (
	"os"
	"os/exec"
	"runtime"
	"strconv"
	"strings"
	"testing"

	"twinfm/internal/procs"
)

// Ctrl+K: 2 pauses the process, 3 resumes it, 4 lowers its priority.
func TestSignalMenu(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("signals and /proc are Linux's here")
	}
	cmd := exec.Command("sleep", "60")
	if err := cmd.Start(); err != nil {
		t.Skip(err)
	}
	defer func() { cmd.Process.Kill(); cmd.Wait() }()
	pid := int32(cmd.Process.Pid)
	state := func() string {
		b, _ := os.ReadFile("/proc/" + strconv.Itoa(int(pid)) + "/stat")
		f := strings.Fields(string(b[strings.LastIndexByte(string(b), ')')+1:]))
		if len(f) == 0 {
			return ""
		}
		return f[0]
	}
	a := duApp(t, t.TempDir())
	var v *procView
	uiDoWait(func() { v = a.openProcesses() })
	waitFor(t, func() bool {
		ok := false
		uiDoWait(func() {
			for i, p := range v.items {
				if p.PID == pid {
					v.cur, ok = i, true
				}
			}
		})
		return ok
	})
	press := func(r rune) {
		uiDoWait(func() {
			d := v.signalMenu()
			if d == nil {
				t.Fatal("no menu")
			}
			a.win.Canvas().Focused().(interface{ TypedRune(rune) }).TypedRune(r)
		})
	}
	press('2')
	waitFor(t, func() bool { return state() == "T" })
	press('3')
	waitFor(t, func() bool { return state() == "S" || state() == "R" })
	before, _ := procs.Nice(pid)
	press('4')
	waitFor(t, func() bool { n, _ := procs.Nice(pid); return n == min(19, before+5) })
	uiDoWait(func() {
		if n := len(a.win.Canvas().Overlays().List()); n != 0 {
			t.Errorf("%d dialogs left open", n)
		}
	})
}

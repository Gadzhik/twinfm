package ui

import (
	"net"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/theme"

	"twinfm/internal/vfs"
)

func TestDefaultKeysUnique(t *testing.T) {
	seen := map[string]string{}
	for _, act := range defaultActions() {
		for _, k := range act.Defaults {
			if other, ok := seen[k]; ok {
				t.Errorf("%s is the key of both %s and %s", k, other, act.ID)
			}
			seen[k] = act.ID
		}
	}
}

func TestProcesses(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	port := strconv.Itoa(ln.Addr().(*net.TCPAddr).Port)
	a := duApp(t, t.TempDir())
	var v *procView
	uiDoWait(func() { v = a.openProcesses() })
	me := int32(os.Getpid())
	waitFor(t, func() bool {
		var n int
		uiDoWait(func() { n = len(v.all) })
		return n > 1
	})
	// the PID as the filter finds this test
	uiDoWait(func() {
		for _, r := range strconv.Itoa(int(me)) {
			v.frame.onRune(r)
		}
	})
	var got []int32
	uiDoWait(func() {
		for _, p := range v.items {
			got = append(got, p.PID)
		}
	})
	// a short PID can also be part of other processes' numbers or names
	found := false
	for _, pid := range got {
		found = found || pid == me
	}
	if !found || len(got) > 20 {
		t.Fatalf("filter by PID %d: %v", me, got)
	}
	var text string
	uiDoWait(func() {
		for i, p := range v.items {
			if p.PID == me {
				v.cur = i
			}
		}
		p, _ := v.current()
		text = v.describe(p)
	})
	if !strings.Contains(text, "PID "+strconv.Itoa(int(me))) || !strings.Contains(text, "Parents:") {
		t.Errorf("details:\n%s", text)
	}
	if !strings.Contains(text, "tcp "+port) && runtime.GOOS == "linux" { // Linux reads its own sockets
		t.Errorf("own port %s not in details:\n%s", port, text)
	}
	// Enter: the program's folder in the panel it was opened from; a view
	// covering that panel is closed, else the folder opened unseen behind it
	var cover *docFrame
	uiDoWait(func() { cover = newDocFrame(a); a.panels[0].openDoc(cover) })
	uiDoWait(func() { v.key(&fyne.KeyEvent{Name: fyne.KeyReturn}) })
	uiDoWait(func() {
		if !cover.closed || a.panels[0].doc != nil {
			t.Error("the program's folder opened behind a view")
		}
	})
	exe, _ := os.Executable()
	exe, _ = filepath.EvalSymlinks(exe)
	var path string
	uiDoWait(func() { path = a.panels[0].tab().path })
	if want := vfs.FromOS(filepath.Dir(exe)); path != want { // panels keep slash paths
		t.Errorf("panel at %s, want %s", path, want)
	}
	// Esc clears the filter, then closes
	uiDoWait(func() { v.key(&fyne.KeyEvent{Name: fyne.KeyEscape}) })
	if v.filter != "" || v.frame.closed {
		t.Fatal("Esc with a filter")
	}
	uiDoWait(func() { v.setSort(4) })
	uiDoWait(func() {
		for i := 1; i < len(v.items); i++ {
			if v.items[i-1].RSS < v.items[i].RSS {
				t.Fatalf("not by memory at %d", i)
			}
		}
		v.key(&fyne.KeyEvent{Name: fyne.KeyEscape})
	})
	if v.ctx.Err() == nil {
		t.Error("still sampling after close")
	}
}

// In a narrow panel the PID, CPU and memory columns still fit their text,
// and the columns together fill the width exactly.
func TestProcColumnWidths(t *testing.T) {
	duApp(t, t.TempDir()) // a theme for MeasureText
	l := colsLayout{procCols, procColMin}
	for _, total := range []float32{450, 700, 1600} {
		ws := l.widths(total)
		sum := float32(0)
		for _, w := range ws {
			sum += w
		}
		if sum < total-0.5 || sum > total+0.5 {
			t.Errorf("%v: widths add up to %v", total, sum)
		}
		for i, m := range procColMin {
			if m == "" {
				continue
			}
			need := fyne.MeasureText(m, theme.TextSize(), fyne.TextStyle{Monospace: true}).Width
			if ws[i] < need {
				t.Errorf("%v: column %d is %v wide, %q needs %v", total, i, ws[i], m, need)
			}
		}
	}
}

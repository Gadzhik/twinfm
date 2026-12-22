package ui

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"fyne.io/fyne/v2/widget"
)

func TestProgCapView(t *testing.T) {
	gcc, err := exec.LookPath("gcc")
	if err != nil {
		t.Skip("no gcc")
	}
	dir := t.TempDir()
	src := filepath.Join(t.TempDir(), "m.c")
	os.WriteFile(src, []byte("#include <sys/ptrace.h>\n#include <unistd.h>\nint main(int c, char **v) { if (c > 5) { ptrace(PTRACE_ATTACH, 1, 0, 0); execve(v[0], v, 0); } return 0; }\n"), 0o644)
	os.MkdirAll(filepath.Join(dir, "bin"), 0o755)
	if b, err := exec.Command(gcc, "-o", filepath.Join(dir, "bin", "tool"), src).CombinedOutput(); err != nil {
		t.Skipf("%v %s", err, b)
	}
	put(t, filepath.Join(dir, "bin", "notes.txt"), []byte("plain"))
	app := duApp(t, dir)
	cursorOn(t, app.panels[0], "bin")
	uiDoWait(func() { app.runAction("progcap") })
	waitFor(t, func() bool { return strings.Contains(docText(app), "Programs read") })
	if txt := docText(app); !strings.Contains(txt, "Programs read: 1. Can do dangerous things: 0. Have abilities to look at: 1.") {
		t.Error(txt)
	}
	var rows []string
	uiDoWait(func() {
		l := app.panels[1].doc.owner.(*docList)
		for i := 0; i < l.Length(); i++ {
			o := l.CreateItem()
			l.UpdateItem(i, o)
			rows = append(rows, o.(*widget.Label).Text)
		}
	})
	all := strings.Join(rows, "\n")
	for _, w := range []string{"!  tool — Linux program (ELF)", "!  reads or changes the memory of other programs", "i  starts other programs"} {
		if !strings.Contains(all, w) {
			t.Errorf("no %q in\n%s", w, all)
		}
	}
	if strings.Contains(all, "notes.txt") {
		t.Error(all)
	}
}

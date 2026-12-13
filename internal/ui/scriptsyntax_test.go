package ui

import (
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"fyne.io/fyne/v2/widget"

	"twinfm/internal/vfs"
)

// A script that does not parse is said so; Run then asks a second press.
func TestScriptSyntax(t *testing.T) {
	if _, err := exec.LookPath("bash"); err != nil {
		t.Skip("no bash")
	}
	bad := "#!/bin/bash\necho \"start\")\nfind . -type f\n"
	if e := scriptSyntaxError(".sh", bad); !strings.HasPrefix(e, "line 2:") {
		t.Errorf("the bad script: %q", e)
	}
	if e := scriptSyntaxError(".sh", "#!/bin/bash\nfor f in *; do echo \"$f\"; done\n"); e != "" {
		t.Errorf("a good script: %s", e)
	}
	if _, err := exec.LookPath("python3"); err == nil {
		if e := scriptSyntaxError(".py", "def f(:\n  pass\n"); e == "" {
			t.Error("bad Python parsed")
		}
		if e := scriptSyntaxError(".py", "print('ok')\n"); e != "" {
			t.Errorf("good Python: %s", e)
		}
	}
	dir := t.TempDir()
	a := duApp(t, dir)
	bash := scriptLangs[2]
	var sd *scriptDialog
	uiDoWait(func() {
		sd = a.showScript("list", bash, a.local, vfs.FromOS(dir), aiScript{FileName: "list.sh", Script: bad, Risk: "read_only"})
	})
	uiDoWait(func() { sd.body.ctrlEnter() }) // Ctrl+Enter presses the run button
	uiDoWait(func() {
		if sd.run.Text != tr("Run anyway") || sd.run.Importance != widget.DangerImportance {
			t.Errorf("run button %q", sd.run.Text)
		}
	})
	if _, err := os.Stat(filepath.Join(dir, "list.sh")); err == nil {
		t.Error("saved and run on the first press")
	}
	uiDoWait(func() { dismissTop(a.win) })
}

// A language named in the task is chosen.
func TestLangInTask(t *testing.T) {
	for task, want := range map[string]string{
		"посчитать строки, на питоне":          "Python",
		"Write it in Python 3":                 "Python",
		"a PowerShell script to list services": "PowerShell",
		"bash: rename all files":               "Bash",
		"сделай батник для очистки":            "cmd (batch)",
		"count the lines in every text file":   "",
	} {
		i, ok := langInTask(task)
		got := ""
		if ok {
			got = scriptLangs[i].Name
		}
		if got != want {
			t.Errorf("%q: %q", task, got)
		}
	}
}

// runnerFS is a local folder that says it runs commands, like SFTP.
type runnerFS struct{ vfs.FS }

func (runnerFS) Run(context.Context, string, string, io.Writer) (func() error, error) {
	return nil, errors.New("must not run")
}
func (runnerFS) Where() string { return "tester@server" }

// A script for a server is checked here too: the first press shows the
// error instead of running it there.
func TestScriptSyntaxRemote(t *testing.T) {
	if _, err := exec.LookPath("bash"); err != nil {
		t.Skip("no bash")
	}
	dir := t.TempDir()
	a := duApp(t, dir)
	var sd *scriptDialog
	uiDoWait(func() {
		sd = a.showScript("count", scriptLangs[2], runnerFS{a.local}, vfs.FromOS(dir), aiScript{FileName: "count.sh", Script: "#!/bin/bash\nP=\"*.*\")\n", Risk: "read_only"})
	})
	uiDoWait(func() { sd.body.ctrlEnter() })
	uiDoWait(func() {
		if sd.run.Text != tr("Run anyway") {
			t.Errorf("run button %q", sd.run.Text)
		}
	})
	if _, err := os.Stat(filepath.Join(dir, "count.sh")); err == nil {
		t.Error("saved and run on the first press")
	}
}

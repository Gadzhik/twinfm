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
	"time"
	"twinfm/internal/platform"

	"fyne.io/fyne/v2/widget"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/driver/desktop"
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
		sd = a.showScript("list", bash, a.local, vfs.FromOS(dir), aiScript{FileName: "list.sh", Script: bad, Risk: "read_only"}, nil)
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
		sd = a.showScript("count", scriptLangs[2], runnerFS{a.local}, vfs.FromOS(dir), aiScript{FileName: "count.sh", Script: "#!/bin/bash\nP=\"*.*\")\n", Risk: "read_only"}, nil)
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

// "Ask to fix": a syntax error goes to the model as it is, otherwise the
// user says what is wrong; the fixed script replaces the old one and the
// run button is itself again.
func TestScriptFix(t *testing.T) {
	if _, err := exec.LookPath("bash"); err != nil {
		t.Skip("no bash")
	}
	dir := t.TempDir()
	a := duApp(t, dir)
	var problems []string
	fixed := "#!/bin/bash\nwc -lw a.txt\n"
	fix := func(script, problem string, then func(aiScript)) {
		problems = append(problems, problem)
		then(aiScript{Script: fixed, Explanation: "counts", Risk: "read_only", Note: "removed the stray )"})
	}
	var sd *scriptDialog
	uiDoWait(func() {
		sd = a.showScript("count", scriptLangs[2], a.local, vfs.FromOS(dir), aiScript{FileName: "count.sh", Script: "#!/bin/bash\nP=\"*.*\")\n", Risk: "read_only"}, fix)
	})
	uiDoWait(func() { sd.body.ctrlEnter() }) // first press: the error, "Run anyway"
	uiDoWait(func() {
		if sd.fix.Hidden {
			t.Fatal("no fix button")
		}
		sd.fix.OnTapped()
	})
	if len(problems) != 1 || !strings.Contains(problems[0], "bash -n") || !strings.Contains(problems[0], "syntax error") {
		t.Fatalf("problem sent: %q", problems)
	}
	uiDoWait(func() {
		if sd.body.Text != fixed || sd.run.Text == tr("Run anyway") || sd.note.Hidden {
			t.Errorf("after the fix: body %q, run %q, note hidden %v", sd.body.Text, sd.run.Text, sd.note.Hidden)
		}
	})
	time.Sleep(300 * time.Millisecond) // the new script's check
	uiDoWait(func() {
		if sd.syntax.Visible() {
			t.Errorf("the old error is still shown: %s", sd.syntax.Text)
		}
	})
	// no syntax error: the user says what is wrong
	sd.askWhatsWrong = func(send func(string)) { send("the table shows \\t") }
	uiDoWait(func() {
		sd.body.TypedShortcut(&desktop.CustomShortcut{KeyName: fyne.KeyR, Modifier: fyne.KeyModifierControl})
	})
	if len(problems) != 2 || problems[1] != `the table shows \t` {
		t.Errorf("problem sent: %q", problems)
	}
	// without a model to ask (or no script) there is no button
	uiDoWait(func() {
		sd2 := a.showScript("count", scriptLangs[2], a.local, vfs.FromOS(dir), aiScript{FileName: "c.sh", Script: "echo"}, nil)
		if sd2.fix.Visible() {
			t.Error("a fix button without a fixer")
		}
		sd2.d.Hide()
	})
	if m := scriptFixRequest("Task: count", "echo $x", "bash -n says: oops", "count"); !strings.Contains(m, "echo $x") || !strings.Contains(m, "oops") || !strings.Contains(m, "Task: count") {
		t.Errorf("request:\n%s", m)
	}
}

// The organize request says when there is no trash: on a server (or a
// system drive) the model is told to move into a folder instead.
func TestOrgNoTrashNote(t *testing.T) {
	dir := t.TempDir()
	a := duApp(t, dir)
	if n := orgNoTrashNote(runnerFS{a.local}, dir); !strings.Contains(n, "no trash") {
		t.Errorf("server: %q", n)
	}
	home, _ := os.UserHomeDir()
	// a home folder has a trash, unless this machine keeps none there
	// (a Windows drive with its Recycle Bin turned off)
	if _, no := platform.NoTrash(home); no {
		t.Logf("no trash in %s on this machine", home)
	} else if n := orgNoTrashNote(a.local, home); n != "" {
		t.Errorf("home folder: %q", n)
	}
}

// What a missing checker prints is not a syntax error of the script.
func TestSyntaxLineOnly(t *testing.T) {
	for msg, want := range map[string]bool{
		"line 3: syntax error: unexpected end of file":                                    true,
		"line 2: Unexpected token '}' in expression or statement.":                        true,
		"Python was not found; run without arguments to install from the Microsoft Store": false,
		"Windows Subsystem for Linux has no installed distributions.":                     false,
		"exit status 1": false,
	} {
		if got := syntaxLine.MatchString(msg); got != want {
			t.Errorf("%q: %v", msg, got)
		}
	}
}

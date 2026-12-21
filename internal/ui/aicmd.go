package ui

import (
	"context"
	"fmt"
	"runtime"
	"strings"
	"twinfm/internal/vfs"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/dialog"
	"fyne.io/fyne/v2/layout"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"

	"twinfm/internal/ai"
)

// aiCommand is Claude's proposal for a task described in plain words.
type aiCommand struct {
	Command     string `json:"command"`
	Explanation string `json:"explanation"`
	Risk        string `json:"risk"` // read_only, changes, dangerous
	Note        string `json:"note"`
}

var aiCommandSchema = map[string]any{
	"type": "object",
	"properties": map[string]any{
		"command":     map[string]any{"type": "string", "description": "The command line to run, or empty when the task cannot be done with one command line"},
		"explanation": map[string]any{"type": "string", "description": "What the command does, step by step, in the user's language; short"},
		"risk":        map[string]any{"type": "string", "enum": []string{"read_only", "changes", "dangerous"}},
		"note":        map[string]any{"type": "string", "description": "Anything to check before running it, or why there is no command; empty if nothing"},
	},
	"required":             []string{"command", "explanation", "risk", "note"},
	"additionalProperties": false,
}

const aiCommandPrompt = `You turn a task described in plain words into one command line for the user's shell, run in the folder the user is in.

Write the command for the operating system and shell given, using tools that come with them or that are very common there; prefer one clear command over a clever one. Quote file names safely. Use the selected names only when the task is about them.
Never make the command delete, overwrite or change more than the task asks for. When the task would destroy data (deleting, overwriting, formatting, killing processes, changing permissions recursively), still give the command if it is what was asked, and mark it dangerous.
risk: read_only when the command only reads or lists; changes when it creates, moves or changes files or settings in an ordinary way; dangerous when its effect is hard to undo or reaches beyond the folder.
If the task is unclear or cannot be done with one command line, leave command empty and say why in note.
Write the explanation and the note in the language of the task.`

// aiCommandLine asks Claude for a command doing task and shows it; it is
// never run without the user pressing Run.
func (a *App) aiCommandLine(task string) {
	p := a.activePanel()
	remote, isRemote := p.tab().fs.(vfs.Runner)
	dir, ok := p.currentDirLocal()
	if isRemote {
		dir = p.tab().path
	} else if !ok {
		a.info(tr("Command line"), tr("Commands run only in local folders and on servers connected over SFTP."))
		return
	}
	shell := a.term.shellSel.Selected
	var names []string
	for _, it := range p.selectedItems() {
		names = append(names, it.Entry.Name)
		if len(names) == 50 {
			break
		}
	}
	var sb strings.Builder
	if isRemote {
		fmt.Fprintf(&sb, "Where: a server reached over SSH (most likely Linux); the command runs there through the login shell, without a terminal for input\nCurrent folder on the server: %s\n", dir)
	} else {
		fmt.Fprintf(&sb, "Operating system: %s\nShell: %s\nCurrent folder: %s\n", runtime.GOOS, shell, dir)
	}
	if len(names) > 0 {
		sb.WriteString("Selected (or under the cursor): " + strings.Join(names, ", ") + "\n")
	}
	sb.WriteString("\nTask: " + task)
	req := sb.String()
	a.withAI(tr("your task, the folder's path and the selected names"), len(req), func(c *ai.Client) {
		a.runQuick(trAI("Claude is thinking…"), func() (func(), error) {
			var out aiCommand
			if err := c.AskJSON(context.Background(), a.knowledgeSystem(context.Background(), "command", aiCommandPrompt, req), []ai.Turn{{User: true, Text: req}}, "medium", aiCommandSchema, &out); err != nil {
				return func() { a.aiError(err) }, nil
			}
			if isRemote {
				return func() {
					a.showAICommand(task, out, func(s string) { a.showRemoteLog(remote, dir, s, p.reload) })
				}, nil
			}
			return func() { a.showAICommand(task, out, nil) }, nil
		})
	}, func() { a.cmdLine.SetText("? " + task) })
}

// aiCmdDialog is the dialog of a proposed command (its parts, for tests).
type aiCmdDialog struct {
	d        *dialog.CustomDialog
	cmd      *dlgEntry
	run, put *widget.Button
}

// showAICommand shows the proposed command: edit it, then run it in the
// terminal or put it into the command line.
// runRemote, when set, runs the command on a server instead of the terminal.
func (a *App) showAICommand(task string, c aiCommand, runRemote func(string)) *aiCmdDialog {
	taskL := widget.NewLabel(task)
	taskL.TextStyle.Italic = true
	taskL.Wrapping = fyne.TextWrapWord
	cmd := newDlgEntry()
	cmd.MultiLine = true
	cmd.Wrapping = fyne.TextWrapWord
	cmd.TextStyle.Monospace = true
	cmd.SetText(c.Command)
	cmd.SetMinRowsVisible(2)
	expl := widget.NewLabel(c.Explanation)
	expl.Wrapping = fyne.TextWrapWord
	risk := widget.NewLabel("")
	risk.Wrapping = fyne.TextWrapWord
	switch c.Risk {
	case "read_only":
		risk.SetText(tr("Only reads: changes nothing."))
		risk.Importance = widget.SuccessImportance
	case "dangerous":
		risk.SetText(tr("Dangerous: what it does is hard or impossible to undo. Read it before running."))
		risk.Importance = widget.DangerImportance
	default:
		risk.SetText(tr("Changes files or settings."))
		risk.Importance = widget.WarningImportance
	}
	note := widget.NewLabel(c.Note)
	note.Wrapping = fyne.TextWrapWord
	if c.Note == "" {
		note.Hide()
	}
	var d *dialog.CustomDialog
	runLabel := tr("Run in the terminal")
	if runRemote != nil {
		runLabel = tr("Run on the server")
	}
	run := widget.NewButtonWithIcon(runLabel, theme.MediaPlayIcon(), func() {
		s := strings.TrimSpace(cmd.Text)
		if s == "" {
			return
		}
		d.Hide()
		if runRemote != nil {
			runRemote(s)
			return
		}
		a.term.runCommand(s)
	})
	run.Importance = widget.HighImportance
	if c.Risk == "dangerous" {
		run.Importance = widget.DangerImportance
	}
	put := widget.NewButtonWithIcon(tr("To the command line"), theme.ContentPasteIcon(), func() {
		d.Hide()
		a.cmdLine.SetText(strings.TrimSpace(cmd.Text))
		a.win.Canvas().Focus(a.cmdLine)
		a.cmdLine.CursorColumn = len([]rune(a.cmdLine.Text))
		a.cmdLine.Refresh()
	})
	copyB := widget.NewButtonWithIcon(tr("Copy"), theme.ContentCopyIcon(), func() {
		a.win.Clipboard().SetContent(strings.TrimSpace(cmd.Text))
	})
	cancel := widget.NewButton(tr("Cancel"), func() { d.Hide() })
	if c.Command == "" {
		run.Disable()
		put.Disable()
		copyB.Disable()
		if c.Note == "" {
			note.SetText(trAI("Claude did not find a command for this."))
			note.Show()
		}
	}
	hint := widget.NewLabel(fmt.Sprintf(tr("Nothing runs until you press “%s”.   Ctrl+Enter: run   Esc: cancel"), runLabel))
	hint.Wrapping = fyne.TextWrapWord
	content := container.NewVBox(taskL, cmd, expl, risk, note, hint,
		container.NewHBox(layout.NewSpacer(), cancel, copyB, put, run))
	cmd.onEsc = func() { d.Hide() }
	cmd.ctrlEnter = run.OnTapped
	if c.Risk == "dangerous" {
		cmd.ctrlEnter = nil // only the button, on purpose
		hint.SetText(fmt.Sprintf(tr("Nothing runs until you press “%s”.   Esc: cancel"), runLabel))
	}
	d = dialog.NewCustomWithoutButtons(trAI("Command from Claude"), content, a.win)
	d.SetOnClosed(a.focusActive)
	d.Resize(fyne.NewSize(680, 0))
	showDialog(a.win, d)
	a.win.Canvas().Focus(cmd)
	return &aiCmdDialog{d: d, cmd: cmd, run: run, put: put}
}

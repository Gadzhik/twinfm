package ui

import (
	"context"
	"os/exec"
	"path/filepath"
	"strings"

	"fyne.io/fyne/v2/theme"

	"twinfm/internal/platform"
	"twinfm/internal/tasks"
)

// Project tasks: the palette with "!" lists what the project in the
// active folder can run (make, npm scripts, go, cargo, just, Taskfile,
// docker compose). Enter runs it with its output in the other panel,
// Ctrl+Enter in the terminal.

func (a *App) showTasks() { a.openPalette("!") }

// taskItems lists the tasks for the palette, the last run first.
func (a *App) taskItems(q string) []palItem {
	dir, ok := a.activePanel().currentDirLocal()
	if !ok {
		return []palItem{{icon: theme.InfoIcon(), title: tr("Project tasks are found in local folders")}}
	}
	if a.pal == nil || a.pal.tasksDir != dir {
		ts := tasks.Discover(dir)
		if a.pal != nil {
			a.pal.tasks, a.pal.tasksDir = ts, dir
		}
		return a.taskList(ts, dir, q)
	}
	return a.taskList(a.pal.tasks, dir, q)
}

func (a *App) taskList(ts []tasks.Task, dir, q string) []palItem {
	if len(ts) == 0 {
		return []palItem{{icon: theme.InfoIcon(), title: tr("No project tasks here"),
			detail: tr("Makefile, package.json, go.mod, Cargo.toml, justfile, Taskfile or compose.yaml in this folder or above")}}
	}
	var items []palItem
	for i, t := range ts {
		t := t
		label := t.Source + ": " + t.Name
		s := fuzzyScore(q, label+" "+t.Desc)
		if s < 0 {
			continue
		}
		s = s*1000 - i // ties: the nearest folder first
		if a.lastTask != nil && a.lastTask.Source == t.Source && a.lastTask.Name == t.Name && a.lastTask.Dir == t.Dir {
			s += 1 << 24
		}
		detail := t.Command
		if t.Desc != "" && t.Desc != t.Name && !strings.Contains(t.Command, t.Desc) {
			detail = t.Desc + "   · " + t.Command
		}
		if t.Dir != dir {
			detail += "   (" + filepath.Base(t.Dir) + ")"
		}
		items = append(items, palItem{icon: theme.MediaPlayIcon(), title: label, detail: detail, score: s,
			run: func(terminal bool) { a.runTask(t, terminal) }})
	}
	return sortItems(items)
}

// runInTerminal runs a command in the terminal, in the local folder dir
// (an OS path), whichever shell the terminal has.
func (a *App) runInTerminal(dir, command string) {
	sh := platform.FindShell(a.term.shellSel.Selected)
	if s := a.term.current(); s != nil {
		sh = s.shell
	}
	sep := "; "
	if sh.Kind() == "cmd" {
		sep = " & "
	}
	a.term.runCommand(strings.TrimSpace(sh.CdCommand(dir)) + sep + command)
}

// runTask runs a task: in the terminal, or with its output followed in
// the other panel (closing it stops the task and what it started).
func (a *App) runTask(t tasks.Task, terminal bool) *logView {
	a.lastTask = &t
	if terminal {
		a.runInTerminal(t.Dir, t.Command)
		return nil
	}
	return a.showCommandLog(t.Command+"   ("+t.Dir+")", t.Source+" "+t.Name,
		func(ctx context.Context) *exec.Cmd { return platform.ShellCommand(ctx, t.Dir, t.Command) })
}

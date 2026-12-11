package ui

import (
	"context"
	"os/exec"
	"strings"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/dialog"
	"fyne.io/fyne/v2/widget"

	"twinfm/internal/services"
	"twinfm/internal/vfs"
)

// journalSince are the choices of "Start from": --since and the lines.
var journalSince = []struct {
	since string
	boot  bool
	lines int
}{{"", false, 500}, {"1 hour ago", false, 5000}, {"today", false, 5000}, {"", true, 5000}}

// showJournal asks what to follow of the system journal and follows it,
// on the server when the panel is one connected over SFTP.
func (a *App) showJournal() {
	p := a.activePanel()
	remote, isRemote := p.tab().fs.(vfs.Runner)
	mgr, ok := services.Find(false)
	if (!ok || mgr.Windows()) && !isRemote { // Windows: the event log of a service is in the Services view
		a.info(tr("System journal"), tr("journalctl was not found: the journal is shown for Linux with systemd."))
		return
	}
	unit := newDlgEntry()
	unit.SetPlaceHolder(tr("every unit, or a name such as nginx"))
	prio := widget.NewSelect([]string{tr("All lines"), tr("Warnings and errors"), tr("Errors only")}, nil)
	prio.SetSelectedIndex(0)
	since := widget.NewSelect([]string{tr("The last 500 lines"), tr("The last hour"), tr("Today"), tr("This boot")}, nil)
	since.SetSelectedIndex(0)
	kernel := widget.NewCheck(tr("Kernel messages only"), nil)
	user := widget.NewCheck(tr("My session's journal (--user)"), nil)
	items := []*widget.FormItem{
		widget.NewFormItem(tr("Unit"), unit),
		widget.NewFormItem(tr("Level"), prio),
		widget.NewFormItem(tr("Start from"), since),
		widget.NewFormItem("", kernel),
		widget.NewFormItem("", user),
	}
	title := tr("System journal")
	if isRemote {
		title += " — " + remote.Where()
	}
	var d *dialog.ConfirmDialog
	d = dialog.NewCustomConfirm(title, tr("Follow"), tr("Cancel"), widget.NewForm(items...), func(ok bool) {
		if !ok {
			a.focusActive()
			return
		}
		s := journalSince[max(0, since.SelectedIndex())]
		q := services.JournalQuery{Unit: strings.TrimSpace(unit.Text), Priority: []string{"", "warning", "err"}[max(0, prio.SelectedIndex())],
			Since: s.since, Boot: s.boot, Lines: s.lines, Kernel: kernel.Checked}
		m := mgr
		m.User = user.Checked
		a.followJournal(m, q, remote)
	}, a.win)
	d.Resize(fyne.NewSize(520, 0))
	unit.onEnter, unit.onEsc = d.Confirm, d.Dismiss
	showDialog(a.win, d)
	a.win.Canvas().Focus(unit)
}

// followJournal opens the journal lines of q in the log view: here, or
// on the server r when it is not nil.
func (a *App) followJournal(m services.Manager, q services.JournalQuery, r vfs.Runner) *logView {
	what := "journalctl"
	if q.Unit != "" {
		what += " -u " + q.Unit
	}
	args := m.JournalArgs(q, true)
	if r != nil {
		quoted := make([]string, len(args))
		for i, s := range args {
			quoted[i] = vfs.ShQuote(s)
		}
		return a.showRemoteLog(r, "/", "journalctl "+strings.Join(quoted, " "), nil)
	}
	return a.showCommandLog(what, what, func(ctx context.Context) *exec.Cmd {
		return m.FollowSystemJournal(ctx, q)
	})
}

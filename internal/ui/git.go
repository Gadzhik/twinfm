package ui

import (
	"context"
	"errors"
	"fmt"
	"image/color"
	"os"
	"strings"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/dialog"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"

	"twinfm/internal/ai"
	"twinfm/internal/gitstat"
	"twinfm/internal/vfs"
)

// Git in the panels: in a local folder inside a git work tree the file
// names are coloured by their state, the status line shows the branch, and
// the Git menu stages, commits, discards and compares with HEAD.

var (
	colGitModified  = color.NRGBA{R: 0xe2, G: 0xc0, B: 0x4d, A: 0xff}
	colGitStaged    = color.NRGBA{R: 0x4d, G: 0xa3, B: 0xff, A: 0xff}
	colGitUntracked = color.NRGBA{R: 0x4c, G: 0xd1, B: 0x6a, A: 0xff}
	colGitConflict  = color.NRGBA{R: 0xf1, G: 0x4c, B: 0x4c, A: 0xff}
)

// The same states on a light background: the colours above are too pale
// there (yellow on white is hard to read).
var (
	colGitModifiedLight  = color.NRGBA{R: 0x8a, G: 0x63, B: 0x00, A: 0xff}
	colGitStagedLight    = color.NRGBA{R: 0x09, G: 0x5f, B: 0xc9, A: 0xff}
	colGitUntrackedLight = color.NRGBA{R: 0x1a, G: 0x7f, B: 0x37, A: 0xff}
	colGitConflictLight  = color.NRGBA{R: 0xc0, G: 0x1f, B: 0x2b, A: 0xff}
)

// lightBackground tells whether the theme in use has a light background.
func lightBackground() bool {
	r, g, b, _ := theme.Color(theme.ColorNameBackground).RGBA()
	return 0.2126*float64(r)+0.7152*float64(g)+0.0722*float64(b) > 0.5*0xffff
}

// gitColor returns the colour for a state; ok is false for clean files.
func gitColor(s gitstat.State) (color.Color, bool) {
	light := lightBackground()
	pick := func(dark, onLight color.Color) color.Color {
		if light {
			return onLight
		}
		return dark
	}
	switch s {
	case gitstat.Modified:
		return pick(colGitModified, colGitModifiedLight), true
	case gitstat.Staged:
		return pick(colGitStaged, colGitStagedLight), true
	case gitstat.Untracked:
		return pick(colGitUntracked, colGitUntrackedLight), true
	case gitstat.Conflict:
		return pick(colGitConflict, colGitConflictLight), true
	case gitstat.Ignored:
		return theme.Color(theme.ColorNameDisabled), true
	}
	return nil, false
}

// loadGit reads the git state of t's folder in the background.
func (p *Panel) loadGit(t *Tab) {
	t.gitGen++
	gen := t.gitGen
	lp, ok := t.fs.(*vfs.Local)
	if !ok || p.app.cfg.HideGit || !gitstat.Available() {
		t.git, t.gitSt = nil, nil
		return
	}
	dir := lp.LocalPath(t.path)
	go func() {
		st, err := gitstat.Read(context.Background(), dir)
		uiDo(func() {
			if gen != t.gitGen {
				return
			}
			t.gitSt = nil
			t.git = nil
			if err == nil && st != nil {
				t.gitSt = st
				t.git = st.For(dir)
			}
			if p.tab() == t {
				p.list.refreshAll()
				p.updateStatus()
			}
		})
	}()
}

// gitStatusText is the branch part of the status line.
func gitStatusText(st *gitstat.Status) string {
	if st == nil {
		return ""
	}
	b := st.Branch
	if b == "" {
		b = "(" + st.Head + ")"
	}
	s := "⎇ " + b
	if st.Ahead > 0 {
		s += fmt.Sprintf(tr(" ↑%d"), st.Ahead)
	}
	if st.Behind > 0 {
		s += fmt.Sprintf(tr(" ↓%d"), st.Behind)
	}
	if st.Changed > 0 {
		s += fmt.Sprintf(tr(" ●%d"), st.Changed)
	}
	return s + "   "
}

func (a *App) toggleGit() {
	a.cfg.HideGit = !a.cfg.HideGit
	for _, p := range a.panels {
		for _, t := range p.tabs {
			p.loadGit(t)
		}
		p.list.refreshAll()
		p.updateStatus()
	}
	if a.cfg.HideGit {
		a.setStatusNote(tr("Git status hidden"))
	} else {
		a.setStatusNote(tr("Git status shown"))
	}
}

// gitTargets returns the repository and the files the git commands act on:
// the selection, or the item under the cursor.
func (a *App) gitTargets() (*gitstat.Status, []string, error) {
	p := a.activePanel()
	t := p.tab()
	lp, ok := t.fs.(*vfs.Local)
	if !ok {
		return nil, nil, errors.New(tr("git works in local folders"))
	}
	if !gitstat.Available() {
		return nil, nil, gitstat.ErrNoGit
	}
	st, err := gitstat.Read(context.Background(), lp.LocalPath(t.path))
	if err != nil {
		return nil, nil, err
	}
	if st == nil {
		return nil, nil, fmt.Errorf(tr("%s is not in a git repository"), t.Display())
	}
	var paths []string
	for _, it := range p.selectedItems() {
		if it.Entry.Name != ".." {
			paths = append(paths, lp.LocalPath(it.Path))
		}
	}
	return st, paths, nil
}

// gitRun runs a git command off the UI thread, then refreshes the panels.
func (a *App) gitRun(msg string, fn func(ctx context.Context) (string, error)) {
	a.runQuick(msg, func() (func(), error) {
		note, err := fn(context.Background())
		if err != nil {
			return nil, err
		}
		return func() {
			a.refreshBoth()
			if note != "" {
				a.setStatusNote(note)
			}
		}, nil
	})
}

// gitStage stages the selected files, or unstages them when all of them
// are staged already.
func (a *App) gitStage() {
	st, paths, err := a.gitTargets()
	if err != nil {
		a.showError(err)
		return
	}
	if len(paths) == 0 {
		return
	}
	t := a.activePanel().tab()
	allStaged := true
	for _, p := range paths {
		if gitstat.Lookup(t.git, vfs.Base(p)) != gitstat.Staged {
			allStaged = false
		}
	}
	if allStaged {
		a.gitRun(tr("Unstaging…"), func(ctx context.Context) (string, error) {
			return tr("Unstaged ") + plural(len(paths), "item"), gitstat.Unstage(ctx, st.Root, paths...)
		})
		return
	}
	a.gitRun(tr("Staging…"), func(ctx context.Context) (string, error) {
		return tr("Staged ") + plural(len(paths), "item"), gitstat.Stage(ctx, st.Root, paths...)
	})
}

// gitDiscard throws away the changes of the selected tracked files.
func (a *App) gitDiscard() {
	st, paths, err := a.gitTargets()
	if err != nil {
		a.showError(err)
		return
	}
	t := a.activePanel().tab()
	var tracked []string
	for _, p := range paths {
		switch gitstat.Lookup(t.git, vfs.Base(p)) {
		case gitstat.Modified, gitstat.Conflict:
			tracked = append(tracked, p)
		}
	}
	if len(tracked) == 0 {
		a.info(tr("Discard changes"), tr("Nothing to discard: put the cursor on a changed file (yellow). New files are removed with Delete; staged changes are unstaged first."))
		return
	}
	what := vfs.Base(tracked[0])
	if len(tracked) > 1 {
		what = plural(len(tracked), "item")
	}
	confirm(a.win, tr("Discard changes"), fmt.Sprintf(tr("Throw away the unstaged changes in %s? This cannot be undone."), what), tr("Discard"), func(ok bool) {
		if !ok {
			return
		}
		a.gitRun(tr("Discarding…"), func(ctx context.Context) (string, error) {
			return tr("Changes discarded"), gitstat.Discard(ctx, st.Root, tracked...)
		})
	})
}

// gitCommit asks for a message and commits what is staged; with nothing
// staged it offers to commit every change.
func (a *App) gitCommit() {
	st, _, err := a.gitTargets()
	if err != nil {
		a.showError(err)
		return
	}
	staged, err := gitstat.StagedFiles(context.Background(), st.Root)
	if err != nil {
		a.showError(err)
		return
	}
	all := len(staged) == 0
	if all && st.Changed == 0 {
		a.info(tr("Commit"), tr("There is nothing to commit: the work tree is clean."))
		return
	}
	var info string
	if all {
		info = fmt.Sprintf(tr("Nothing is staged: all %s will be committed (git add -A)."), plural(st.Changed, "changed file"))
	} else {
		show := staged
		if len(show) > 12 {
			show = append(append([]string(nil), show[:12]...), fmt.Sprintf(tr("… and %d more"), len(staged)-12))
		}
		info = plural(len(staged), "staged file") + ":\n  " + strings.Join(show, "\n  ")
	}
	branch := st.Branch
	if branch == "" {
		branch = "detached HEAD"
	}
	lbl := widget.NewLabel(info)
	lbl.Wrapping = fyne.TextWrapWord
	msg := newDlgEntry()
	msg.MultiLine = true
	msg.Wrapping = fyne.TextWrapWord
	msg.SetPlaceHolder(trAI("Commit message (Ctrl+Enter commits, Ctrl+I: Claude writes it)"))
	msg.SetMinRowsVisible(4)
	var d *dialog.ConfirmDialog
	ctx, cancel := context.WithCancel(context.Background())
	aiBtn := widget.NewButtonWithIcon(trAI("Write with Claude (Ctrl+I)"), theme.DocumentCreateIcon(), nil)
	aiNote := widget.NewLabel("")
	aiNote.Wrapping = fyne.TextWrapWord
	aiNote.Hide()
	aiBtn.OnTapped = func() { a.aiCommitMessage(ctx, st, all, msg, aiBtn, aiNote) }
	// Tab types a tab in the message: the button needs a key of its own
	msg.ctrlKeys = map[fyne.KeyName]func(){fyne.KeyI: func() {
		if !aiBtn.Disabled() {
			aiBtn.OnTapped()
		}
	}}
	top := container.NewVBox(lbl, container.NewBorder(nil, nil, nil, aiBtn, aiNote))
	content := fyne.CanvasObject(container.NewBorder(top, nil, nil, nil, msg))
	// git refuses to commit without an author: ask for one here rather than
	// showing git's "Please tell me who you are"
	var name, email *dlgEntry
	var global *widget.Check
	if !gitstat.HasIdentity(context.Background(), st.Root) {
		name, email = newDlgEntry(), newDlgEntry()
		name.SetPlaceHolder(tr("Your Name"))
		email.SetPlaceHolder("you@example.com")
		global = widget.NewCheck(tr("Use for all repositories (git config --global)"), nil)
		who := widget.NewLabel(tr("Git does not know who you are yet: the commit needs an author."))
		who.Wrapping = fyne.TextWrapWord
		form := widget.NewForm(widget.NewFormItem(tr("Name"), name), widget.NewFormItem(tr("E-mail"), email))
		content = container.NewBorder(top, container.NewVBox(who, form, global), nil, nil, msg)
	}
	d = dialog.NewCustomConfirm(tr("Commit to ")+branch, tr("Commit"), tr("Cancel"), content, func(ok bool) {
		text := strings.TrimSpace(msg.Text)
		if !ok {
			cancel() // a message still being written stops here
			return
		}
		// something missing: say what, then the same dialog again, with what
		// was typed (it used to be lost with the dialog)
		again := func(m string, at fyne.Focusable) {
			message(a.win, tr("Commit"), m, func() {
				showDialog(a.win, d)
				a.win.Canvas().Focus(at)
			})
		}
		if text == "" {
			again(tr("Write a commit message first."), msg)
			return
		}
		var who [2]string
		if name != nil {
			who = [2]string{strings.TrimSpace(name.Text), strings.TrimSpace(email.Text)}
			if who[0] == "" || !strings.Contains(who[1], "@") {
				at := name
				if who[0] != "" {
					at = email
				}
				again(tr("Enter the author's name and e-mail first."), at)
				return
			}
		}
		cancel()
		toAll := global != nil && global.Checked
		a.gitRun(tr("Committing…"), func(ctx context.Context) (string, error) {
			if who[0] != "" {
				if err := gitstat.SetIdentity(ctx, st.Root, who[0], who[1], toAll); err != nil {
					return "", err
				}
			}
			if all {
				if err := gitstat.StageAll(ctx, st.Root); err != nil {
					return "", err
				}
			}
			sum, err := gitstat.Commit(ctx, st.Root, text)
			return tr("Committed ") + sum, err
		})
	}, a.win)
	msg.onEsc = func() { d.Dismiss() }
	msg.ctrlEnter = func() { d.Confirm() }
	if name != nil {
		for _, e := range []*dlgEntry{name, email} {
			e.onEsc = func() { d.Dismiss() }
			e.onEnter = func() { d.Confirm() }
		}
	}
	d.Resize(fyne.NewSize(560, 0))
	showDialog(a.win, d)
	a.win.Canvas().Focus(msg)
}

// gitDiff compares the file under the cursor with its last committed
// version (or, for a staged file, with HEAD all the same: what the next
// commit plus the unstaged work would change).
func (a *App) gitDiff() {
	p := a.activePanel()
	t := p.tab()
	e, ok := t.current()
	if !ok || e.IsDir || e.Name == ".." {
		a.info(tr("Diff with HEAD"), tr("Put the cursor on a file."))
		return
	}
	st, _, err := a.gitTargets()
	if err != nil {
		a.showError(err)
		return
	}
	lp := t.fs.(*vfs.Local)
	path := lp.LocalPath(t.fs.Join(t.path, e.Name))
	vpath := t.fs.Join(t.path, e.Name)
	a.runQuick(tr("Reading…"), func() (func(), error) {
		old, found, err := gitstat.Show(context.Background(), st.Root, "HEAD", path)
		if err != nil {
			return nil, err
		}
		if isBinary(old) {
			return nil, fmt.Errorf(tr("%s is not a text file"), e.Name)
		}
		cur, err := readText(t.fs, vpath)
		if err != nil {
			if _, serr := os.Stat(path); serr != nil {
				cur = nil // deleted in the work tree
			} else {
				return nil, err
			}
		}
		title := e.Name + " @ HEAD"
		if st.Head != "" {
			title = e.Name + " @ " + st.Head
		}
		if !found {
			title = e.Name + " (new file)"
		}
		left := diffSource{title: title, data: old}
		right := diffSource{fs: t.fs, path: vpath, title: e.Name + " (working copy)", data: cur, writable: true}
		return func() { a.showDiff(left, right) }, nil
	})
}

// gitMenuItems are the Git entries of the file context menu, when the
// panel shows a git work tree.
func (a *App) gitMenuItems(p *Panel) []*fyne.MenuItem {
	t := p.tab()
	if t.gitSt == nil {
		return nil
	}
	sub := fyne.NewMenuItem(tr("Git"), nil)
	sub.ChildMenu = fyne.NewMenu("",
		a.menuItem("git_diff"),
		a.menuItem("git_log"),
		a.menuItem("git_stage"),
		a.menuItem("git_discard"),
		fyne.NewMenuItemSeparator(),
		a.menuItem("git_commit"),
		a.menuItem("git_branch"),
		a.menuItem("git_pull"),
		a.menuItem("git_push"),
	)
	return []*fyne.MenuItem{sub}
}

// aiCommitMessage has Claude write the commit message into msg from the
// changes the commit would record. What the user already typed goes along
// as notes. The button stays off while the message is being written.
func (a *App) aiCommitMessage(ctx context.Context, st *gitstat.Status, all bool, msg *dlgEntry, btn *widget.Button, note *widget.Label) {
	btn.Disable()
	setNote := func(s string) {
		note.SetText(s)
		note.Show()
	}
	setNote(tr("Reading the changes…"))
	notes := strings.TrimSpace(msg.Text)
	go func() {
		diff, err := gitstat.CommitDiff(ctx, st.Root, all)
		subjects := gitstat.RecentSubjects(ctx, st.Root, 15)
		uiDo(func() {
			if err != nil || strings.TrimSpace(diff) == "" {
				btn.Enable()
				note.Hide()
				if err == nil {
					err = errors.New(tr("There are no changes to describe."))
				}
				a.showError(err)
				return
			}
			cut := ""
			if len(diff) > aiMaxDiff {
				// said in the dialog and in the request, never silently
				diff = diff[:aiMaxDiff]
				cut = fmt.Sprintf(trAI("The changes are large: Claude sees the first %s of them."), humanSize(aiMaxDiff))
			}
			a.withAI(tr("the changes to commit"), len(diff), func(c *ai.Client) {
				setNote(strings.TrimSpace(trAI("Claude is writing…") + "  " + cut))
				go func() {
					var sb strings.Builder
					creq := commitRequest(st.Branch, subjects, notes, diff, cut != "")
					text, err := c.Ask(ctx, a.knowledgeSystem(ctx, "commit", commitSystemPrompt, creq), []ai.Turn{{User: true, Text: creq}}, "low",
						func(piece string) {
							sb.WriteString(piece)
							s := sb.String()
							uiDo(func() {
								if ctx.Err() == nil {
									msg.SetText(s)
								}
							})
						})
					uiDo(func() {
						btn.Enable()
						if ctx.Err() != nil {
							return // the dialog was closed
						}
						if err != nil {
							note.Hide()
							msg.SetText(notes)
							a.aiError(err)
							return
						}
						msg.SetText(text)
						setNote(strings.TrimSpace(trAI("Written by Claude: check it before committing.") + "  " + cut))
						a.win.Canvas().Focus(msg)
					})
				}()
			}, func() { btn.Enable(); note.Hide() })
		})
	}()
}

// aiMaxDiff bounds the patch sent for a commit message (about 150k tokens).
const aiMaxDiff = 600 << 10

const commitSystemPrompt = `You write git commit messages for the change you are shown.

Reply with the commit message only: no code fences, no quotes, no remarks before or after it.
The first line is a summary of at most 72 characters in the imperative mood ("Add", "Fix", "Remove").
If the change is more than trivial, follow it with a blank line and a short body that says what changed and why, wrapped at 72 columns; bullet points are fine for separate changes.
Describe what the change does for the project, not the diff line by line.
Match the language and style of the repository's recent commit subjects when there are any.
If the author's notes are given, they say what the change is for: build the message around them.`

func commitRequest(branch string, subjects []string, notes, diff string, cut bool) string {
	var sb strings.Builder
	if branch != "" {
		fmt.Fprintf(&sb, "Branch: %s\n\n", branch)
	}
	if len(subjects) > 0 {
		sb.WriteString("Recent commit subjects in this repository:\n")
		for _, s := range subjects {
			sb.WriteString("- " + s + "\n")
		}
		sb.WriteString("\n")
	}
	if notes != "" {
		sb.WriteString("The author's notes about the change:\n" + notes + "\n\n")
	}
	if cut {
		sb.WriteString("The change is large; the patch below is cut off before its end.\n\n")
	}
	sb.WriteString("The change:\n<patch>\n" + diff + "\n</patch>")
	return sb.String()
}

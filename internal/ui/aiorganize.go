package ui

import (
	"context"
	"errors"
	"fmt"
	"io"
	"path"
	"strings"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/dialog"
	"fyne.io/fyne/v2/layout"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"

	"twinfm/internal/ai"
	"twinfm/internal/platform"
	"twinfm/internal/vfs"
)

// Organize files by description (Alt+Shift+O): "photos into folders by
// year" becomes a list of operations inside the current folder (new
// folder, move, copy, rename, to the trash) that TwinFM checks and shows;
// only the ticked ones are done. Nothing is ever deleted for good and no
// file is overwritten.

const organizeMaxEntries = 600

type orgOp struct {
	Op   string `json:"op"` // mkdir, move, copy, rename, trash
	From string `json:"from"`
	To   string `json:"to"`
	Why  string `json:"why"`
}

type orgPlan struct {
	Operations []orgOp `json:"operations"`
	Summary    string  `json:"summary"`
	Note       string  `json:"note"`
}

var orgSchema = map[string]any{
	"type": "object",
	"properties": map[string]any{
		"operations": map[string]any{
			"type": "array",
			"items": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"op":   map[string]any{"type": "string", "enum": []string{"mkdir", "move", "copy", "rename", "trash"}},
					"from": map[string]any{"type": "string", "description": "Path relative to the folder, with / between parts; empty for mkdir"},
					"to":   map[string]any{"type": "string", "description": "New path relative to the folder (mkdir: the folder to make); empty for trash"},
					"why":  map[string]any{"type": "string", "description": "A few words, in the user's language"},
				},
				"required":             []string{"op", "from", "to", "why"},
				"additionalProperties": false,
			},
		},
		"summary": map[string]any{"type": "string", "description": "What the plan does, one or two sentences, in the user's language"},
		"note":    map[string]any{"type": "string", "description": "What could not be done or was guessed; empty if nothing"},
	},
	"required":             []string{"operations", "summary", "note"},
	"additionalProperties": false,
}

const orgPrompt = `You organize files in a folder as the user describes. You get the folder's listing (paths relative to it, sizes, modification dates) and the task, and you answer with a list of operations that TwinFM will show to the user before doing any.

Operations: mkdir (to = the new folder), move (from → to, also into folders), copy, rename (in the same folder), trash (from; it goes to the recycle bin). Paths are relative to the folder, with "/" between parts; never absolute, never "..". Make the folders before moving into them. Never overwrite: a target must not exist. Only touch what the task is about, and only things in the listing. Do not invent facts that are not in the names, sizes or dates; say in note what you could not decide.`

// organize asks for the task.
func (a *App) organize() {
	p := a.activePanel()
	t := p.tab()
	if t.fs.ReadOnly() {
		a.showError(vfs.ErrReadOnly)
		return
	}
	task := newDlgEntry()
	task.MultiLine = true
	task.Wrapping = fyne.TextWrapWord
	task.SetMinRowsVisible(3)
	task.SetPlaceHolder(tr("For example: put the photos into folders by year; move installers older than a year into an Old folder"))
	where := widget.NewLabel(fmt.Sprintf(tr("In %s. You see the plan before anything is done."), t.Display()))
	where.Wrapping = fyne.TextWrapWord
	var d *dialog.ConfirmDialog
	d = dialog.NewCustomConfirm(tr("Organize files"), tr("Plan"), tr("Cancel"), container.NewVBox(task, where), func(ok bool) {
		if !ok || strings.TrimSpace(task.Text) == "" {
			a.focusActive()
			return
		}
		a.askOrganize(t.fs, t.path, strings.TrimSpace(task.Text))
	}, a.win)
	task.ctrlEnter = func() { d.Confirm() }
	task.onEsc = func() { d.Dismiss() }
	d.Resize(fyne.NewSize(620, 0))
	showDialog(a.win, d)
	a.win.Canvas().Focus(task)
}

// orgListing lists the folder for the model: relative paths, two levels.
func orgListing(f vfs.FS, dir string) (string, map[string]bool, error) {
	var sb strings.Builder
	have := map[string]bool{}
	n := 0
	var walk func(rel string, depth int) error
	walk = func(rel string, depth int) error {
		es, err := f.List(f.Join(dir, rel))
		if err != nil {
			return err
		}
		for _, e := range es {
			if n >= organizeMaxEntries {
				return nil
			}
			r := path.Join(rel, e.Name)
			have[r] = true
			n++
			if e.IsDir {
				have[r+"/"] = true // marks a folder
				fmt.Fprintf(&sb, "%s/\n", r)
				if depth < 1 && !e.IsLink {
					if err := walk(r, depth+1); err != nil {
						fmt.Fprintf(&sb, "  (could not be listed: %v)\n", err)
					}
				}
				continue
			}
			fmt.Fprintf(&sb, "%s\t%d\t%s\n", r, e.Size, e.ModTime.Format("2006-01-02"))
		}
		return nil
	}
	if err := walk("", 0); err != nil {
		return "", nil, err
	}
	if n >= organizeMaxEntries {
		fmt.Fprintf(&sb, "(the listing stops after %d entries)\n", organizeMaxEntries)
	}
	return sb.String(), have, nil
}

// orgNoTrashNote tells the model when the folder has no trash (a server,
// a cloud, a system drive such as /tmp), so that it proposes no "trash"
// that would only be skipped.
func orgNoTrashNote(f vfs.FS, dir string) string {
	lp, local := f.(vfs.LocalPather)
	if local {
		if _, no := platform.NoTrash(lp.LocalPath(dir)); !no {
			return ""
		}
	}
	return "\nThis folder has no trash (it is on a server, in a cloud, on a system drive, a USB stick or a network folder, or the Recycle Bin is turned off): never use the trash operation. If the task asks to delete files, move them into a new folder named \"To delete\" (in the task's language) instead, and say in note that deleting them is left to the user.\n"
}

func (a *App) askOrganize(f vfs.FS, dir, task string) {
	a.runQuick(tr("Reading…"), func() (func(), error) {
		listing, have, err := orgListing(f, dir)
		if err != nil {
			return nil, err
		}
		req := "Today's date: " + todayISO() + "\nFolder listing (path, size in bytes, modified):\n" + listing + orgNoTrashNote(f, dir) + "\nTask: " + task + "\n\n" + textLang(task)
		return func() {
			a.withAI(tr("your task and the folder's listing (names, sizes, dates)"), len(req), func(c *ai.Client) {
				a.runQuick(trAI("Claude is thinking…"), func() (func(), error) {
					var plan orgPlan
					if err := c.AskJSON(context.Background(), a.knowledgeSystem(context.Background(), "organize", orgPrompt, req), []ai.Turn{{User: true, Text: req}}, "high", orgSchema, &plan); err != nil {
						return func() { a.aiError(err) }, nil
					}
					return func() { a.showOrganize(f, dir, task, plan, have) }, nil
				})
			}, a.focusActive)
		}, nil
	})
}

// cleanRel checks a relative path of the plan: inside the folder.
func cleanRel(p string) (string, error) {
	p = strings.TrimSpace(strings.ReplaceAll(p, `\`, "/"))
	if p == "" {
		return "", errors.New("empty path")
	}
	if strings.HasPrefix(p, "/") || (len(p) >= 2 && p[1] == ':') {
		return "", fmt.Errorf("%s: not inside the folder", p)
	}
	c := path.Clean(p)
	if c == "." || c == ".." || strings.HasPrefix(c, "../") {
		return "", fmt.Errorf("%s: not inside the folder", p)
	}
	return c, nil
}

// checkedOp is an operation after checking: ok, or why not.
type checkedOp struct {
	orgOp
	problem string
}

// checkPlan checks the operations in order against the listing (have) and
// what the earlier ones make or take away: sources must be there, targets
// must not, everything stays inside the folder.
func checkPlan(ops []orgOp, have map[string]bool, trashOK bool) []checkedOp {
	exists := map[string]bool{}
	for k := range have {
		exists[k] = true
	}
	var out []checkedOp
	for _, o := range ops {
		c := checkedOp{orgOp: o}
		bad := func(s string) { c.problem = s }
		from, ferr := cleanRel(o.From)
		to, terr := cleanRel(o.To)
		switch o.Op {
		case "mkdir":
			switch {
			case terr != nil:
				bad(terr.Error())
			case exists[to]:
				bad(tr("already there"))
			default:
				c.To = to
				for d := to; d != "."; d = path.Dir(d) {
					exists[d], exists[d+"/"] = true, true
				}
			}
		case "move", "rename", "copy":
			// "move a.jpg → 2024" with 2024 a folder: into it, as mv does
			if ferr == nil && terr == nil && o.Op != "rename" && exists[to+"/"] {
				to = path.Join(to, path.Base(from))
			}
			// a folder the plan forgot to make first is made, when the
			// move itself is sound (models often skip the mkdir)
			if ferr == nil && terr == nil && o.Op != "rename" && exists[from] && !exists[to] {
				var missing []string
				for d := path.Dir(to); d != "." && !exists[d]; d = path.Dir(d) {
					missing = append(missing, d)
				}
				for i := len(missing) - 1; i >= 0; i-- {
					d := missing[i]
					out = append(out, checkedOp{orgOp: orgOp{Op: "mkdir", To: d, Why: tr("the plan moves files into it")}})
					exists[d], exists[d+"/"] = true, true
				}
			}
			switch {
			case ferr != nil:
				bad(ferr.Error())
			case terr != nil:
				bad(terr.Error())
			case !exists[from]:
				bad(tr("not in the folder"))
			case exists[to]:
				bad(tr("the target exists: nothing is overwritten"))
			case path.Dir(to) != "." && !exists[path.Dir(to)]:
				bad(tr("its folder is not made first"))
			case o.Op == "rename" && path.Dir(from) != path.Dir(to):
				bad(tr("a rename stays in its folder"))
			default:
				c.From, c.To = from, to
				exists[to] = true
				if o.Op != "copy" {
					for k := range exists {
						if k == from || strings.HasPrefix(k, from+"/") {
							delete(exists, k)
							exists[to+k[len(from):]] = true // a folder's contents go along
						}
					}
				}
			}
		case "trash":
			switch {
			case !trashOK:
				bad(tr("the trash is only for local folders"))
			case ferr != nil:
				bad(ferr.Error())
			case !exists[from]:
				bad(tr("not in the folder"))
			default:
				c.From, c.To = from, ""
				for k := range exists {
					if k == from || strings.HasPrefix(k, from+"/") {
						delete(exists, k)
					}
				}
			}
		default:
			bad(tr("unknown operation"))
		}
		out = append(out, c)
	}
	return out
}

func opLine(o checkedOp) string {
	switch o.Op {
	case "mkdir":
		return fmt.Sprintf(tr("new folder %s"), o.To)
	case "move":
		return fmt.Sprintf(tr("move %s → %s"), o.From, o.To)
	case "copy":
		return fmt.Sprintf(tr("copy %s → %s"), o.From, o.To)
	case "rename":
		return fmt.Sprintf(tr("rename %s → %s"), o.From, path.Base(o.To))
	case "trash":
		return fmt.Sprintf(tr("to the trash: %s"), o.From)
	}
	return o.Op + " " + o.From + " " + o.To
}

// orgDialog is the plan's dialog (its parts, for tests).
type orgDialog struct {
	d      *dialog.CustomDialog
	ops    []checkedOp
	checks []*widget.Check
	do     *widget.Button
}

func (a *App) showOrganize(f vfs.FS, dir, task string, plan orgPlan, have map[string]bool) *orgDialog {
	_, local := f.(vfs.LocalPather)
	ops := checkPlan(plan.Operations, have, local)
	taskL := widget.NewLabel(task)
	taskL.TextStyle.Italic = true
	taskL.Wrapping = fyne.TextWrapWord
	sum := widget.NewLabel(plan.Summary)
	sum.Wrapping = fyne.TextWrapWord
	note := widget.NewLabel(plan.Note)
	note.Wrapping = fyne.TextWrapWord
	if plan.Note == "" {
		note.Hide()
	}
	list := container.NewVBox()
	var checks []*widget.Check
	good := 0
	for _, o := range ops {
		ck := widget.NewCheck(opLine(o), nil)
		checks = append(checks, ck)
		row := container.NewVBox(ck)
		if o.problem != "" {
			ck.Disable()
			l := widget.NewLabel("    " + tr("skipped:") + " " + o.problem)
			l.Importance = widget.WarningImportance
			row.Add(l)
		} else {
			ck.SetChecked(true)
			good++
			if o.Why != "" {
				l := widget.NewLabel("    " + o.Why)
				l.Importance = widget.LowImportance
				l.Truncation = fyne.TextTruncateEllipsis
				row.Add(l)
			}
		}
		list.Add(row)
	}
	if len(ops) == 0 {
		list.Add(widget.NewLabel(trAI("Claude proposes nothing to do.")))
	}
	var d *dialog.CustomDialog
	do := widget.NewButtonWithIcon(tr("Do the ticked ones"), theme.ConfirmIcon(), nil)
	do.Importance = widget.HighImportance
	if good == 0 {
		do.Disable()
	}
	do.OnTapped = func() {
		var todo []checkedOp
		for i, o := range ops {
			if o.problem == "" && checks[i].Checked {
				todo = append(todo, o)
			}
		}
		d.Hide()
		a.runOrganize(f, dir, todo)
	}
	cancel := widget.NewButton(tr("Cancel"), func() { d.Hide() })
	scroll := container.NewVScroll(list)
	scroll.SetMinSize(fyne.NewSize(0, 300))
	top := container.NewVBox(taskL, sum, note)
	bottom := container.NewVBox(widget.NewLabel(tr("Nothing is deleted for good and nothing is overwritten. Untick what you do not want. Ctrl+Enter: do the ticked ones.")),
		container.NewHBox(layout.NewSpacer(), cancel, do))
	d = dialog.NewCustomWithoutButtons(trAI("Plan from Claude"), container.NewBorder(top, bottom, nil, nil, scroll), a.win)
	d.SetOnClosed(a.focusActive)
	d.Resize(fyne.NewSize(760, 600))
	showDialog(a.win, d)
	onCtrlEnter(a.win, func() {
		if !do.Disabled() {
			do.OnTapped()
		}
	})
	return &orgDialog{d: d, ops: ops, checks: checks, do: do}
}

// runOrganize does the operations in order and stops at the first error.
func (a *App) runOrganize(f vfs.FS, dir string, todo []checkedOp) {
	done := 0
	a.runQuick(tr("Organizing…"), func() (func(), error) {
		abs := func(rel string) string { return f.Join(append([]string{dir}, strings.Split(rel, "/")...)...) }
		for _, o := range todo {
			var err error
			switch o.Op {
			case "mkdir":
				err = mkdirAll(f, dir, o.To)
			case "move", "rename":
				// deeper than the listing went, a target may still be there
				if _, serr := f.Stat(abs(o.To)); serr == nil {
					err = errors.New(tr("the target exists: nothing is overwritten"))
				} else {
					err = f.Rename(abs(o.From), abs(o.To))
				}
			case "copy":
				err = copyFileFS(f, abs(o.From), abs(o.To))
			case "trash":
				lp := f.(vfs.LocalPather).LocalPath(abs(o.From))
				if top, no := platform.NoTrash(lp); no {
					err = fmt.Errorf(tr("there is no trash on %s: nothing is deleted for good from a plan"), top)
				} else {
					err = platform.Trash(lp)
				}
			}
			if err != nil {
				return nil, fmt.Errorf("%s: %w\n\n%s", opLine(o), err, fmt.Sprintf(tr("%d of %d operations were done."), done, len(todo)))
			}
			done++
		}
		return func() {
			for _, p := range a.panels {
				if p.tab().fs == f && strings.HasPrefix(p.tab().path, dir) {
					p.reload()
				}
			}
			a.setStatusNote(fmt.Sprintf(tr("Organized: %d operations done"), done))
		}, nil
	})
}

func mkdirAll(f vfs.FS, dir, rel string) error {
	cur := dir
	for _, part := range strings.Split(rel, "/") {
		cur = f.Join(cur, part)
		if e, err := f.Stat(cur); err == nil {
			if !e.IsDir {
				return fmt.Errorf("%s is a file", part)
			}
			continue
		}
		if err := f.Mkdir(cur); err != nil {
			return err
		}
	}
	return nil
}

// copyFileFS copies one file within a file system (folders are not copied
// by a plan).
func copyFileFS(f vfs.FS, from, to string) error {
	e, err := f.Stat(from)
	if err != nil {
		return err
	}
	if e.IsDir {
		return errors.New(tr("folders are moved, not copied, by a plan"))
	}
	if _, err := f.Stat(to); err == nil {
		return errors.New(tr("the target exists: nothing is overwritten"))
	}
	r, err := f.Open(from)
	if err != nil {
		return err
	}
	defer r.Close()
	w, err := f.Create(to)
	if err != nil {
		return err
	}
	if _, err := io.Copy(w, r); err != nil {
		w.Close()
		return err
	}
	return w.Close()
}

package ui

import (
	"errors"
	"fmt"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/dialog"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"

	"twinfm/internal/platform"
	"twinfm/internal/rules"
)

// Folder rules, as Hazel: "the PDFs in Downloads older than a week go to
// Documents/{year}". Each rule shows what it would do before it does it;
// a rule marked automatic runs by itself every few minutes while TwinFM
// is open.

// ruleTrash puts a file in the trash, never deleting it for good where
// there is no trash.
func ruleTrash(p string) error {
	if top, no := platform.NoTrash(p); no {
		return fmt.Errorf(tr("%s: there is no trash on %s, so the rule does not delete it"), filepath.Base(p), top)
	}
	return platform.Trash(p)
}

// rulesEvery is how often the automatic rules run.
var rulesEvery = 5 * time.Minute

// watchRules runs the automatic rules while TwinFM is open.
func (a *App) watchRules() {
	time.Sleep(time.Minute) // not while TwinFM is starting
	for {
		a.runAutoRules()
		time.Sleep(rulesEvery)
	}
}

// runAutoRules runs each automatic rule once and says what moved.
func (a *App) runAutoRules() {
	got := make(chan []rules.Rule, 1) // buffered: uiDo may run it right here
	uiDo(func() { got <- append([]rules.Rule(nil), a.cfg.Rules...) })
	for _, r := range <-got {
		if !r.Auto || r.Off {
			continue
		}
		steps, err := rules.Plan(r, time.Now())
		if err != nil || len(steps) == 0 {
			continue
		}
		res := rules.Run(r, steps, ruleTrash)
		msg := fmt.Sprintf(tr("Rule \"%s\": %s"), ruleName(r), plural(res.Done, "file"))
		if len(res.Errors) > 0 {
			msg += fmt.Sprintf(tr(", %d failed: %v"), len(res.Errors), res.Errors[0])
		}
		uiDo(func() {
			a.setStatusNote(msg)
			if res.Done > 0 {
				a.refreshBoth()
			}
			if len(res.Errors) > 0 {
				a.fa.SendNotification(fyne.NewNotification("TwinFM", msg))
			}
		})
	}
}

func ruleName(r rules.Rule) string {
	if r.Name != "" {
		return r.Name
	}
	return r.Match + " → " + ruleAction(r)
}

func ruleAction(r rules.Rule) string {
	switch r.Action {
	case rules.Move:
		return fmt.Sprintf(tr("move to %s"), r.Target)
	case rules.Copy:
		return fmt.Sprintf(tr("copy to %s"), r.Target)
	}
	return tr("to the trash")
}

// ruleText is a rule in one line, for the list.
func ruleText(r rules.Rule) string {
	s := fmt.Sprintf(tr("In %s: %s"), r.Folder, r.Match)
	if r.OlderDays > 0 {
		s += fmt.Sprintf(tr(", not changed for %d days"), r.OlderDays)
	}
	s += " → " + ruleAction(r)
	if r.Off {
		s += tr("   (off)")
	} else if r.Auto {
		s += tr("   (automatic)")
	}
	return s
}

type rulesView struct {
	a      *App
	from   *Panel // the panel it was opened from: its folder fills a new rule
	frame  *docFrame
	list   *docList
	sel    int
	status *widget.Label
}

func (a *App) showRules() {
	p := a.activePanel()
	v := &rulesView{a: a, from: p}
	f := newDocFrame(a)
	f.owner = v
	v.frame = f
	low := func(b *widget.Button) *widget.Button { b.Importance = widget.LowImportance; return b }
	header, _ := docHeader(tr("Folder rules"),
		low(widget.NewButtonWithIcon(tr("Add…"), theme.ContentAddIcon(), func() { v.edit(-1) })),
		low(widget.NewButtonWithIcon(tr("Edit…"), theme.DocumentCreateIcon(), func() { v.edit(v.sel) })),
		low(widget.NewButtonWithIcon(tr("Preview and run…"), theme.MediaPlayIcon(), v.preview)),
		low(widget.NewButtonWithIcon(tr("Remove"), theme.DeleteIcon(), v.remove)),
		low(widget.NewButtonWithIcon("", theme.ViewFullScreenIcon(), func() { f.toggleMaximize() })),
		low(widget.NewButtonWithIcon("", theme.CancelIcon(), f.Close)))
	v.status = widget.NewLabel("")
	v.status.Wrapping = fyne.TextWrapWord
	v.list = newDocList(f,
		func() int { return len(v.a.cfg.Rules) },
		func() fyne.CanvasObject {
			l := widget.NewLabel("")
			l.Truncation = fyne.TextTruncateEllipsis
			return l
		},
		func(i widget.ListItemID, o fyne.CanvasObject) {
			r := v.a.cfg.Rules[i]
			l := o.(*widget.Label)
			l.TextStyle.Bold = !r.Off
			l.SetText(ruleName(r) + "  —  " + ruleText(r))
		},
	)
	v.list.OnSelected = func(i widget.ListItemID) { v.sel = i; f.Unfocus() }
	v.updateStatus()
	f.SetContent(container.NewBorder(header, v.status, nil, nil, v.list))
	f.onKey = func(ev *fyne.KeyEvent) {
		switch ev.Name {
		case fyne.KeyEscape:
			f.Close()
		case fyne.KeyUp:
			v.move(-1)
		case fyne.KeyDown:
			v.move(1)
		case fyne.KeyReturn, fyne.KeyEnter:
			v.preview()
		case fyne.KeyF4:
			v.edit(v.sel)
		case fyne.KeyDelete:
			v.remove()
		case fyne.KeyInsert:
			v.edit(-1)
		}
	}
	p.other().openDoc(f)
	f.focus()
	if len(a.cfg.Rules) > 0 {
		v.list.Select(0)
	}
}

func (v *rulesView) updateStatus() {
	if len(v.a.cfg.Rules) == 0 {
		v.status.SetText(tr("No rules yet. Add one: a folder, a mask, what to do with the files. Insert: add, F4: edit, Enter: preview and run, Del: remove."))
		return
	}
	v.status.SetText(fmt.Sprintf(tr("Enter: preview and run. Automatic rules run by themselves every %d minutes while TwinFM is open. Only the files directly in the folder are looked at, not those in its subfolders; hidden files and unfinished downloads are left alone; nothing is overwritten."), int(rulesEvery.Minutes())))
}

func (v *rulesView) move(d int) {
	n := len(v.a.cfg.Rules)
	if n == 0 {
		return
	}
	v.sel = max(0, min(n-1, v.sel+d))
	v.list.Select(v.sel)
}

func (v *rulesView) remove() {
	if v.sel < 0 || v.sel >= len(v.a.cfg.Rules) {
		return
	}
	r := v.a.cfg.Rules[v.sel]
	confirm(v.a.win, tr("Remove the rule"), fmt.Sprintf(tr("Remove the rule \"%s\"? The files are not touched."), ruleName(r)), tr("Remove"), func(ok bool) {
		if !ok {
			return
		}
		v.a.cfg.Rules = append(v.a.cfg.Rules[:v.sel:v.sel], v.a.cfg.Rules[v.sel+1:]...)
		_ = v.a.cfg.Save()
		v.sel = max(0, min(v.sel, len(v.a.cfg.Rules)-1))
		v.list.Refresh()
		v.updateStatus()
	})
}

var ruleActions = []struct{ id, label string }{
	{rules.Move, "Move to a folder"}, {rules.Copy, "Copy to a folder"}, {rules.Trash, "Put in the trash"},
}

// edit adds a rule (i < 0) or changes rule i.
func (v *rulesView) edit(i int) {
	r := rules.Rule{Match: "*", Action: rules.Move}
	if i >= 0 {
		if i >= len(v.a.cfg.Rules) {
			return
		}
		r = v.a.cfg.Rules[i]
	} else if t := v.from.tab(); t != nil && t.fs == v.a.local {
		r.Folder = filepath.FromSlash(t.path)
	}
	name, folder, match, days, target := newDlgEntry(), newDlgEntry(), newDlgEntry(), newDlgEntry(), newDlgEntry()
	name.SetText(r.Name)
	name.SetPlaceHolder(tr("optional, e.g. Old downloads"))
	folder.SetText(r.Folder)
	match.SetText(r.Match)
	match.SetPlaceHolder(tr("*.pdf; *.djvu   (* = every file)"))
	if r.OlderDays > 0 {
		days.SetText(strconv.Itoa(r.OlderDays))
	}
	days.SetPlaceHolder(tr("0 = any"))
	target.SetText(r.Target)
	target.SetPlaceHolder(tr("e.g. ~/Documents/{year}/{month} or {ext}"))
	var labels []string
	for _, x := range ruleActions {
		labels = append(labels, tr(x.label))
	}
	action := widget.NewSelect(labels, nil)
	for _, x := range ruleActions {
		if x.id == r.Action {
			action.SetSelected(tr(x.label))
		}
	}
	action.OnChanged = func(s string) {
		if s == tr("Put in the trash") {
			target.Disable()
		} else {
			target.Enable()
		}
	}
	action.OnChanged(action.Selected)
	auto := widget.NewCheck(tr("Run by itself while TwinFM is open"), nil)
	auto.Checked = r.Auto
	off := widget.NewCheck(tr("Turned off"), nil)
	off.Checked = r.Off
	note := widget.NewLabel(tr("In the target, {year} {month} {day} are the file's date and {ext} its extension; a relative target is inside the folder. A mask without * or ? matches names containing it."))
	note.Wrapping = fyne.TextWrapWord
	title, okText := tr("Add a rule"), tr("Add")
	if i >= 0 {
		title, okText = tr("Edit the rule"), tr("Save")
	}
	d := dialog.NewForm(title, okText, tr("Cancel"), []*widget.FormItem{
		widget.NewFormItem(tr("Name"), name),
		widget.NewFormItem(tr("Folder"), folder),
		widget.NewFormItem(tr("Files"), match),
		widget.NewFormItem(tr("Not changed for (days)"), days),
		widget.NewFormItem(tr("Action"), action),
		widget.NewFormItem(tr("Target"), target),
		widget.NewFormItem("", auto),
		widget.NewFormItem("", off),
		widget.NewFormItem("", note),
	}, func(ok bool) {
		if !ok {
			v.frame.focus()
			return
		}
		n := rules.Rule{Name: strings.TrimSpace(name.Text), Folder: strings.TrimSpace(folder.Text), Match: strings.TrimSpace(match.Text),
			Target: strings.TrimSpace(target.Text), Auto: auto.Checked, Off: off.Checked}
		for _, x := range ruleActions {
			if tr(x.label) == action.Selected {
				n.Action = x.id
			}
		}
		if n.Action == rules.Trash {
			n.Target = ""
		}
		if s := strings.TrimSpace(days.Text); s != "" {
			d, err := strconv.Atoi(s)
			if err != nil || d < 0 {
				v.a.showError(errors.New(tr("Days: a whole number, 0 or more.")))
				return
			}
			n.OlderDays = d
		}
		if err := v.check(n); err != nil {
			v.a.showError(err)
			return
		}
		if i >= 0 {
			v.a.cfg.Rules[i] = n
		} else {
			v.a.cfg.Rules = append(v.a.cfg.Rules, n)
			i = len(v.a.cfg.Rules) - 1
		}
		_ = v.a.cfg.Save()
		v.sel = i
		v.list.Refresh()
		v.list.Select(i)
		v.updateStatus()
		v.frame.focus()
	}, v.a.win)
	d.Resize(fyne.NewSize(680, 0))
	armForm(v.a.win, d, name, name, folder, match, days, target)
}

// check says in the user's words what is wrong with a rule.
func (v *rulesView) check(r rules.Rule) error {
	switch {
	case r.Folder == "":
		return errors.New(tr("Give the folder."))
	case !filepath.IsAbs(r.Folder):
		return errors.New(tr("The folder must be a full path, e.g. ~/Downloads written out."))
	case r.Match == "":
		return errors.New(tr("Give the files: a mask such as *.pdf, or * for every file."))
	case r.Action != rules.Trash && r.Target == "":
		return errors.New(tr("Give the target folder."))
	case r.Action == "":
		return errors.New(tr("Choose what to do with the files."))
	}
	if r.Folder == "/" || filepath.Dir(r.Folder) == r.Folder {
		return errors.New(tr("Not on a whole drive: choose a folder."))
	}
	return r.Check()
}

// preview shows what the selected rule would do now and runs it if
// asked.
func (v *rulesView) preview() {
	if v.sel < 0 || v.sel >= len(v.a.cfg.Rules) {
		return
	}
	r := v.a.cfg.Rules[v.sel]
	steps, err := rules.Plan(r, time.Now())
	if err != nil {
		v.a.showError(err)
		return
	}
	if len(steps) == 0 {
		v.a.setStatusNote(fmt.Sprintf(tr("Rule \"%s\": nothing to do now"), ruleName(r)))
		return
	}
	var b strings.Builder
	for k, s := range steps {
		if k == 200 {
			fmt.Fprintf(&b, tr("…and %d more\n"), len(steps)-k)
			break
		}
		if s.Dst == "" {
			fmt.Fprintf(&b, "%s  →  %s\n", filepath.Base(s.Src), tr("the trash"))
		} else {
			rel, err := filepath.Rel(r.Folder, s.Dst)
			if err != nil || strings.HasPrefix(rel, "..") {
				rel = s.Dst
			}
			fmt.Fprintf(&b, "%s  →  %s\n", filepath.Base(s.Src), rel)
		}
	}
	text := widget.NewLabel(b.String())
	text.Wrapping = fyne.TextWrapWord
	scroll := container.NewVScroll(text)
	scroll.SetMinSize(fyne.NewSize(640, 320))
	d := dialog.NewCustomConfirm(fmt.Sprintf(tr("Rule \"%s\": %s"), ruleName(r), plural(len(steps), "file")), tr("Run"), tr("Cancel"), scroll, func(ok bool) {
		if !ok {
			v.frame.focus()
			return
		}
		res := rules.Run(r, steps, ruleTrash)
		msg := fmt.Sprintf(tr("Rule \"%s\": %s"), ruleName(r), plural(res.Done, "file"))
		if len(res.Errors) > 0 {
			msg += fmt.Sprintf(tr(", %d failed: %v"), len(res.Errors), res.Errors[0])
			v.a.showError(errors.New(msg))
		}
		v.a.setStatusNote(msg)
		v.a.refreshBoth()
		v.frame.focus()
	}, v.a.win)
	showDialog(v.a.win, d)
}

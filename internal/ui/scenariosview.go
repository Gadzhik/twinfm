package ui

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/dialog"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"

	"twinfm/internal/flows"
	"twinfm/internal/vfs"
)

// Scenarios: chains of steps done to files (choose, convert pictures,
// remove their metadata, rename, copy, move, pack, trash), run by hand on
// the files of the panel, by a key of their own, or by themselves on the
// new files of a folder.

// flowsEvery is how often the automatic scenarios look at their folders.
var flowsEvery = time.Minute

// what the automatic scenarios took: scenario id -> path -> state
var flowsMu sync.Mutex

func (a *App) flowsDonePath() string {
	return filepath.Join(filepath.Dir(a.cfg.Path()), "scenarios-done.json")
}

func (a *App) loadFlowsDone() map[string]map[string]string {
	m := map[string]map[string]string{}
	if b, err := os.ReadFile(a.flowsDonePath()); err == nil {
		json.Unmarshal(b, &m)
	}
	return m
}

func (a *App) saveFlowsDone(m map[string]map[string]string) {
	b, _ := json.Marshal(m)
	tmp := a.flowsDonePath() + ".tmp"
	if os.WriteFile(tmp, b, 0o600) == nil {
		os.Rename(tmp, a.flowsDonePath())
	}
}

func newFlowID() string {
	b := make([]byte, 6)
	rand.Read(b)
	return hex.EncodeToString(b)
}

// watchFlows runs the automatic scenarios while TwinFM is open.
func (a *App) watchFlows() {
	time.Sleep(flowsEvery) // not while TwinFM is starting
	for {
		a.runAutoFlows()
		time.Sleep(flowsEvery)
	}
}

// runAutoFlows gives each automatic scenario the new files of its folder.
func (a *App) runAutoFlows() {
	got := make(chan []flows.Flow, 1)
	uiDo(func() { got <- append([]flows.Flow(nil), a.cfg.Flows...) })
	list := <-got
	flowsMu.Lock()
	defer flowsMu.Unlock()
	done := a.loadFlowsDone()
	changed := false
	for _, f := range list {
		if !f.Auto || f.ID == "" || f.Check() != nil {
			continue
		}
		mine := done[f.ID]
		if mine == nil {
			mine = map[string]string{}
			done[f.ID] = mine
		}
		for p := range mine { // gone: forgotten
			if _, err := os.Lstat(p); err != nil {
				delete(mine, p)
				changed = true
			}
		}
		files, err := flows.New(f.Watch, mine, time.Now())
		if err != nil || len(files) == 0 {
			continue
		}
		rep, err := flows.Run(context.Background(), f, files, flows.Options{Trash: ruleTrash})
		if err != nil {
			continue
		}
		did, failed := 0, 0
		var first error
		for _, r := range rep.Files {
			if r.Err != nil {
				failed++
				if first == nil {
					first = r.Err
				}
				continue
			}
			if r.Skipped > 0 {
				continue // perhaps later (a file not old enough yet)
			}
			did++
			// taken: neither it, nor what it made in the folder, is taken again
			for _, x := range append([]string{r.File}, r.Outs...) {
				if fi, err := os.Stat(x); err == nil && filepath.Dir(x) == filepath.Clean(f.Watch) {
					mine[x] = flows.Sig(fi)
				}
			}
			changed = true
		}
		if did == 0 && failed == 0 {
			continue
		}
		msg := fmt.Sprintf(tr("Scenario \"%s\": %s"), f.Name, plural(did, "file"))
		if failed > 0 {
			msg += fmt.Sprintf(tr(", %d failed: %v"), failed, first)
		}
		uiDo(func() {
			a.setStatusNote(msg)
			a.refreshBoth()
			if failed > 0 {
				a.fa.SendNotification(fyne.NewNotification("TwinFM", msg))
			}
		})
	}
	if changed {
		a.saveFlowsDone(done)
	}
}

// ---------------------------------------------------------------- running by hand

// flowFiles are the files a scenario run by hand takes: the selected ones
// (or the one under the cursor); on a folder or "..", all the files of
// the folder (not of its subfolders).
func (a *App) flowFiles(p *Panel) ([]string, error) {
	t := p.tab()
	lp, ok := t.fs.(vfs.LocalPather)
	if !ok {
		return nil, errors.New(tr("Scenarios work on the files of this computer: copy the files here first."))
	}
	var files []string
	sel := false
	for _, e := range t.items {
		if t.sel[e.Name] {
			sel = true
			if !e.IsDir {
				files = append(files, lp.LocalPath(t.fs.Join(t.path, e.Name)))
			}
		}
	}
	if !sel {
		if e, ok := t.current(); ok && !e.IsDir && e.Name != ".." {
			files = append(files, lp.LocalPath(t.fs.Join(t.path, e.Name)))
		} else {
			for _, e := range t.items {
				if !e.IsDir && e.Name != ".." {
					files = append(files, lp.LocalPath(t.fs.Join(t.path, e.Name)))
				}
			}
		}
	}
	if len(files) == 0 {
		return nil, errors.New(tr("No files here for the scenario (folders are not entered)."))
	}
	return files, nil
}

// runFlowNo runs the scenario of that number (1…) on the panel's files.
func (a *App) runFlowNo(n int) {
	if n < 1 || n > len(a.cfg.Flows) {
		a.info(tr("Scenarios"), fmt.Sprintf(tr("There is no scenario %d: Scenarios… (Ctrl+Alt+S) makes one."), n))
		return
	}
	a.runFlow(a.cfg.Flows[n-1], a.activePanel())
}

func (a *App) runFlow1() { a.runFlowNo(1) }
func (a *App) runFlow2() { a.runFlowNo(2) }
func (a *App) runFlow3() { a.runFlowNo(3) }
func (a *App) runFlow4() { a.runFlowNo(4) }
func (a *App) runFlow5() { a.runFlowNo(5) }
func (a *App) runFlow6() { a.runFlowNo(6) }
func (a *App) runFlow7() { a.runFlowNo(7) }
func (a *App) runFlow8() { a.runFlowNo(8) }
func (a *App) runFlow9() { a.runFlowNo(9) }

func flowErr(err error) string {
	var ce *flows.CheckError
	if errors.As(err, &ce) {
		if ce.Step == 0 {
			return tr(ce.Msg)
		}
		return fmt.Sprintf(tr("Step %d: "), ce.Step) + tr(ce.Msg)
	}
	return err.Error()
}

// runFlow shows the plan, then runs it (without asking, when the
// scenario says so and keeps the originals).
func (a *App) runFlow(f flows.Flow, p *Panel) {
	if err := f.Check(); err != nil {
		a.showError(errors.New(flowErr(err)))
		return
	}
	files, err := a.flowFiles(p)
	if err != nil {
		a.showError(err)
		return
	}
	run := func() {
		a.runQuick(fmt.Sprintf(tr("Scenario \"%s\"…"), f.Name), func() (func(), error) {
			rep, err := flows.Run(context.Background(), f, files, flows.Options{Trash: ruleTrash})
			if err != nil {
				return nil, errors.New(flowErr(err))
			}
			return func() {
				a.refreshBoth()
				a.flowReport(f, rep, false, nil)
			}, nil
		})
	}
	if f.NoAsk && !f.Risky() {
		run()
		return
	}
	a.runQuick(tr("Making the plan…"), func() (func(), error) {
		rep, err := flows.Run(context.Background(), f, files, flows.Options{DryRun: true, Trash: ruleTrash})
		if err != nil {
			return nil, errors.New(flowErr(err))
		}
		return func() { a.flowReport(f, rep, true, run) }, nil
	})
}

// actText: a step done to a file; a path under the file's folder is
// written from there.
func actText(x flows.Act, file string) string {
	if x.Arg == "" {
		return tr(x.What)
	}
	arg := x.Arg
	if filepath.IsAbs(arg) {
		if rel, err := filepath.Rel(filepath.Dir(file), arg); err == nil && !strings.HasPrefix(rel, "..") {
			arg = rel
		}
	}
	return tr(x.What) + " " + arg
}

// flowLines: the report in lines, and how many were done, left out, failed.
func flowLines(rep *flows.Report) (lines []string, bad []bool, did, left, failed int) {
	for _, r := range rep.Files {
		name := filepath.Base(r.File)
		switch {
		case r.Err != nil:
			failed++
			lines = append(lines, name+":  "+tr("error")+": "+r.Err.Error())
			bad = append(bad, true)
		case r.Skipped > 0:
			left++
			lines = append(lines, name+":  "+fmt.Sprintf(tr("left out by step %d"), r.Skipped))
			bad = append(bad, false)
		default:
			did++
			var acts []string
			for _, x := range r.Actions {
				acts = append(acts, actText(x, r.File))
			}
			lines = append(lines, name+":  "+strings.Join(acts, "  →  "))
			bad = append(bad, false)
		}
	}
	return
}

// flowReport shows a plan (with Run) or what was done.
func (a *App) flowReport(f flows.Flow, rep *flows.Report, plan bool, run func()) {
	lines, bad, did, left, failed := flowLines(rep)
	// whole lines, wrapped: where each file goes must be seen
	const most = 300
	box := container.NewVBox()
	for i, ln := range lines {
		if i == most {
			box.Add(widget.NewLabel(fmt.Sprintf(tr("…and %d more."), len(lines)-most)))
			break
		}
		l := widget.NewLabel(ln)
		l.Wrapping = fyne.TextWrapWord
		if bad[i] {
			l.Importance = widget.DangerImportance
		}
		box.Add(l)
	}
	list := container.NewVScroll(box)
	var sum string
	if plan {
		sum = fmt.Sprintf(tr("The plan of \"%s\": %d files to do, %d left out by the filters. Nothing is done yet."), f.Name, did, left)
		if f.Risky() {
			sum += " " + tr("The originals are moved or put in the trash (not deleted for good).")
		}
	} else {
		sum = fmt.Sprintf(tr("\"%s\" done: %d files, %d left out, %d failed."), f.Name, did, left, failed)
		a.setStatusNote(sum)
	}
	head := widget.NewLabel(sum)
	head.Wrapping = fyne.TextWrapWord
	content := container.NewBorder(head, nil, nil, nil, list)
	var d dialog.Dialog
	if plan {
		if did == 0 {
			message(a.win, tr("Scenarios"), sum+"\n\n"+tr("No file would be done."), nil)
			return
		}
		d = dialog.NewCustomConfirm(tr("Scenarios"), tr("Run"), tr("Cancel"), content, func(ok bool) {
			if ok {
				run()
			}
		}, a.win)
	} else {
		d = dialog.NewCustom(tr("Scenarios"), tr("Close"), content, a.win)
	}
	d.Resize(fyne.NewSize(900, 520))
	showDialog(a.win, d)
}

// ---------------------------------------------------------------- the window

type flowsView struct {
	a      *App
	from   *Panel
	frame  *docFrame
	list   *docList
	sel    int
	status *widget.Label
	editor *dialog.CustomDialog // the open editor (for tests)
}

func flowSummary(f flows.Flow) string {
	var ks []string
	for _, s := range f.Steps {
		ks = append(ks, tr(stepTitle(s.Kind)))
	}
	s := strings.Join(ks, " → ")
	if f.Auto {
		s += "   " + fmt.Sprintf(tr("(by itself in %s)"), f.Watch)
	}
	return s
}

func (a *App) showScenarios() {
	p := a.activePanel()
	v := &flowsView{a: a, from: p}
	f := newDocFrame(a)
	f.owner = v
	v.frame = f
	v.status = widget.NewLabel("")
	v.status.Wrapping = fyne.TextWrapWord
	low := func(b *widget.Button) *widget.Button { b.Importance = widget.LowImportance; return b }
	header, _ := docHeader(tr("Scenarios"),
		low(widget.NewButtonWithIcon("", theme.ViewFullScreenIcon(), func() { f.toggleMaximize() })),
		low(widget.NewButtonWithIcon("", theme.CancelIcon(), f.Close)))
	buttons := container.NewGridWithColumns(3,
		low(widget.NewButtonWithIcon(tr("Run on the panel's files"), theme.MediaPlayIcon(), v.run)),
		low(widget.NewButtonWithIcon(tr("New…"), theme.ContentAddIcon(), v.add)),
		low(widget.NewButtonWithIcon(tr("Edit…"), theme.DocumentCreateIcon(), v.edit)),
		low(widget.NewButtonWithIcon(tr("Up"), theme.MoveUpIcon(), func() { v.shift(-1) })),
		low(widget.NewButtonWithIcon(tr("Down"), theme.MoveDownIcon(), func() { v.shift(1) })),
		low(widget.NewButtonWithIcon(tr("Delete"), theme.DeleteIcon(), v.remove)))
	v.list = newDocList(f,
		func() int { return len(a.cfg.Flows) },
		func() fyne.CanvasObject {
			name := widget.NewLabel("")
			name.TextStyle.Bold = true
			name.Truncation = fyne.TextTruncateEllipsis
			steps := widget.NewLabel("")
			steps.Truncation = fyne.TextTruncateEllipsis
			return container.NewVBox(name, steps)
		},
		func(i widget.ListItemID, o fyne.CanvasObject) {
			c := o.(*fyne.Container)
			fl := a.cfg.Flows[i]
			key := ""
			if i < 9 {
				if k := strings.Join(a.keysFor(fmt.Sprintf("scenario_%d", i+1)), ", "); k != "" {
					key = "   [" + k + "]"
				}
			}
			c.Objects[0].(*widget.Label).SetText(fmt.Sprintf("%d. %s%s", i+1, fl.Name, key))
			c.Objects[1].(*widget.Label).SetText(flowSummary(fl))
		})
	v.list.OnSelected = func(i widget.ListItemID) { v.sel = i; f.focusAfterTap(v.list) }
	f.SetContent(container.NewBorder(container.NewVBox(header, buttons, v.status), nil, nil, nil, v.list))
	f.onKey = func(ev *fyne.KeyEvent) {
		switch ev.Name {
		case fyne.KeyEscape:
			f.Close()
		case fyne.KeyReturn, fyne.KeyEnter:
			v.run()
		case fyne.KeyF4:
			v.edit()
		case fyne.KeyInsert:
			v.add()
		case fyne.KeyDelete:
			v.remove()
		case fyne.KeyUp, fyne.KeyDown:
			if len(a.cfg.Flows) == 0 {
				return
			}
			d := 1
			if ev.Name == fyne.KeyUp {
				d = -1
			}
			v.sel = max(0, min(len(a.cfg.Flows)-1, v.sel+d))
			v.list.Select(v.sel)
			v.list.ScrollTo(v.sel)
		}
	}
	f.onRune = func(r rune) {
		switch r {
		case 'e', 'E':
			v.edit()
		case 'n', 'N':
			v.add()
		}
	}
	p.other().openDoc(f)
	v.refresh()
	f.focus()
}

func (v *flowsView) refresh() {
	n := len(v.a.cfg.Flows)
	v.sel = max(0, min(v.sel, n-1))
	v.list.Refresh()
	if n > 0 {
		v.list.Select(v.sel)
	}
	v.status.SetText(tr("Enter runs the scenario on the files of the panel beside: the selected ones, the one under the cursor, or, on a folder, all the files there. The plan is shown first. The first nine scenarios can have keys of their own: Configure hotkeys… → Run scenario 1…9."))
}

func (v *flowsView) current() (int, bool) {
	if v.sel < 0 || v.sel >= len(v.a.cfg.Flows) {
		return 0, false
	}
	return v.sel, true
}

func (v *flowsView) run() {
	if i, ok := v.current(); ok {
		v.a.runFlow(v.a.cfg.Flows[i], v.from)
	}
}

func (v *flowsView) shift(d int) {
	i, ok := v.current()
	j := i + d
	if !ok || j < 0 || j >= len(v.a.cfg.Flows) {
		return
	}
	fs := v.a.cfg.Flows
	fs[i], fs[j] = fs[j], fs[i]
	_ = v.a.cfg.Save()
	v.sel = j
	v.refresh()
}

func (v *flowsView) remove() {
	i, ok := v.current()
	if !ok {
		return
	}
	a := v.a
	confirm(a.win, tr("Scenarios"), fmt.Sprintf(tr("Delete the scenario \"%s\"? Files are not touched."), a.cfg.Flows[i].Name), tr("Delete"), func(ok bool) {
		defer v.frame.focus()
		if ok {
			a.cfg.Flows = append(a.cfg.Flows[:i], a.cfg.Flows[i+1:]...)
			_ = a.cfg.Save()
			v.refresh()
		}
	})
}

// flowExamples are offered for a new scenario.
func flowExamples() []flows.Flow {
	return []flows.Flow{
		{Name: tr("Photos for sending: smaller, without the place"), Steps: []flows.Step{
			{Kind: flows.Filter, Match: "*.jpg; *.jpeg; *.png; *.heic; *.webp"},
			{Kind: flows.Pictures, MaxW: 2048, MaxH: 2048, Quality: 85, AutoOrient: true, Format: "jpg"},
			{Kind: flows.Strip},
			{Kind: flows.Copy, Pattern: tr("for sending")}}},
		{Name: tr("Photos named by the date taken"), Steps: []flows.Step{
			{Kind: flows.Filter, Match: "*.jpg; *.jpeg"},
			{Kind: flows.Rename, Pattern: "{date} {time}"},
			{Kind: flows.Move, Pattern: "."}}},
		{Name: tr("Old downloads to the archive, by month"), Steps: []flows.Step{
			{Kind: flows.Filter, OlderDays: 30},
			{Kind: flows.Move, Pattern: "~/Archive/{year}-{month}"}}},
		{Name: tr("Documents packed with the date"), Steps: []flows.Step{
			{Kind: flows.Filter, Match: "*.pdf; *.doc; *.docx; *.odt; *.xlsx; *.ods"},
			{Kind: flows.Pack, Pattern: "documents {date}"}}},
	}
}

func (v *flowsView) add() {
	a := v.a
	ex := flowExamples()
	names := []string{tr("Empty")}
	for _, f := range ex {
		names = append(names, f.Name)
	}
	pick := widget.NewRadioGroup(names, nil)
	pick.SetSelected(names[1])
	d := dialog.NewCustomConfirm(tr("New scenario"), tr("Next"), tr("Cancel"), container.NewVBox(widget.NewLabel(tr("Start from:")), pick), func(ok bool) {
		if !ok {
			v.frame.focus()
			return
		}
		f := flows.Flow{Name: tr("New scenario"), Steps: []flows.Step{{Kind: flows.Filter}, {Kind: flows.Copy}}}
		for i, n := range names {
			if n == pick.Selected && i > 0 {
				f = ex[i-1]
			}
		}
		f.ID = newFlowID()
		v.editFlow(f, -1)
	}, a.win)
	showDialog(a.win, d)
}

func (v *flowsView) edit() {
	if i, ok := v.current(); ok {
		v.editFlow(v.a.cfg.Flows[i], i)
	}
}

// ---------------------------------------------------------------- the editor

func stepTitle(kind string) string {
	switch kind {
	case flows.Filter:
		return "Choose files"
	case flows.Pictures:
		return "Convert pictures"
	case flows.Strip:
		return "Remove metadata"
	case flows.Rename:
		return "Rename"
	case flows.Copy:
		return "Copy to a folder"
	case flows.Move:
		return "Move to a folder"
	case flows.Pack:
		return "Pack into a zip"
	case flows.Trash:
		return "Originals to the trash"
	}
	return kind
}

const patternHelp = "{name} {ext} {date} {time} {year} {month} {day} {n}: the date is when the photo was taken, else the file's time; {n} counts 001, 002…"

func numText(n int64) string {
	if n == 0 {
		return ""
	}
	return strconv.FormatInt(n, 10)
}

// stepEditor builds a step's fields; get reads them back.
func stepEditor(s *flows.Step) (fyne.CanvasObject, func() error) {
	entry := func(text, hint string) *dlgEntry {
		e := newDlgEntry()
		e.SetText(text)
		e.SetPlaceHolder(hint)
		return e
	}
	help := func(s string) *widget.Label {
		l := widget.NewLabel(s)
		l.Wrapping = fyne.TextWrapWord
		l.Importance = widget.LowImportance
		return l
	}
	num := func(e *dlgEntry, name string, to *int64) error {
		t := strings.TrimSpace(e.Text)
		if t == "" {
			*to = 0
			return nil
		}
		n, err := strconv.ParseInt(t, 10, 64)
		if err != nil || n < 0 {
			return fmt.Errorf(tr("%s: a number, 0 or more."), name)
		}
		*to = n
		return nil
	}
	form := func(items ...*widget.FormItem) fyne.CanvasObject { return widget.NewForm(items...) }
	switch s.Kind {
	case flows.Filter:
		match := entry(s.Match, tr("*.jpg; *.png (empty: every file)"))
		older, newer := entry(numText(int64(s.OlderDays)), ""), entry(numText(int64(s.NewerDays)), "")
		minKB, maxKB := entry(numText(s.MinKB), ""), entry(numText(s.MaxKB), "")
		return form(widget.NewFormItem(tr("Mask"), match),
				widget.NewFormItem(tr("Not changed for (days)"), older),
				widget.NewFormItem(tr("Changed in the last (days)"), newer),
				widget.NewFormItem(tr("At least (KB)"), minKB),
				widget.NewFormItem(tr("At most (KB)"), maxKB)), func() error {
				s.Match = strings.TrimSpace(match.Text)
				var o, n int64
				for _, x := range []error{num(older, tr("Not changed for (days)"), &o), num(newer, tr("Changed in the last (days)"), &n), num(minKB, tr("At least (KB)"), &s.MinKB), num(maxKB, tr("At most (KB)"), &s.MaxKB)} {
					if x != nil {
						return x
					}
				}
				s.OlderDays, s.NewerDays = int(o), int(n)
				return nil
			}
	case flows.Pictures:
		w, h := entry(numText(int64(s.MaxW)), tr("no limit")), entry(numText(int64(s.MaxH)), tr("no limit"))
		q := entry(numText(int64(s.Quality)), "90")
		formats := []string{tr("as it is"), "JPEG", "PNG"}
		format := widget.NewSelect(formats, nil)
		switch s.Format {
		case "jpg":
			format.SetSelected("JPEG")
		case "png":
			format.SetSelected("PNG")
		default:
			format.SetSelected(formats[0])
		}
		orient := widget.NewCheck(tr("Turn upright as the camera says"), nil)
		orient.SetChecked(s.AutoOrient)
		return form(widget.NewFormItem(tr("Width at most (px)"), w),
				widget.NewFormItem(tr("Height at most (px)"), h),
				widget.NewFormItem(tr("Format"), format),
				widget.NewFormItem(tr("JPEG quality (1–100)"), q),
				widget.NewFormItem("", orient),
				widget.NewFormItem("", help(tr("Pictures are never made larger. Encoding again drops their metadata; HEIC and WebP become JPEG.")))), func() error {
				var mw, mh, mq int64
				for _, x := range []error{num(w, tr("Width at most (px)"), &mw), num(h, tr("Height at most (px)"), &mh), num(q, tr("JPEG quality (1–100)"), &mq)} {
					if x != nil {
						return x
					}
				}
				s.MaxW, s.MaxH, s.Quality, s.AutoOrient = int(mw), int(mh), int(mq), orient.Checked
				s.Format = map[string]string{"JPEG": "jpg", "PNG": "png"}[format.Selected]
				return nil
			}
	case flows.Rename:
		pat := entry(s.Pattern, "{date} {time}")
		return form(widget.NewFormItem(tr("Name"), pat), widget.NewFormItem("", help(tr(patternHelp)+" "+tr("The extension stays unless the pattern has {ext}; a taken name gets (2)…")))), func() error {
			s.Pattern = strings.TrimSpace(pat.Text)
			return nil
		}
	case flows.Copy, flows.Move, flows.Pack:
		label, hint := tr("Folder"), "Pictures/{year}"
		if s.Kind == flows.Pack {
			label, hint = tr("Archive"), "photos {date}"
		}
		pat := entry(s.Pattern, hint)
		note := tr("A relative folder is under the file's folder; ~ is the home folder. Nothing is overwritten: a taken name gets (2).")
		if s.Kind == flows.Move {
			note += " " + tr("Unchanged files are moved; changed ones are written there and their originals go to the trash.")
		}
		if s.Kind == flows.Pack {
			note = tr("One zip of all the files, next to the first of them unless the name has a folder.")
		}
		return form(widget.NewFormItem(label, pat), widget.NewFormItem("", help(note+" "+tr(patternHelp)))), func() error {
			s.Pattern = strings.TrimSpace(pat.Text)
			return nil
		}
	case flows.Strip:
		return help(tr("JPEG and PNG lose their EXIF (place, camera, serial numbers, dates), XMP and comments; the picture itself is copied as it is.")), func() error { return nil }
	case flows.Trash:
		return help(tr("The originals go to the trash, after everything before is written: they can be brought back from there.")), func() error { return nil }
	}
	return widget.NewLabel(""), func() error { return nil }
}

// editFlow edits a scenario (at index i; -1: a new one).
func (v *flowsView) editFlow(f flows.Flow, i int) {
	a := v.a
	f.Steps = append([]flows.Step(nil), f.Steps...)
	name := newDlgEntry()
	name.SetText(f.Name)
	watch := newDlgEntry()
	watch.SetText(f.Watch)
	watch.SetPlaceHolder(tr("a folder, e.g. ~/Downloads"))
	auto := widget.NewCheck(tr("Run by itself on the new files of this folder while TwinFM is open"), nil)
	auto.SetChecked(f.Auto)
	ask := widget.NewCheck(tr("Show the plan before running by hand (always when the originals go)"), nil)
	ask.SetChecked(!f.NoAsk)
	stepsBox := container.NewVBox()
	var getters []func() error
	var build func()
	collect := func() error {
		for _, g := range getters {
			if err := g(); err != nil {
				return err
			}
		}
		return nil
	}
	build = func() {
		stepsBox.RemoveAll()
		getters = nil
		for k := range f.Steps {
			k := k
			s := &f.Steps[k]
			body, get := stepEditor(s)
			getters = append(getters, get)
			moveStep := func(d int) {
				j := k + d
				if j < 0 || j >= len(f.Steps) {
					return
				}
				collect()
				f.Steps[k], f.Steps[j] = f.Steps[j], f.Steps[k]
				build()
			}
			title := widget.NewLabel(fmt.Sprintf(tr("Step %d: "), k+1) + tr(stepTitle(s.Kind)))
			title.TextStyle.Bold = true
			bar := container.NewBorder(nil, nil, nil, container.NewHBox(
				widget.NewButtonWithIcon("", theme.MoveUpIcon(), func() { moveStep(-1) }),
				widget.NewButtonWithIcon("", theme.MoveDownIcon(), func() { moveStep(1) }),
				widget.NewButtonWithIcon("", theme.DeleteIcon(), func() {
					collect()
					f.Steps = append(f.Steps[:k], f.Steps[k+1:]...)
					build()
				})), title)
			stepsBox.Add(widget.NewCard("", "", container.NewVBox(bar, body)))
		}
		stepsBox.Refresh()
	}
	build()
	var kinds []string
	for _, k := range flows.Kinds {
		kinds = append(kinds, tr(stepTitle(k)))
	}
	addStep := widget.NewSelect(kinds, nil)
	addStep.PlaceHolder = tr("Add a step…")
	addStep.OnChanged = func(sel string) {
		for j, k := range kinds {
			if k == sel {
				collect()
				f.Steps = append(f.Steps, flows.Step{Kind: flows.Kinds[j]})
				build()
			}
		}
		addStep.ClearSelected()
	}
	top := widget.NewForm(widget.NewFormItem(tr("Name"), name), widget.NewFormItem(tr("Watched folder"), watch),
		widget.NewFormItem("", auto), widget.NewFormItem("", ask))
	content := container.NewBorder(top, addStep, nil, nil, container.NewVScroll(stepsBox))
	title := tr("New scenario")
	if i >= 0 {
		title = tr("Edit scenario")
	}
	var d *dialog.CustomDialog
	save := func() {
		if err := collect(); err != nil {
			a.showError(err)
			return
		}
		f.Name = strings.TrimSpace(name.Text)
		if f.Name == "" {
			a.showError(errors.New(tr("Give the scenario a name.")))
			return
		}
		f.Watch = strings.TrimSpace(watch.Text)
		if strings.HasPrefix(f.Watch, "~") {
			if home, err := os.UserHomeDir(); err == nil {
				f.Watch = filepath.Join(home, f.Watch[1:])
			}
		}
		if f.Watch != "" {
			if fi, err := os.Stat(f.Watch); err != nil || !fi.IsDir() {
				a.showError(fmt.Errorf(tr("%s is not a folder of this computer."), f.Watch))
				return
			}
			f.Watch = filepath.Clean(f.Watch)
		}
		f.Auto, f.NoAsk = auto.Checked, !ask.Checked
		if err := f.Check(); err != nil { // the editor stays open to fix it
			a.showError(errors.New(flowErr(err)))
			return
		}
		if i >= 0 && i < len(a.cfg.Flows) {
			a.cfg.Flows[i] = f
			v.sel = i
		} else {
			a.cfg.Flows = append(a.cfg.Flows, f)
			v.sel = len(a.cfg.Flows) - 1
		}
		_ = a.cfg.Save()
		v.refresh()
		d.Hide()
	}
	saveBtn := widget.NewButtonWithIcon(tr("Save"), theme.ConfirmIcon(), save)
	saveBtn.Importance = widget.HighImportance
	cancel := widget.NewButtonWithIcon(tr("Cancel"), theme.CancelIcon(), func() { d.Hide() })
	d = dialog.NewCustomWithoutButtons(title, container.NewBorder(nil, container.NewCenter(container.NewHBox(cancel, saveBtn)), nil, nil, content), a.win)
	d.SetOnClosed(func() { v.frame.focus() })
	v.editor = d
	d.Resize(fyne.NewSize(760, 640))
	showDialog(a.win, d)
}

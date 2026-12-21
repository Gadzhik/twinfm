package ui

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/dialog"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"

	"twinfm/internal/ai"
	"twinfm/internal/gitstat"
	"twinfm/internal/merge"
	"twinfm/internal/vfs"
)

// conflictView resolves the conflicts of a file left by a merge, rebase,
// cherry-pick or stash pop: each conflict as our side, the base (when git
// wrote it) and their side, with the result below.
type conflictView struct {
	a     *App
	root  string
	path  string
	name  string
	file  *merge.File
	cs    []*merge.Conflict
	cur   int
	dirty bool

	frame              *docFrame
	info               *widget.Label
	ours, base, theirs *codeView
	oursL, theirsL     *widget.Label
	oursCol, baseCol   fyne.CanvasObject
	theirsCol          fyne.CanvasObject
	cols               *fyne.Container
	before, after      *widget.Label
	result             *dlgEntry
	status             *widget.Label
	setting            bool   // the result is being filled in, not typed
	note               string // Claude's explanation of the current conflict
	noteFor            *merge.Conflict
}

// gitConflicts opens the conflicts of the file under the cursor.
func (a *App) gitConflicts() {
	p := a.activePanel()
	t := p.tab()
	e, ok := t.current()
	if !ok || e.IsDir || e.Name == ".." {
		a.info(tr("Conflicts"), tr("Put the cursor on a file."))
		return
	}
	st, _, err := a.gitTargets()
	if err != nil {
		a.showError(err)
		return
	}
	path := t.fs.(*vfs.Local).LocalPath(t.fs.Join(t.path, e.Name))
	b, err := os.ReadFile(path)
	if err != nil {
		a.showError(err)
		return
	}
	if isBinary(b) {
		a.showError(fmt.Errorf(tr("%s is not a text file"), e.Name))
		return
	}
	f := merge.Parse(string(b))
	if len(f.Conflicts()) == 0 {
		a.info(tr("Conflicts"), fmt.Sprintf(tr("%s has no conflict markers."), e.Name))
		return
	}
	a.showConflicts(st.Root, path, f)
}

func (a *App) showConflicts(root, path string, file *merge.File) *conflictView {
	v := &conflictView{a: a, root: root, path: path, name: filepath.Base(path), file: file, cs: file.Conflicts()}
	f := newDocFrame(a)
	f.owner = v
	v.frame = f
	low := func(label string, icon fyne.Resource, fn func()) *widget.Button {
		b := widget.NewButtonWithIcon(label, icon, func() { fn(); f.Unfocus() })
		b.Importance = widget.LowImportance
		return b
	}
	header, _ := docHeader(tr("Conflicts — ")+v.name,
		low("", theme.MoveUpIcon(), func() { v.goTo(v.cur - 1) }),
		low("", theme.MoveDownIcon(), func() { v.goTo(v.cur + 1) }),
		low(tr("Ours (O)"), nil, func() { v.choose(merge.Ours) }),
		low(tr("Theirs (T)"), nil, func() { v.choose(merge.Theirs) }),
		low(tr("Both (B)"), nil, func() { v.choose(merge.Both) }),
		low(aiName, theme.QuestionIcon(), func() { v.askClaude() }),
		low(tr("Save"), theme.DocumentSaveIcon(), v.save),
		low("", theme.ViewFullScreenIcon(), func() { f.toggleMaximize() }),
		low("", theme.CancelIcon(), f.Close))
	v.info = widget.NewLabel("")
	v.info.Wrapping = fyne.TextWrapWord
	code := func() *codeView {
		cv := newCodeView()
		cv.onTap = f.Unfocus
		return cv
	}
	v.ours, v.base, v.theirs = code(), code(), code()
	v.oursL, v.theirsL = widget.NewLabel(""), widget.NewLabel("")
	col := func(l *widget.Label, cv *codeView) fyne.CanvasObject {
		l.TextStyle.Bold = true
		l.Truncation = fyne.TextTruncateEllipsis
		return container.NewBorder(l, nil, nil, nil, cv)
	}
	v.oursCol, v.theirsCol = col(v.oursL, v.ours), col(v.theirsL, v.theirs)
	v.baseCol = col(widget.NewLabel(tr("Base (before both)")), v.base)
	v.cols = container.NewGridWithColumns(3, v.oursCol, v.baseCol, v.theirsCol)
	mono := func() *widget.Label {
		l := widget.NewLabel("")
		l.TextStyle.Monospace = true
		l.Importance = widget.LowImportance
		l.Truncation = fyne.TextTruncateClip // several lines, long ones cut
		return l
	}
	v.before, v.after = mono(), mono()
	v.result = newDlgEntry()
	v.result.MultiLine = true
	v.result.TextStyle.Monospace = true
	v.result.onEsc = f.focus
	v.result.ctrlKeys = map[fyne.KeyName]func(){fyne.KeyS: v.save, fyne.KeyI: func() { v.askClaude() }}
	v.result.SetPlaceHolder(trAI("Not resolved: O, T or B takes a side, Ctrl+I asks Claude, or type the result here"))
	v.result.OnChanged = func(s string) {
		if v.setting || v.cur >= len(v.cs) {
			return
		}
		v.cs[v.cur].Set(splitResult(s))
		v.dirty = true
		v.updateInfo()
	}
	resLabel := widget.NewLabel(tr("Result (editable; Esc leaves the field)"))
	resLabel.TextStyle.Bold = true
	resBox := container.NewBorder(container.NewVBox(resLabel, v.before), v.after, nil, nil, v.result)
	split := container.NewVSplit(v.cols, resBox)
	split.Offset = 0.5
	v.status = widget.NewLabel(trAI("O: ours   T: theirs   B: both   R: back to the markers   N / P: next / previous   Ctrl+I: Claude   Ctrl+S: save (and stage when all are resolved)   Esc: close"))
	v.status.Truncation = fyne.TextTruncateEllipsis
	f.SetContent(container.NewBorder(container.NewVBox(header, v.info), v.status, nil, nil, split))
	f.onKey = v.key
	f.onRune = v.rune
	f.shortcuts["Ctrl+S"] = v.save
	f.shortcuts["Ctrl+I"] = func() { v.askClaude() }
	f.closeIntercept = v.askClose
	a.activePanel().other().openDoc(f)
	f.toggleMaximize() // three columns need the width
	f.focus()
	v.goTo(0)
	return v
}

func splitResult(s string) []string {
	if s == "" {
		return nil
	}
	return strings.Split(strings.TrimSuffix(s, "\n"), "\n")
}

func (v *conflictView) goTo(i int) {
	if len(v.cs) == 0 {
		return
	}
	v.cur = max(0, min(len(v.cs)-1, i))
	c := v.cs[v.cur]
	show := func(cv *codeView, ls []string) {
		cv.SetText(v.name, strings.Join(ls, "\n"), true)
	}
	show(v.ours, c.Ours)
	show(v.base, c.Base)
	show(v.theirs, c.Theirs)
	v.oursL.SetText(fmt.Sprintf(tr("Ours: %s"), orDash(c.OursLabel)))
	v.theirsL.SetText(fmt.Sprintf(tr("Theirs: %s"), orDash(c.TheirsLabel)))
	if c.HasBase {
		v.cols.Objects = []fyne.CanvasObject{v.oursCol, v.baseCol, v.theirsCol}
		v.cols.Layout = container.NewGridWithColumns(3).Layout
	} else {
		v.cols.Objects = []fyne.CanvasObject{v.oursCol, v.theirsCol}
		v.cols.Layout = container.NewGridWithColumns(2).Layout
	}
	v.cols.Refresh()
	before, after := v.file.Context(c, 3)
	v.before.SetText(strings.Join(before, "\n"))
	v.after.SetText(strings.Join(after, "\n"))
	v.fillResult()
	v.updateInfo()
}

func orDash(s string) string {
	if s == "" {
		return "—"
	}
	return s
}

func (v *conflictView) fillResult() {
	c := v.cs[v.cur]
	v.setting = true
	if c.Resolved {
		v.result.SetText(strings.Join(c.Result, "\n"))
	} else {
		v.result.SetText("")
	}
	v.setting = false
}

func (v *conflictView) updateInfo() {
	c := v.cs[v.cur]
	state := tr("not resolved")
	if c.Resolved {
		state = tr("resolved")
	}
	s := fmt.Sprintf(tr("Conflict %d of %d (line %d): %s   ·   %d left"), v.cur+1, len(v.cs), c.Start+1, state, v.file.Unresolved())
	if v.noteFor == c && v.note != "" {
		s += "\nClaude: " + v.note
	}
	if v.dirty {
		s = "● " + s
	}
	v.info.SetText(s)
}

func (v *conflictView) choose(ch merge.Choice) {
	if v.cur >= len(v.cs) {
		return
	}
	v.cs[v.cur].Choose(ch)
	v.dirty = true
	v.fillResult()
	v.updateInfo()
	v.next()
}

// next goes on to the next open conflict, if there is one.
func (v *conflictView) next() {
	for i := 1; i < len(v.cs); i++ {
		j := (v.cur + i) % len(v.cs)
		if !v.cs[j].Resolved {
			v.goTo(j)
			return
		}
	}
}

func (v *conflictView) key(ev *fyne.KeyEvent) {
	switch ev.Name {
	case fyne.KeyEscape, fyne.KeyF10:
		v.frame.Close()
	case fyne.KeyUp, fyne.KeyPageUp:
		v.goTo(v.cur - 1)
	case fyne.KeyDown, fyne.KeyPageDown:
		v.goTo(v.cur + 1)
	case fyne.KeyHome:
		v.goTo(0)
	case fyne.KeyEnd:
		v.goTo(len(v.cs) - 1)
	case fyne.KeyReturn, fyne.KeyEnter:
		v.a.win.Canvas().Focus(v.result)
	}
}

func (v *conflictView) rune(r rune) {
	switch r {
	case 'o', 'O', 'щ', 'Щ':
		v.choose(merge.Ours)
	case 't', 'T', 'е', 'Е':
		v.choose(merge.Theirs)
	case 'b', 'B', 'и', 'И':
		v.choose(merge.Both)
	case 'r', 'R', 'к', 'К':
		v.cs[v.cur].Reopen()
		v.dirty = true
		v.fillResult()
		v.updateInfo()
	case 'n', 'N', 'т', 'Т':
		v.goTo(v.cur + 1)
	case 'p', 'P', 'з', 'З':
		v.goTo(v.cur - 1)
	}
}

// save writes the file; with every conflict resolved it is staged too, as
// git expects to mark it resolved.
func (v *conflictView) save() {
	if err := os.WriteFile(v.path, []byte(v.file.Text()), 0o644); err != nil {
		v.a.showError(err)
		return
	}
	v.dirty = false
	left := v.file.Unresolved()
	if left == 0 {
		if err := gitstat.Stage(context.Background(), v.root, v.path); err != nil {
			v.a.showError(err)
			return
		}
		v.a.setStatusNote(fmt.Sprintf(tr("%s saved and staged: the conflicts are resolved"), v.name))
	} else {
		v.a.setStatusNote(fmt.Sprintf(tr("%s saved; conflicts left: %d"), v.name, left))
	}
	v.updateInfo()
	v.a.refreshBoth()
}

func (v *conflictView) askClose() {
	if !v.dirty {
		v.frame.forceClose()
		return
	}
	d := dialog.NewCustomConfirm(tr("Unsaved changes"), tr("Save"), tr("Close without saving"),
		widget.NewLabel(tr("The resolved conflicts are not saved yet.")), func(save bool) {
			if save {
				v.save()
				if v.dirty {
					return
				}
			}
			v.frame.forceClose()
		}, v.a.win)
	showDialog(v.a.win, d)
}

// conflictAnswer is Claude's resolution of one conflict.
type conflictAnswer struct {
	Resolution  string `json:"resolution"`
	Explanation string `json:"explanation"`
}

var conflictSchema = map[string]any{
	"type": "object",
	"properties": map[string]any{
		"resolution":  map[string]any{"type": "string", "description": "The lines that replace the whole conflict (markers removed), exactly as they go into the file"},
		"explanation": map[string]any{"type": "string", "description": "One or two sentences: what each side changed and how the resolution keeps both intents, or what needs a human decision"},
	},
	"required":             []string{"resolution", "explanation"},
	"additionalProperties": false,
}

const conflictPrompt = `You resolve one merge conflict in a file. You get the conflict as git left it: our side, the merge base when known, their side, and the file around it.
Work out what each side changed relative to the base and write the lines that keep both intents. Keep the file's style and indentation. Do not touch anything outside the conflict. If the sides truly contradict each other, pick the one that fits the surrounding code and say in the explanation what a human should check.
Write the explanation in the language of the user's interface: %s.`

// askClaude asks Claude to resolve the current conflict; the answer goes
// into the result for the user to check.
func (v *conflictView) askClaude() {
	if v.cur >= len(v.cs) {
		return
	}
	c := v.cs[v.cur]
	whole := strings.Join(v.file.Lines(), "\n")
	if len(whole) > askFileMax {
		whole = whole[:askFileMax] + "\n(the rest of the file is cut)"
	}
	var b strings.Builder
	fmt.Fprintf(&b, "<file path=%q>\n%s\n</file>\n\n<conflict line=\"%d\">\n<ours label=%q>\n%s\n</ours>\n", v.name, whole, c.Start+1, c.OursLabel, strings.Join(c.Ours, "\n"))
	if c.HasBase {
		fmt.Fprintf(&b, "<base>\n%s\n</base>\n", strings.Join(c.Base, "\n"))
	}
	fmt.Fprintf(&b, "<theirs label=%q>\n%s\n</theirs>\n</conflict>\n", c.TheirsLabel, strings.Join(c.Theirs, "\n"))
	req := b.String()
	lang := "English"
	if curLang == "ru" {
		lang = "Russian"
	}
	a := v.a
	a.withAI(fmt.Sprintf(tr("conflict %d of %s and the file around it"), v.cur+1, v.name), len(req), func(cl *ai.Client) {
		a.runQuick(trAI("Claude is thinking…"), func() (func(), error) {
			var out conflictAnswer
			if err := cl.AskJSON(context.Background(), a.knowledgeSystem(context.Background(), "conflict", fmt.Sprintf(conflictPrompt, lang), req), []ai.Turn{{User: true, Text: req}}, "high", conflictSchema, &out); err != nil {
				return func() { a.aiError(err) }, nil
			}
			return func() {
				c.Set(splitResult(out.Resolution))
				v.note, v.noteFor = out.Explanation, c
				v.dirty = true
				if v.cs[v.cur] == c {
					v.fillResult()
				}
				v.updateInfo()
				v.frame.focus()
			}, nil
		})
	}, nil)
}

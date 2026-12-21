package ui

import (
	"context"
	"fmt"
	"os/exec"
	"regexp"
	"runtime"
	"strings"
	"time"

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

// Write a script (Alt+Shift+W): a task in words becomes a script file in
// the current folder. It runs only when the user says so.

type scriptLang struct {
	Name, Ext string
	// run is the command line running file name in the terminal (or on
	// a server).
	run func(name string) string
}

var scriptLangs = []scriptLang{
	{"PowerShell", ".ps1", func(n string) string {
		return "powershell -NoProfile -ExecutionPolicy Bypass -File " + quoteArg(n)
	}},
	{"Python", ".py", func(n string) string {
		if runtime.GOOS == "windows" {
			return "python " + quoteArg(n)
		}
		return "python3 " + quoteArg(n)
	}},
	{"Bash", ".sh", func(n string) string { return "bash " + quoteArg(n) }},
	{"cmd (batch)", ".cmd", func(n string) string { return "cmd /c " + quoteArg(n) }},
}

// langInTask finds a language named in a task ("на питоне", "in
// PowerShell", "a bash script").
func langInTask(task string) (int, bool) {
	t := " " + strings.ToLower(task) + " "
	for _, c := range []struct {
		name  string
		words []string
	}{
		{"Python", []string{"python", "питон", " py "}},
		{"PowerShell", []string{"powershell", "pwsh"}},
		{"Bash", []string{"bash", " sh ", "shell script", "баш"}},
		{"cmd (batch)", []string{".bat", ".cmd", "batch", "батник", " cmd "}},
	} {
		for _, w := range c.words {
			if strings.Contains(t, w) {
				for i, l := range scriptLangs {
					if l.Name == c.name {
						return i, true
					}
				}
			}
		}
	}
	return 0, false
}

// quoteArg quotes a file name for the shells the terminal runs.
func quoteArg(n string) string {
	if !strings.ContainsAny(n, " &()[]{};'\"$`!^%") {
		return n
	}
	return `"` + n + `"`
}

type aiScript struct {
	FileName    string `json:"file_name"`
	Script      string `json:"script"`
	Explanation string `json:"explanation"`
	Risk        string `json:"risk"`
	Note        string `json:"note"`
}

var aiScriptSchema = map[string]any{
	"type": "object",
	"properties": map[string]any{
		"file_name":   map[string]any{"type": "string", "description": "A short file name for the script with its extension, no folders: English words joined by underscores or hyphens (list_big_files.sh)"},
		"script":      map[string]any{"type": "string", "description": "The whole script, with short comments; empty when the task cannot be done"},
		"explanation": map[string]any{"type": "string", "description": "What the script does, in a few lines, in the user's language"},
		"risk":        map[string]any{"type": "string", "enum": []string{"read_only", "changes", "dangerous"}},
		"note":        map[string]any{"type": "string", "description": "What to check or change before running it (paths, parameters), or why there is no script; empty if nothing"},
	},
	"required":             []string{"file_name", "script", "explanation", "risk", "note"},
	"additionalProperties": false,
}

const aiScriptPrompt = `You write a script for a task the user describes, in the language given, for the operating system given. The script will be saved in the user's current folder and run from there.

Write a complete, working script that does exactly the task: no more. Use what comes with the language and the system, or very common tools. Quote paths safely. Put the values the user may want to change (folders, patterns, limits) as clearly named variables at the top. Print what the script does as it goes. Stop on errors instead of going on. For anything that deletes or overwrites, make the script show what it would do first, or ask before doing it, unless the task says otherwise.
risk: read_only when the script only reads or reports; changes when it creates, moves or changes files in an ordinary way; dangerous when its effect is hard to undo or reaches beyond the folder.
If the task is unclear or cannot be done, leave script empty and say why in note. Write the explanation, the note and the comments in the language of the task.`

func defaultScriptLang() int {
	if runtime.GOOS == "windows" {
		return 0
	}
	return 2
}

// writeScript asks for the task and the language.
func (a *App) writeScript() {
	p := a.activePanel()
	t := p.tab()
	if t.fs.ReadOnly() {
		a.showError(vfs.ErrReadOnly)
		return
	}
	task := newDlgEntry()
	task.MultiLine = true
	task.Wrapping = fyne.TextWrapWord
	task.SetMinRowsVisible(4)
	task.SetPlaceHolder(tr("What should the script do? For example: copy the photos of each month into a folder named like 2024-05"))
	var names []string
	for _, l := range scriptLangs {
		names = append(names, l.Name)
	}
	lang := widget.NewSelect(names, nil)
	lang.SetSelectedIndex(defaultScriptLang())
	where := widget.NewLabel(fmt.Sprintf(tr("Saved in %s"), t.Display()))
	where.Truncation = fyne.TextTruncateEllipsis
	var d *dialog.ConfirmDialog
	d = dialog.NewCustomConfirm(tr("Write a script"), tr("Write"), tr("Cancel"),
		container.NewVBox(widget.NewForm(widget.NewFormItem(tr("Task"), task), widget.NewFormItem(tr("Language"), lang)), where),
		func(ok bool) {
			if !ok || strings.TrimSpace(task.Text) == "" {
				a.focusActive()
				return
			}
			a.askScript(strings.TrimSpace(task.Text), scriptLangs[lang.SelectedIndex()])
		}, a.win)
	picked := false // the user chose the language: the task's words no longer do
	lang.OnChanged = func(string) { picked = true }
	task.OnChanged = func(s string) {
		if i, ok := langInTask(s); ok && !picked && i != lang.SelectedIndex() {
			lang.OnChanged = nil
			lang.SetSelectedIndex(i)
			lang.OnChanged = func(string) { picked = true }
		}
	}
	// Tab leaves the task for the language (a long text would take a tab)
	task.keys = map[fyne.KeyName]func(){fyne.KeyTab: func() { a.win.Canvas().Focus(lang) }}
	task.ctrlEnter = func() { d.Confirm() }
	task.onEsc = func() { d.Dismiss() }
	d.Resize(fyne.NewSize(640, 0))
	showDialog(a.win, d)
	a.win.Canvas().Focus(task)
}

func (a *App) askScript(task string, lang scriptLang) {
	p := a.activePanel()
	t := p.tab()
	f, dir := t.fs, t.path
	osName := runtime.GOOS
	if _, remote := f.(vfs.Runner); remote {
		osName = "the server's (most likely Linux)"
	}
	var sel []string
	for _, it := range p.selectedItems() {
		sel = append(sel, it.Entry.Name)
		if len(sel) == 50 {
			break
		}
	}
	var sb strings.Builder
	fmt.Fprintf(&sb, "Operating system: %s\nLanguage: %s (%s)\nCurrent folder: %s\n", osName, lang.Name, lang.Ext, locDisplay(f, dir))
	if len(sel) > 0 {
		sb.WriteString("Selected (or under the cursor): " + strings.Join(sel, ", ") + "\n")
	}
	sb.WriteString("\nTask: " + task + "\n\n" + textLang(task))
	req := sb.String()
	a.withAI(tr("your task, the folder's path and the selected names"), len(req), func(c *ai.Client) {
		a.runQuick(trAI("Claude is writing the script…"), func() (func(), error) {
			var out aiScript
			if err := c.AskJSON(context.Background(), a.knowledgeSystem(context.Background(), "script", aiScriptPrompt, req), []ai.Turn{{User: true, Text: req}}, "high", aiScriptSchema, &out); err != nil {
				return func() { a.aiError(err) }, nil
			}
			return func() { a.showScript(task, lang, f, dir, out, a.scriptFixer(req, task)) }, nil
		})
	}, a.focusActive)
}

// scriptFixFn asks the model to fix script for problem (a syntax error
// found here, or what the user says is wrong); then gets the new one.
type scriptFixFn func(script, problem string, then func(aiScript))

// scriptFixRequest is the request for fixing script: the first request,
// the script, its problem.
func scriptFixRequest(req, script, problem, task string) string {
	return req + "\n\nThe script written for it:\n```\n" + script + "\n```\n\nIt has this problem:\n" + problem +
		"\n\nFix it: give the whole corrected script in the same JSON. Change only what the problem needs and keep the rest as it is; say in note what you changed.\n\n" + textLang(task)
}

// scriptFixer fixes scripts written for the request req.
func (a *App) scriptFixer(req, task string) scriptFixFn {
	return func(script, problem string, then func(aiScript)) {
		msg := scriptFixRequest(req, script, problem, task)
		a.withAI(tr("the script and what is wrong with it"), len(msg), func(c *ai.Client) {
			a.runQuick(trAI("Claude is fixing the script…"), func() (func(), error) {
				var out aiScript
				if err := c.AskJSON(context.Background(), a.knowledgeSystem(context.Background(), "script", aiScriptPrompt, msg), []ai.Turn{{User: true, Text: msg}}, "high", aiScriptSchema, &out); err != nil {
					return func() { a.aiError(err) }, nil
				}
				return func() { then(out) }, nil
			})
		}, nil)
	}
}

// scriptDialog is the proposed script's dialog (its parts, for tests).
type scriptDialog struct {
	d              *dialog.CustomDialog
	name, body     *dlgEntry
	save, run, fix *widget.Button
	note, syntax   *widget.Label
	askWhatsWrong  func(send func(string)) // the user says what is wrong (tests replace it)
}

// showScript shows the script to edit, save, and run if wanted.
// fix, when not nil, asks the model to fix the script.
func (a *App) showScript(task string, lang scriptLang, f vfs.FS, dir string, s aiScript, fix scriptFixFn) *scriptDialog {
	sd := &scriptDialog{}
	name := newDlgEntry()
	fn := strings.TrimSpace(vfs.Base(strings.ReplaceAll(s.FileName, `\`, "/")))
	if fn == "" || fn == "." || fn == "/" {
		fn = "script" + lang.Ext
	}
	if !strings.HasSuffix(strings.ToLower(fn), lang.Ext) {
		fn += lang.Ext
	}
	name.SetText(fn)
	body := newDlgEntry()
	body.MultiLine = true
	body.TextStyle.Monospace = true
	body.SetText(s.Script)
	body.SetMinRowsVisible(14)
	taskL := widget.NewLabel(task)
	taskL.TextStyle.Italic = true
	taskL.Wrapping = fyne.TextWrapWord
	expl := widget.NewLabel(s.Explanation)
	expl.Wrapping = fyne.TextWrapWord
	risk := widget.NewLabel("")
	risk.Wrapping = fyne.TextWrapWord
	setRisk := func(r string) {
		switch r {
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
		risk.Refresh()
	}
	setRisk(s.Risk)
	note := widget.NewLabel(s.Note)
	note.Wrapping = fyne.TextWrapWord
	if s.Note == "" {
		note.Hide()
	}
	_, remote := f.(vfs.Runner)
	_, local := f.(vfs.LocalPather)
	var d *dialog.CustomDialog
	write := func() (string, bool) {
		n := strings.TrimSpace(name.Text)
		if n == "" || strings.ContainsAny(n, `/\`) {
			a.info(tr("Write a script"), tr("Give the script a file name (without folders)."))
			return "", false
		}
		full := f.Join(dir, n)
		if _, err := f.Stat(full); err == nil {
			a.info(tr("Write a script"), fmt.Sprintf(tr("%s already exists: give the script another name."), n))
			return "", false
		}
		text := body.Text
		if lang.Ext == ".ps1" || lang.Ext == ".cmd" {
			text = strings.ReplaceAll(strings.ReplaceAll(text, "\r\n", "\n"), "\n", "\r\n")
		}
		w, err := f.Create(full)
		if err == nil {
			_, err = w.Write([]byte(text))
			if cerr := w.Close(); err == nil {
				err = cerr
			}
		}
		if err == nil && lang.Ext == ".sh" {
			if ch, ok := f.(vfs.Chmoder); ok {
				_ = ch.Chmod(full, 0o755)
			}
		}
		if err != nil {
			a.showError(err)
			return "", false
		}
		d.Hide()
		p := a.activePanel()
		if p.tab().fs == f && p.tab().path == dir {
			p.load(p.tab(), n)
		}
		return n, true
	}
	save := widget.NewButtonWithIcon(tr("Save"), theme.DocumentSaveIcon(), func() { write() })
	edit := widget.NewButtonWithIcon(tr("Save and edit"), theme.DocumentCreateIcon(), func() {
		if n, ok := write(); ok {
			a.editPath(f, f.Join(dir, n))
		}
	})
	runLabel := tr("Save and run in the terminal")
	if remote {
		runLabel = tr("Save and run on the server")
	}
	syntax := widget.NewLabel("")
	syntax.Wrapping = fyne.TextWrapWord
	syntax.Importance = widget.DangerImportance
	syntax.Hide()
	showSyntax := func(e string) {
		if e == "" {
			syntax.Hide()
			return
		}
		syntax.SetText(tr("The script does not parse: ") + e)
		syntax.Show()
	}
	// the text is checked here even for a server: only bash, Python or
	// PowerShell on this computer read it, nothing runs
	check := func(text string) {
		if strings.TrimSpace(text) == "" {
			return
		}
		go func() {
			e := scriptSyntaxError(lang.Ext, text)
			uiDo(func() { showSyntax(e) })
		}()
	}
	check(s.Script)
	var run *widget.Button
	run = widget.NewButtonWithIcon(runLabel, theme.MediaPlayIcon(), func() {
		if e := scriptSyntaxError(lang.Ext, body.Text); e != "" && run.Importance != widget.DangerImportance {
			// first press: say so; a second press runs it anyway
			showSyntax(e)
			run.Importance = widget.DangerImportance
			run.SetText(tr("Run anyway"))
			return
		}
		n, ok := write()
		if !ok {
			return
		}
		cmd := lang.run(n)
		if r, isRemote := f.(vfs.Runner); isRemote {
			a.showRemoteLog(r, dir, cmd, a.activePanel().reload)
			return
		}
		a.runInTerminal(f.(vfs.LocalPather).LocalPath(dir), cmd)
	})
	resetRun := func(r string) {
		run.SetText(runLabel)
		run.Importance = widget.HighImportance
		if r == "dangerous" {
			run.Importance = widget.DangerImportance
		}
		run.Refresh()
	}
	resetRun(s.Risk)
	fixB := widget.NewButtonWithIcon(trAI("Ask Claude to fix it (Ctrl+R)"), theme.ViewRefreshIcon(), nil)
	sd.askWhatsWrong = func(send func(string)) {
		what := newDlgEntry()
		what.SetPlaceHolder(tr("For example: the table shows \\t instead of spaces"))
		fd := dialog.NewForm(trAI("Ask Claude to fix it"), tr("Send"), tr("Cancel"),
			[]*widget.FormItem{widget.NewFormItem(tr("What is wrong?"), what)}, func(ok bool) {
				if p := strings.TrimSpace(what.Text); ok && p != "" {
					send(p)
				} else {
					a.win.Canvas().Focus(body)
				}
			}, a.win)
		what.onEnter = fd.Submit
		fd.Resize(fyne.NewSize(620, 160))
		showDialog(a.win, fd)
		a.win.Canvas().Focus(what)
	}
	fixB.OnTapped = func() {
		send := func(problem string) {
			fix(body.Text, problem, func(out aiScript) {
				if strings.TrimSpace(out.Script) == "" {
					note.SetText(fmt.Sprintf(trAI("Claude did not fix the script: %s"), out.Note))
					note.Show()
					a.win.Canvas().Focus(body)
					return
				}
				body.SetText(out.Script)
				expl.SetText(out.Explanation)
				setRisk(out.Risk)
				note.SetText(out.Note)
				note.Hidden = out.Note == ""
				note.Refresh()
				resetRun(out.Risk)
				showSyntax("")
				check(out.Script)
				a.win.Canvas().Focus(body)
			})
		}
		// a syntax error found here goes along as it is; otherwise the
		// user says what is wrong
		if e := scriptSyntaxError(lang.Ext, body.Text); e != "" {
			send("A syntax check before running (" + map[string]string{".sh": "bash -n", ".py": "Python's compiler", ".ps1": "PowerShell's parser"}[lang.Ext] + ") says:\n" + e)
			return
		}
		sd.askWhatsWrong(send)
	}
	if fix == nil || strings.TrimSpace(s.Script) == "" {
		fixB.Hide()
	}
	if !remote && !local {
		run.Disable() // an archive, a cloud: nowhere to run it
	}
	cancel := widget.NewButton(tr("Cancel"), func() { d.Hide() })
	if strings.TrimSpace(s.Script) == "" {
		save.Disable()
		edit.Disable()
		run.Disable()
		if s.Note == "" {
			note.SetText(trAI("Claude did not write a script for this."))
			note.Show()
		}
	}
	hint := widget.NewLabel(fmt.Sprintf(tr("Nothing runs until you press the button (Ctrl+Enter: %s). Esc: cancel"), runLabel))
	top := container.NewVBox(taskL, widget.NewForm(widget.NewFormItem(tr("File"), name)))
	bottom := container.NewVBox(expl, risk, note, syntax, hint, container.NewHBox(fixB, layout.NewSpacer(), cancel, save, edit, run))
	content := container.NewBorder(top, bottom, nil, nil, body)
	for _, e := range []*dlgEntry{name, body} {
		e.onEsc = func() { d.Hide() }
		e.ctrlEnter = func() { // the main button, as in the task's dialog
			if !run.Disabled() {
				run.OnTapped()
			}
		}
		e.ctrlKeys = map[fyne.KeyName]func(){fyne.KeyR: func() {
			if fixB.Visible() {
				fixB.OnTapped()
			}
		}}
	}
	d = dialog.NewCustomWithoutButtons(fmt.Sprintf(trAI("Script from Claude (%s)"), lang.Name), content, a.win)
	d.SetOnClosed(a.focusActive)
	d.Resize(fyne.NewSize(820, 640))
	showDialog(a.win, d)
	a.win.Canvas().Focus(body)
	sd.d, sd.name, sd.body, sd.save, sd.run, sd.fix, sd.note, sd.syntax = d, name, body, save, run, fixB, note, syntax
	return sd
}

// scriptSyntaxError checks a script without running it: bash -n, Python's
// parser, PowerShell's parser. "" when it parses, or when there is no
// checker for the language on this computer.
func scriptSyntaxError(ext, text string) string {
	var name string
	var args []string
	switch ext {
	case ".sh":
		name, args = "bash", []string{"-n"}
	case ".py":
		name, args = "python3", []string{"-c", "import ast,sys\ntry:\n ast.parse(sys.stdin.read())\nexcept SyntaxError as e:\n print('line %d: %s' % (e.lineno or 0, e.msg)); sys.exit(1)"}
		if runtime.GOOS == "windows" {
			name = "python"
		}
	case ".ps1":
		name, args = "powershell", []string{"-NoProfile", "-NonInteractive", "-Command",
			`$e=$null; [void][System.Management.Automation.Language.Parser]::ParseInput([Console]::In.ReadToEnd(),[ref]$null,[ref]$e); if ($e) { $e | Select-Object -First 3 | ForEach-Object { 'line ' + $_.Extent.StartLineNumber + ': ' + $_.Message }; exit 1 }`}
		if runtime.GOOS != "windows" {
			name = "pwsh"
		}
	default:
		return ""
	}
	bin, err := exec.LookPath(name)
	if err != nil {
		return ""
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, bin, args...)
	platform.HideWindow(cmd)
	cmd.Stdin = strings.NewReader(text)
	out, err := cmd.CombinedOutput()
	if err == nil || ctx.Err() != nil {
		return ""
	}
	msg := strings.TrimSpace(string(out))
	// "/usr/bin/bash: line 3: …" → "line 3: …"
	var lines []string
	for _, l := range strings.Split(msg, "\n") {
		if i := strings.Index(l, "bash: "); i >= 0 && !strings.Contains(l[:i], " ") {
			l = l[i+len("bash: "):]
		}
		lines = append(lines, l)
	}
	msg = strings.Join(lines, "\n")
	// a checker that is not really there answers too: bash.exe of WSL
	// with no distribution installed, the Microsoft Store's python.exe
	// ("Python was not found…"). Every real parser error names a line.
	if !syntaxLine.MatchString(msg) {
		return ""
	}
	return msg
}

// syntaxLine is how bash -n, Python's ast and PowerShell's parser (as
// asked above) name the place of an error.
var syntaxLine = regexp.MustCompile(`(?i)\bline \d+`)

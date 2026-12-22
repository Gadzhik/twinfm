package ui

import (
	"context"
	"errors"
	"fmt"
	"runtime"
	"strconv"
	"strings"
	"time"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/dialog"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"

	"twinfm/internal/maldoc"
	"twinfm/internal/sandbox"
	"twinfm/internal/vfs"
)

// Running a program cut off from the computer (bubblewrap on Linux).

// sandboxCommand is the command line offered for a file.
func sandboxCommand(name string) string {
	q := name
	if strings.ContainsAny(name, " \t\"'") {
		q = "'" + strings.ReplaceAll(name, "'", "") + "'"
	}
	switch low := strings.ToLower(name); {
	case strings.HasSuffix(low, ".sh"):
		return "sh " + q
	case strings.HasSuffix(low, ".py"):
		return "python3 " + q
	case strings.HasSuffix(low, ".js"):
		return "node " + q
	case strings.HasSuffix(low, ".pl"):
		return "perl " + q
	case strings.HasSuffix(low, ".jar"):
		return "java -jar " + q
	}
	return "./" + q
}

func (a *App) showSandbox() {
	if !sandbox.Available() {
		msg := tr("Running in a sandbox works on Linux only.")
		if runtime.GOOS == "linux" {
			msg = tr("Running in a sandbox needs bubblewrap: install the bubblewrap package (pacman -S bubblewrap, apt install bubblewrap, dnf install bubblewrap).")
		}
		a.showError(errors.New(msg))
		return
	}
	p := a.activePanel()
	t := p.tab()
	if t == nil {
		return
	}
	dir, ok := p.currentDirLocal()
	if !ok {
		a.showError(errors.New(tr("Open a folder on this computer.")))
		return
	}
	cmd := newDlgEntry()
	if e, has := t.current(); has && !e.IsDir {
		cmd.SetText(sandboxCommand(e.Name))
	}
	cmd.SetPlaceHolder(tr("for example ./setup.sh --help"))
	secs := newDlgEntry()
	secs.SetText("60")
	netw := widget.NewCheck(tr("Let it use the network"), nil)
	trace := widget.NewCheck(tr("Trace what it does (strace): programs, files, connections"), nil)
	if sandbox.CanTrace() {
		trace.SetChecked(true)
	} else {
		trace.Text = tr("Trace what it does: install strace first (pacman -S strace, apt install strace)")
		trace.Disable()
	}
	note := widget.NewLabel(fmt.Sprintf(tr("It runs with no network, no home folder, no display, no other programs to see, and can write only in a new empty folder. It can read the files of %s and the system's programs. A sandbox lowers the risk, it does not remove it: the system's kernel is shared."), dir))
	note.Wrapping = fyne.TextWrapWord
	d := dialog.NewForm(tr("Run in a sandbox"), tr("Run"), tr("Cancel"), []*widget.FormItem{
		widget.NewFormItem(tr("Command"), cmd),
		widget.NewFormItem(tr("Seconds"), secs),
		widget.NewFormItem("", netw),
		widget.NewFormItem("", trace),
		widget.NewFormItem("", note),
	}, func(ok bool) {
		if !ok {
			return
		}
		words := splitCommand(strings.TrimSpace(cmd.Text))
		if len(words) == 0 {
			a.showError(errors.New(tr("Write the command to run.")))
			return
		}
		n, err := strconv.Atoi(strings.TrimSpace(secs.Text))
		if err != nil || n < 1 || n > 3600 {
			a.showError(errors.New(tr("Seconds: a number from 1 to 3600.")))
			return
		}
		o := sandbox.Options{Dir: dir, Command: words, Network: netw.Checked, Limit: time.Duration(n) * time.Second, Trace: trace.Checked}
		a.runQuick(fmt.Sprintf(tr("Running in the sandbox, at most %d seconds…"), n), func() (func(), error) {
			r, err := sandbox.Run(context.Background(), o)
			if err != nil {
				return nil, err
			}
			return func() { a.sandboxDoc(p, strings.TrimSpace(cmd.Text), o, r) }, nil
		})
	}, a.win)
	d.Resize(fyne.NewSize(620, 420))
	armForm(a.win, d, cmd, cmd, secs)
}

func sandboxLines(cmd string, o sandbox.Options, r *sandbox.Result) []verifyLine {
	var out []verifyLine
	out = append(out, verifyLine{widget.MediumImportance, fmt.Sprintf(tr("Command: %s"), cmd)})
	if o.Network {
		out = append(out, verifyLine{widget.WarningImportance, tr("It could use the network.")})
	} else {
		out = append(out, verifyLine{widget.MediumImportance, tr("No network, no home folder, no other programs.")})
	}
	took := r.Took.Round(10 * time.Millisecond).String()
	switch {
	case r.TimedOut:
		out = append(out, verifyLine{widget.WarningImportance, fmt.Sprintf(tr("Stopped at the time limit (%s)."), o.Limit)})
	case r.Exit == 0:
		out = append(out, verifyLine{widget.SuccessImportance, fmt.Sprintf(tr("Finished with code 0 in %s."), took)})
	default:
		out = append(out, verifyLine{widget.WarningImportance, fmt.Sprintf(tr("Finished with code %d in %s."), r.Exit, took)})
	}
	if r.Trace != nil {
		out = append(out, traceLines(o, r)...)
	}
	if len(r.Files) == 0 {
		out = append(out, verifyLine{widget.MediumImportance, tr("It left no files.")})
	} else {
		var b strings.Builder
		fmt.Fprintf(&b, tr("It left %d files in %s:"), len(r.Files), r.Work)
		for i, f := range r.Files {
			if i == 200 {
				fmt.Fprintf(&b, "\n…")
				break
			}
			fmt.Fprintf(&b, "\n%s  %s", f.Path, humanSize(f.Size))
		}
		out = append(out, verifyLine{widget.MediumImportance, b.String()})
	}
	text := strings.ToValidUTF8(string(r.Output), "�")
	if text == "" {
		out = append(out, verifyLine{widget.MediumImportance, tr("No output.")})
	} else {
		head := fmt.Sprintf(tr("Output (%s):"), humanSize(int64(len(r.Output))))
		if r.Cut {
			head += " " + tr("only the first 1 MB is kept")
		}
		out = append(out, verifyLine{widget.MediumImportance, head + "\n" + text})
	}
	return out
}

func (a *App) sandboxDoc(p *Panel, cmd string, o sandbox.Options, r *sandbox.Result) {
	f := newDocFrame(a)
	lines := sandboxLines(cmd, o, r)
	low := func(b *widget.Button) *widget.Button { b.Importance = widget.LowImportance; return b }
	header, _ := docHeader(tr("Sandbox — ")+cmd,
		low(widget.NewButtonWithIcon(tr("Open the work folder"), theme.FolderOpenIcon(), func() {
			p.navigate(a.local, vfs.FromOS(r.Work), nil, "")
			p.showFiles()
		})),
		low(widget.NewButtonWithIcon(tr("Copy all"), theme.ContentCopyIcon(), func() {
			var b strings.Builder
			for _, l := range lines {
				b.WriteString(l.text + "\n\n")
			}
			a.fa.Clipboard().SetContent(b.String())
		})),
		low(widget.NewButtonWithIcon("", theme.ViewFullScreenIcon(), func() { f.toggleMaximize() })),
		low(widget.NewButtonWithIcon("", theme.CancelIcon(), f.Close)))
	box := container.NewVBox()
	for i, l := range lines {
		lb := widget.NewLabel(l.text)
		lb.Wrapping = fyne.TextWrapWord
		lb.Importance = l.imp
		if i == len(lines)-1 && len(r.Output) > 0 {
			lb.TextStyle = fyne.TextStyle{Monospace: true}
		}
		box.Add(lb)
	}
	f.owner = box
	f.SetContent(container.NewBorder(header, nil, nil, nil, container.NewVScroll(box)))
	f.onKey = func(ev *fyne.KeyEvent) {
		if ev.Name == fyne.KeyEscape {
			f.Close()
		}
	}
	p.other().openDoc(f)
	f.focus()
}

// traceLines tell what the trace shows the program did.
func traceLines(o sandbox.Options, r *sandbox.Result) []verifyLine {
	t := r.Trace
	var out []verifyLine
	add := func(imp widget.Importance, s string) { out = append(out, verifyLine{imp, s}) }
	list := func(head string, n int, items []string) {
		var b strings.Builder
		b.WriteString(fmt.Sprintf(head, n))
		for i, s := range items {
			if i == 200 {
				b.WriteString("\n…")
				break
			}
			b.WriteString("\n" + s)
		}
		add(widget.MediumImportance, b.String())
	}
	add(widget.MediumImportance, fmt.Sprintf(tr("What it did (strace). In the sandbox /sandbox/in is %s, /sandbox/work is %s. A program can notice it is traced and behave otherwise."), o.Dir, r.Work))
	for _, f := range t.Findings {
		imp := widget.WarningImportance
		if f.Level == maldoc.Bad {
			imp = widget.DangerImportance
		}
		args := make([]any, len(f.Args))
		for i, x := range f.Args {
			if s, ok := x.(string); ok {
				x = tr(s)
			}
			args[i] = x
		}
		add(imp, fmt.Sprintf(tr(f.Text), args...))
	}
	if len(t.Execs) > 0 {
		var items []string
		for _, e := range t.Execs {
			s := e.Path
			if len(e.Args) > 1 {
				s += "  " + strings.Join(e.Args[1:], " ")
			}
			if !e.OK {
				s += "  " + tr("(failed)")
			}
			items = append(items, s)
		}
		list(tr("Programs it started (%d):"), len(items), items)
	}
	if t.Processes > 0 {
		add(widget.MediumImportance, fmt.Sprintf(tr("Processes and threads it started: %d"), t.Processes))
	}
	if len(t.Read) > 0 {
		list(fmt.Sprintf(tr("Files it read (%%d), besides %d of the system's:"), t.System), len(t.Read), t.Read)
	} else if t.System > 0 {
		add(widget.MediumImportance, fmt.Sprintf(tr("It read %d of the system's files (libraries, settings) and none of its own."), t.System))
	}
	if len(t.Written) > 0 {
		list(tr("Files it wrote (%d):"), len(t.Written), t.Written)
	}
	if len(t.Deleted) > 0 {
		list(tr("Files it deleted (%d):"), len(t.Deleted), t.Deleted)
	}
	if len(t.Renamed) > 0 {
		var items []string
		for _, p := range t.Renamed {
			items = append(items, p[0]+"  →  "+p[1])
		}
		list(tr("Files it renamed (%d):"), len(items), items)
	}
	if len(t.Refused) > 0 {
		list(tr("Changes the sandbox refused (%d):"), len(t.Refused), t.Refused)
	}
	if len(t.Connects) > 0 {
		var items []string
		for _, c := range t.Connects {
			s := c.To + "  " + tr("connected")
			if !c.OK {
				s = c.To + "  " + fmt.Sprintf(tr("failed (%s)"), c.Err)
			}
			items = append(items, s)
		}
		list(tr("Connections it tried (%d):"), len(items), items)
	}
	if len(t.Execs) == 0 && len(t.Read) == 0 && len(t.Written) == 0 && len(t.Connects) == 0 && len(t.Deleted) == 0 {
		add(widget.MediumImportance, tr("The trace shows no program started, no file of its own read or written and no connection."))
	}
	if r.TraceCut {
		add(widget.WarningImportance, tr("The trace was longer than 32 MB: what came after is not told."))
	}
	return out
}

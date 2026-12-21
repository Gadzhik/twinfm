package ui

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"

	"twinfm/internal/autostart"
	"twinfm/internal/vfs"
)

// What starts by itself: autostart files, enabled services, cron, the
// window manager's start lines, shell start files, SSH keys,
// ld.so.preload; on Windows the Run keys and Startup folders. Entries
// with hints come first.

// autostartEnv is where to look; overridable in tests.
var autostartEnv = func() autostart.Env {
	home, _ := os.UserHomeDir()
	env := autostart.Env{Home: home, Root: "/"}
	if runtime.GOOS != "windows" {
		env.Crontab = func() (string, error) {
			if _, err := exec.LookPath("crontab"); err != nil {
				return "", err
			}
			b, err := exec.Command("crontab", "-l").Output()
			return string(b), err
		}
	}
	return env
}

var hintText = map[string]string{
	autostart.HintTemp:      "runs from a temporary folder",
	autostart.HintDownloads: "runs from Downloads",
	autostart.HintHidden:    "runs a hidden file or one in a hidden folder",
	autostart.HintPipeShell: "pipes a download into a shell",
	autostart.HintEncoded:   "decodes and runs hidden text (base64, eval)",
	autostart.HintNetShell:  "opens a shell over the network",
	autostart.HintPreload:   "loads a library into every program (LD_PRELOAD)",
	autostart.HintMissing:   "the program it runs is missing",
	autostart.HintRecent:    "changed in the last 7 days",
	autostart.HintPowerShel: "runs hidden or encoded PowerShell",
	autostart.HintCommand:   "the key is limited to a command",
}

type autostartView struct {
	a       *App
	frame   *docFrame
	all     []autostart.Entry
	shown   []autostart.Entry
	sel     int
	onlyOwn *widget.Check
	list    *docList
	summary *widget.Label
}

func (a *App) showAutostart() {
	p := a.activePanel()
	v := &autostartView{a: a}
	f := newDocFrame(a)
	f.owner = v
	v.frame = f
	low := func(b *widget.Button) *widget.Button { b.Importance = widget.LowImportance; return b }
	v.onlyOwn = widget.NewCheck(tr("Hide what came with the system"), nil)
	v.onlyOwn.Checked = true
	v.onlyOwn.OnChanged = func(bool) { v.filter(); f.Unfocus() }
	header, _ := docHeader(tr("What starts by itself"),
		v.onlyOwn,
		low(widget.NewButtonWithIcon(tr("Read again"), theme.ViewRefreshIcon(), v.load)),
		low(widget.NewButtonWithIcon("", theme.ViewFullScreenIcon(), func() { f.toggleMaximize() })),
		low(widget.NewButtonWithIcon("", theme.CancelIcon(), f.Close)))
	v.summary = widget.NewLabel("")
	v.summary.Wrapping = fyne.TextWrapWord
	v.list = newDocList(f,
		func() int { return len(v.shown) },
		func() fyne.CanvasObject { return newAutostartRow() },
		func(i widget.ListItemID, o fyne.CanvasObject) { o.(*autostartRow).set(v.shown[i]) },
	)
	v.list.OnSelected = func(i widget.ListItemID) { v.sel = i; f.Unfocus() }
	f.SetContent(container.NewBorder(header, v.summary, nil, nil, v.list))
	f.onKey = v.key
	p.other().openDoc(f)
	f.focus()
	v.load()
}

func (v *autostartView) load() {
	v.all = autostart.List(autostartEnv())
	v.filter()
}

func (v *autostartView) filter() {
	var hinted, rest []autostart.Entry
	for _, e := range v.all {
		if v.onlyOwn.Checked && !e.Local && len(e.Hints) == 0 {
			continue
		}
		if len(e.Hints) > 0 && e.Enabled {
			hinted = append(hinted, e)
		} else {
			rest = append(rest, e)
		}
	}
	v.shown = append(hinted, rest...)
	v.sel = 0
	v.list.Refresh()
	if len(v.shown) > 0 {
		v.list.Select(0)
	}
	n := 0
	for _, e := range v.all {
		if len(e.Hints) > 0 && e.Enabled {
			n++
		}
	}
	s := fmt.Sprintf(tr("%d entries, %d worth a look (first). Hints are not verdicts: check where an entry came from before removing it."), len(v.all), n)
	if v.onlyOwn.Checked {
		s += fmt.Sprintf(tr(" %d that came with the system are hidden."), len(v.all)-len(v.shown))
	}
	v.summary.SetText(s + tr("   Enter: show the file in the panel   F3: view it   Esc: close"))
}

func (v *autostartView) current() (autostart.Entry, bool) {
	if v.sel < 0 || v.sel >= len(v.shown) {
		return autostart.Entry{}, false
	}
	return v.shown[v.sel], true
}

func (v *autostartView) reveal() {
	e, ok := v.current()
	if !ok || e.File == "" {
		return
	}
	p := v.frame.panel.other()
	p.showFiles()
	p.navigate(v.a.local, vfs.FromOS(filepath.Dir(e.File)), nil, filepath.Base(e.File))
	p.focus()
}

func (v *autostartView) view() {
	e, ok := v.current()
	if !ok || e.File == "" {
		return
	}
	p := vfs.FromOS(e.File)
	if st, err := v.a.local.Stat(p); err == nil && !st.IsDir {
		v.a.openViewer(v.a.local, p, st)
	}
}

func (v *autostartView) key(ev *fyne.KeyEvent) {
	switch ev.Name {
	case fyne.KeyEscape:
		v.frame.Close()
	case fyne.KeyUp, fyne.KeyDown, fyne.KeyPageUp, fyne.KeyPageDown:
		if len(v.shown) == 0 {
			return
		}
		d := map[fyne.KeyName]int{fyne.KeyUp: -1, fyne.KeyDown: 1, fyne.KeyPageUp: -10, fyne.KeyPageDown: 10}[ev.Name]
		v.sel = max(0, min(len(v.shown)-1, v.sel+d))
		v.list.Select(v.sel)
		v.list.ScrollTo(v.sel)
	case fyne.KeyReturn, fyne.KeyEnter:
		v.reveal()
	case fyne.KeyF3:
		v.view()
	}
}

type autostartRow struct {
	widget.BaseWidget
	name, cmd, hints *widget.Label
}

func newAutostartRow() *autostartRow {
	r := &autostartRow{name: widget.NewLabel(""), cmd: widget.NewLabel(""), hints: widget.NewLabel("")}
	r.name.TextStyle.Bold = true
	r.name.Truncation = fyne.TextTruncateEllipsis
	r.cmd.Truncation = fyne.TextTruncateEllipsis
	r.cmd.TextStyle.Monospace = true
	r.hints.Importance = widget.WarningImportance
	r.hints.Truncation = fyne.TextTruncateEllipsis
	r.ExtendBaseWidget(r)
	return r
}

func (r *autostartRow) CreateRenderer() fyne.WidgetRenderer {
	return widget.NewSimpleRenderer(container.NewVBox(r.name, r.cmd, r.hints))
}

func (r *autostartRow) set(e autostart.Entry) {
	name := tr(e.Source) + ":  " + e.Name
	if !e.Enabled {
		name += tr("   (turned off)")
		r.name.Importance = widget.LowImportance
	} else {
		r.name.Importance = widget.MediumImportance
	}
	if e.Local {
		name += tr("   (added here)")
	}
	r.name.SetText(name)
	r.cmd.SetText(e.Command)
	var hs []string
	for _, h := range e.Hints {
		hs = append(hs, tr(hintText[h]))
	}
	r.hints.SetText(strings.Join(hs, "; "))
	if len(hs) == 0 {
		r.hints.Hide()
	} else {
		r.hints.Show()
	}
}

package ui

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"regexp"
	"strings"
	"time"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"

	"twinfm/internal/vfs"
)

const (
	logTail     = 512 << 10 // read from the end when the view opens
	logStep     = 4 << 20   // most read in one poll
	logMaxLines = 200000    // older lines are dropped
	logAskLines = 300       // lines sent to Claude
)

// Line kinds, for colours and counts.
const (
	logNormal = iota
	logDebug
	logWarn
	logError
	logMark // a note of the viewer itself (file truncated…)
)

var (
	logErrRe   = regexp.MustCompile(`(?i)\b(error|err|fatal|panic|crit(ical)?|emerg|alert|exception|fail(ed|ure)?|traceback)\b`)
	logWarnRe  = regexp.MustCompile(`(?i)\b(warn(ing)?)\b`)
	logDebugRe = regexp.MustCompile(`(?i)\b(debug|trace|verbose)\b`)
)

// ansiRe matches terminal escape sequences (colours, cursor moves) that
// programs write into logs.
var ansiRe = regexp.MustCompile(`\x1b(\[[0-9;?]*[ -/]*[@-~]|\][^\x07\x1b]*(\x07|\x1b\\)|[@-Z\\-_])`)

// newLogLine cleans a raw line (line end, tabs, terminal colours) and
// guesses its level.
func newLogLine(l string) logLine {
	l = strings.TrimSuffix(l, "\r")
	if strings.IndexByte(l, 0x1b) >= 0 {
		l = ansiRe.ReplaceAllString(l, "")
	}
	l = strings.ReplaceAll(l, "\t", "    ")
	return logLine{text: l, level: logLevel(l)}
}

// logLevel guesses a line's level from its start.
func logLevel(s string) int {
	if len(s) > 240 {
		s = s[:240]
	}
	switch {
	case logErrRe.MatchString(s):
		return logError
	case logWarnRe.MatchString(s):
		return logWarn
	case logDebugRe.MatchString(s):
		return logDebug
	}
	return logNormal
}

type logLine struct {
	text  string
	level int
}

// logView follows a growing file, like tail -f.
type logView struct {
	a      *App
	frame  *docFrame
	srcs   []*logSrc // files followed, or none for a command
	title  string    // what is followed, for the header and Claude
	name   string    // short form, for the conversation's title
	every  time.Duration
	ctx    context.Context
	cancel context.CancelFunc

	// owned by the UI thread
	lines   []logLine
	shown   []int // indices into lines that pass the filter
	filter  string
	re      *regexp.Regexp
	useRe   bool
	level   int // the least level shown: logNormal shows all
	follow  bool
	paused  bool
	pending []logLine // read while paused
	errs    int
	warns   int
	dropped int

	list    *docList
	status  *widget.Label
	filterE *dlgEntry
	pauseB  *widget.Button
	followC *widget.Check
}

// logSrc is one followed file; owned by the reader goroutine.
type logSrc struct {
	fs      vfs.FS
	path    string
	prefix  string // "name: " when several files are followed
	off     int64
	partial string
	id      os.FileInfo // a local file's identity, to see it replaced
}

// followLog follows the selected files, or the file under the cursor.
func (a *App) followLog() {
	p := a.activePanel()
	t := p.tab()
	var paths []string
	for _, it := range p.selectedItems() {
		if !it.Entry.IsDir {
			paths = append(paths, t.fs.Join(t.path, it.Entry.Name))
		}
	}
	if len(paths) == 0 {
		a.info(tr("Follow log"), tr("Put the cursor on a file."))
		return
	}
	a.showLog(t.fs, paths...)
}

// showLog follows the files; lines of several files get their names.
func (a *App) showLog(f vfs.FS, paths ...string) *logView {
	v := &logView{a: a, follow: true, every: 500 * time.Millisecond,
		title: locDisplay(f, paths[0]), name: vfs.Base(paths[0])}
	for _, p := range paths {
		s := &logSrc{fs: f, path: p}
		if len(paths) > 1 {
			s.prefix = vfs.Base(p) + ": "
		}
		v.srcs = append(v.srcs, s)
	}
	if len(paths) > 1 {
		names := make([]string, len(paths))
		for i, p := range paths {
			names[i] = vfs.Base(p)
		}
		v.title = locDisplay(f, f.Parent(paths[0])) + ": " + strings.Join(names, ", ")
		v.name = fmt.Sprintf(tr("%d logs"), len(paths))
	}
	if _, local := f.(*vfs.Local); !local {
		v.every = 2 * time.Second // a server: ask less often
	}
	v.ctx, v.cancel = context.WithCancel(context.Background())
	return a.openLogView(v, v.run)
}

// showCommandLog follows the output of a command (stdout and stderr),
// e.g. `docker logs -f`. mk makes the command bound to the view's context:
// closing the view ends it.
func (a *App) showCommandLog(title, name string, mk func(ctx context.Context) *exec.Cmd) *logView {
	v := &logView{a: a, follow: true, title: title, name: name}
	v.ctx, v.cancel = context.WithCancel(context.Background())
	return a.openLogView(v, func() { v.runCommand(mk(v.ctx)) })
}

// showRemoteLog runs cmdline on the server r, in dir, with its output in
// the other panel; closing the view stops it. done (may be nil) runs on
// the UI thread when it ends.
func (a *App) showRemoteLog(r vfs.Runner, dir, cmdline string, done func()) *logView {
	v := &logView{a: a, follow: true, title: r.Where() + ": " + cmdline, name: cmdline}
	v.ctx, v.cancel = context.WithCancel(context.Background())
	return a.openLogView(v, func() {
		v.runProc(func(out io.Writer) (func() error, error) {
			wait, err := r.Run(v.ctx, dir, cmdline, out)
			if err != nil || done == nil {
				return wait, err
			}
			return func() error {
				err := wait()
				uiDo(done)
				return err
			}, nil
		})
	})
}

func (a *App) openLogView(v *logView, run func()) *logView {
	fr := newDocFrame(a)
	fr.owner = v
	v.frame = fr
	fr.onClosed = v.cancel
	low := func(label string, icon fyne.Resource, fn func()) *widget.Button {
		b := widget.NewButtonWithIcon(label, icon, func() { fn(); v.focusFilter() })
		b.Importance = widget.LowImportance
		return b
	}
	v.pauseB = low(tr("Pause"), theme.MediaPauseIcon(), v.togglePause)
	askB := widget.NewButtonWithIcon(trAI("Ask Claude (Ctrl+I)"), theme.QuestionIcon(), func() { v.askClaude() })
	askB.Importance = widget.LowImportance
	header, _ := docHeader(tr("Log — ")+v.title,
		v.pauseB,
		low(tr("Clear"), theme.ContentClearIcon(), v.clear),
		askB,
		low("", theme.ViewFullScreenIcon(), func() { fr.toggleMaximize() }),
		low("", theme.CancelIcon(), fr.Close))
	v.list = newDocList(v.frame, func() int { return len(v.shown) },
		func() fyne.CanvasObject {
			l := widget.NewLabel("")
			l.TextStyle.Monospace = true
			l.Truncation = fyne.TextTruncateEllipsis
			return l
		},
		func(i widget.ListItemID, o fyne.CanvasObject) {
			if i >= len(v.shown) {
				return
			}
			ln := v.lines[v.shown[i]]
			l := o.(*widget.Label)
			l.Importance = map[int]widget.Importance{logDebug: widget.LowImportance, logWarn: widget.WarningImportance,
				logError: widget.DangerImportance, logMark: widget.HighImportance}[ln.level]
			l.TextStyle.Italic = ln.level == logMark
			l.SetText(ln.text)
		})
	v.list.OnSelected = func(widget.ListItemID) {
		// reading something: stop jumping to the end
		v.setFollow(false)
		v.focusFilter()
	}
	v.filterE = newDlgEntry()
	v.filterE.SetPlaceHolder(tr("Filter: show only lines with this text"))
	v.filterE.OnChanged = func(s string) { v.filter = s; v.compile(); v.refilter() }
	v.filterE.onEsc = fr.Close
	v.filterE.ctrlKeys = map[fyne.KeyName]func(){fyne.KeyI: func() { v.askClaude() }}
	v.filterE.keys = map[fyne.KeyName]func(){
		fyne.KeyPageUp:   func() { v.setFollow(false); v.list.ScrollToOffset(v.list.GetScrollOffset() - v.list.Size().Height*0.9) },
		fyne.KeyPageDown: func() { v.list.ScrollToOffset(v.list.GetScrollOffset() + v.list.Size().Height*0.9) },
		fyne.KeyF10:      fr.Close,
	}
	reC := widget.NewCheck(tr("Regular expression"), func(on bool) { v.useRe = on; v.compile(); v.refilter(); v.focusFilter() })
	levelS := widget.NewSelect([]string{tr("All lines"), tr("Warnings and errors"), tr("Errors only")}, nil)
	levelS.SetSelectedIndex(0)
	levelS.OnChanged = func(string) {
		v.level = []int{logNormal, logWarn, logError}[max(0, levelS.SelectedIndex())]
		v.refilter()
		v.focusFilter()
	}
	v.followC = widget.NewCheck(tr("Follow the end"), nil)
	v.followC.SetChecked(true) // before the callback: the widgets are not shown yet
	v.followC.OnChanged = func(on bool) { v.setFollow(on); v.focusFilter() }
	v.status = widget.NewLabel("")
	v.status.Truncation = fyne.TextTruncateEllipsis
	top := container.NewBorder(nil, nil, nil, container.NewHBox(levelS, reC, v.followC), v.filterE)
	fr.SetContent(container.NewBorder(container.NewVBox(header, top), v.status, nil, nil, v.list))
	fr.focusObj = v.filterE
	fr.shortcuts["Ctrl+End"] = func() { v.setFollow(true) }
	a.activePanel().other().openDoc(fr)
	fr.focus()
	v.updateStatus()
	go run()
	return v
}

// runCommand feeds the command's output to the view, a batch every 100 ms.
func (v *logView) runCommand(cmd *exec.Cmd) {
	v.runProc(func(out io.Writer) (func() error, error) {
		cmd.Stdout, cmd.Stderr = out, out
		if err := cmd.Start(); err != nil {
			return nil, err
		}
		return cmd.Wait, nil
	})
}

// runProc shows the output of something started by start (a local
// process, a command on a server) until it ends.
func (v *logView) runProc(start func(out io.Writer) (wait func() error, err error)) {
	pr, pw := io.Pipe()
	wait, err := start(pw)
	if err != nil {
		v.feed([]logLine{{text: "— " + err.Error() + " —", level: logMark}})
		return
	}
	began := time.Now()
	go func() {
		err := wait()
		took := time.Since(began).Round(100 * time.Millisecond).String()
		msg := fmt.Sprintf(tr("done in %s"), took)
		if err != nil && v.ctx.Err() == nil {
			msg = "\x01" + fmt.Sprintf(tr("failed: %s (%s)"), err, took) // \x01: shown as an error
		}
		pw.CloseWithError(errors.New(msg))
	}()
	lines := make(chan string, 1024)
	go func() {
		sc := bufio.NewScanner(pr)
		sc.Buffer(make([]byte, 64<<10), 4<<20)
		for sc.Scan() {
			lines <- strings.TrimSuffix(sc.Text(), "\r") // a terminal's line ends
		}
		if err := sc.Err(); err != nil && v.ctx.Err() == nil {
			lines <- "\x00" + err.Error()
		}
		close(lines)
	}()
	tick := time.NewTicker(100 * time.Millisecond)
	defer tick.Stop()
	var batch []logLine
	for {
		select {
		case l, ok := <-lines:
			if !ok {
				v.feed(batch)
				return
			}
			if strings.HasPrefix(l, "\x00") {
				lvl, text := logMark, l[1:]
				if strings.HasPrefix(text, "\x01") {
					lvl, text = logError, text[1:]
				}
				batch = append(batch, logLine{text: "— " + text + " —", level: lvl})
				continue
			}
			batch = append(batch, newLogLine(l))
		case <-tick.C:
			v.feed(batch)
			batch = nil
		case <-v.ctx.Done():
			return
		}
	}
}

// feed hands lines to the UI thread.
func (v *logView) feed(lines []logLine) {
	if len(lines) == 0 {
		return
	}
	uiDo(func() {
		if v.ctx.Err() == nil {
			v.add(lines)
		}
	})
}

func (v *logView) focusFilter() { v.a.win.Canvas().Focus(v.filterE) }

func (v *logView) setFollow(on bool) {
	v.follow = on
	if v.followC.Checked != on {
		v.followC.SetChecked(on)
	}
	if on {
		v.list.UnselectAll()
		v.list.ScrollToBottom()
	}
}

func (v *logView) togglePause() {
	v.paused = !v.paused
	if v.paused {
		v.pauseB.SetText(tr("Resume"))
		v.pauseB.SetIcon(theme.MediaPlayIcon())
	} else {
		v.pauseB.SetText(tr("Pause"))
		v.pauseB.SetIcon(theme.MediaPauseIcon())
		lines := v.pending
		v.pending = nil
		v.add(lines)
	}
	v.updateStatus()
}

// clear forgets the lines read so far; new ones still come.
func (v *logView) clear() {
	v.lines, v.shown = nil, nil
	v.errs, v.warns, v.dropped = 0, 0, 0
	v.list.Refresh()
	v.updateStatus()
}

func (v *logView) compile() {
	v.re = nil
	if v.useRe && v.filter != "" {
		re, err := regexp.Compile("(?i)" + v.filter)
		if err == nil {
			v.re = re
		}
	}
}

// keep tells whether a line passes the level and the filter.
func (v *logView) keep(l logLine) bool {
	return l.level == logMark || (l.level >= v.level && v.match(l.text))
}

func (v *logView) match(s string) bool {
	switch {
	case v.filter == "":
		return true
	case v.useRe:
		return v.re != nil && v.re.MatchString(s)
	}
	return strings.Contains(strings.ToLower(s), strings.ToLower(v.filter))
}

func (v *logView) refilter() {
	v.shown = v.shown[:0]
	for i, l := range v.lines {
		if v.keep(l) {
			v.shown = append(v.shown, i)
		}
	}
	v.list.UnselectAll()
	v.list.Refresh()
	if v.follow {
		v.list.ScrollToBottom()
	}
	v.updateStatus()
}

// add appends lines read from the file (UI thread).
func (v *logView) add(lines []logLine) {
	if v.paused {
		v.pending = append(v.pending, lines...)
		v.updateStatus()
		return
	}
	if len(lines) == 0 {
		return
	}
	for _, l := range lines {
		switch l.level {
		case logError:
			v.errs++
		case logWarn:
			v.warns++
		}
		v.lines = append(v.lines, l)
		if v.keep(l) {
			v.shown = append(v.shown, len(v.lines)-1)
		}
	}
	if over := len(v.lines) - logMaxLines; over > 0 {
		over += logMaxLines / 10 // drop in chunks, not line by line
		v.lines = append([]logLine(nil), v.lines[over:]...)
		v.dropped += over
		v.refilter()
		return
	}
	v.list.Refresh()
	if v.follow {
		v.list.ScrollToBottom()
	}
	v.updateStatus()
}

func (v *logView) updateStatus() {
	s := fmt.Sprintf(tr("%d lines"), len(v.lines))
	if v.filter != "" || v.level != logNormal {
		s = fmt.Sprintf(tr("%d of %d lines"), len(v.shown), len(v.lines))
		if v.useRe && v.re == nil {
			s += "  " + tr("(not a valid regular expression)")
		}
	}
	s += fmt.Sprintf(tr("   ·   errors: %d   warnings: %d"), v.errs, v.warns)
	if v.dropped > 0 {
		s += fmt.Sprintf(tr("   ·   %d older lines dropped"), v.dropped)
	}
	if v.paused {
		s += "   ·   " + fmt.Sprintf(tr("paused: %d new lines wait"), len(v.pending))
	}
	v.status.SetText(s + "   ·   " + trAI("Ctrl+End: follow the end   Ctrl+I: ask Claude   Esc: close"))
}

// run reads the end of the files, then what is added to them.
func (v *logView) run() {
	first := true
	for {
		var lines []logLine
		for _, s := range v.srcs {
			got, err := s.poll(first)
			if err != nil {
				msg := err.Error()
				if errors.Is(err, errLogGone) {
					msg = tr("the file is gone; waiting for it to come back")
				}
				got = append(got, logLine{text: "— " + msg + " —", level: logMark})
			}
			for _, l := range got {
				if s.prefix != "" {
					if l.level == logMark {
						l.text = "— " + s.prefix + strings.TrimPrefix(l.text, "— ")
					} else {
						l.text = s.prefix + l.text
					}
				}
				lines = append(lines, l)
			}
		}
		first = false
		if v.ctx.Err() != nil {
			return
		}
		if len(lines) > 0 {
			uiDo(func() {
				if v.ctx.Err() == nil {
					v.add(lines)
				}
			})
		}
		select {
		case <-v.ctx.Done():
			return
		case <-time.After(v.every):
		}
	}
}

var errLogGone = errors.New("the file is gone; waiting for it to come back")

// poll reads what was added since the last call. The first call starts
// logTail bytes before the end.
func (v *logSrc) poll(first bool) ([]logLine, error) {
	e, err := v.fs.Stat(v.path)
	if err != nil {
		if v.off == -1 {
			return nil, nil // already said
		}
		v.off, v.partial = -1, ""
		return nil, errLogGone
	}
	wasGone := v.off == -1
	var out []logLine
	replaced := false
	if _, local := v.fs.(*vfs.Local); local {
		if id, err := os.Stat(v.path); err == nil {
			// On Windows Stat reads the file's id only when SameFile first
			// needs it, by path: kept lazy, the old id would be read from the
			// new file of the same name and a rotation never seen. Load it now.
			os.SameFile(id, id)
			replaced = v.id != nil && !os.SameFile(v.id, id)
			v.id = id
		}
	}
	switch {
	case first:
		v.off = max(0, e.Size-logTail)
		if v.off > 0 {
			out = append(out, logLine{text: fmt.Sprintf(tr("— the first %s are not shown —"), humanSize(v.off)), level: logMark})
		}
	case v.off == -1:
		v.off = 0
		out = append(out, logLine{text: tr("— the file is back —"), level: logMark})
	case replaced && v.off > 0:
		v.off, v.partial = 0, ""
		out = append(out, logLine{text: tr("— a new file in its place (rotated): reading it from the start —"), level: logMark})
	case e.Size < v.off:
		v.off, v.partial = 0, ""
		out = append(out, logLine{text: tr("— the file was truncated or rotated: reading it from the start —"), level: logMark})
	case e.Size == v.off:
		return nil, nil
	}
	start := v.off
	r, err := v.fs.Open(v.path)
	if errors.Is(err, fs.ErrNotExist) {
		// removed between the Stat and here: on Windows a file being
		// deleted still answers Stat (and, its id unread, looked replaced)
		v.off, v.partial, v.id = -1, "", nil
		if wasGone {
			return nil, nil // already said
		}
		return nil, errLogGone
	}
	if err != nil {
		return out, err
	}
	defer r.Close()
	if start > 0 {
		s, ok := r.(io.Seeker)
		if !ok {
			return out, errors.New(tr("this file system cannot read from the middle of a file"))
		}
		if _, err := s.Seek(start, io.SeekStart); err != nil {
			return out, err
		}
	}
	b, err := io.ReadAll(io.LimitReader(r, logStep))
	if err != nil {
		return out, err
	}
	v.off += int64(len(b))
	text := v.partial + string(b)
	if first && start > 0 {
		// the read started inside a line
		if i := strings.IndexByte(text, '\n'); i >= 0 {
			text = text[i+1:]
		}
	}
	parts := strings.Split(text, "\n")
	v.partial = parts[len(parts)-1] // no line end yet: wait for the rest
	for _, l := range parts[:len(parts)-1] {
		out = append(out, newLogLine(l))
	}
	return out, nil
}

// askClaude sends the lines in view (the filtered ones, if a filter is
// set), up to logAskLines from the end, to a conversation with Claude.
func (v *logView) askClaude() *askView {
	idx := v.shown
	if len(idx) > logAskLines {
		idx = idx[len(idx)-logAskLines:]
	}
	if len(idx) == 0 {
		v.a.info(trAI("Ask Claude"), tr("There are no lines to send."))
		return nil
	}
	var sb strings.Builder
	what := fmt.Sprintf(tr("the last %d lines of the log"), len(idx))
	if v.filter != "" {
		what = fmt.Sprintf(tr("the last %d lines of the log that match the filter"), len(idx))
	}
	fmt.Fprintf(&sb, "<log source=%q lines=\"%d\" errors=\"%d\" warnings=\"%d\"", v.title, len(v.lines), v.errs, v.warns)
	if v.filter != "" {
		fmt.Fprintf(&sb, " filter=%q", v.filter)
	}
	sb.WriteString(">\n")
	if len(idx) < len(v.shown) {
		fmt.Fprintf(&sb, "(only the last %d lines are shown)\n", len(idx))
	}
	for _, i := range idx {
		sb.WriteString(v.lines[i].text)
		sb.WriteByte('\n')
	}
	sb.WriteString("</log>\n")
	ask := v.a.showAsk(v.name, sb.String(), what)
	ask.input.SetText(tr("What went wrong here, and how do I fix it?"))
	return ask
}

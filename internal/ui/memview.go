package ui

import (
	"context"
	"debug/elf"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"

	"twinfm/internal/maldoc"
	"twinfm/internal/memdump"
)

// The memory of a process: its map with the signs of code not loaded from
// a file, a dump into a file, and what a Linux dump holds.

// showMemDump: on a core dump under the cursor, look inside it; otherwise
// open the processes, where Ctrl+M opens a process's memory.
func (a *App) showMemDump() {
	p := a.activePanel()
	if t := p.tab(); t != nil {
		if dir, ok := p.currentDirLocal(); ok {
			if e, has := t.current(); has && !e.IsDir && isCore(filepath.Join(dir, e.Name)) {
				a.analyzeDump(p, filepath.Join(dir, e.Name))
				return
			}
		}
	}
	v := a.openProcesses()
	v.showNote(tr("Select a process and press Ctrl+M to see its memory"))
}

func isCore(path string) bool {
	f, err := elf.Open(path)
	if err != nil {
		return false
	}
	defer f.Close()
	return f.Type == elf.ET_CORE
}

func (a *App) analyzeDump(p *Panel, path string) {
	a.runQuick(fmt.Sprintf(tr("Looking into %s…"), filepath.Base(path)), func() (func(), error) {
		r, _, err := memdump.Analyze(path)
		if err != nil {
			return nil, err
		}
		return func() {
			a.maldocDoc(p, path, []*maldoc.Report{r}, 1, docLook{
				title:   tr("Memory dump — "),
				summary: tr("Dumps read: %d. Dangerous signs: %d. To look at: %d."),
				help:    tr("Read from the program's own memory, not from the files it loaded. The dump can also be checked with Scan for malware (YARA rules). Q moves it into quarantine."),
				empty:   tr("Nothing found in the program's own memory."),
			})
		}, nil
	})
}

// noRightText says why the memory cannot be read and what would allow it.
func noRightText(e *memdump.ErrNoRight) string {
	if runtime.GOOS == "windows" {
		return tr("Windows does not let this user read that process. Run TwinFM as administrator; protected processes cannot be read at all.")
	}
	switch e.Scope {
	case 1:
		return tr("Linux lets a program read another one's memory only if it started it (kernel.yama.ptrace_scope = 1). To dump this process run TwinFM as root, or allow it until the next restart with: sudo sysctl kernel.yama.ptrace_scope=0 — and set it back to 1 afterwards.")
	case 2:
		return tr("On this system only root may read another program's memory (kernel.yama.ptrace_scope = 2): run TwinFM as root.")
	case 3:
		return tr("This system lets nobody read another program's memory until the next restart (kernel.yama.ptrace_scope = 3).")
	}
	return tr("The system does not let this user read that process: it belongs to another user, or it is protected. Run TwinFM as root.")
}

func (v *procView) memory() {
	pr, ok := v.current()
	if !ok {
		return
	}
	a := v.a
	dir, ok := v.frame.panel.other().currentDirLocal()
	if !ok {
		dir, _ = os.UserHomeDir()
	}
	a.memoryDoc(v.frame.panel, int(pr.PID), pr.Name, dir)
}

func (a *App) memoryDoc(host *Panel, pid int, name, dumpDir string) {
	regs, rerr := memdump.Regions(pid)
	f := newDocFrame(a)
	var rows []mailRow
	head := func(s string) { rows = append(rows, mailRow{text: s, head: true}) }
	switch {
	case errors.Is(rerr, memdump.ErrUnsupported):
		rows = append(rows, mailRow{text: tr("The memory map is read on Linux only; the dump works here too.")})
	case rerr != nil:
		rows = append(rows, mailRow{text: fmt.Sprintf(tr("The memory map cannot be read: %v"), rerr), imp: widget.WarningImportance})
	default:
		head(tr("Signs"))
		fs := memdump.Look(regs)
		if len(fs) == 0 {
			rows = append(rows, mailRow{text: "      " + tr("all code in it was loaded from files")})
		}
		for _, x := range fs {
			rows = append(rows, mailFindingRow(x, "      "))
		}
		var total, x uint64
		for _, r := range regs {
			total += r.Size()
			if r.Exec() {
				x += r.Size()
			}
		}
		head(fmt.Sprintf(tr("Regions (%d), %s in all, %s can run code"), len(regs), humanSize(int64(total)), humanSize(int64(x))))
		for i, r := range regs {
			if i == 3000 {
				rows = append(rows, mailRow{text: "      …"})
				break
			}
			imp := widget.MediumImportance
			if r.Exec() && r.Anonymous() && !r.Kernel() {
				imp = widget.WarningImportance
			}
			path := r.Path
			if path == "" {
				path = tr("(its own memory)")
			}
			rows = append(rows, mailRow{text: fmt.Sprintf("      %012x  %s  %9s  %s", r.Start, r.Perms, humanSize(int64(r.Size())), path), imp: imp,
				detail: fmt.Sprintf("%x-%x %s %x %s", r.Start, r.End, r.Perms, r.Offset, r.Path)})
		}
	}
	detail := widget.NewLabel("")
	detail.Wrapping = fyne.TextWrapWord
	detail.TextStyle = fyne.TextStyle{Monospace: true}
	list := newDocList(f,
		func() int { return len(rows) },
		func() fyne.CanvasObject {
			l := widget.NewLabel("")
			l.Truncation = fyne.TextTruncateEllipsis
			return l
		},
		func(i widget.ListItemID, o fyne.CanvasObject) {
			l := o.(*widget.Label)
			l.Text, l.Importance = rows[i].text, rows[i].imp
			l.TextStyle = fyne.TextStyle{Bold: rows[i].head, Monospace: strings.HasPrefix(rows[i].text, "      0") || strings.Contains(rows[i].text, "  r") && !rows[i].head}
			l.Refresh()
		})
	list.OnSelected = func(i widget.ListItemID) { detail.SetText(rows[i].detail); f.Unfocus() }
	dump := func() {
		msg := fmt.Sprintf(tr("Write the memory of %s (%d) into %s?"), name, pid, dumpDir) + "\n\n" +
			tr("The process is stopped while it is read and goes on afterwards: seconds for a small program, longer for a big one. The file holds everything in its memory, passwords included: keep it safe and delete it when done.")
		confirm(a.win, tr("Dump the memory"), msg, tr("Dump"), func(yes bool) {
			if !yes {
				return
			}
			a.runQuick(fmt.Sprintf(tr("Reading the memory of %s…"), name), func() (func(), error) {
				out, err := memdump.Dump(context.Background(), pid, name, dumpDir)
				var nr *memdump.ErrNoRight
				if errors.As(err, &nr) {
					return nil, errors.New(noRightText(nr))
				}
				if err != nil {
					return nil, err
				}
				return func() {
					a.refreshBoth()
					a.setStatusNote(fmt.Sprintf(tr("Saved: %s"), out))
					if runtime.GOOS == "linux" {
						a.analyzeDump(host, out)
					}
				}, nil
			})
		})
	}
	all := func() string {
		var b strings.Builder
		for _, x := range rows {
			b.WriteString(x.text + "\n")
		}
		return b.String()
	}
	low := func(b *widget.Button) *widget.Button { b.Importance = widget.LowImportance; return b }
	header, _ := docHeader(fmt.Sprintf(tr("Memory — %s (%d)"), name, pid),
		low(widget.NewButtonWithIcon(tr("Dump…"), theme.DownloadIcon(), dump)),
		low(widget.NewButtonWithIcon(tr("Copy all"), theme.ContentCopyIcon(), func() { a.fa.Clipboard().SetContent(all()) })),
		low(widget.NewButtonWithIcon("", theme.ViewFullScreenIcon(), func() { f.toggleMaximize() })),
		low(widget.NewButtonWithIcon("", theme.CancelIcon(), f.Close)))
	note := widget.NewLabel(tr("Nothing is changed in the process. D writes its memory into a file (asks first); on Linux the dump is then read for programs loaded by hand, secrets and addresses."))
	note.Wrapping = fyne.TextWrapWord
	f.owner = list
	f.SetContent(container.NewBorder(container.NewVBox(header, note), container.NewVScroll(detail), nil, nil, list))
	sel := -1
	f.onKey = func(ev *fyne.KeyEvent) {
		switch ev.Name {
		case fyne.KeyEscape:
			f.Close()
		case fyne.KeyUp, fyne.KeyDown:
			d := 1
			if ev.Name == fyne.KeyUp {
				d = -1
			}
			sel = max(0, min(len(rows)-1, sel+d))
			list.Select(sel)
			list.ScrollTo(sel)
		}
	}
	f.onRune = func(ch rune) {
		if ch == 'd' || ch == 'D' || ch == 'в' || ch == 'В' {
			dump()
		}
	}
	host.openDoc(f)
	f.focus()
}

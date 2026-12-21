package ui

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"unicode/utf8"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"

	"twinfm/internal/osint"
)

// Indicators of compromise in a file: a report, a log, an e-mail, or the
// text strings of a program.

const iocMax = 32 << 20

type iocView struct {
	a       *App
	frame   *docFrame
	items   []osint.IOC
	sel     int
	list    *docList
	summary *widget.Label
}

func (a *App) showIOCs() {
	p := a.activePanel()
	t := p.tab()
	if t == nil {
		return
	}
	dir, ok := p.currentDirLocal()
	e, has := t.current()
	if !ok || !has || e.IsDir || e.Name == ".." {
		a.showError(errors.New(tr("Put the cursor on a file on this computer: a report, a log, an e-mail or a program.")))
		return
	}
	path := filepath.Join(dir, e.Name)
	text, binary, err := iocText(path)
	if err != nil {
		a.showError(err)
		return
	}
	v := &iocView{a: a, items: osint.ExtractIOCs(text)}
	f := newDocFrame(a)
	f.owner = v
	v.frame = f
	low := func(b *widget.Button) *widget.Button { b.Importance = widget.LowImportance; return b }
	header, _ := docHeader(tr("Indicators — ")+e.Name,
		low(widget.NewButtonWithIcon(tr("Copy all"), theme.ContentCopyIcon(), v.copyAll)),
		low(widget.NewButtonWithIcon("", theme.ViewFullScreenIcon(), func() { f.toggleMaximize() })),
		low(widget.NewButtonWithIcon("", theme.CancelIcon(), f.Close)))
	v.list = newDocList(f,
		func() int { return len(v.items) },
		func() fyne.CanvasObject {
			kind, val, info := widget.NewLabel("SHA-256"), widget.NewLabel(""), widget.NewLabel("")
			kind.TextStyle.Bold = true
			val.Truncation = fyne.TextTruncateEllipsis
			val.TextStyle.Monospace = true
			info.Importance = widget.LowImportance
			return container.NewBorder(nil, nil, container.NewGridWrap(fyne.NewSize(90, kind.MinSize().Height), kind), info, val)
		},
		func(i widget.ListItemID, o fyne.CanvasObject) {
			it := v.items[i]
			c := o.(*fyne.Container)
			val := c.Objects[0].(*widget.Label)
			kind := c.Objects[1].(*fyne.Container).Objects[0].(*widget.Label)
			info := c.Objects[2].(*widget.Label)
			kind.SetText(it.Type)
			val.SetText(it.Value)
			s := fmt.Sprintf(tr("line %d"), it.Line)
			if it.Count > 1 {
				s = fmt.Sprintf("×%d, ", it.Count) + s
			}
			if it.Private {
				s += tr(", private or reserved")
			}
			info.SetText(s)
		},
	)
	v.list.OnSelected = func(i widget.ListItemID) { v.sel = i; f.Unfocus() }
	note := tr("Enter: copy the value   C: copy all (type, value; pastes into a spreadsheet)   Esc: close. Defanged forms (hxxp, [.], [at]) are read too.")
	if binary {
		note = tr("A binary file: its text strings were searched. ") + note
	}
	v.summary = widget.NewLabel(fmt.Sprintf(tr("Found: %d. "), len(v.items)) + note)
	v.summary.Wrapping = fyne.TextWrapWord
	var body fyne.CanvasObject = v.list
	if len(v.items) == 0 {
		body = centered(tr("No indicators found."))
	}
	f.SetContent(container.NewBorder(header, v.summary, nil, nil, body))
	f.onKey = v.key
	f.onRune = func(r rune) {
		if r == 'c' || r == 'C' || r == 'с' || r == 'С' {
			v.copyAll()
		}
	}
	p.other().openDoc(f)
	f.focus()
	if len(v.items) > 0 {
		v.list.Select(0)
	}
}

// iocText reads a file's text; of a binary file, its printable strings.
func iocText(p string) (string, bool, error) {
	f, err := os.Open(p)
	if err != nil {
		return "", false, err
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, iocMax))
	if err != nil {
		return "", false, err
	}
	if !bytes.Contains(data[:min(len(data), 8192)], []byte{0}) && utf8.Valid(data[:min(len(data), 8192)]) {
		return string(data), false, nil
	}
	return printableStrings(data, 6), true, nil
}

// printableStrings: runs of at least n printable ASCII bytes, a line each
// (as the strings tool gives them).
func printableStrings(data []byte, n int) string {
	var b strings.Builder
	start := -1
	flush := func(end int) {
		if start >= 0 && end-start >= n {
			b.Write(data[start:end])
			b.WriteByte('\n')
		}
		start = -1
	}
	for i, c := range data {
		if c >= 0x20 && c < 0x7f || c == '\t' {
			if start < 0 {
				start = i
			}
			continue
		}
		flush(i)
	}
	flush(len(data))
	return b.String()
}

func (v *iocView) copyAll() {
	var lines []string
	for _, it := range v.items {
		lines = append(lines, it.Type+"\t"+it.Value)
	}
	v.a.fa.Clipboard().SetContent(strings.Join(lines, "\n"))
	v.a.setStatusNote(fmt.Sprintf(tr("Copied: %d"), len(lines)))
}

func (v *iocView) key(ev *fyne.KeyEvent) {
	switch ev.Name {
	case fyne.KeyEscape:
		v.frame.Close()
	case fyne.KeyUp, fyne.KeyDown:
		if len(v.items) == 0 {
			return
		}
		d := 1
		if ev.Name == fyne.KeyUp {
			d = -1
		}
		v.sel = max(0, min(len(v.items)-1, v.sel+d))
		v.list.Select(v.sel)
		v.list.ScrollTo(v.sel)
	case fyne.KeyReturn, fyne.KeyEnter:
		if v.sel < len(v.items) {
			v.a.fa.Clipboard().SetContent(v.items[v.sel].Value)
			v.a.setStatusNote(tr("Copied: ") + v.items[v.sel].Value)
		}
	}
}

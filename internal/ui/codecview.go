package ui

import (
	"fmt"
	"strings"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"

	"twinfm/internal/codec"
)

// Encode and decode: Base64, hex, ROT13, XOR… and a guess of what a text
// is encoded with.

type codecView struct {
	a      *App
	frame  *docFrame
	in     *dlgEntry
	key    *dlgEntry
	op     *widget.Select
	out    *dlgEntry
	status *widget.Label
}

func init() { codec.Tr = func(s string) string { return tr(s) } }

func (a *App) showCodec() {
	p := a.activePanel()
	v := &codecView{a: a}
	f := newDocFrame(a)
	f.owner = v
	v.frame = f
	names := make([]string, len(codec.Ops))
	for i, o := range codec.Ops {
		names[i] = tr(o.Name)
	}
	// Escape in any field closes the view, as in the other views
	field := func(multi bool) *dlgEntry {
		e := newDlgEntry()
		e.MultiLine = multi
		e.onEsc = f.Close
		return e
	}
	v.in = field(true)
	v.in.SetPlaceHolder(tr("Text to encode or decode"))
	v.in.Wrapping = fyne.TextWrapBreak
	v.in.OnChanged = func(string) { v.run() }
	v.key = field(false)
	v.key.SetPlaceHolder(tr("key: for XOR text or 0x5a…, for Caesar the shift"))
	v.key.OnChanged = func(string) { v.run() }
	v.op = widget.NewSelect(names, func(string) { v.run() })
	v.op.SetSelectedIndex(0)
	v.out = field(true)
	v.out.Wrapping = fyne.TextWrapBreak
	v.status = widget.NewLabel("")
	v.status.Wrapping = fyne.TextWrapWord
	low := func(b *widget.Button) *widget.Button { b.Importance = widget.LowImportance; return b }
	header, _ := docHeader(tr("Encode / decode"),
		low(widget.NewButtonWithIcon(tr("Guess"), theme.SearchIcon(), v.guess)),
		low(widget.NewButtonWithIcon(tr("Output → input"), theme.MoveUpIcon(), func() { v.in.SetText(v.out.Text) })),
		low(widget.NewButtonWithIcon(tr("Copy"), theme.ContentCopyIcon(), func() { a.fa.Clipboard().SetContent(v.out.Text) })),
		low(widget.NewButtonWithIcon("", theme.ViewFullScreenIcon(), func() { f.toggleMaximize() })),
		low(widget.NewButtonWithIcon("", theme.CancelIcon(), f.Close)))
	controls := container.NewBorder(nil, nil, v.op, nil, v.key)
	split := container.NewVSplit(v.in, v.out)
	f.SetContent(container.NewBorder(container.NewVBox(header, controls), v.status, nil, nil, split))
	f.onKey = func(ev *fyne.KeyEvent) {
		if ev.Name == fyne.KeyEscape {
			f.Close()
		}
	}
	p.other().openDoc(f)
	a.win.Canvas().Focus(v.in)
}

func (v *codecView) run() {
	if v.out == nil || v.op.SelectedIndex() < 0 {
		return
	}
	if v.in.Text == "" {
		v.out.SetText("")
		v.status.SetText("")
		return
	}
	o := codec.Ops[v.op.SelectedIndex()]
	res, err := o.Fn([]byte(v.in.Text), v.key.Text)
	if err != nil {
		v.out.SetText("")
		v.status.SetText(err.Error())
		return
	}
	v.out.SetText(string(res))
	if codec.Readable(res) < 0.95 {
		v.status.SetText(fmt.Sprintf(tr("%d bytes, not all of them text: shown as they are; \"text → hex\" shows them all."), len(res)))
	} else {
		v.status.SetText(fmt.Sprintf(tr("%d bytes"), len(res)))
	}
}

// guess lists every chain of decoders that gives readable text.
func (v *codecView) guess() {
	gs := codec.GuessAll([]byte(v.in.Text), 4)
	if len(gs) == 0 {
		v.status.SetText(tr("No decoding gives readable text."))
		return
	}
	var b strings.Builder
	for i, g := range gs {
		if i == 20 {
			break
		}
		var chain []string
		for _, c := range g.Chain {
			chain = append(chain, tr(c))
		}
		fmt.Fprintf(&b, "%s\n%s\n\n", strings.Join(chain, " | "), g.Output)
	}
	v.out.SetText(strings.TrimSpace(b.String()))
	v.status.SetText(fmt.Sprintf(tr("%d readable decodings, the deepest first."), len(gs)))
}

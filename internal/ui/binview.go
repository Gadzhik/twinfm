package ui

import (
	"errors"
	"fmt"
	"path/filepath"
	"strings"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"

	"twinfm/internal/binfo"
)

// What a program file is and how it was hardened.

func (a *App) showBinInfo() {
	p := a.activePanel()
	t := p.tab()
	dir, ok := p.currentDirLocal()
	if t == nil || !ok {
		a.showError(errors.New(tr("Put the cursor on a program on this computer.")))
		return
	}
	e, has := t.current()
	if !has || e.IsDir || e.Name == ".." {
		a.showError(errors.New(tr("Put the cursor on a program on this computer.")))
		return
	}
	path := filepath.Join(dir, e.Name)
	r, err := binfo.Inspect(path)
	if err != nil {
		if errors.Is(err, binfo.ErrNotProgram) {
			err = errors.New(tr("Not a program file (ELF, PE or Mach-O)."))
		}
		a.showError(err)
		return
	}
	f := newDocFrame(a)
	low := func(b *widget.Button) *widget.Button { b.Importance = widget.LowImportance; return b }
	header, _ := docHeader(tr("Program — ")+e.Name,
		low(widget.NewButtonWithIcon("", theme.ViewFullScreenIcon(), func() { f.toggleMaximize() })),
		low(widget.NewButtonWithIcon("", theme.CancelIcon(), f.Close)))
	box := container.NewVBox()
	for _, l := range binLines(r) {
		lb := widget.NewLabel(l.text)
		lb.Wrapping = fyne.TextWrapWord
		lb.Importance = l.imp
		box.Add(lb)
	}
	f.SetContent(container.NewBorder(header, nil, nil, nil, container.NewVScroll(box)))
	f.owner = box
	f.onKey = func(ev *fyne.KeyEvent) {
		if ev.Name == fyne.KeyEscape {
			f.Close()
		}
	}
	p.other().openDoc(f)
	f.focus()
}

func kindText(k string) string {
	switch k {
	case binfo.KindExec:
		return tr("executable")
	case binfo.KindPIE:
		return tr("position-independent executable")
	case binfo.KindShared:
		return tr("shared library")
	case binfo.KindObject:
		return tr("object file")
	case binfo.KindCore:
		return tr("core dump")
	case binfo.KindDLL:
		return "DLL"
	case binfo.KindBundle:
		return tr("bundle")
	}
	return k
}

// binLines: one finding a line, coloured good, bad or plain.
func binLines(r *binfo.Report) []verifyLine {
	var out []verifyLine
	plain, good, bad, warn := widget.MediumImportance, widget.SuccessImportance, widget.DangerImportance, widget.WarningImportance
	add := func(imp widget.Importance, s string) { out = append(out, verifyLine{imp, s}) }
	head := fmt.Sprintf(tr("%s, %d-bit, %s, %s"), r.Format, r.Bits, r.Arch, kindText(r.Kind))
	if r.Subsystem != "" {
		head += ", " + r.Subsystem
	}
	add(plain, head)
	if r.Go != "" {
		s := fmt.Sprintf(tr("Built with Go %s"), r.Go)
		if r.GoModule != "" {
			s += " (" + r.GoModule + ")"
		}
		add(plain, s)
	}
	if r.DotNet {
		add(plain, tr(".NET assembly: its code is in the managed part, not described here"))
	}
	switch {
	case r.Static:
		add(plain, tr("Linked statically: no libraries are loaded"))
	case r.Interp != "":
		add(plain, fmt.Sprintf(tr("Loader: %s"), r.Interp))
	}
	if len(r.Libraries) > 0 {
		libs := r.Libraries
		more := ""
		if len(libs) > 40 {
			libs, more = libs[:40], fmt.Sprintf(" +%d", len(r.Libraries)-40)
		}
		add(plain, fmt.Sprintf(tr("Libraries (%d): %s"), len(r.Libraries), strings.Join(libs, ", ")+more))
	}
	if r.RPath != "" {
		imp := plain
		for _, d := range strings.Split(r.RPath, ":") {
			if d == "" || (!strings.HasPrefix(d, "/") && !strings.HasPrefix(d, "$ORIGIN")) {
				imp = bad
			}
		}
		s := fmt.Sprintf(tr("Libraries are looked for first in: %s"), r.RPath)
		if imp == bad {
			s += tr(" — a relative folder: a library put in the current folder would be loaded")
		}
		add(imp, s)
	}
	yn := func(t binfo.Tri, yes, no string, noImp widget.Importance) {
		switch t {
		case binfo.Yes:
			add(good, "✓ "+yes)
		case binfo.No:
			add(noImp, "✗ "+no)
		}
	}
	if r.Kind != binfo.KindObject && r.Kind != binfo.KindCore {
		if r.Format == "PE" {
			yn(r.PIE, tr("ASLR: loaded at a random address"), tr("No ASLR: always loaded at the same address"), bad)
			if r.Bits == 64 {
				yn(r.HighASLR, tr("High-entropy (64-bit) ASLR"), tr("No high-entropy ASLR"), warn)
			}
			yn(r.NX, tr("DEP: data is not executable"), tr("No DEP: data can be run as code"), bad)
			yn(r.CFG, tr("Control Flow Guard"), tr("No Control Flow Guard (common outside Microsoft's compiler)"), plain)
			if r.Signed {
				add(plain, tr("An Authenticode signature is attached (not verified here: Windows checks it in the file's properties)"))
			} else {
				add(warn, tr("Not signed"))
			}
		} else {
			if r.Kind == binfo.KindExec || r.Kind == binfo.KindPIE {
				yn(r.PIE, tr("PIE: loaded at a random address (ASLR)"), tr("Not PIE: the program is always at the same address"), warn)
			}
			yn(r.NX, tr("The stack is not executable (NX)"), tr("The stack is EXECUTABLE"), bad)
			switch r.RELRO {
			case "full":
				add(good, tr("✓ Full RELRO: the linking tables are read-only"))
			case "partial":
				add(warn, tr("Partial RELRO: the function table stays writable"))
			case "none":
				add(bad, tr("✗ No RELRO"))
			}
			yn(r.Canary, tr("Stack canaries"), tr("No stack canaries"), warn)
			yn(r.Fortify, tr("FORTIFY_SOURCE: checked string and memory functions"), tr("No FORTIFY_SOURCE functions"), plain)
			if r.Format == "Mach-O" && r.Signed {
				add(plain, tr("A code signature is attached (not verified here)"))
			}
		}
		if r.Go != "" && r.Format != "PE" {
			add(plain, tr("Go programs do not use C canaries or FORTIFY: Go checks bounds itself."))
		}
	}
	if len(r.WX) > 0 {
		add(bad, fmt.Sprintf(tr("✗ Writable and executable at once: %s"), strings.Join(r.WX, ", ")))
	}
	if r.Packed != "" {
		add(warn, fmt.Sprintf(tr("Packed with %s: the real code is unpacked when it runs (common in malware, also in honest small programs)"), r.Packed))
	} else if len(r.Entropy) > 0 {
		add(warn, fmt.Sprintf(tr("The code looks compressed or encrypted (%s): it may be packed"), strings.Join(r.Entropy, ", ")))
	}
	switch {
	case r.DebugInfo:
		add(plain, tr("Has debugging information"))
	case r.Stripped:
		add(plain, tr("Stripped: no symbol names"))
	}
	return out
}

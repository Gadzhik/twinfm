package ui

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"strings"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"

	"twinfm/internal/osv"
)

// Known vulnerabilities of a project's pinned dependencies, from OSV.dev:
// only package names and versions are sent, after asking.

// osvBase is the API's address; tests point it at a fake server.
var osvBase = osv.Base

func (a *App) showOSV() {
	p := a.activePanel()
	t := p.tab()
	if t == nil {
		return
	}
	dir, ok := p.currentDirLocal()
	if !ok {
		a.showError(errors.New(tr("Open a project folder on this computer.")))
		return
	}
	var files []string
	if e, has := t.current(); has && !e.IsDir {
		for _, n := range osv.Lockfiles {
			if e.Name == n {
				files = []string{filepath.Join(dir, e.Name)}
			}
		}
	}
	if files == nil {
		files = osv.Find(dir, 100000)
	}
	var pkgs []osv.Package
	var errs []string
	for _, f := range files {
		ps, err := osv.Read(f)
		if err != nil {
			errs = append(errs, filepath.Base(f)+": "+err.Error())
		}
		pkgs = append(pkgs, ps...)
	}
	if len(pkgs) == 0 {
		msg := tr("No pinned dependencies found here (go.mod, Cargo.lock, package-lock.json, requirements.txt with name==version).")
		if len(errs) > 0 {
			msg += "\n" + strings.Join(errs, "\n")
		}
		a.showError(errors.New(msg))
		return
	}
	msg := fmt.Sprintf(tr("Send the names and versions of %d packages (from %d files) to OSV.dev to look for known vulnerabilities? Nothing else is sent."), len(pkgs), len(files))
	confirm(a.win, "OSV.dev", msg, tr("Check"), func(ok bool) {
		if !ok {
			return
		}
		a.runQuick(tr("Asking OSV.dev…"), func() (func(), error) {
			vs, err := osv.Client{Base: osvBase}.Check(context.Background(), pkgs)
			if err != nil {
				return nil, err
			}
			return func() { a.openOSVReport(p, dir, pkgs, vs, errs) }, nil
		})
	})
}

func osvLines(dir string, pkgs []osv.Package, vs []osv.Vuln, errs []string) []verifyLine {
	var out []verifyLine
	hit := map[string]bool{}
	for _, v := range vs {
		hit[v.Package.Ecosystem+v.Package.Name+v.Package.Version] = true
	}
	if len(vs) == 0 {
		out = append(out, verifyLine{widget.SuccessImportance, fmt.Sprintf(tr("✓ No known vulnerabilities in %d packages. Only what OSV.dev knows of is found."), len(pkgs))})
	} else {
		out = append(out, verifyLine{widget.DangerImportance, fmt.Sprintf(tr("%d known vulnerabilities in %d of %d packages:"), len(vs), len(hit), len(pkgs))})
	}
	for _, e := range errs {
		out = append(out, verifyLine{widget.WarningImportance, e})
	}
	for _, v := range vs {
		rel, err := filepath.Rel(dir, v.Package.From)
		if err != nil {
			rel = v.Package.From
		}
		id := v.ID
		if len(v.Aliases) > 0 {
			id += " (" + strings.Join(v.Aliases, ", ") + ")"
		}
		s := fmt.Sprintf("%s %s@%s — %s", v.Package.Ecosystem, v.Package.Name, v.Package.Version, id)
		if v.Summary != "" {
			s += "\n" + v.Summary
		}
		var more []string
		if v.Severity != "" {
			more = append(more, fmt.Sprintf(tr("severity: %s"), v.Severity))
		}
		if len(v.Fixed) > 0 {
			more = append(more, fmt.Sprintf(tr("fixed in %s"), strings.Join(v.Fixed, ", ")))
		} else {
			more = append(more, tr("no fixed version listed"))
		}
		more = append(more, rel, v.Link)
		s += "\n" + strings.Join(more, "  ·  ")
		imp := widget.WarningImportance
		if sv := strings.ToUpper(v.Severity); sv == "HIGH" || sv == "CRITICAL" {
			imp = widget.DangerImportance
		}
		out = append(out, verifyLine{imp, s})
	}
	return out
}

func (a *App) openOSVReport(p *Panel, dir string, pkgs []osv.Package, vs []osv.Vuln, errs []string) {
	f := newDocFrame(a)
	lines := osvLines(dir, pkgs, vs, errs)
	low := func(b *widget.Button) *widget.Button { b.Importance = widget.LowImportance; return b }
	header, _ := docHeader(tr("Vulnerable dependencies — ")+filepath.Base(dir),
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
	for _, l := range lines {
		lb := widget.NewLabel(l.text)
		lb.Wrapping = fyne.TextWrapWord
		lb.Importance = l.imp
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

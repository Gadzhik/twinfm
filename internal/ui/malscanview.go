package ui

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/dialog"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"

	"twinfm/internal/malscan"
	"twinfm/internal/vfs"
)

// Looking for malware with ClamAV and YARA, when they are installed.

// malscanDB is a ClamAV database to use instead of the installed one
// (tests).
var malscanDB = ""

// yaraDir is where YARA rules are kept unless another place is given.
func (a *App) yaraDir() string {
	return filepath.Join(filepath.Dir(a.cfg.QuarantineDir()), "yara")
}

func (a *App) showMalscan() {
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
	target, isDir := dir, true
	if e, has := t.current(); has && e.Name != ".." {
		target, isDir = filepath.Join(dir, e.Name), e.IsDir
	}
	clam, yara := malscan.ClamAV(), malscan.YARA()
	if clam == "" && yara == "" {
		if runtime.GOOS == "windows" {
			a.showError(errors.New(tr("Neither ClamAV nor YARA was found: install ClamAV for Windows (clamav.net) into Program Files, or put the folder of clamscan.exe or of yara64.exe (YARA's releases on GitHub) on the PATH.")))
			return
		}
		a.showError(errors.New(tr("Neither ClamAV nor YARA is installed: install clamav (then run sudo freshclam once) or yara.")))
		return
	}
	useClam := widget.NewCheck(tr("ClamAV (its virus database)"), nil)
	useClam.SetChecked(clam != "")
	if clam == "" {
		useClam.Text = tr("ClamAV: not installed")
		useClam.Disable()
	}
	useYara := widget.NewCheck(tr("YARA with the rules in"), nil)
	rules := newDlgEntry()
	rules.SetText(a.yaraDir())
	if yara == "" {
		useYara.Text = tr("YARA: not installed")
		useYara.Disable()
		rules.Disable()
	} else {
		useYara.SetChecked(len(malscan.RuleFiles(a.yaraDir())) > 0)
	}
	what := tr("Scans %s and the folders in it on this computer; nothing is sent. Files over %d MB are skipped. YARA rules: a .yar file, or a folder of them (put rules from sources you trust into %s).")
	if !isDir {
		what = tr("Scans the file %s on this computer; nothing is sent. Files over %d MB are skipped. YARA rules: a .yar file, or a folder of them (put rules from sources you trust into %s).")
	}
	note := widget.NewLabel(fmt.Sprintf(what, target, malscan.MaxFile, a.yaraDir()))
	note.Wrapping = fyne.TextWrapWord
	d := dialog.NewForm(tr("Scan for malware"), tr("Scan"), tr("Cancel"), []*widget.FormItem{
		widget.NewFormItem("", useClam),
		widget.NewFormItem("", useYara),
		widget.NewFormItem(tr("Rules"), rules),
		widget.NewFormItem("", note),
	}, func(ok bool) {
		if !ok {
			return
		}
		var ruleFiles []string
		if useYara.Checked {
			if ruleFiles = malscan.RuleFiles(strings.TrimSpace(rules.Text)); len(ruleFiles) == 0 {
				a.showError(fmt.Errorf(tr("No YARA rules (.yar, .yara) in %s."), strings.TrimSpace(rules.Text)))
				return
			}
		}
		if !useClam.Checked && len(ruleFiles) == 0 {
			a.showError(errors.New(tr("Choose ClamAV or YARA.")))
			return
		}
		doClam := useClam.Checked
		a.runQuick(fmt.Sprintf(tr("Scanning %s…"), filepath.Base(target)), func() (func(), error) {
			r := &malscan.Report{}
			scanned := -1
			ctx := context.Background()
			if doClam {
				found, problems, n, err := malscan.Clam(ctx, clam, target, malscanDB)
				switch {
				case errors.Is(err, malscan.ErrNoDatabase):
					if runtime.GOOS == "windows" {
						r.Problems = append(r.Problems, tr("ClamAV has no virus database yet: in ClamAV's folder copy conf_examples\\freshclam.conf.sample to freshclam.conf, delete its line \"Example\", and run freshclam.exe once."))
					} else {
						r.Problems = append(r.Problems, tr("ClamAV has no virus database yet: run sudo freshclam (or start the clamav-freshclam service) once."))
					}
				case err != nil:
					r.Problems = append(r.Problems, "ClamAV: "+err.Error())
				default:
					r.Engines = append(r.Engines, "ClamAV")
					r.Findings = append(r.Findings, found...)
					r.Problems = append(r.Problems, problems...)
					scanned = n
				}
			}
			if len(ruleFiles) > 0 {
				found, problems, err := malscan.Yara(ctx, yara, target, ruleFiles)
				r.Problems = append(r.Problems, problems...)
				if err != nil {
					r.Problems = append(r.Problems, "YARA: "+err.Error())
				} else {
					r.Engines = append(r.Engines, fmt.Sprintf(tr("YARA (%d rules files)"), len(ruleFiles)-len(problems)))
					r.Findings = append(r.Findings, found...)
				}
			}
			return func() { a.malscanDoc(p, target, r, scanned) }, nil
		})
	}, a.win)
	d.Resize(fyne.NewSize(620, 360))
	armForm(a.win, d, rules, rules)
}

func malscanLine(f malscan.Finding, base string) string {
	rel, err := filepath.Rel(base, f.Path)
	if err != nil || rel == "." {
		rel = filepath.Base(f.Path)
	}
	s := fmt.Sprintf("✗  %s: %s — %s", f.Engine, f.Name, rel)
	if f.Note != "" {
		s += "  · " + f.Note
	}
	return s
}

func (a *App) malscanDoc(p *Panel, target string, r *malscan.Report, scanned int) {
	f := newDocFrame(a)
	items := r.Findings
	base := target
	if fi, err := os.Stat(target); err == nil && !fi.IsDir() {
		base = filepath.Dir(target)
	}
	sel := 0
	list := newDocList(f,
		func() int { return len(items) },
		func() fyne.CanvasObject {
			l := widget.NewLabel("")
			l.Truncation = fyne.TextTruncateEllipsis
			l.Importance = widget.DangerImportance
			return l
		},
		func(i widget.ListItemID, o fyne.CanvasObject) {
			l := o.(*widget.Label)
			l.SetText(malscanLine(items[i], base))
		})
	list.OnSelected = func(i widget.ListItemID) { sel = i; f.Unfocus() }
	all := func() string {
		var b strings.Builder
		for _, x := range items {
			b.WriteString(malscanLine(x, base) + "\n")
		}
		for _, x := range r.Problems {
			b.WriteString(x + "\n")
		}
		return b.String()
	}
	low := func(b *widget.Button) *widget.Button { b.Importance = widget.LowImportance; return b }
	header, _ := docHeader(tr("Malware scan — ")+filepath.Base(target),
		low(widget.NewButtonWithIcon(tr("Copy all"), theme.ContentCopyIcon(), func() { a.fa.Clipboard().SetContent(all()) })),
		low(widget.NewButtonWithIcon("", theme.ViewFullScreenIcon(), func() { f.toggleMaximize() })),
		low(widget.NewButtonWithIcon("", theme.CancelIcon(), f.Close)))
	var text string
	if len(r.Engines) == 0 {
		text = tr("No scanner could run.")
	} else {
		text = fmt.Sprintf(tr("Scanned with %s."), strings.Join(r.Engines, ", "))
		if scanned >= 0 {
			text += " " + fmt.Sprintf(tr("ClamAV read %d files."), scanned)
		}
		if len(items) == 0 {
			text += " " + tr("Nothing found. A scanner finds only what its database and rules know.")
		} else {
			text += " " + fmt.Sprintf(tr("%d found. Enter shows the file; Q moves it into quarantine, after asking."), len(items))
		}
	}
	sum := widget.NewLabel(text)
	sum.Wrapping = fyne.TextWrapWord
	sum.Importance = widget.SuccessImportance
	if len(items) > 0 || len(r.Engines) == 0 {
		sum.Importance = widget.DangerImportance
	}
	top := container.NewVBox(header, sum)
	if len(r.Problems) > 0 {
		pr := r.Problems
		if len(pr) > 8 {
			pr = append(append([]string(nil), pr[:8]...), fmt.Sprintf(tr("… and %d more (Copy all)"), len(r.Problems)-8))
		}
		pl := widget.NewLabel(strings.Join(pr, "\n"))
		pl.Wrapping = fyne.TextWrapWord
		pl.Importance = widget.WarningImportance
		top.Add(pl)
	}
	var body fyne.CanvasObject = list
	if len(items) == 0 {
		body = centered("")
	}
	f.owner = list
	f.SetContent(container.NewBorder(top, nil, nil, nil, body))
	cur := func() (malscan.Finding, bool) {
		if sel < 0 || sel >= len(items) {
			return malscan.Finding{}, false
		}
		return items[sel], true
	}
	f.onKey = func(ev *fyne.KeyEvent) {
		switch ev.Name {
		case fyne.KeyEscape:
			f.Close()
		case fyne.KeyReturn, fyne.KeyEnter:
			if x, ok := cur(); ok {
				p.navigate(a.local, vfs.FromOS(filepath.Dir(x.Path)), nil, filepath.Base(x.Path))
				p.showFiles()
			}
		case fyne.KeyUp, fyne.KeyDown:
			if len(items) == 0 {
				return
			}
			d := 1
			if ev.Name == fyne.KeyUp {
				d = -1
			}
			sel = max(0, min(len(items)-1, sel+d))
			list.Select(sel)
			list.ScrollTo(sel)
		}
	}
	f.onRune = func(ch rune) {
		if ch != 'q' && ch != 'Q' && ch != 'й' && ch != 'Й' {
			return
		}
		x, ok := cur()
		if !ok {
			return
		}
		msg := fmt.Sprintf(tr("Move %s into quarantine? It is kept in a zip encrypted with the password \"infected\" and removed from here; it can be restored."), x.Path)
		confirm(a.win, tr("Quarantine"), msg, tr("Quarantine"), func(yes bool) {
			if !yes {
				return
			}
			if _, err := a.quarantineStore().Add(x.Path, x.Engine+": "+x.Name, time.Now()); err != nil {
				a.showError(err)
				return
			}
			// every finding of that file goes
			kept := items[:0:0]
			for _, y := range items {
				if y.Path != x.Path {
					kept = append(kept, y)
				}
			}
			items = kept
			sel = min(sel, max(0, len(items)-1))
			list.Refresh()
			a.refreshBoth()
			a.setStatusNote(fmt.Sprintf(tr("Quarantined: %d"), 1))
		})
	}
	p.other().openDoc(f)
	f.focus()
}

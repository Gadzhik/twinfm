package ui

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"

	"twinfm/internal/smart"
)

// Disk health from smartctl: a saved `smartctl --json -a` file under the
// cursor, or the disks themselves (reading them needs an administrator).

// smartBin is smartctl; tests replace the readers.
var (
	smartScan = smart.Scan
	smartRead = smart.Read
)

func smartProblem(p smart.Problem) string {
	var f string
	switch p.Format {
	case "the drive reports itself FAILING: copy what matters off it now":
		f = tr("the drive reports itself FAILING: copy what matters off it now")
	case "an attribute is at or below its failure threshold":
		f = tr("an attribute is at or below its failure threshold")
	case "an attribute was at or below its threshold in the past":
		f = tr("an attribute was at or below its threshold in the past")
	case "the self-test log has errors":
		f = tr("the self-test log has errors")
	case "critical warning: spare space is below its threshold":
		f = tr("critical warning: spare space is below its threshold")
	case "critical warning: the temperature is or was out of range":
		f = tr("critical warning: the temperature is or was out of range")
	case "critical warning: reliability is degraded by media or internal errors":
		f = tr("critical warning: reliability is degraded by media or internal errors")
	case "critical warning: the drive is read-only":
		f = tr("critical warning: the drive is read-only")
	case "critical warning: the volatile memory backup failed":
		f = tr("critical warning: the volatile memory backup failed")
	case "its rated life is used up (%d%%)":
		f = tr("its rated life is used up (%d%%)")
	case "%d%% of its rated life is used":
		f = tr("%d%% of its rated life is used")
	case "spare space %d%%, at its threshold of %d%%":
		f = tr("spare space %d%%, at its threshold of %d%%")
	case "%d media errors: data could not be read or written correctly":
		f = tr("%d media errors: data could not be read or written correctly")
	case "%d sectors could not be read and wait to be replaced: copy what matters off it":
		f = tr("%d sectors could not be read and wait to be replaced: copy what matters off it")
	case "%d sectors could not be read in the drive's own scan":
		f = tr("%d sectors could not be read in the drive's own scan")
	case "%d bad sectors were replaced by spares: keep a backup and watch whether the number grows":
		f = tr("%d bad sectors were replaced by spares: keep a backup and watch whether the number grows")
	case "%d read errors the drive could not correct":
		f = tr("%d read errors the drive could not correct")
	case "%d °C, at or above its limit of %d °C":
		f = tr("%d °C, at or above its limit of %d °C")
	default:
		return p.Text
	}
	return fmt.Sprintf(f, p.Args...)
}

func smartLines(r *smart.Report) []verifyLine {
	plain, good, bad, warn := widget.MediumImportance, widget.SuccessImportance, widget.DangerImportance, widget.WarningImportance
	var out []verifyLine
	add := func(imp widget.Importance, s string) { out = append(out, verifyLine{imp, s}) }
	head := strings.TrimSpace(r.Model)
	if r.Device != "" {
		head = r.Device + " — " + head
	}
	if r.Capacity > 0 {
		head += ", " + humanSize(r.Capacity)
	}
	add(widget.HighImportance, head)
	ps := r.Problems()
	switch {
	case r.Passed != nil && *r.Passed && len(ps) == 0:
		add(good, tr("✓ Healthy: nothing to worry about in what the drive reports."))
	case r.Passed == nil && len(ps) == 0:
		add(plain, tr("The drive gives no overall health."))
	}
	for _, p := range ps {
		imp := warn
		if p.Serious {
			imp = bad
		}
		add(imp, smartProblem(p))
	}
	var facts []string
	if r.NVMe {
		facts = append(facts, fmt.Sprintf(tr("life used %d%%"), r.PercentUsed), fmt.Sprintf(tr("spare %d%% (warns at %d%%)"), r.Spare, r.SpareThreshold))
	}
	if n, ok := r.ATA[smart.ATAReallocated]; ok {
		facts = append(facts, fmt.Sprintf(tr("%d sectors replaced"), n))
	}
	if r.Temp > 0 {
		facts = append(facts, fmt.Sprintf("%d °C", r.Temp))
	}
	if r.PowerHours > 0 {
		facts = append(facts, fmt.Sprintf(tr("%d hours on"), r.PowerHours))
	}
	if r.Written > 0 {
		facts = append(facts, fmt.Sprintf(tr("%s written"), humanSize(r.Written)))
	}
	if r.NVMe {
		facts = append(facts, fmt.Sprintf(tr("%d unsafe shutdowns"), r.UnsafeShutdowns))
		if r.ErrorLog > 0 {
			facts = append(facts, fmt.Sprintf(tr("%d entries in the error log (often harmless commands the system sent)"), r.ErrorLog))
		}
	}
	if r.Serial != "" || r.Firmware != "" {
		facts = append(facts, fmt.Sprintf(tr("serial %s, firmware %s"), r.Serial, r.Firmware))
	}
	if len(facts) > 0 {
		add(plain, strings.Join(facts, "  ·  "))
	}
	return out
}

func (a *App) showSmart() {
	p := a.activePanel()
	// a saved report under the cursor
	if t := p.tab(); t != nil {
		if dir, ok := p.currentDirLocal(); ok {
			if e, has := t.current(); has && !e.IsDir && strings.HasSuffix(strings.ToLower(e.Name), ".json") && e.Size < 4<<20 {
				data, err := os.ReadFile(filepath.Join(dir, e.Name))
				if err == nil {
					if r, err := smart.Parse(data); err == nil {
						a.openSmart(p, e.Name, []*smart.Report{r}, nil)
						return
					}
				}
			}
		}
	}
	bin := smart.Bin()
	if bin == "" {
		a.showError(errors.New(tr("smartctl (smartmontools) is not installed. Install it, or open a file saved by smartctl --json -a.")))
		return
	}
	a.runQuick(tr("Reading the disks…"), func() (func(), error) {
		ds, err := smartScan(context.Background(), bin)
		if err != nil {
			return nil, err
		}
		var rs []*smart.Report
		var locked []string
		for _, d := range ds {
			r, err := smartRead(context.Background(), bin, d.Name, false)
			switch {
			case errors.Is(err, smart.ErrNeedsAdmin):
				locked = append(locked, d.Name)
			case err != nil:
				rs = append(rs, &smart.Report{Device: d.Name, Messages: []string{err.Error()}})
			default:
				rs = append(rs, r)
			}
		}
		return func() { a.openSmart(p, tr("disks"), rs, locked) }, nil
	})
}

func (a *App) openSmart(p *Panel, title string, rs []*smart.Report, locked []string) {
	f := newDocFrame(a)
	box := container.NewVBox()
	fill := func() {
		box.Objects = nil
		for _, r := range rs {
			for _, l := range smartLines(r) {
				lb := widget.NewLabel(l.text)
				lb.Wrapping = fyne.TextWrapWord
				lb.Importance = l.imp
				box.Add(lb)
			}
			for _, m := range r.Messages {
				lb := widget.NewLabel(m)
				lb.Importance = widget.WarningImportance
				lb.Wrapping = fyne.TextWrapWord
				box.Add(lb)
			}
			box.Add(widget.NewSeparator())
		}
		if len(locked) > 0 {
			lb := widget.NewLabel(fmt.Sprintf(tr("%s: reading needs an administrator. \"Read as administrator\" runs smartctl through pkexec: the system asks for the password in its own window."), strings.Join(locked, ", ")))
			lb.Wrapping = fyne.TextWrapWord
			box.Add(lb)
		}
		box.Refresh()
	}
	low := func(b *widget.Button) *widget.Button { b.Importance = widget.LowImportance; return b }
	var admin *widget.Button
	admin = low(widget.NewButtonWithIcon(tr("Read as administrator"), theme.WarningIcon(), func() {
		bin := smart.Bin()
		todo := locked
		a.runQuick(tr("Reading the disks…"), func() (func(), error) {
			var got []*smart.Report
			var still []string
			var firstErr error
			for _, d := range todo {
				r, err := smartRead(context.Background(), bin, d, true)
				if err != nil {
					still = append(still, d)
					if firstErr == nil {
						firstErr = err
					}
					continue
				}
				got = append(got, r)
			}
			return func() {
				rs, locked = append(rs, got...), still
				if len(locked) == 0 {
					admin.Hide()
				}
				fill()
				if firstErr != nil {
					a.setStatusNote(firstErr.Error())
				}
			}, nil
		})
	}))
	if len(locked) == 0 {
		admin.Hide()
	}
	header, _ := docHeader(tr("Disk health — ")+title, admin,
		low(widget.NewButtonWithIcon("", theme.ViewFullScreenIcon(), func() { f.toggleMaximize() })),
		low(widget.NewButtonWithIcon("", theme.CancelIcon(), f.Close)))
	fill()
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

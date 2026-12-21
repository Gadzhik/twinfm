package ui

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"path/filepath"
	"strings"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/dialog"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"
	"github.com/zalando/go-keyring"

	"twinfm/internal/verify"
	"twinfm/internal/vt"
)

// VirusTotal by hash: only the SHA-256 leaves the computer, and only
// after asking. The API key lives in the system keyring.

const keyringVT = "virustotal-api-key"

// vtBase is the API's address; tests point it at a fake server.
var vtBase = vt.Base

func vtKey() string {
	k, err := keyring.Get(keyringService, keyringVT)
	if err != nil {
		return ""
	}
	return k
}

// showVTKey sets or removes the VirusTotal API key.
func (a *App) showVTKey() {
	pw := newDlgPassword()
	note := widget.NewLabel(tr("A free key is on your VirusTotal account page (API key). It is kept in the system keyring, never in the config file. Leave it empty to remove the stored key."))
	note.Wrapping = fyne.TextWrapWord
	d := dialog.NewForm(tr("VirusTotal API key"), tr("Save"), tr("Cancel"), []*widget.FormItem{
		widget.NewFormItem(tr("API key"), pw), widget.NewFormItem("", note),
	}, func(ok bool) {
		if !ok {
			return
		}
		k := strings.TrimSpace(pw.Text)
		if k == "" {
			_ = keyring.Delete(keyringService, keyringVT)
			a.setStatusNote(tr("The VirusTotal key was removed"))
			return
		}
		if err := keyring.Set(keyringService, keyringVT, k); err != nil {
			a.showError(fmt.Errorf("%s: %w", tr("The system keyring refused the key"), err))
			return
		}
		a.setStatusNote(tr("The VirusTotal key was saved in the system keyring"))
	}, a.win)
	d.Resize(fyne.NewSize(520, 220))
	armForm(a.win, d, pw, pw)
}

func (a *App) showVirusTotal() {
	p := a.activePanel()
	t := p.tab()
	if t == nil {
		return
	}
	dir, ok := p.currentDirLocal()
	e, has := t.current()
	if !ok || !has || e.IsDir || e.Name == ".." {
		a.showError(errors.New(tr("Put the cursor on a file on this computer to look it up.")))
		return
	}
	path := filepath.Join(dir, e.Name)
	a.runQuick(tr("Computing SHA-256…"), func() (func(), error) {
		sum, err := verify.HashFile(context.Background(), path, verify.SHA256)
		if err != nil {
			return nil, err
		}
		return func() { a.askVirusTotal(p, e.Name, sum) }, nil
	})
}

func (a *App) askVirusTotal(p *Panel, name, sum string) {
	key := vtKey()
	msg := fmt.Sprintf(tr("Send the SHA-256 of %s to VirusTotal?\n\n%s\n\nOnly the hash leaves this computer, not the file. VirusTotal keeps a record of what it is asked."), name, sum)
	if key == "" {
		msg += "\n\n" + tr("No API key is stored, so its page opens in the browser. To see the answer here, set a key with \"VirusTotal API key…\".")
		confirm(a.win, "VirusTotal", msg, tr("Open in the browser"), func(ok bool) {
			if ok {
				u, _ := url.Parse(vt.GUI(sum))
				_ = a.fa.OpenURL(u)
			}
		})
		return
	}
	confirm(a.win, "VirusTotal", msg, tr("Ask VirusTotal"), func(ok bool) {
		if !ok {
			return
		}
		a.runQuick(tr("Asking VirusTotal…"), func() (func(), error) {
			r, err := vt.Client{Key: key, Base: vtBase}.File(context.Background(), sum)
			return func() { a.openVTReport(p, name, sum, r, err) }, nil
		})
	})
}

func (a *App) openVTReport(p *Panel, name, sum string, r *vt.Report, err error) {
	f := newDocFrame(a)
	low := func(b *widget.Button) *widget.Button { b.Importance = widget.LowImportance; return b }
	header, _ := docHeader("VirusTotal — "+name,
		low(widget.NewButtonWithIcon(tr("Open on the site"), theme.ComputerIcon(), func() {
			u, _ := url.Parse(vt.GUI(sum))
			_ = a.fa.OpenURL(u)
		})),
		low(widget.NewButtonWithIcon("", theme.CancelIcon(), f.Close)))
	box := container.NewVBox()
	for _, l := range vtLines(sum, r, err) {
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

func vtLines(sum string, r *vt.Report, err error) []verifyLine {
	plain, good, bad, warn := widget.MediumImportance, widget.SuccessImportance, widget.DangerImportance, widget.WarningImportance
	out := []verifyLine{{plain, "SHA-256: " + sum}}
	add := func(imp widget.Importance, s string) { out = append(out, verifyLine{imp, s}) }
	switch {
	case errors.Is(err, vt.ErrNotFound):
		add(warn, tr("VirusTotal has never seen this file. That alone says nothing: a new or private file is unknown too."))
		return out
	case errors.Is(err, vt.ErrBadKey):
		add(bad, tr("VirusTotal refused the API key: set it again with \"VirusTotal API key…\"."))
		return out
	case errors.Is(err, vt.ErrQuota):
		add(warn, tr("The API key's quota (per minute, day or month) is used up: try later."))
		return out
	case err != nil:
		add(bad, err.Error())
		return out
	}
	switch m, s := r.Malicious(), r.Suspicious(); {
	case m > 0:
		add(bad, fmt.Sprintf(tr("✗ %d of %d engines call it malicious, %d suspicious."), m, r.Engines(), s))
	case s > 0:
		add(warn, fmt.Sprintf(tr("%d of %d engines call it suspicious, none malicious."), s, r.Engines()))
	default:
		add(good, fmt.Sprintf(tr("✓ None of %d engines flagged it. That is not a proof it is safe: a new threat may be unknown yet."), r.Engines()))
	}
	if r.Name != "" {
		add(plain, fmt.Sprintf(tr("Known as: %s"), r.Name))
	}
	if r.Type != "" {
		add(plain, fmt.Sprintf(tr("Type: %s"), r.Type))
	}
	if !r.FirstSeen.IsZero() {
		add(plain, fmt.Sprintf(tr("First seen: %s"), r.FirstSeen.Local().Format("2006-01-02 15:04")))
	}
	if !r.Analyzed.IsZero() {
		add(plain, fmt.Sprintf(tr("Last analysed: %s"), r.Analyzed.Local().Format("2006-01-02 15:04")))
	}
	if r.Reputation != 0 {
		add(plain, fmt.Sprintf(tr("Community score: %d"), r.Reputation))
	}
	for _, d := range r.Detections {
		imp := bad
		if d.Category == "suspicious" {
			imp = warn
		}
		s := d.Engine
		if d.Result != "" {
			s += ": " + d.Result
		}
		add(imp, s)
	}
	return out
}

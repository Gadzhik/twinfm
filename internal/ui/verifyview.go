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

	"twinfm/internal/verify"
)

// Verify a download: where it came from, its SHA-256, the checksums
// beside it, a hash pasted from the publisher's page, and its gpg and
// minisign signatures.

// verifyGPGEnv adds to gpg's environment; tests point GNUPGHOME away.
var verifyGPGEnv []string

type verifyView struct {
	a     *App
	frame *docFrame
	file  string // OS path
	lines *fyne.Container
	paste *dlgEntry
	key   *dlgEntry
}

func (a *App) showVerify() {
	p := a.activePanel()
	t := p.tab()
	if t == nil {
		return
	}
	dir, ok := p.currentDirLocal()
	e, has := t.current()
	if !ok || !has || e.IsDir || e.Name == ".." {
		a.showError(errors.New(tr("Put the cursor on a file on this computer to verify it.")))
		return
	}
	v := &verifyView{a: a, file: filepath.Join(dir, e.Name)}
	f := newDocFrame(a)
	f.owner = v
	v.frame = f
	low := func(b *widget.Button) *widget.Button { b.Importance = widget.LowImportance; return b }
	header, _ := docHeader(tr("Verify — ")+e.Name,
		low(widget.NewButtonWithIcon(tr("Check again"), theme.ViewRefreshIcon(), v.run)),
		low(widget.NewButtonWithIcon("", theme.ViewFullScreenIcon(), func() { f.toggleMaximize() })),
		low(widget.NewButtonWithIcon("", theme.CancelIcon(), f.Close)))
	v.lines = container.NewVBox()
	v.paste = newDlgEntry()
	v.paste.onEsc = f.Close // Escape closes the view from a field too
	v.paste.SetPlaceHolder(tr("a SHA-256 (or SHA-512) from the publisher's page"))
	v.paste.OnSubmitted = func(string) { v.run() }
	v.key = newDlgEntry()
	v.key.onEsc = f.Close
	v.key.SetPlaceHolder(tr("the publisher's minisign public key (RWS…), for a .minisig beside the file"))
	v.key.OnSubmitted = func(string) { v.run() }
	note := widget.NewLabel(tr("A checksum beside the file only proves the download is whole: whoever could change the file could change the checksum next to it. A hash from the publisher's own page, or a signature by a key you got from them, proves it is theirs."))
	note.Wrapping = fyne.TextWrapWord
	note.Importance = widget.LowImportance
	form := container.NewVBox(
		container.NewBorder(nil, nil, widget.NewLabel(tr("Expected hash")), widget.NewButton(tr("Compare"), v.run), v.paste),
		container.NewBorder(nil, nil, widget.NewLabel(tr("minisign key")), widget.NewButton(tr("Check"), v.run), v.key),
		note,
	)
	f.SetContent(container.NewBorder(header, form, nil, nil, container.NewVScroll(v.lines)))
	f.onKey = func(ev *fyne.KeyEvent) {
		if ev.Name == fyne.KeyEscape {
			f.Close()
		}
	}
	p.other().openDoc(f)
	f.focus()
	v.run()
}

// line is one finding: good, bad, warning or plain.
type verifyLine struct {
	imp  widget.Importance
	text string
}

func (v *verifyView) run() {
	v.lines.Objects = []fyne.CanvasObject{widget.NewProgressBarInfinite()}
	v.lines.Refresh()
	file, pasted, key := v.file, v.paste.Text, v.key.Text
	go func() {
		ls := verifyFile(context.Background(), file, pasted, key)
		uiDo(func() {
			var objs []fyne.CanvasObject
			for _, l := range ls {
				lb := widget.NewLabel(l.text)
				lb.Wrapping = fyne.TextWrapWord
				lb.Importance = l.imp
				objs = append(objs, lb)
			}
			v.lines.Objects = objs
			v.lines.Refresh()
		})
	}()
}

// verifyFile does every check that applies and says each in a line.
func verifyFile(ctx context.Context, file, pasted, minisignKey string) []verifyLine {
	var out []verifyLine
	add := func(imp widget.Importance, format string, a ...any) {
		out = append(out, verifyLine{imp, fmt.Sprintf(format, a...)})
	}
	plain, good, bad, warn := widget.MediumImportance, widget.SuccessImportance, widget.DangerImportance, widget.WarningImportance

	if u, r := verify.Origin(file); u != "" || r != "" {
		if u != "" {
			add(plain, tr("Downloaded from: %s"), u)
		}
		if r != "" {
			add(plain, tr("From the page: %s"), r)
		}
	} else {
		add(plain, "%s", tr("Where it was downloaded from is not recorded."))
	}
	sha, err := verify.HashFile(ctx, file, verify.SHA256)
	if err != nil {
		add(bad, "%v", err)
		return out
	}
	add(plain, "SHA-256: %s", sha)

	// a hash typed in
	if strings.TrimSpace(pasted) != "" {
		c, err := verify.CheckHash(ctx, file, pasted, "")
		switch {
		case err != nil:
			add(bad, tr("The expected hash: %v"), err)
		case c.Matches && c.WeakNote:
			add(warn, tr("✓ Matches the %s you gave — but %s is weak: it catches a broken download, not a forged one."), c.Alg, c.Alg)
		case c.Matches:
			add(good, tr("✓ Matches the %s you gave: if you took it from the publisher's own page, this is their file."), c.Alg)
		default:
			add(bad, tr("✗ Does NOT match the %s you gave: the file differs from the one published (damaged, another version, or changed). Do not run it."), c.Alg)
		}
	}

	// checksum files beside it
	found := verify.FindSums(file)
	if len(found) == 0 {
		add(plain, "%s", tr("No checksum file beside it (SHA256SUMS, *.sha256…)."))
	}
	for _, s := range found {
		c, err := verify.CheckHash(ctx, file, s.Hash, s.From)
		name := filepath.Base(s.From)
		switch {
		case err != nil:
			add(bad, "%s: %v", name, err)
		case c.Matches && c.WeakNote:
			add(warn, tr("✓ Matches %s (%s, a weak algorithm)."), name, c.Alg)
		case c.Matches:
			add(good, tr("✓ Matches %s (%s). It proves the download is whole; a signature on %s proves more."), name, c.Alg, name)
		default:
			add(bad, tr("✗ Does NOT match %s (%s)."), name, c.Alg)
		}
		// a signed checksum file
		if gs, _ := verify.Signatures(s.From); len(gs) > 0 {
			out = append(out, gpgLines(ctx, gs[0], s.From)...)
		}
	}

	// signatures on the file itself
	gs, ms := verify.Signatures(file)
	for _, g := range gs {
		out = append(out, gpgLines(ctx, g, file)...)
	}
	for _, m := range ms {
		sig, err := os.ReadFile(m)
		if err != nil {
			add(bad, "%v", err)
			continue
		}
		if strings.TrimSpace(minisignKey) == "" {
			add(warn, tr("%s: a minisign signature. Paste the publisher's public key below (from their site, not from beside the file) to check it."), filepath.Base(m))
			continue
		}
		k, err := verify.ParseMinisignKey(minisignKey)
		if err != nil {
			add(bad, tr("The minisign key: %v"), err)
			continue
		}
		r, err := verify.VerifyMinisign(k, string(sig), file)
		if err != nil {
			add(bad, tr("✗ %s: %v"), filepath.Base(m), err)
			continue
		}
		add(good, tr("✓ %s: signed by the key %s. Signed comment: %s"), filepath.Base(m), r.KeyID, r.TrustedComment)
	}
	if len(gs) == 0 && len(ms) == 0 {
		add(plain, "%s", tr("No signature beside it (.asc, .sig, .minisig)."))
	}
	return out
}

func gpgLines(ctx context.Context, sig, file string) []verifyLine {
	name := filepath.Base(sig)
	bin := verify.GPGBin()
	if bin == "" {
		return []verifyLine{{widget.WarningImportance, fmt.Sprintf(tr("%s: an OpenPGP signature, but gpg is not installed to check it."), name)}}
	}
	r, err := verify.VerifyGPG(ctx, bin, sig, file, verifyGPGEnv)
	if err != nil && r.Status == verify.GPGError {
		return []verifyLine{{widget.DangerImportance, fmt.Sprintf("%s: %v", name, err)}}
	}
	who := r.Signer
	if r.Fingerprint != "" {
		who += "  [" + r.Fingerprint + "]"
	}
	switch r.Status {
	case verify.GPGGood:
		l := verifyLine{widget.SuccessImportance, fmt.Sprintf(tr("✓ %s: a good signature by %s."), name, who)}
		if r.Trust != "full" && r.Trust != "ultimate" {
			l.imp = widget.WarningImportance
			l.text += tr(" The key is not marked trusted: compare its fingerprint with the one on the publisher's site.")
		}
		return []verifyLine{l}
	case verify.GPGBad:
		return []verifyLine{{widget.DangerImportance, fmt.Sprintf(tr("✗ %s: a BAD signature (by %s): the file or the signature was changed. Do not run it."), name, who)}}
	case verify.GPGNoKey:
		return []verifyLine{{widget.WarningImportance, fmt.Sprintf(tr("%s: signed by the key %s, which is not in your keyring. Import the publisher's key from their site (not by this id from a key server) and check again."), name, r.KeyID)}}
	case verify.GPGExpired:
		return []verifyLine{{widget.WarningImportance, fmt.Sprintf(tr("%s: signed by %s, but the key or the signature has expired."), name, who)}}
	case verify.GPGRevoked:
		return []verifyLine{{widget.DangerImportance, fmt.Sprintf(tr("%s: signed by %s, but that key was REVOKED."), name, who)}}
	}
	return []verifyLine{{widget.DangerImportance, fmt.Sprintf("%s: %v", name, err)}}
}

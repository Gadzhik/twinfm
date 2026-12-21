package ui

import (
	"fmt"
	"path/filepath"
	"strings"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"

	"twinfm/internal/certs"
	"twinfm/internal/vfs"
)

// Certificates and keys in a folder (or one file): what they are, until
// when they are valid, and what is wrong with them.

type certView struct {
	a       *App
	frame   *docFrame
	root    string
	items   []certs.Item
	sel     int
	list    *docList
	summary *widget.Label
	body    *fyne.Container
}

func kindLabel(k certs.Kind) string {
	switch k {
	case certs.Certificate:
		return tr("Certificate")
	case certs.Request:
		return tr("Certificate request")
	case certs.PrivateKey:
		return tr("Private key")
	case certs.PublicKey:
		return tr("Public key")
	case certs.SSHPublic:
		return tr("SSH public key")
	case certs.SSHPrivate:
		return tr("SSH private key")
	case certs.PKCS12:
		return tr("PKCS#12 bundle (needs its password: not opened)")
	}
	return string(k)
}

func certProblem(p string) string {
	switch p {
	case certs.Expired:
		return tr("expired")
	case certs.ExpiresSoon:
		return tr("expires within 30 days")
	case certs.NotYetValid:
		return tr("not valid yet")
	case certs.WeakKey:
		return tr("a weak key")
	case certs.WeakSig:
		return tr("signed with a weak hash (SHA-1 or MD5)")
	case certs.NoPassword:
		return tr("not protected by a password")
	case certs.OpenToOthers:
		return tr("others can read it")
	}
	return p
}

func (a *App) showCerts() {
	p := a.activePanel()
	t := p.tab()
	dir, ok := p.currentDirLocal()
	if t == nil || !ok {
		a.showError(fmt.Errorf("%s", tr("Open a folder on this computer to look for certificates and keys in it.")))
		return
	}
	root := dir
	if e, has := t.current(); has && !e.IsDir && e.Name != ".." {
		root = filepath.Join(dir, e.Name)
	}
	v := &certView{a: a, root: root}
	f := newDocFrame(a)
	f.owner = v
	v.frame = f
	low := func(b *widget.Button) *widget.Button { b.Importance = widget.LowImportance; return b }
	header, _ := docHeader(tr("Certificates and keys — ")+filepath.Base(root),
		low(widget.NewButtonWithIcon(tr("Check again"), theme.ViewRefreshIcon(), v.load)),
		low(widget.NewButtonWithIcon("", theme.ViewFullScreenIcon(), func() { f.toggleMaximize() })),
		low(widget.NewButtonWithIcon("", theme.CancelIcon(), f.Close)))
	v.summary = widget.NewLabel("")
	v.summary.Wrapping = fyne.TextWrapWord
	v.list = newDocList(f,
		func() int { return len(v.items) },
		func() fyne.CanvasObject {
			top, sub := widget.NewLabel(""), widget.NewLabel("")
			top.Truncation, sub.Truncation = fyne.TextTruncateEllipsis, fyne.TextTruncateEllipsis
			return container.NewVBox(top, sub)
		},
		func(i widget.ListItemID, o fyne.CanvasObject) {
			it := v.items[i]
			box := o.(*fyne.Container)
			top, sub := box.Objects[0].(*widget.Label), box.Objects[1].(*widget.Label)
			top.SetText(certTitle(it))
			top.Importance = widget.MediumImportance
			for _, p := range it.Problems {
				if certs.Serious(p) {
					top.Importance = widget.DangerImportance
					break
				}
				top.Importance = widget.WarningImportance
			}
			top.Refresh()
			sub.SetText(certDetails(it, v.root))
		},
	)
	v.list.OnSelected = func(i widget.ListItemID) { v.sel = i; f.Unfocus() }
	v.body = container.NewStack(v.list)
	f.SetContent(container.NewBorder(header, v.summary, nil, nil, v.body))
	f.onKey = v.key
	p.other().openDoc(f)
	f.focus()
	v.load()
}

// certTitle: what it is, whose, and what is wrong.
func certTitle(it certs.Item) string {
	s := kindLabel(it.Kind)
	if it.Subject != "" {
		s += ": " + it.Subject
	} else if it.Comment != "" {
		s += ": " + it.Comment
	}
	if len(it.Problems) > 0 {
		var ps []string
		for _, p := range it.Problems {
			ps = append(ps, certProblem(p))
		}
		s += "  —  " + strings.Join(ps, ", ")
	}
	return s
}

func certDetails(it certs.Item, root string) string {
	rel, err := filepath.Rel(filepath.Dir(root), it.Path)
	if err != nil {
		rel = it.Path
	}
	parts := []string{rel}
	if it.Index > 0 {
		parts[0] += fmt.Sprintf(" #%d", it.Index)
	}
	if it.Key != "" {
		parts = append(parts, it.Key)
	}
	if it.Kind == certs.Certificate {
		parts = append(parts, fmt.Sprintf(tr("valid %s – %s"), it.NotBefore.Local().Format("2006-01-02"), it.NotAfter.Local().Format("2006-01-02")))
		switch {
		case it.SelfSigned && it.CA:
			parts = append(parts, tr("root, self-signed"))
		case it.SelfSigned:
			parts = append(parts, tr("self-signed"))
		case it.CA:
			parts = append(parts, tr("CA, issued by ")+it.Issuer)
		default:
			parts = append(parts, tr("issued by ")+it.Issuer)
		}
		parts = append(parts, it.SigAlg)
	}
	if (it.Kind == certs.PrivateKey || it.Kind == certs.SSHPrivate) && it.Encrypted {
		parts = append(parts, tr("password-protected"))
	}
	if len(it.Names) > 0 {
		n := it.Names
		if len(n) > 4 {
			n = append(n[:4:4], fmt.Sprintf("+%d", len(it.Names)-4))
		}
		parts = append(parts, strings.Join(n, " "))
	}
	return strings.Join(parts, "  ·  ")
}

func (v *certView) load() {
	v.summary.SetText(tr("Looking…"))
	root := v.root
	go func() {
		items, err := certs.Scan(root, certs.Options{})
		uiDo(func() {
			v.items, v.sel = items, 0
			if err != nil && len(items) == 0 {
				v.body.Objects = []fyne.CanvasObject{centered(err.Error())}
			} else if len(items) == 0 {
				v.body.Objects = []fyne.CanvasObject{centered(tr("No certificates or keys found here."))}
			} else {
				v.body.Objects = []fyne.CanvasObject{v.list}
				v.list.Refresh()
				v.list.Select(0)
			}
			v.body.Refresh()
			bad := 0
			for _, it := range items {
				if len(it.Problems) > 0 {
					bad++
				}
			}
			v.summary.SetText(fmt.Sprintf(tr("Found: %d, with problems: %d. Enter: show in the panel   Esc: close. A self-signed root's own signature does not matter: it is trusted as it is."), len(items), bad))
		})
	}()
}

func (v *certView) key(ev *fyne.KeyEvent) {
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
			p := v.frame.panel.other()
			path := v.items[v.sel].Path
			p.showFiles()
			p.navigate(v.a.local, vfs.FromOS(filepath.Dir(path)), nil, filepath.Base(path))
			p.focus()
		}
	}
}

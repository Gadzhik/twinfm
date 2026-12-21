package ui

import (
	"fmt"
	"os"
	"path/filepath"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"

	"twinfm/internal/permaudit"
	"twinfm/internal/vfs"
)

// Loose permissions and weak keys: the SSH folder and keys, credential
// files, PATH, the home folder, setuid programs in odd places. A finding
// fixed by a mode change is fixed with F (after asking).

// permEnv is where to look; overridable in tests.
var permEnv = permaudit.Default

// problemLabel translates a problem (the strings are permaudit's).
func problemLabel(p string) string {
	switch p {
	case permaudit.SSHDirOpen:
		return tr("the SSH folder can be read or changed by others")
	case permaudit.KeyReadable:
		return tr("a private key others can read")
	case permaudit.KeyNoPassphrase:
		return tr("a private key without a passphrase")
	case permaudit.KeyWeakDSA:
		return tr("a DSA key: no longer accepted by OpenSSH")
	case permaudit.KeyWeakRSA:
		return tr("an RSA key shorter than 2048 bits")
	case permaudit.AuthKeysOpen:
		return tr("authorized_keys can be changed by others")
	case permaudit.CredReadable:
		return tr("a file with credentials others can read")
	case permaudit.PathWritable:
		return tr("a folder in PATH others can write to: they could put programs there you would run")
	case permaudit.PathRelative:
		return tr("PATH has a relative entry (. or empty): programs in the current folder are run")
	case permaudit.HomeOpen:
		return tr("your home folder can be changed by others")
	case permaudit.WorldWritable:
		return tr("a file anyone can change")
	case permaudit.SetuidOdd:
		return tr("a setuid or setgid program in an unusual place")
	case permaudit.ClosedHome:
		return tr("others cannot reach it now: your home folder is closed to them")
	}
	return p
}

type permView struct {
	a       *App
	frame   *docFrame
	finds   []permaudit.Finding
	sel     int
	list    *docList
	summary *widget.Label
	body    *fyne.Container
}

func (a *App) showPermAudit() {
	p := a.activePanel()
	v := &permView{a: a}
	f := newDocFrame(a)
	f.owner = v
	v.frame = f
	low := func(b *widget.Button) *widget.Button { b.Importance = widget.LowImportance; return b }
	header, _ := docHeader(tr("Permissions and keys"),
		low(widget.NewButtonWithIcon(tr("Fix…"), theme.ConfirmIcon(), v.fix)),
		low(widget.NewButtonWithIcon(tr("Check again"), theme.ViewRefreshIcon(), v.load)),
		low(widget.NewButtonWithIcon("", theme.ViewFullScreenIcon(), func() { f.toggleMaximize() })),
		low(widget.NewButtonWithIcon("", theme.CancelIcon(), f.Close)))
	v.summary = widget.NewLabel("")
	v.summary.Wrapping = fyne.TextWrapWord
	v.list = newDocList(f,
		func() int { return len(v.finds) },
		func() fyne.CanvasObject {
			top, sub := widget.NewLabel(""), widget.NewLabel("")
			top.Truncation, sub.Truncation = fyne.TextTruncateEllipsis, fyne.TextTruncateEllipsis
			sub.TextStyle.Monospace = true
			return container.NewVBox(top, sub)
		},
		func(i widget.ListItemID, o fyne.CanvasObject) {
			x := v.finds[i]
			box := o.(*fyne.Container)
			top, sub := box.Objects[0].(*widget.Label), box.Objects[1].(*widget.Label)
			top.Importance = map[permaudit.Severity]widget.Importance{permaudit.High: widget.DangerImportance, permaudit.Medium: widget.WarningImportance, permaudit.Info: widget.LowImportance}[x.Severity]
			top.SetText(problemLabel(x.Problem))
			s := x.Path
			if x.Mode != 0 {
				s += "   " + x.Mode.String()
			}
			if x.Fix != 0 {
				s += "   →  " + x.Fix.String()
			}
			if x.Detail != "" {
				s += "   (" + problemLabel(x.Detail) + ")"
			}
			sub.SetText(s)
		},
	)
	v.list.OnSelected = func(i widget.ListItemID) { v.sel = i; f.Unfocus() }
	v.body = container.NewStack(v.list)
	f.SetContent(container.NewBorder(header, v.summary, nil, nil, v.body))
	f.onKey = v.key
	f.onRune = func(r rune) {
		if r == 'f' || r == 'F' || r == 'а' || r == 'А' {
			v.fix()
		}
	}
	p.other().openDoc(f)
	f.focus()
	v.load()
}

func (v *permView) load() {
	v.summary.SetText(tr("Checking…"))
	go func() {
		fs := permaudit.Audit(permEnv())
		uiDo(func() {
			v.finds = fs
			v.sel = 0
			if len(fs) == 0 {
				v.body.Objects = []fyne.CanvasObject{centered(tr("Nothing found: the SSH folder and keys, credential files, PATH and the home folder are in order."))}
			} else {
				v.body.Objects = []fyne.CanvasObject{v.list}
				v.list.Refresh()
				v.list.Select(0)
			}
			v.body.Refresh()
			n := map[permaudit.Severity]int{}
			for _, f := range fs {
				n[f.Severity]++
			}
			v.summary.SetText(fmt.Sprintf(tr("%d serious, %d to fix, %d notes. F: fix the permissions (asks first)   Enter: show in the panel   Esc: close. A key without a passphrase: give it one with the command shown (ssh-keygen -p)."), n[permaudit.High], n[permaudit.Medium], n[permaudit.Info]))
		})
	}()
}

func (v *permView) current() (permaudit.Finding, bool) {
	if v.sel < 0 || v.sel >= len(v.finds) {
		return permaudit.Finding{}, false
	}
	return v.finds[v.sel], true
}

func (v *permView) fix() {
	f, ok := v.current()
	if !ok {
		return
	}
	if f.Fix == 0 {
		v.a.setStatusNote(tr("This one is not fixed by permissions"))
		return
	}
	msg := fmt.Sprintf(tr("Change the permissions of %s from %s to %s?"), f.Path, f.Mode.String(), f.Fix.String())
	confirm(v.a.win, tr("Fix the permissions"), msg, tr("Change"), func(ok bool) {
		if !ok {
			v.frame.focus()
			return
		}
		if err := permaudit.Fix(f); err != nil {
			v.a.showError(err)
			return
		}
		v.a.setStatusNote(fmt.Sprintf(tr("%s: now %s"), filepath.Base(f.Path), f.Fix.String()))
		v.load()
		v.frame.focus()
	})
}

func (v *permView) reveal() {
	f, ok := v.current()
	if !ok || f.Path == "" {
		return
	}
	if _, err := os.Lstat(f.Path); err != nil {
		return
	}
	p := v.frame.panel.other()
	p.showFiles()
	p.navigate(v.a.local, vfs.FromOS(filepath.Dir(f.Path)), nil, filepath.Base(f.Path))
	p.focus()
}

func (v *permView) key(ev *fyne.KeyEvent) {
	switch ev.Name {
	case fyne.KeyEscape:
		v.frame.Close()
	case fyne.KeyUp, fyne.KeyDown:
		if len(v.finds) == 0 {
			return
		}
		d := 1
		if ev.Name == fyne.KeyUp {
			d = -1
		}
		v.sel = max(0, min(len(v.finds)-1, v.sel+d))
		v.list.Select(v.sel)
		v.list.ScrollTo(v.sel)
	case fyne.KeyReturn, fyne.KeyEnter:
		v.reveal()
	}
}

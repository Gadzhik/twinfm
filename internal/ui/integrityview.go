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
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"

	"twinfm/internal/integrity"
	"twinfm/internal/vfs"
)

// Integrity check (AIDE-like): a snapshot of a folder's files (hashes,
// modes, owners, link targets) and, later, what changed since: added,
// removed, edited, permissions or owner changed. Snapshots marked daily
// are checked by themselves while TwinFM is open.

func (a *App) integrityStore() integrity.Store {
	return integrity.Store{Dir: a.cfg.IntegrityDir()}
}

type integrityView struct {
	a       *App
	frame   *docFrame
	root    string // OS path
	base    *integrity.Baseline
	changes []integrity.Change
	now     *integrity.Baseline // the last check's state, for "accept"
	sel     int
	cancel  context.CancelFunc
	busy    bool

	body    *fyne.Container
	list    *docList
	info    *widget.Label
	summary *widget.Label
	daily   *widget.Check
}

func (a *App) showIntegrity() {
	p := a.activePanel()
	root, ok := p.currentDirLocal()
	if !ok {
		a.showError(errors.New(tr("The integrity check works on this computer's folders only.")))
		return
	}
	v := &integrityView{a: a, root: root}
	f := newDocFrame(a)
	f.owner = v
	v.frame = f
	low := func(b *widget.Button) *widget.Button { b.Importance = widget.LowImportance; return b }
	v.daily = widget.NewCheck(tr("Check daily"), nil)
	header, _ := docHeader(tr("Integrity — ")+root,
		low(widget.NewButtonWithIcon(tr("Check now"), theme.ViewRefreshIcon(), v.check)),
		low(widget.NewButtonWithIcon(tr("Take a new snapshot"), theme.DocumentSaveIcon(), v.snapshot)),
		v.daily,
		low(widget.NewButtonWithIcon(tr("Forget"), theme.DeleteIcon(), v.forget)),
		low(widget.NewButtonWithIcon("", theme.ViewFullScreenIcon(), func() { f.toggleMaximize() })),
		low(widget.NewButtonWithIcon("", theme.CancelIcon(), f.Close)))
	v.info = widget.NewLabel("")
	v.info.Wrapping = fyne.TextWrapWord
	v.summary = widget.NewLabel("")
	v.summary.Wrapping = fyne.TextWrapWord
	v.body = container.NewStack()
	f.SetContent(container.NewBorder(container.NewVBox(header, v.info), v.summary, nil, nil, v.body))
	f.onKey = v.key
	// the buttons from the keyboard: F5 check, S snapshot, D daily
	f.onRune = func(ch rune) {
		switch ch {
		case 's', 'S', 'ы', 'Ы':
			if !v.busy {
				v.snapshot()
			}
		case 'd', 'D', 'в', 'В':
			if !v.daily.Disabled() {
				v.daily.SetChecked(!v.daily.Checked)
			}
		}
	}
	f.onClosed = func() {
		if v.cancel != nil {
			v.cancel()
		}
	}
	p.other().openDoc(f)
	f.focus()
	b, err := a.integrityStore().Load(root)
	switch {
	case errors.Is(err, integrity.ErrNone):
		v.showNone()
	case err != nil:
		v.show(centered(err.Error()))
	default:
		v.setBase(b)
		v.check()
	}
}

func (v *integrityView) show(o fyne.CanvasObject) {
	v.body.Objects = []fyne.CanvasObject{o}
	v.body.Refresh()
}

func (v *integrityView) showNone() {
	v.base = nil
	v.daily.OnChanged = nil
	v.daily.SetChecked(false)
	v.daily.Disable()
	v.info.SetText(tr("No snapshot of this folder yet. Take one while the folder is as it should be; a check later lists every file added, removed or changed since, and changed permissions and owners."))
	var watched []string
	for _, b := range v.a.integrityStore().All() {
		watched = append(watched, b.Root)
	}
	msg := tr("Take a new snapshot: S, or the button above.")
	if len(watched) > 0 {
		msg += "\n\n" + tr("Folders with a snapshot:") + "\n" + strings.Join(watched, "\n")
	}
	v.show(centered(msg))
	v.summary.SetText(integrityHint())
}

func (v *integrityView) setBase(b *integrity.Baseline) {
	v.base = b
	f, d, u := b.Counts()
	sum, _ := v.a.integrityStore().Sum(v.root)
	s := fmt.Sprintf(tr("Snapshot of %s: %d files, %d folders"), b.Taken.Local().Format("2006-01-02 15:04"), f, d)
	if u > 0 {
		s += fmt.Sprintf(tr(", %d could not be read (only their size, time, mode and owner are compared)"), u)
	}
	if len(sum) >= 16 {
		s += fmt.Sprintf(tr(". The snapshot's own hash: %s… — note it elsewhere: anything running as you could rewrite the snapshot too."), sum[:16])
	}
	v.info.SetText(s)
	v.daily.OnChanged = nil
	v.daily.SetChecked(b.Daily)
	v.daily.Enable()
	v.daily.OnChanged = func(on bool) {
		v.base.Daily = on
		if err := v.a.integrityStore().Save(v.base); err != nil {
			v.a.showError(err)
		}
		v.setBase(v.base)
		v.frame.Unfocus()
	}
}

// scan reads the folder in the background, then calls done on the UI.
func (v *integrityView) scan(what string, done func(*integrity.Baseline)) {
	if v.busy {
		return
	}
	v.busy = true
	ctx, cancel := context.WithCancel(context.Background())
	v.cancel = cancel
	label := widget.NewLabel(what)
	label.Alignment = fyne.TextAlignCenter
	v.show(container.NewCenter(container.NewVBox(widget.NewProgressBarInfinite(), label)))
	v.summary.SetText(tr("Esc: stop"))
	go func() {
		b, err := integrity.Scan(ctx, v.root, nil, func(n int, p string) {
			uiDo(func() { label.SetText(fmt.Sprintf("%s… %s   %s", what, plural(n, "file"), p)) })
		})
		uiDo(func() {
			v.busy = false
			if ctx.Err() != nil {
				v.summary.SetText(tr("Stopped."))
				return
			}
			if err != nil {
				v.show(centered(err.Error()))
				return
			}
			done(b)
		})
	}()
}

func (v *integrityView) snapshot() {
	if v.base != nil && v.now == nil && !v.busy {
		// a new snapshot drops the old one: only from a checked state,
		// so that changes are seen before they are accepted
		v.check()
		v.a.setStatusNote(tr("Checked first: look at the changes, then take the new snapshot to accept them"))
		return
	}
	if v.now != nil {
		v.save(v.now)
		return
	}
	v.scan(tr("Reading"), v.save)
}

func (v *integrityView) save(b *integrity.Baseline) {
	if v.base != nil {
		b.Daily = v.base.Daily
	} else {
		b.Daily = true
	}
	b.Checked = time.Now()
	if err := v.a.integrityStore().Save(b); err != nil {
		v.a.showError(err)
		return
	}
	v.now, v.changes = nil, nil
	v.setBase(b)
	v.show(centered(tr("Snapshot taken. A check (F5) lists what changes from now on.")))
	v.summary.SetText("")
	v.a.setStatusNote(fmt.Sprintf(tr("Snapshot of %s taken"), v.root))
}

func (v *integrityView) check() {
	if v.base == nil {
		return
	}
	v.scan(tr("Checking"), func(now *integrity.Baseline) {
		v.now = now
		v.changes = integrity.Compare(v.base, now)
		v.base.Checked = time.Now()
		_ = v.a.integrityStore().Save(v.base)
		v.setBase(v.base)
		v.showChanges()
	})
}

func (v *integrityView) showChanges() {
	if len(v.changes) == 0 {
		v.show(centered(tr("No changes since the snapshot. F5: check again, D: check daily.")))
		v.summary.SetText("")
		return
	}
	if v.list == nil {
		v.list = newDocList(v.frame,
			func() int { return len(v.changes) },
			func() fyne.CanvasObject {
				l := widget.NewLabel("")
				l.Truncation = fyne.TextTruncateEllipsis
				return l
			},
			func(i widget.ListItemID, o fyne.CanvasObject) {
				l := o.(*widget.Label)
				c := v.changes[i]
				l.Importance = widget.MediumImportance
				if c.Has(integrity.Removed) || c.Has(integrity.Perms) || c.Has(integrity.Owner) {
					l.Importance = widget.WarningImportance
				}
				l.SetText(changeText(c))
			},
		)
		v.list.OnSelected = func(i widget.ListItemID) { v.sel = i; v.frame.Unfocus() }
	}
	v.show(v.list)
	v.list.Refresh()
	v.sel = 0
	v.list.Select(0)
	var add, rem, mod int
	for _, c := range v.changes {
		switch {
		case c.Has(integrity.Added):
			add++
		case c.Has(integrity.Removed):
			rem++
		default:
			mod++
		}
	}
	v.summary.SetText(fmt.Sprintf(tr("%d added, %d removed, %d changed. If they are yours, take a new snapshot (S) to accept them. Enter: show in the panel   F3: view   F5: check again   Esc: close"), add, rem, mod))
}

func kindName(k string) string {
	switch k {
	case "f":
		return tr("file")
	case "d":
		return tr("folder")
	case "l":
		return tr("link")
	}
	return tr("special file")
}

// changeText is one change in words.
func changeText(c integrity.Change) string {
	var parts []string
	for _, w := range c.What {
		switch w {
		case integrity.Added:
			parts = append(parts, map[string]string{"f": tr("new file"), "d": tr("new folder"), "l": tr("new link")}[c.New.Kind]+map[bool]string{true: tr("new special file")}[c.New.Kind == "o"])
		case integrity.Removed:
			parts = append(parts, map[string]string{"f": tr("file removed"), "d": tr("folder removed"), "l": tr("link removed")}[c.Old.Kind]+map[bool]string{true: tr("special file removed")}[c.Old.Kind == "o"])
		case integrity.Content:
			s := tr("contents changed")
			if c.Old.Size != c.New.Size {
				s += fmt.Sprintf(" (%s → %s)", humanSize(c.Old.Size), humanSize(c.New.Size))
			}
			parts = append(parts, s)
		case integrity.Type:
			parts = append(parts, fmt.Sprintf(tr("was: %s, now: %s"), kindName(c.Old.Kind), kindName(c.New.Kind)))
		case integrity.Link:
			parts = append(parts, fmt.Sprintf(tr("link: %s → %s"), c.Old.Link, c.New.Link))
		case integrity.Perms:
			parts = append(parts, fmt.Sprintf(tr("permissions %s → %s"), c.Old.Mode, c.New.Mode))
		case integrity.Owner:
			parts = append(parts, fmt.Sprintf(tr("owner %d:%d → %d:%d"), c.Old.UID, c.Old.GID, c.New.UID, c.New.GID))
		case integrity.Readable:
			if c.New.NoRead {
				parts = append(parts, tr("cannot be read any more"))
			} else {
				parts = append(parts, tr("can be read now"))
			}
		}
	}
	return c.Path + "   —   " + strings.Join(parts, "; ")
}

func (v *integrityView) forget() {
	if v.base == nil {
		return
	}
	confirm(v.a.win, tr("Forget the snapshot"), fmt.Sprintf(tr("Forget the snapshot of %s? The folder itself is not touched."), v.root), tr("Forget"), func(ok bool) {
		if !ok {
			return
		}
		if err := v.a.integrityStore().Remove(v.root); err != nil {
			v.a.showError(err)
			return
		}
		v.now, v.changes = nil, nil
		v.showNone()
	})
}

func (v *integrityView) current() (integrity.Change, bool) {
	if v.sel < 0 || v.sel >= len(v.changes) || v.base == nil {
		return integrity.Change{}, false
	}
	return v.changes[v.sel], true
}

func (v *integrityView) reveal() {
	c, ok := v.current()
	if !ok {
		return
	}
	full := filepath.Join(v.root, filepath.FromSlash(c.Path))
	dir, name := filepath.Dir(full), filepath.Base(full)
	if c.Has(integrity.Removed) {
		name = ""
	}
	p := v.frame.panel.other()
	p.showFiles()
	p.navigate(v.a.local, vfs.FromOS(dir), nil, name)
	p.focus()
}

func (v *integrityView) view() {
	c, ok := v.current()
	if !ok || c.Has(integrity.Removed) || c.New.Kind != "f" {
		return
	}
	full := vfs.FromOS(filepath.Join(v.root, filepath.FromSlash(c.Path)))
	if e, err := v.a.local.Stat(full); err == nil {
		v.a.openViewer(v.a.local, full, e)
	}
}

func (v *integrityView) key(ev *fyne.KeyEvent) {
	switch ev.Name {
	case fyne.KeyEscape:
		if v.busy && v.cancel != nil {
			v.cancel()
			return
		}
		v.frame.Close()
	case fyne.KeyUp, fyne.KeyDown:
		if v.list == nil || len(v.changes) == 0 {
			return
		}
		d := 1
		if ev.Name == fyne.KeyUp {
			d = -1
		}
		v.sel = max(0, min(len(v.changes)-1, v.sel+d))
		v.list.Select(v.sel)
		v.list.ScrollTo(v.sel)
	case fyne.KeyReturn, fyne.KeyEnter:
		v.reveal()
	case fyne.KeyF3:
		v.view()
	case fyne.KeyF5:
		if !v.busy {
			v.check()
		}
	}
}

// watchIntegrity checks the daily snapshots while TwinFM is open and
// tells of changes.
func (a *App) watchIntegrity() {
	time.Sleep(10 * time.Minute) // not while TwinFM is starting
	for {
		a.checkDailyIntegrity(time.Now())
		time.Sleep(time.Hour)
	}
}

// checkDailyIntegrity checks each daily snapshot not checked for a day.
// The snapshot is not replaced: changes are told until accepted.
func (a *App) checkDailyIntegrity(now time.Time) {
	st := a.integrityStore()
	for _, b := range st.All() {
		if !b.Daily || now.Sub(b.Checked) < 23*time.Hour {
			continue
		}
		if _, err := os.Stat(b.Root); err != nil {
			continue
		}
		cur, err := integrity.Scan(context.Background(), b.Root, nil, nil)
		if err != nil {
			continue
		}
		cs := integrity.Compare(b, cur)
		b.Checked = now
		_ = st.Save(b)
		if len(cs) > 0 {
			msg := fmt.Sprintf(tr("%s: %s since the snapshot. Open the integrity check there to see which."), b.Root, plural(len(cs), "change"))
			uiDo(func() {
				a.fa.SendNotification(fyne.NewNotification("TwinFM", msg))
				a.setStatusNote(msg)
			})
		}
	}
}

// integrityHint names folders worth a snapshot, those of this system.
func integrityHint() string {
	if runtime.GOOS == "windows" {
		return tr("Good folders to watch: %USERPROFILE%\\.ssh, the Startup folder (shell:startup), C:\\Windows\\System32\\drivers\\etc, a website's files. Not a whole user folder: it changes all the time.")
	}
	return tr("Good folders to watch: ~/.ssh, ~/.config/autostart, ~/.local/bin, /etc, a website's files. Not a whole home folder: it changes all the time.")
}

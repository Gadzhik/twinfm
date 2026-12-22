package ui

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/dialog"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"

	"twinfm/internal/versions"
	"twinfm/internal/vfs"
)

// Automatic versions: every few minutes TwinFM copies the files changed
// in the folders chosen into a store, so an earlier state of a file, or a
// deleted file, can be brought back.

// versionsDir is where the versions are kept; tests set their own.
var versionsDir = func(a *App) string {
	if d := a.cfg.Versions.Store; d != "" {
		return d
	}
	return filepath.Join(dataHome(), "twinfm", "versions")
}

// dataHome is the folder for an application's data on this system.
func dataHome() string {
	switch runtime.GOOS {
	case "windows":
		if d := os.Getenv("LOCALAPPDATA"); d != "" {
			return d
		}
	case "darwin":
		if h, err := os.UserHomeDir(); err == nil {
			return filepath.Join(h, "Library", "Application Support")
		}
	}
	if d := os.Getenv("XDG_DATA_HOME"); filepath.IsAbs(d) {
		return d
	}
	h, _ := os.UserHomeDir()
	return filepath.Join(h, ".local", "share")
}

type verService struct {
	s      *versions.Store
	ctx    context.Context
	cancel context.CancelFunc
	busy   atomic.Bool
	err    error // of the last look
}

func (a *App) verInterval() time.Duration {
	if m := a.cfg.Versions.Interval; m > 0 {
		return time.Duration(m) * time.Minute
	}
	return 10 * time.Minute
}

func (a *App) verExclude() []string {
	if a.cfg.Versions.Exclude != nil {
		return a.cfg.Versions.Exclude
	}
	return versions.DefaultExclude
}

func (a *App) verPolicy() versions.Policy {
	c := a.cfg.Versions
	return versions.Policy{MaxFile: int64(c.MaxFile) << 20, Keep: time.Duration(c.KeepDays) * 24 * time.Hour, Space: int64(c.SpaceGiB) << 30}
}

func (a *App) verMaxFile() int {
	if m := a.cfg.Versions.MaxFile; m > 0 {
		return m
	}
	return 100
}

func (a *App) verKeepDays() int {
	if d := a.cfg.Versions.KeepDays; d > 0 {
		return d
	}
	return 365
}

// verStart starts keeping versions (at start, or when turned on).
func (a *App) verStart() error {
	a.verStop()
	s, err := versions.Open(versionsDir(a))
	if err != nil {
		return err
	}
	s.Set(a.cfg.Versions.Roots, a.verExclude(), a.verPolicy())
	v := &verService{s: s}
	v.ctx, v.cancel = context.WithCancel(context.Background())
	a.vers = v
	if a.chron != nil {
		a.chron.r.Ignore(s.Dir())
	}
	every := a.verInterval()
	go func() {
		a.verLook(v)
		t := time.NewTicker(every)
		defer t.Stop()
		for {
			select {
			case <-v.ctx.Done():
				return
			case <-t.C:
				a.verLook(v)
			}
		}
	}()
	return nil
}

// verLook keeps what changed; not twice at once.
func (a *App) verLook(v *verService) (int, error) {
	if !v.busy.CompareAndSwap(false, true) {
		return 0, nil
	}
	defer v.busy.Store(false)
	n, err := v.s.Look(v.ctx)
	uiDo(func() {
		v.err = err
		if a.verView != nil {
			a.verView.reload()
		}
	})
	return n, err
}

func (a *App) verStop() {
	if a.vers != nil {
		a.vers.cancel()
		a.vers.s.Close()
		a.vers = nil
	}
}

func (a *App) startVersionsAtLaunch() {
	if a.cfg.Versions.On && len(a.cfg.Versions.Roots) > 0 {
		if err := a.verStart(); err != nil {
			a.setStatusNote(tr("Versions of files are not being kept: ") + err.Error())
		}
	}
}

func (a *App) verRootOf(p string) string {
	for _, r := range a.cfg.Versions.Roots {
		if p == r || strings.HasPrefix(p, r+string(filepath.Separator)) {
			return r
		}
	}
	return ""
}

// ---------------------------------------------------------------- the window

type verView struct {
	a      *App
	frame  *docFrame
	from   *Panel
	file   string // the file whose versions are shown; "" = the deleted files of dir
	dir    string
	list   *docList
	vs     []versions.Version
	sel    int
	title  *widget.Label
	status *widget.Label
	tmp    string // copies opened for viewing
	body   *fyne.Container
}

// say sets the status line; the list moves down when it takes more lines.
func (v *verView) say(s string) {
	v.status.SetText(s)
	if v.body != nil {
		v.body.Refresh()
	}
}

// showVersions: the versions of the file under the cursor, or the files
// deleted in the folder.
func (a *App) showVersions() {
	p := a.activePanel()
	t := p.tab()
	if t == nil {
		return
	}
	dir, ok := p.currentDirLocal()
	if !ok {
		a.showError(errors.New(tr("Open a folder on this computer: versions are kept of its files.")))
		return
	}
	file := ""
	if e, has := t.current(); has && !e.IsDir && e.Name != ".." {
		file = filepath.Join(dir, e.Name)
	}
	open := func() { a.versionsDoc(p, file, dir) }
	if a.vers != nil && a.verRootOf(dir) != "" {
		open()
		return
	}
	a.verOffer(dir, open)
}

// verOffer proposes keeping versions of a folder.
func (a *App) verOffer(dir string, then func()) {
	msg := fmt.Sprintf(tr("Keep earlier versions of the files in %s?\n\nEvery %d minutes TwinFM copies the files changed since the last look (each content once, compressed) to %s, while it runs; deleted files can be brought back too. Versions are kept %d days; files over %d MiB are not kept. Settings… changes this.\n\nThis is not a backup: on the same disk, a broken disk takes the versions with it. Settings… can put them on another disk."),
		dir, int(a.verInterval().Minutes()), versionsDir(a), a.verKeepDays(), a.verMaxFile())
	if a.vers != nil {
		msg = fmt.Sprintf(tr("Versions are not kept of %s. Keep them of it too?"), dir)
	}
	confirm(a.win, tr("Versions of files"), msg, tr("Keep versions"), func(ok bool) {
		if !ok {
			return
		}
		var roots []string
		for _, r := range a.cfg.Versions.Roots {
			if !strings.HasPrefix(r, dir+string(filepath.Separator)) { // one inside the new is in it
				roots = append(roots, r)
			}
		}
		a.cfg.Versions.Roots = append(roots, dir)
		a.cfg.Versions.On = true
		_ = a.cfg.Save()
		if err := a.verStart(); err != nil {
			a.showError(err)
			return
		}
		then()
	})
}

func (a *App) versionsDoc(p *Panel, file, dir string) {
	if a.verView != nil {
		a.verView.frame.Close()
	}
	v := &verView{a: a, from: p, file: file, dir: dir}
	f := newDocFrame(a)
	f.owner = v
	v.frame = f
	v.title = widget.NewLabel("")
	v.title.TextStyle.Bold = true
	v.title.Truncation = fyne.TextTruncateEllipsis
	v.status = widget.NewLabel("")
	v.status.Wrapping = fyne.TextWrapWord
	low := func(b *widget.Button) *widget.Button { b.Importance = widget.LowImportance; return b }
	header, _ := docHeader(tr("Versions of files"),
		low(widget.NewButtonWithIcon("", theme.ViewFullScreenIcon(), func() { f.toggleMaximize() })),
		low(widget.NewButtonWithIcon("", theme.CancelIcon(), f.Close)))
	buttons := container.NewGridWithColumns(3,
		low(widget.NewButtonWithIcon(tr("View"), theme.VisibilityIcon(), v.view)),
		low(widget.NewButtonWithIcon(tr("Compare with now"), theme.ContentCopyIcon(), v.compare)),
		low(widget.NewButtonWithIcon(tr("Bring back"), theme.HistoryIcon(), v.restore)),
		low(widget.NewButtonWithIcon(tr("Bring back as a copy"), theme.ContentPasteIcon(), v.restoreCopy)),
		low(widget.NewButtonWithIcon(tr("Deleted files here"), theme.DeleteIcon(), v.deletedHere)),
		low(widget.NewButtonWithIcon(tr("Keep now"), theme.DocumentSaveIcon(), v.keepNow)),
		low(widget.NewButtonWithIcon(tr("Settings…"), theme.SettingsIcon(), v.settings)),
		low(widget.NewButtonWithIcon(tr("Forget these versions"), theme.ContentClearIcon(), v.forget)),
		low(widget.NewButtonWithIcon(tr("Keeping on / off"), theme.MediaRecordIcon(), v.onOff)))
	v.list = newDocList(f,
		func() int { return len(v.vs) },
		func() fyne.CanvasObject {
			l := widget.NewLabel("")
			l.Truncation = fyne.TextTruncateEllipsis
			return l
		},
		func(i widget.ListItemID, o fyne.CanvasObject) { v.setRow(o.(*widget.Label), i) })
	v.list.OnSelected = func(i widget.ListItemID) { v.sel = i; f.focusAfterTap(v.list) }
	v.body = container.NewBorder(container.NewVBox(header, buttons, v.title, v.status), nil, nil, nil, v.list)
	f.SetContent(v.body)
	f.onKey = func(ev *fyne.KeyEvent) {
		switch ev.Name {
		case fyne.KeyEscape:
			f.Close()
		case fyne.KeyReturn, fyne.KeyEnter, fyne.KeyF3:
			v.view()
		case fyne.KeyDelete:
			v.forget()
		case fyne.KeyUp, fyne.KeyDown:
			if len(v.vs) == 0 {
				return
			}
			d := 1
			if ev.Name == fyne.KeyUp {
				d = -1
			}
			v.sel = max(0, min(len(v.vs)-1, v.sel+d))
			v.list.Select(v.sel)
			v.list.ScrollTo(v.sel)
		}
	}
	f.onRune = func(r rune) {
		switch r {
		case 'r', 'R':
			v.restore()
		case 'c', 'C':
			v.compare()
		case 's', 'S':
			v.restoreCopy()
		case 'd', 'D':
			v.deletedHere()
		}
	}
	f.onClosed = func() {
		if a.verView == v {
			a.verView = nil
		}
		if v.tmp != "" {
			os.RemoveAll(v.tmp)
		}
	}
	a.verView = v
	p.other().openDoc(f)
	v.reload()
	f.focus()
}

func (v *verView) reload() {
	a := v.a
	if a.vers == nil {
		v.vs = nil
		v.list.Refresh()
		v.title.SetText("")
		v.say(tr("Versions are not being kept. Keeping on / off starts it."))
		return
	}
	var err error
	if v.file != "" {
		v.title.SetText(fmt.Sprintf(tr("Versions of %s"), v.file))
		v.vs, err = a.vers.s.Versions(v.file)
	} else {
		v.title.SetText(fmt.Sprintf(tr("Files deleted in %s"), v.dir))
		v.vs, err = a.vers.s.Deleted(v.dir)
	}
	if err != nil {
		v.say(err.Error())
		return
	}
	v.sel = max(0, min(v.sel, len(v.vs)-1))
	v.list.Refresh()
	if len(v.vs) > 0 {
		v.list.Select(v.sel)
	}
	st := a.vers.s.Status()
	last := tr("not yet")
	if !st.Last.IsZero() {
		last = st.Last.Format("15:04")
	}
	s := fmt.Sprintf(tr("%d shown. Keeping versions of %s: %d files, %d versions, %s in %s. A look every %d minutes (the last at %s)."),
		len(v.vs), strings.Join(a.cfg.Versions.Roots, ", "), st.Files, st.Versions, humanSize(st.Stored), a.vers.s.Dir(), int(a.verInterval().Minutes()), last)
	if st.Skipped > 0 {
		s += " " + fmt.Sprintf(tr("%d files over %d MiB are not kept."), st.Skipped, a.verMaxFile())
	}
	if a.vers.err != nil {
		s += " " + a.vers.err.Error()
	}
	if v.file != "" && a.verRootOf(v.file) == "" {
		s = tr("This file is not in a folder whose versions are kept.") + " " + s
	}
	if len(v.vs) == 0 && v.file != "" {
		s = tr("No versions of this file yet: it is kept at the next look, and each change after.") + " " + s
	}
	if len(v.vs) == 0 && v.file == "" {
		s = tr("No deleted files found here yet: a deletion is noticed at the next look (Keep now looks at once).") + " " + s
	}
	v.say(s)
}

// same: the version is what the file is now.
func (v *verView) same(x versions.Version) bool {
	fi, err := os.Stat(x.Path)
	return err == nil && !x.Deleted && fi.Size() == x.Size && fi.ModTime().Equal(x.MTime)
}

func (v *verView) setRow(l *widget.Label, i int) {
	x := v.vs[i]
	rel := x.Path
	if r, err := filepath.Rel(v.dir, x.Path); err == nil && !strings.HasPrefix(r, "..") {
		rel = r
	}
	l.Importance = widget.MediumImportance
	switch {
	case v.file == "" && !x.Time.IsZero():
		l.SetText(fmt.Sprintf(tr("found deleted %s   %s   %s   (modified %s)"), x.Time.Format("2006-01-02 15:04"), rel, humanSize(x.Size), x.MTime.Format("2006-01-02 15:04")))
	case x.Deleted:
		l.Importance = widget.WarningImportance
		l.SetText(fmt.Sprintf(tr("%s   found deleted"), x.Time.Format("2006-01-02 15:04")))
	default:
		s := fmt.Sprintf(tr("%s   modified %s   %s"), x.Time.Format("2006-01-02 15:04"), x.MTime.Format("2006-01-02 15:04:05"), humanSize(x.Size))
		if v.same(x) {
			s += "   · " + tr("as it is now")
		}
		l.SetText(s)
	}
}

func (v *verView) selected() (versions.Version, bool) {
	if v.sel < 0 || v.sel >= len(v.vs) || v.a.vers == nil {
		return versions.Version{}, false
	}
	x := v.vs[v.sel]
	if x.Deleted {
		v.say(tr("This line only says when the file was found deleted: choose a version under it."))
		return x, false
	}
	return x, true
}

func (v *verView) view() {
	x, ok := v.selected()
	if !ok {
		return
	}
	a := v.a
	s := a.vers.s
	a.runQuick(tr("Reading…"), func() (func(), error) {
		if v.tmp == "" {
			d, err := os.MkdirTemp("", "twinfm-version-*")
			if err != nil {
				return nil, err
			}
			v.tmp = d
		}
		dst := filepath.Join(v.tmp, x.Time.Format("150405")+"-"+filepath.Base(x.Path))
		if err := s.Restore(x, dst); err != nil {
			return nil, err
		}
		p := vfs.FromOS(dst)
		e, err := a.local.Stat(p)
		if err != nil {
			return nil, err
		}
		return func() { a.openViewer(a.local, p, e) }, nil
	})
}

func (v *verView) compare() {
	x, ok := v.selected()
	if !ok {
		return
	}
	a := v.a
	s := a.vers.s
	a.runQuick(tr("Reading…"), func() (func(), error) {
		r, err := s.Open(x)
		if err != nil {
			return nil, err
		}
		old, err := io.ReadAll(io.LimitReader(r, diffLimit+1))
		r.Close()
		if err != nil {
			return nil, err
		}
		if len(old) > diffLimit || isBinary(old) {
			return nil, fmt.Errorf(tr("%s is not a text file"), filepath.Base(x.Path))
		}
		now, err := readText(a.local, vfs.FromOS(x.Path))
		if err != nil {
			if errors.Is(err, os.ErrNotExist) {
				return nil, fmt.Errorf(tr("%s is not there any more: bring it back first."), x.Path)
			}
			return nil, err
		}
		name := filepath.Base(x.Path)
		left := diffSource{title: fmt.Sprintf(tr("%s as of %s"), name, x.MTime.Format("2006-01-02 15:04")), short: name + " " + x.MTime.Format("01-02 15:04"), data: old}
		right := diffSource{fs: a.local, path: vfs.FromOS(x.Path), title: x.Path, short: name, data: now, writable: true}
		return func() { a.showDiff(left, right) }, nil
	})
}

func (v *verView) restore() {
	x, ok := v.selected()
	if !ok {
		return
	}
	a := v.a
	_, err := os.Stat(x.Path)
	there := err == nil
	if there && v.same(x) {
		v.say(tr("The file is already as in this version."))
		return
	}
	msg := fmt.Sprintf(tr("Put %s back as it was on %s?"), x.Path, x.MTime.Format("2006-01-02 15:04"))
	if there {
		msg += "\n\n" + tr("What is there now is kept as a version first, so this can be undone.")
	}
	confirm(a.win, tr("Bring back"), msg, tr("Bring back"), func(ok bool) {
		defer v.frame.focus()
		if ok {
			v.doRestore(x, x.Path)
		}
	})
}

func (v *verView) restoreCopy() {
	x, ok := v.selected()
	if !ok {
		return
	}
	ext := filepath.Ext(x.Path)
	base := strings.TrimSuffix(x.Path, ext) + " (" + x.MTime.Format("2006-01-02 15-04") + ")"
	to := base + ext
	for i := 2; ; i++ {
		if _, err := os.Lstat(to); err != nil {
			break
		}
		to = base + " " + strconv.Itoa(i) + ext
	}
	v.doRestore(x, to)
}

func (v *verView) doRestore(x versions.Version, to string) {
	a := v.a
	s := a.vers.s
	a.runQuick(tr("Bringing back…"), func() (func(), error) {
		if err := s.Restore(x, to); err != nil {
			return nil, err
		}
		return func() {
			v.from.navigate(a.local, vfs.FromOS(filepath.Dir(to)), nil, filepath.Base(to))
			v.reload()
			v.say(fmt.Sprintf(tr("Brought back: %s"), to))
		}, nil
	})
}

func (v *verView) deletedHere() {
	if v.file == "" {
		if e, ok := v.from.tab().current(); ok && !e.IsDir && e.Name != ".." {
			v.file = filepath.Join(v.dir, e.Name)
		} else {
			return
		}
	} else {
		v.file = ""
	}
	v.sel = 0
	v.reload()
}

func (v *verView) keepNow() {
	a := v.a
	if a.vers == nil {
		v.onOff()
		return
	}
	sv := a.vers
	v.say(tr("Looking…"))
	go func() {
		n, err := a.verLook(sv)
		uiDo(func() {
			if err == nil {
				v.say(fmt.Sprintf(tr("Versions kept now: %d."), n) + "  " + v.status.Text)
			}
		})
	}()
}

func (v *verView) forget() {
	a := v.a
	if a.vers == nil {
		return
	}
	what := v.file
	if what == "" {
		x, ok := v.selected()
		if !ok {
			return
		}
		what = x.Path
	}
	confirm(a.win, tr("Forget these versions"), fmt.Sprintf(tr("Remove all kept versions of %s from the store? The file itself is not touched. This cannot be undone."), what), tr("Forget"), func(ok bool) {
		defer v.frame.focus()
		if ok {
			if err := a.vers.s.Forget(what); err != nil {
				a.showError(err)
			}
			v.reload()
		}
	})
}

func (v *verView) onOff() {
	a := v.a
	if a.vers != nil {
		a.verStop()
		a.cfg.Versions.On = false
		_ = a.cfg.Save()
		v.reload()
		return
	}
	a.verOffer(v.dir, v.reload)
}

// settings: the folders, where the versions are kept, and how long.
func (v *verView) settings() {
	a := v.a
	c := a.cfg.Versions
	roots := newDlgEntry()
	roots.MultiLine = true
	roots.SetMinRowsVisible(3)
	roots.SetText(strings.Join(c.Roots, "\n"))
	addHere := widget.NewButton(tr("Add the folder of the other panel"), func() {
		t := strings.TrimSpace(roots.Text)
		if t != "" {
			t += "\n"
		}
		roots.SetText(t + v.dir)
	})
	excl := newDlgEntry()
	excl.SetText(strings.Join(a.verExclude(), ", "))
	store := newDlgEntry()
	store.SetText(versionsDir(a))
	num := func(n int) *dlgEntry { e := newDlgEntry(); e.SetText(strconv.Itoa(n)); return e }
	every, maxFile, keep, space := num(int(a.verInterval().Minutes())), num(a.verMaxFile()), num(a.verKeepDays()), num(c.SpaceGiB)
	d := dialog.NewForm(tr("Versions: settings"), tr("Save"), tr("Cancel"), []*widget.FormItem{
		widget.NewFormItem(tr("Folders"), roots),
		widget.NewFormItem("", addHere),
		widget.NewFormItem(tr("Left out"), excl),
		widget.NewFormItem(tr("Kept in"), store),
		widget.NewFormItem(tr("Look every (minutes)"), every),
		widget.NewFormItem(tr("Largest file (MiB)"), maxFile),
		widget.NewFormItem(tr("Keep (days)"), keep),
		widget.NewFormItem(tr("Most space (GiB, 0: no limit)"), space),
	}, func(ok bool) {
		defer v.frame.focus()
		if !ok {
			return
		}
		var rs []string
		for _, l := range strings.Split(roots.Text, "\n") {
			if l = strings.TrimSpace(l); l == "" {
				continue
			}
			if fi, err := os.Stat(l); err != nil || !fi.IsDir() {
				a.showError(fmt.Errorf(tr("%s is not a folder of this computer."), l))
				return
			}
			rs = append(rs, filepath.Clean(l))
		}
		var ex []string
		for _, x := range strings.Split(excl.Text, ",") {
			if x = strings.TrimSpace(x); x != "" {
				ex = append(ex, x)
			}
		}
		nums := []struct {
			e        *dlgEntry
			min, max int
			name     string
			to       *int
		}{{every, 1, 1440, tr("Look every (minutes)"), &c.Interval}, {maxFile, 1, 1 << 20, tr("Largest file (MiB)"), &c.MaxFile}, {keep, 1, 36500, tr("Keep (days)"), &c.KeepDays}, {space, 0, 1 << 20, tr("Most space (GiB, 0: no limit)"), &c.SpaceGiB}}
		for _, n := range nums {
			x, err := strconv.Atoi(strings.TrimSpace(n.e.Text))
			if err != nil || x < n.min || x > n.max {
				a.showError(fmt.Errorf(tr("%s: a number from %d to %d."), n.name, n.min, n.max))
				return
			}
			*n.to = x
		}
		st := filepath.Clean(strings.TrimSpace(store.Text))
		if !filepath.IsAbs(st) {
			a.showError(errors.New(tr("Kept in: a full path of a folder.")))
			return
		}
		c.Store = ""
		if st != filepath.Join(dataHome(), "twinfm", "versions") {
			c.Store = st
		}
		c.Roots, c.Exclude = rs, ex
		if ex == nil {
			c.Exclude = []string{}
		}
		if len(rs) == 0 {
			c.On = false
		}
		a.cfg.Versions = c
		_ = a.cfg.Save()
		if a.vers != nil {
			a.verStop()
			if c.On {
				if err := a.verStart(); err != nil {
					a.showError(err)
				}
			}
		}
		v.reload()
	}, a.win)
	d.Resize(fyne.NewSize(640, 0))
	armForm(a.win, d, roots, excl, store, every, maxFile, keep, space)
}

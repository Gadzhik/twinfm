package ui

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"

	"twinfm/internal/platform"
	"twinfm/internal/snapshots"
	"twinfm/internal/vfs"
)

// The time machine: the snapshots the system keeps of a disk (btrfs with
// snapper on Linux, shadow copies on Windows, Time Machine backups on
// macOS), and how a file or a folder was in them.

// snapsFor finds the snapshots; tests set their own.
var snapsFor = snapshots.For

type snapRow struct {
	snap  snapshots.Snap
	path  string // in the snapshot
	dir   bool
	size  int64
	mtime time.Time
	count int       // snapshots with this state
	first time.Time // the oldest of them
}

type snapView struct {
	a      *App
	from   *Panel
	frame  *docFrame
	target string // the file or folder on the disk now
	dir    bool
	rows   []snapRow
	list   *docList
	sel    int
	status *widget.Label
	body   *fyne.Container
	tmp    string
}

func snapKind(k string) string {
	switch k {
	case "snapper":
		return tr("snapshot")
	case "shadow":
		return tr("shadow copy")
	case "timemachine":
		return "Time Machine"
	}
	return k
}

// snapProblem says why no snapshot is shown, and what to do.
func snapProblem(err error) string {
	var p *snapshots.Problem
	if !errors.As(err, &p) {
		return err.Error()
	}
	var what string
	switch {
	case errors.Is(err, snapshots.ErrNone):
		what = tr("There are no snapshots of %s.")
	case errors.Is(err, snapshots.ErrNoAccess):
		what = tr("The snapshots of %s cannot be read.")
	default:
		what = tr("%s has no snapshots.")
	}
	return fmt.Sprintf(what, p.Where) + "\n\n" + tr(p.Hint)
}

// showSnapshots: the file under the cursor, or the folder (on "..", the
// folder open), as it was in the system's snapshots.
func (a *App) showSystemSnapshots() {
	p := a.activePanel()
	t := p.tab()
	if t == nil {
		return
	}
	dir, ok := p.currentDirLocal()
	if !ok {
		a.showError(errors.New(tr("Open a folder on this computer: its disk's snapshots are looked at.")))
		return
	}
	target, isDir := dir, true
	if e, has := t.current(); has && e.Name != ".." {
		target, isDir = filepath.Join(dir, e.Name), e.IsDir
	}
	a.runQuick(tr("Looking for snapshots…"), func() (func(), error) {
		snaps, err := snapsFor(target)
		if err != nil {
			return func() { message(a.win, tr("Snapshots of the system"), snapProblem(err), nil) }, nil
		}
		var rows []snapRow
		if isDir { // every snapshot: the folder as it was in it
			for _, s := range snaps {
				q := s.Path(target)
				if fi, err := os.Stat(q); err == nil && fi.IsDir() {
					rows = append(rows, snapRow{snap: s, path: q, dir: true, mtime: fi.ModTime(), count: 1, first: s.Time})
				}
			}
		} else {
			for _, st := range snapshots.States(snaps, target) {
				rows = append(rows, snapRow{snap: st.Last, path: st.Path, dir: st.Dir, size: st.Size, mtime: st.MTime, count: st.Count, first: st.First.Time})
			}
		}
		return func() { a.snapshotsDoc(p, target, isDir, rows, len(snaps)) }, nil
	})
}

func (a *App) snapshotsDoc(p *Panel, target string, isDir bool, rows []snapRow, total int) {
	v := &snapView{a: a, from: p, target: target, dir: isDir, rows: rows}
	f := newDocFrame(a)
	f.owner = v
	v.frame = f
	v.status = widget.NewLabel("")
	v.status.Wrapping = fyne.TextWrapWord
	low := func(b *widget.Button) *widget.Button { b.Importance = widget.LowImportance; return b }
	header, _ := docHeader(tr("Snapshots of the system")+" — "+target,
		low(widget.NewButtonWithIcon("", theme.ViewFullScreenIcon(), func() { f.toggleMaximize() })),
		low(widget.NewButtonWithIcon("", theme.CancelIcon(), f.Close)))
	buttons := container.NewGridWithColumns(3,
		low(widget.NewButtonWithIcon(tr("Open in the panel"), theme.FolderOpenIcon(), v.open)),
		low(widget.NewButtonWithIcon(tr("View"), theme.VisibilityIcon(), v.view)),
		low(widget.NewButtonWithIcon(tr("Compare with now"), theme.ContentCopyIcon(), v.compare)),
		low(widget.NewButtonWithIcon(tr("Bring back"), theme.HistoryIcon(), v.restore)),
		low(widget.NewButtonWithIcon(tr("Bring back as a copy"), theme.ContentPasteIcon(), v.restoreCopy)))
	v.list = newDocList(f,
		func() int { return len(v.rows) },
		func() fyne.CanvasObject {
			l := widget.NewLabel("")
			l.Truncation = fyne.TextTruncateEllipsis
			return l
		},
		func(i widget.ListItemID, o fyne.CanvasObject) { v.setRow(o.(*widget.Label), v.rows[i]) })
	v.list.OnSelected = func(i widget.ListItemID) { v.sel = i; f.focusAfterTap(v.list) }
	v.body = container.NewBorder(container.NewVBox(header, buttons, v.status), nil, nil, nil, v.list)
	f.SetContent(v.body)
	f.onKey = func(ev *fyne.KeyEvent) {
		switch ev.Name {
		case fyne.KeyEscape:
			f.Close()
		case fyne.KeyReturn, fyne.KeyEnter:
			v.open()
		case fyne.KeyF3:
			v.view()
		case fyne.KeyUp, fyne.KeyDown:
			if len(v.rows) == 0 {
				return
			}
			d := 1
			if ev.Name == fyne.KeyUp {
				d = -1
			}
			v.sel = max(0, min(len(v.rows)-1, v.sel+d))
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
		}
	}
	f.onClosed = func() {
		if v.tmp != "" {
			os.RemoveAll(v.tmp)
		}
	}
	p.other().openDoc(f)
	if len(rows) > 0 {
		v.list.Select(0)
	}
	s := fmt.Sprintf(tr("%d snapshots of the disk; %s is in %d of them, %d different states shown."), total, filepath.Base(target), v.countIn(), len(rows))
	if isDir {
		s = fmt.Sprintf(tr("%d snapshots of the disk; the folder is in %d of them."), total, len(rows))
	}
	v.say(s + " " + tr("Enter opens it in the panel as it was (read only): copy from there with F5. The snapshots are only read."))
	f.focus()
}

func (v *snapView) countIn() int {
	n := 0
	for _, r := range v.rows {
		n += r.count
	}
	return n
}

func (v *snapView) say(s string) {
	v.status.SetText(s)
	v.body.Refresh()
}

func (v *snapView) setRow(l *widget.Label, r snapRow) {
	s := fmt.Sprintf("%s   %s %s", r.snap.Time.Format("2006-01-02 15:04"), snapKind(r.snap.Kind), r.snap.ID)
	if r.snap.Note != "" {
		s += " (" + r.snap.Note + ")"
	}
	if !r.dir {
		s += "   " + fmt.Sprintf(tr("modified %s"), r.mtime.Format("2006-01-02 15:04")) + "   " + humanSize(r.size)
		if r.count > 1 {
			s += "   " + fmt.Sprintf(tr("(the same in %d snapshots since %s)"), r.count, r.first.Format("2006-01-02 15:04"))
		}
		if fi, err := os.Stat(v.target); err == nil && fi.Size() == r.size && fi.ModTime().Equal(r.mtime) {
			s += "   · " + tr("as it is now")
		}
	}
	l.SetText(s)
}

func (v *snapView) current() (snapRow, bool) {
	if v.sel < 0 || v.sel >= len(v.rows) {
		return snapRow{}, false
	}
	return v.rows[v.sel], true
}

// open shows the snapshot's folder in the panel, on the file.
func (v *snapView) open() {
	r, ok := v.current()
	if !ok {
		return
	}
	dir, name := filepath.Dir(r.path), filepath.Base(r.path)
	if r.dir && v.dir {
		dir, name = r.path, ""
	}
	v.from.navigate(v.a.local, vfs.FromOS(dir), nil, name)
	v.from.focus()
}

func (v *snapView) file() (snapRow, bool) {
	r, ok := v.current()
	if !ok {
		return r, false
	}
	if r.dir {
		v.say(tr("This is a folder: Enter opens it as it was, and its files can be copied from there."))
		return r, false
	}
	return r, true
}

func (v *snapView) view() {
	r, ok := v.file()
	if !ok {
		return
	}
	a := v.a
	p := vfs.FromOS(r.path)
	e, err := a.local.Stat(p)
	if err != nil {
		a.showError(err)
		return
	}
	a.openViewer(a.local, p, e)
}

func (v *snapView) compare() {
	r, ok := v.file()
	if !ok {
		return
	}
	a := v.a
	a.runQuick(tr("Reading…"), func() (func(), error) {
		old, err := readText(a.local, vfs.FromOS(r.path))
		if err != nil {
			return nil, err
		}
		now, err := readText(a.local, vfs.FromOS(v.target))
		if err != nil {
			if errors.Is(err, os.ErrNotExist) {
				return nil, fmt.Errorf(tr("%s is not there any more: bring it back first."), v.target)
			}
			return nil, err
		}
		name := filepath.Base(v.target)
		left := diffSource{title: fmt.Sprintf(tr("%s as of %s"), name, r.snap.Time.Format("2006-01-02 15:04")), short: name + " " + r.snap.Time.Format("01-02 15:04"), data: old}
		right := diffSource{fs: a.local, path: vfs.FromOS(v.target), title: v.target, short: name, data: now, writable: true}
		return func() { a.showDiff(left, right) }, nil
	})
}

func (v *snapView) restore() {
	r, ok := v.file()
	if !ok {
		return
	}
	a := v.a
	msg := fmt.Sprintf(tr("Put %s back as it was in the snapshot of %s?"), v.target, r.snap.Time.Format("2006-01-02 15:04"))
	if _, err := os.Stat(v.target); err == nil {
		if a.vers != nil && a.verRootOf(v.target) != "" {
			msg += "\n\n" + tr("What is there now is kept as a version first, so this can be undone.")
		} else {
			msg += "\n\n" + tr("What is there now goes to the trash first, so this can be undone.")
		}
	}
	confirm(a.win, tr("Bring back"), msg, tr("Bring back"), func(ok bool) {
		defer v.frame.focus()
		if ok {
			v.doRestore(r, v.target, true)
		}
	})
}

func (v *snapView) restoreCopy() {
	r, ok := v.file()
	if !ok {
		return
	}
	ext := filepath.Ext(v.target)
	base := strings.TrimSuffix(v.target, ext) + " (" + r.snap.Time.Format("2006-01-02 15-04") + ")"
	to := base + ext
	for i := 2; ; i++ {
		if _, err := os.Lstat(to); err != nil {
			break
		}
		to = base + " " + strconv.Itoa(i) + ext
	}
	v.doRestore(r, to, false)
}

// doRestore copies the file out of the snapshot; what is at to is kept
// first (as a version, or in the trash).
func (v *snapView) doRestore(r snapRow, to string, replace bool) {
	a := v.a
	a.runQuick(tr("Bringing back…"), func() (func(), error) {
		if replace {
			if _, err := os.Stat(to); err == nil {
				if a.vers != nil && a.verRootOf(to) != "" {
					if err := a.vers.s.KeepFile(to); err != nil {
						return nil, err
					}
				} else {
					if top, no := platform.NoTrash(to); no {
						return nil, fmt.Errorf(tr("There is no trash on %s: bring it back as a copy instead."), top)
					}
					if err := platform.Trash(to); err != nil {
						return nil, err
					}
				}
			}
		}
		if err := copyOut(r.path, to); err != nil {
			return nil, err
		}
		return func() {
			v.from.navigate(a.local, vfs.FromOS(filepath.Dir(to)), nil, filepath.Base(to))
			v.say(fmt.Sprintf(tr("Brought back: %s"), to))
		}, nil
	})
}

// copyOut writes a file through a temporary name, keeping its time.
func copyOut(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	fi, err := in.Stat()
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(dst), "."+filepath.Base(dst)+".twinfm-part-*")
	if err != nil {
		return err
	}
	if _, err := io.Copy(tmp, in); err != nil {
		tmp.Close()
		os.Remove(tmp.Name())
		return err
	}
	if err := tmp.Close(); err != nil {
		os.Remove(tmp.Name())
		return err
	}
	os.Chmod(tmp.Name(), fi.Mode().Perm()|0o200)
	os.Chtimes(tmp.Name(), time.Now(), fi.ModTime())
	if err := os.Rename(tmp.Name(), dst); err != nil {
		os.Remove(tmp.Name())
		return err
	}
	return nil
}

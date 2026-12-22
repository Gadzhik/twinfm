package ui

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/dialog"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"

	"twinfm/internal/platform"
	"twinfm/internal/syncthing"
	"twinfm/internal/undo"
	"twinfm/internal/vfs"
)

// stFinder finds the Syncthing to ask; tests put a fake one here.
var stFinder = syncthing.Find

// stState is what the Syncthing window shows of a folder.
type stState struct {
	dir       string // the panel's folder
	root      string // the Syncthing folder's top (.stfolder), or ""
	report    *syncthing.Report
	apiErr    error
	client    *syncthing.Client
	conflicts []syncthing.Conflict
	file      string // the file under the cursor, for its versions
	versions  []syncthing.Version
}

func (a *App) gatherST(dir, file string) *stState {
	s := &stState{dir: dir, file: file}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	s.client, s.apiErr = stFinder()
	if s.apiErr == nil {
		s.report, s.apiErr = s.client.FolderOf(ctx, dir)
	}
	s.root = syncthing.Root(dir)
	if s.root == "" && s.report != nil {
		s.root = s.report.Folder.Path
	}
	top := s.root
	if top == "" {
		top = dir
	}
	s.conflicts = syncthing.Conflicts(top)
	if file != "" && s.root != "" {
		s.versions = syncthing.Versions(s.root, file)
	}
	return s
}

// showSyncthing shows the Syncthing state of the panel's folder, its
// conflict copies and the old versions of the file under the cursor.
func (a *App) showSyncthing() {
	p := a.activePanel()
	t := p.tab()
	lp, ok := t.fs.(vfs.LocalPather)
	if !ok {
		a.showError(errors.New(tr("Syncthing works with this computer's own folders: open one of them.")))
		return
	}
	dir := lp.LocalPath(t.path)
	file := ""
	if e, ok := t.current(); ok && !e.IsDir && e.Name != ".." {
		file = lp.LocalPath(t.fs.Join(t.path, e.Name))
	}
	a.runQuick(tr("Asking Syncthing…"), func() (func(), error) {
		s := a.gatherST(dir, file)
		return func() { a.stDialog(s) }, nil
	})
}

func (s *stState) statusText() string {
	var b strings.Builder
	switch {
	case s.report != nil:
		r := s.report
		name := r.Folder.Label
		if name == "" {
			name = r.Folder.ID
		}
		fmt.Fprintf(&b, tr("Syncthing folder \"%s\": %s"), name, r.Folder.Path)
		b.WriteString("\n")
		st := stStateName(r.Status.State)
		if r.Folder.Paused {
			st = tr("paused")
		}
		fmt.Fprintf(&b, tr("State: %s"), st)
		if r.Status.GlobalBytes > 0 {
			done := 100 * float64(r.Status.GlobalBytes-r.Status.NeedBytes) / float64(r.Status.GlobalBytes)
			fmt.Fprintf(&b, tr(", %.0f%% in sync"), done)
		}
		if r.Status.NeedFiles > 0 || r.Status.NeedDeletes > 0 {
			fmt.Fprintf(&b, tr(", still to fetch: %d files (%s)"), r.Status.NeedFiles, humanSize(r.Status.NeedBytes))
		}
		b.WriteString("\n")
		if r.Status.Error != "" {
			b.WriteString(tr("Error:") + " " + r.Status.Error + "\n")
		}
		if len(r.Devices) == 0 {
			b.WriteString(tr("Shared with no other device.") + "\n")
		}
		for _, d := range r.Devices {
			on := tr("not connected")
			if d.Connected {
				on = tr("connected")
			}
			fmt.Fprintf(&b, "• %s: %s\n", d.Name, on)
		}
		if len(r.Errors) > 0 {
			fmt.Fprintf(&b, tr("Files that could not be synced: %d"), len(r.Errors))
			b.WriteString("\n")
			for i, e := range r.Errors {
				if i == 5 {
					b.WriteString("…\n")
					break
				}
				b.WriteString("  " + e + "\n")
			}
		}
	case errors.Is(s.apiErr, syncthing.ErrNoConfig):
		b.WriteString(tr("Syncthing is not set up on this computer (no config.xml), so its state is not known. Conflict copies and old versions are found by their files all the same.") + "\n")
	case errors.Is(s.apiErr, syncthing.ErrNotRunning):
		b.WriteString(tr("Syncthing is not running, so its state is not known. Conflict copies and old versions are found by their files all the same.") + "\n")
	case errors.Is(s.apiErr, syncthing.ErrNotShared):
		b.WriteString(tr("This folder is not in any of Syncthing's folders.") + "\n")
	case s.apiErr != nil:
		b.WriteString(tr("Syncthing could not be asked:") + " " + s.apiErr.Error() + "\n")
	}
	if s.report == nil && s.root != "" {
		fmt.Fprintf(&b, tr("Its Syncthing folder (.stfolder) begins at %s."), s.root)
		b.WriteString("\n")
	}
	return strings.TrimSpace(b.String())
}

func stStateName(st string) string {
	switch st {
	case "idle":
		return tr("up to date")
	case "scanning", "scan-waiting":
		return tr("looking at the files")
	case "syncing", "sync-waiting", "sync-preparing":
		return tr("syncing")
	case "cleaning", "clean-waiting":
		return tr("cleaning up")
	case "error":
		return tr("error")
	}
	return st
}

func (a *App) stDialog(s *stState) {
	var d dialog.Dialog
	box := container.NewVBox()
	reopen := func() {
		d.Hide()
		a.runQuick(tr("Asking Syncthing…"), func() (func(), error) {
			n := a.gatherST(s.dir, s.file)
			return func() { a.stDialog(n) }, nil
		})
	}
	status := widget.NewLabel(s.statusText())
	status.Wrapping = fyne.TextWrapWord
	box.Add(status)
	if s.report != nil {
		scan := widget.NewButtonWithIcon(tr("Look at the files again now"), theme.ViewRefreshIcon(), func() {
			id := s.report.Folder.ID
			a.runQuick(tr("Asking Syncthing…"), func() (func(), error) {
				ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
				defer cancel()
				if err := s.client.Scan(ctx, id); err != nil {
					return nil, err
				}
				return reopen, nil
			})
		})
		box.Add(container.NewHBox(scan))
	}

	box.Add(widget.NewSeparator())
	head := widget.NewLabelWithStyle(fmt.Sprintf(tr("Conflict copies: %d"), len(s.conflicts)), fyne.TextAlignLeading, fyne.TextStyle{Bold: true})
	box.Add(head)
	if len(s.conflicts) == 0 {
		box.Add(widget.NewLabel(tr("None: no file was changed on two devices at once.")))
	} else {
		hint := widget.NewLabel(tr("When a file was changed on two devices at once, Syncthing keeps one change in the file and the other in a copy named .sync-conflict-<date>-<device>. Keep one of them: the other goes to the trash."))
		hint.Wrapping = fyne.TextWrapWord
		hint.Importance = widget.LowImportance
		box.Add(hint)
	}
	for i, c := range s.conflicts {
		if i == 200 {
			box.Add(widget.NewLabel(fmt.Sprintf(tr("…and %d more"), len(s.conflicts)-200)))
			break
		}
		rel, _ := filepath.Rel(s.dir, c.Original)
		if strings.HasPrefix(rel, "..") {
			rel = c.Original
		}
		_, origErr := os.Stat(c.Original)
		text := fmt.Sprintf(tr("%s: a copy of %s from device %s, %s"), rel, c.When.Format("2006-01-02 15:04"), c.Device, humanSize(c.Size))
		if origErr != nil {
			text += " " + tr("(the file itself is gone)")
		}
		l := widget.NewLabel(text)
		l.Wrapping = fyne.TextWrapWord
		c := c
		cmp := widget.NewButton(tr("Compare"), func() { a.stCompare(c.Original, c.Path) })
		if origErr != nil {
			cmp.Disable()
		}
		keepCopy := widget.NewButton(tr("Keep the copy"), func() {
			d.Hide()
			a.stKeepCopy(c, reopen)
		})
		keepOrig := widget.NewButton(tr("Keep the file"), func() {
			d.Hide()
			a.stKeepOriginal(c, reopen)
		})
		if origErr != nil {
			keepOrig.Disable()
		}
		box.Add(container.NewBorder(nil, nil, nil, container.NewHBox(cmp, keepCopy, keepOrig), l))
	}

	if s.file != "" {
		box.Add(widget.NewSeparator())
		box.Add(widget.NewLabelWithStyle(fmt.Sprintf(tr("Old versions of %s: %d"), filepath.Base(s.file), len(s.versions)), fyne.TextAlignLeading, fyne.TextStyle{Bold: true}))
		if len(s.versions) == 0 {
			msg := tr("None in .stversions: Syncthing keeps old versions only when \"File Versioning\" is on for the folder.")
			if s.root == "" {
				msg = tr("The file is not in a Syncthing folder (no .stfolder above it).")
			}
			l := widget.NewLabel(msg)
			l.Wrapping = fyne.TextWrapWord
			box.Add(l)
		}
		for _, v := range s.versions {
			v := v
			when := tr("deleted or replaced (trash-can versioning)")
			if !v.When.IsZero() {
				when = fmt.Sprintf(tr("replaced on %s"), v.When.Format("2006-01-02 15:04:05"))
			}
			l := widget.NewLabel(fmt.Sprintf("%s, %s", when, humanSize(v.Size)))
			view := widget.NewButton(tr("View"), func() {
				fi, err := os.Stat(v.Path)
				if err != nil {
					a.showError(err)
					return
				}
				d.Hide()
				a.openViewer(a.local, filepath.ToSlash(v.Path), vfs.Entry{Name: filepath.Base(v.Path), Size: fi.Size(), ModTime: fi.ModTime(), Mode: fi.Mode()})
			})
			restore := widget.NewButton(tr("Restore"), func() {
				d.Hide()
				a.stRestore(s.file, v, reopen)
			})
			box.Add(container.NewBorder(nil, nil, nil, container.NewHBox(view, restore), l))
		}
	}
	title := tr("Syncthing")
	if s.report != nil && s.report.Folder.Label != "" {
		title += ": " + s.report.Folder.Label
	}
	scroll := container.NewVScroll(box)
	scroll.SetMinSize(fyne.NewSize(760, 420))
	content, k := withKeys(scroll, func() { d.Hide() }, func() { d.Hide() })
	d = dialog.NewCustom(title, tr("Close"), content, a.win)
	d.SetOnClosed(a.focusActive)
	showDialog(a.win, d)
	a.win.Canvas().Focus(k)
}

// stCompare opens the file and its conflict copy side by side.
func (a *App) stCompare(orig, cp string) {
	a.runQuick(tr("Reading…"), func() (func(), error) {
		var out [2]diffSource
		for i, p := range []string{orig, cp} {
			vp := filepath.ToSlash(p)
			b, err := readText(a.local, vp)
			if err != nil {
				return nil, err
			}
			out[i] = diffSource{fs: a.local, path: vp, title: p, short: filepath.Base(p), data: b, writable: true}
		}
		return func() { a.showDiff(out[0], out[1]) }, nil
	})
}

func (a *App) stAfter(rec undo.Record, err error, then func()) {
	if len(rec.Steps) > 0 {
		a.undo.Add(rec)
	}
	a.refreshBoth()
	if err != nil {
		a.showError(err)
		return
	}
	then()
}

// stKeepCopy puts the conflict copy in the file's place; the file goes
// to the trash. Ctrl+Z takes it back.
func (a *App) stKeepCopy(c syncthing.Conflict, then func()) {
	rec := undo.Record{Kind: undo.KindRename, Items: 1, Name: filepath.Base(c.Original)}
	var err error
	if _, serr := os.Stat(c.Original); serr == nil {
		var t platform.Trashed
		if t, err = platform.TrashItem(c.Original); err == nil {
			rec.Steps = append(rec.Steps, undo.Step{Op: undo.Trashed, From: t.Original, Trash: t})
		}
	}
	if err == nil {
		if err = platform.RenameNoReplace(c.Path, c.Original); err == nil {
			rec.Steps = append(rec.Steps, undo.Step{Op: undo.Renamed, From: c.Path, To: c.Original})
		}
	}
	a.stAfter(rec, err, then)
}

// stKeepOriginal sends the conflict copy to the trash.
func (a *App) stKeepOriginal(c syncthing.Conflict, then func()) {
	rec := undo.Record{Kind: undo.KindTrash, Items: 1, Name: filepath.Base(c.Path)}
	t, err := platform.TrashItem(c.Path)
	if err == nil {
		rec.Steps = append(rec.Steps, undo.Step{Op: undo.Trashed, From: t.Original, Trash: t})
	}
	a.stAfter(rec, err, then)
}

// stRestore puts a copy of an old version in the file's place; the
// file as it is now goes to the trash, the version stays where it is.
func (a *App) stRestore(file string, v syncthing.Version, then func()) {
	rec := undo.Record{Kind: undo.KindCopy, Items: 1, Name: filepath.Base(file)}
	var err error
	if _, serr := os.Stat(file); serr == nil {
		var t platform.Trashed
		if t, err = platform.TrashItem(file); err == nil {
			rec.Steps = append(rec.Steps, undo.Step{Op: undo.Trashed, From: t.Original, Trash: t})
		}
	}
	if err == nil {
		err = copyNew(v.Path, file)
		if err == nil {
			if fi, serr := os.Stat(file); serr == nil {
				rec.Steps = append(rec.Steps, undo.Step{Op: undo.Copied, From: v.Path, To: file, Size: fi.Size(), Mod: fi.ModTime()})
			}
		}
	}
	a.stAfter(rec, err, then)
}

// copyNew copies a file to a name that must not exist yet.
func copyNew(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	fi, err := in.Stat()
	if err != nil {
		return err
	}
	out, err := os.OpenFile(dst, os.O_CREATE|os.O_EXCL|os.O_WRONLY, fi.Mode().Perm())
	if err != nil {
		return err
	}
	_, err = io.Copy(out, in)
	if cerr := out.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		os.Remove(dst)
		return err
	}
	return os.Chtimes(dst, fi.ModTime(), fi.ModTime())
}

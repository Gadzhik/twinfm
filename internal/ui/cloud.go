package ui

import (
	"errors"
	"net/url"
	"runtime"
	"strings"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/dialog"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"

	"twinfm/internal/vfs"
)

// Cloud storage through rclone: Network → Cloud storage lists the remotes
// of the user's rclone config; one opens as a folder in the active panel.

// showCloud lists the rclone remotes.
func (a *App) showCloud() {
	a.runQuick(tr("Starting rclone…"), func() (func(), error) {
		rs, err := vfs.RcloneRemotes()
		return func() {
			if errors.Is(err, vfs.ErrNoRclone) {
				a.rcloneMissing()
				return
			}
			if err != nil {
				a.showError(err)
				return
			}
			a.cloudRemotes = rs
			a.cloudDialog(rs)
		}, nil
	})
}

func (a *App) rcloneMissing() {
	how := tr("Install it with your package manager (e.g. sudo pacman -S rclone, sudo apt install rclone) or from rclone.org.")
	if runtime.GOOS == "windows" {
		how = tr("Install it with: winget install Rclone.Rclone   (or download it from rclone.org and set the path to rclone.exe below).")
	}
	lbl := widget.NewLabel(tr("Cloud storage works through rclone, which is not found.\n\n") + how +
		tr("\nThen set up your clouds with  rclone config  (Google Drive, OneDrive, Dropbox, S3 and many more)."))
	lbl.Wrapping = fyne.TextWrapWord
	path := newDlgEntry()
	path.SetText(a.cfg.RclonePath)
	path.SetPlaceHolder(tr("path to rclone (empty: from PATH)"))
	link, _ := url.Parse("https://rclone.org/downloads/")
	content := container.NewVBox(lbl, widget.NewHyperlink(tr("rclone.org/downloads"), link), widget.NewForm(widget.NewFormItem(tr("rclone"), path)))
	var d *dialog.ConfirmDialog
	d = dialog.NewCustomConfirm(tr("Cloud storage"), tr("Save and retry"), tr("Close"), content, func(ok bool) {
		if !ok {
			a.focusActive()
			return
		}
		a.cfg.RclonePath = strings.TrimSpace(path.Text)
		vfs.RclonePath = a.cfg.RclonePath
		_ = a.cfg.Save()
		a.showCloud()
	}, a.win)
	path.onEnter = func() { d.Confirm() }
	path.onEsc = func() { d.Dismiss() }
	d.Resize(fyne.NewSize(560, 0))
	showDialog(a.win, d)
	a.win.Canvas().Focus(path)
}

// cloudDialog shows the remotes; choosing one opens it.
func (a *App) cloudDialog(rs []string) {
	setup := widget.NewButtonWithIcon(tr("Set up a cloud (rclone config)"), theme.SettingsIcon(), nil)
	if len(rs) == 0 {
		lbl := widget.NewLabel(tr("rclone has no remotes yet. Run  rclone config  to add Google Drive, OneDrive, Dropbox, S3 or any other cloud, then open Cloud storage again."))
		lbl.Wrapping = fyne.TextWrapWord
		var d *dialog.CustomDialog
		setup.OnTapped = func() { d.Hide(); a.term.runCommand("rclone config") }
		d = showCustom(a.win, tr("Cloud storage"), tr("Close"), container.NewVBox(lbl, setup), fyne.NewSize(520, 0), a.focusActive)
		return
	}
	var d *dialog.CustomDialog
	p := a.activePanel()
	list := widget.NewList(func() int { return len(rs) },
		func() fyne.CanvasObject {
			return container.NewHBox(widget.NewIcon(theme.StorageIcon()), widget.NewLabel(""))
		},
		func(i widget.ListItemID, o fyne.CanvasObject) {
			o.(*fyne.Container).Objects[1].(*widget.Label).SetText(rs[i] + ":")
		})
	list.OnSelected = func(i widget.ListItemID) {
		d.Hide()
		a.openCloud(p, rs[i], "/")
	}
	setup.OnTapped = func() { d.Hide(); a.term.runCommand("rclone config") }
	hint := widget.NewLabel(tr("Click a cloud, or ↑ / ↓ and Space"))
	hint.Importance = widget.LowImportance
	h := min(len(rs), 8)
	content := container.NewBorder(nil, container.NewVBox(hint, setup), nil, nil, list)
	d = dialog.NewCustom(tr("Cloud storage"), tr("Close"), content, a.win)
	d.SetOnClosed(a.focusActive)
	d.Resize(fyne.NewSize(420, float32(h)*40+170))
	showDialog(a.win, d)
	a.win.Canvas().Focus(list)
}

// openCloud opens remote at path in panel p.
func (a *App) openCloud(p *Panel, remote, path string) {
	a.setActive(p)
	a.connect(vfs.ConnParams{Proto: "rclone", Host: remote, Dir: path})
}

// cloudMenuItems are the clouds in the drives / bookmarks menu.
func (a *App) cloudMenuItems(p *Panel) []*fyne.MenuItem {
	var items []*fyne.MenuItem
	for _, r := range a.cloudRemotes {
		r := r
		items = append(items, fyne.NewMenuItem("☁ "+r+":", func() { a.openCloud(p, r, "/") }))
	}
	return append(items, fyne.NewMenuItem(tr("☁ Cloud storage…"), func() { a.setActive(p); a.showCloud() }))
}

// cloudBookmark opens a bookmark saved in a cloud ("rclone:gdrive:" + base).
func (a *App) cloudBookmark(p *Panel, conn, path string) bool {
	rest, ok := strings.CutPrefix(conn, "rclone:")
	if !ok {
		return false
	}
	remote, base, _ := strings.Cut(rest, ":")
	a.setActive(p)
	a.connect(vfs.ConnParams{Proto: "rclone", Host: remote, Share: base, Dir: path})
	return true
}

package ui

import (
	"context"
	"fmt"
	"net/url"
	"runtime"
	"strings"
	"time"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/canvas"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/dialog"
	"fyne.io/fyne/v2/widget"

	"twinfm/internal/assets"
	"twinfm/internal/update"
)

// Version is set at build time: -ldflags "-X twinfm/internal/ui.Version=v1.2.3".
var Version = "dev"

func repoURL(path string) *url.URL {
	u, _ := url.Parse("https://github.com/" + update.Repo + path)
	return u
}

func (a *App) showAbout() {
	icon := canvas.NewImageFromResource(assets.Icon)
	icon.FillMode = canvas.ImageFillContain
	icon.SetMinSize(fyne.NewSize(96, 96))
	name := widget.NewLabel(tr("TwinFM"))
	name.TextStyle.Bold = true
	ver := widget.NewLabel(fmt.Sprintf(tr("Version %s   ·   %s/%s   ·   %s"), Version, runtime.GOOS, runtime.GOARCH, strings.SplitN(runtime.Version(), "-", 2)[0]))
	desc := widget.NewLabel(tr("A dual-pane file manager for Linux and Windows.\nFree software under the GNU AGPL v3.0."))
	links := container.NewHBox(
		widget.NewHyperlink(tr("Website"), repoURL("")),
		widget.NewHyperlink(tr("Releases"), repoURL("/releases")),
		widget.NewHyperlink(tr("Report a problem"), repoURL("/issues")),
		widget.NewHyperlink(tr("License"), repoURL("/blob/main/LICENSE")),
	)
	auto := widget.NewCheck(tr("Check for updates at start (once a day)"), func(on bool) {
		a.cfg.CheckUpdates = on
		_ = a.cfg.Save()
	})
	auto.SetChecked(a.cfg.CheckUpdates)
	var d dialog.Dialog
	check := widget.NewButton(tr("Check now"), func() {
		d.Hide()
		a.checkUpdates(true)
	})
	content := container.NewBorder(nil, nil, container.NewCenter(icon), nil,
		container.NewVBox(name, ver, desc, links, container.NewHBox(auto, check)))
	d = dialog.NewCustom(tr("About TwinFM"), tr("Close"), content, a.win)
	d.SetOnClosed(a.focusActive)
	showDialog(a.win, d)
}

// autoCheckUpdates looks for a new release at start when the user asked for
// it, at most once a day, and only mentions a newer one in the status line.
func (a *App) autoCheckUpdates() {
	if !a.cfg.CheckUpdates || time.Since(a.cfg.UpdateChecked) < 24*time.Hour {
		return
	}
	go func() {
		r, err := update.Latest(context.Background())
		if err != nil {
			return
		}
		uiDo(func() {
			a.cfg.UpdateChecked = time.Now()
			_ = a.cfg.Save()
			if update.Newer(r.Tag, Version) {
				a.setStatusNote(fmt.Sprintf(tr("TwinFM %s is available: Help → Check for updates"), r.Tag))
			}
		})
	}()
}

// checkUpdates asks GitHub for the latest release and says what it found.
func (a *App) checkUpdates(verbose bool) {
	a.runQuick(tr("Checking for updates…"), func() (func(), error) {
		r, err := update.Latest(context.Background())
		if err != nil {
			return nil, fmt.Errorf(tr("could not check for updates: %w"), err)
		}
		return func() {
			a.cfg.UpdateChecked = time.Now()
			_ = a.cfg.Save()
			if !update.Newer(r.Tag, Version) {
				if verbose {
					a.info(tr("Updates"), fmt.Sprintf(tr("TwinFM %s is the latest version."), Version))
				}
				return
			}
			msg := fmt.Sprintf(tr("TwinFM %s is available (you have %s).\n\nOpen the release page to download it?"), r.Tag, Version)
			confirm(a.win, tr("Update available"), msg, tr("Open"), func(ok bool) {
				if ok {
					if u, err := url.Parse(r.URL); err == nil {
						_ = a.fa.OpenURL(u)
					}
				}
				a.focusActive()
			})
		}, nil
	})
}

package ui

import (
	"fmt"
	"os"
	"runtime"
	"time"

	"fyne.io/fyne/v2"

	"twinfm/internal/platform"
	"twinfm/internal/vfs"
)

// Low disk space: a drive with the home folder or a panel's folder (on
// Windows every drive) that is almost full is said once, as a system
// notification and in the panel's status line; again only when what is
// left has halved since.

const (
	spaceFirst = 15 * time.Second
	spaceEvery = 10 * time.Minute
	gib        = 1 << 30
)

// lowSpace: under 2 GB left, or under 5 % when that is also under 10 GB
// (on a big drive 5 % is still a lot).
func lowSpace(free, total uint64) bool {
	if total == 0 {
		return false
	}
	return free < 2*gib || free*20 < total && free < 10*gib
}

type spaceCheck struct {
	warned map[string]uint64 // a drive (its total size and where) → free when last said
}

// spacePaths are the places looked at: the home folder, the panels'
// local folders, and on Windows every drive.
func (a *App) spacePaths() []string {
	var ps []string
	if h, err := os.UserHomeDir(); err == nil {
		ps = append(ps, h)
	}
	uiDoWait(func() {
		for _, p := range a.panels {
			if t := p.tab(); t != nil && len(t.stack) == 0 {
				if lp, ok := t.fs.(vfs.LocalPather); ok && t.fs.Scheme() == "local" {
					ps = append(ps, lp.LocalPath(t.path))
				}
			}
		}
	})
	if runtime.GOOS == "windows" {
		ps = append(ps, platform.Drives()...)
	}
	return ps
}

// check says what is newly low: path → free, total.
func (c *spaceCheck) check(paths []string, free func(string) (uint64, uint64, bool)) []spaceLow {
	if c.warned == nil {
		c.warned = map[string]uint64{}
	}
	seen := map[string]bool{}
	var out []spaceLow
	for _, p := range paths {
		f, t, ok := free(p)
		if !ok {
			continue
		}
		key := volumeKey(p, t)
		if seen[key] {
			continue
		}
		seen[key] = true
		if !lowSpace(f, t) {
			delete(c.warned, key) // freed: say it again when it is low again
			continue
		}
		if last, ok := c.warned[key]; ok && f > last/2 {
			continue
		}
		c.warned[key] = f
		out = append(out, spaceLow{p, f, t})
	}
	return out
}

type spaceLow struct {
	path        string
	free, total uint64
}

// volumeKey tells drives apart: the drive letter on Windows; elsewhere
// the size (two folders on one file system have the same).
func volumeKey(p string, total uint64) string {
	if runtime.GOOS == "windows" && len(p) >= 2 && p[1] == ':' {
		return string(p[0]|0x20) + ":"
	}
	return fmt.Sprint(total)
}

func (a *App) watchSpace() {
	var c spaceCheck
	time.Sleep(spaceFirst)
	for {
		if !a.cfg.LowSpaceOff {
			for _, l := range c.check(a.spacePaths(), platform.FreeSpace) {
				msg := fmt.Sprintf(tr("Little space left on the drive with %s: %s free of %s. Disk usage (Ctrl+Shift+U) shows what takes it; Clean up finds what can go."),
					l.path, humanSize(int64(l.free)), humanSize(int64(l.total)))
				uiDo(func() {
					a.fa.SendNotification(fyne.NewNotification("TwinFM", msg))
					a.activePanel().holdNote(msg)
				})
			}
		}
		time.Sleep(spaceEvery)
	}
}

func (a *App) toggleLowSpace() {
	a.cfg.LowSpaceOff = !a.cfg.LowSpaceOff
	_ = a.cfg.Save()
	msg := tr("Low disk space warnings are on")
	if a.cfg.LowSpaceOff {
		msg = tr("Low disk space warnings are off")
	}
	a.activePanel().holdNote(msg)
}

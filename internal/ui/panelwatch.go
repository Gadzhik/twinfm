package ui

import (
	"os"
	"sync"
	"time"

	"github.com/fsnotify/fsnotify"

	"twinfm/internal/vfs"
)

// A panel shows a folder of this computer as it is: when something else
// (a browser, another program, a terminal) changes it, the list is read
// again, keeping the cursor and the selection. At most once a second,
// so a big copy into the folder does not keep it reading. One watcher
// serves all the panels (the system allows a user only a few).

// watchPause is the least time between two readings caused by changes.
var watchPause = time.Second

// watchCheck is how often the folders shown are looked for: renamed, a
// folder sends no event on Windows, and removed, an empty one sends its
// own name only.
var watchCheck = 2 * time.Second

type panelWatcher struct {
	mu      sync.Mutex
	w       *fsnotify.Watcher
	byDir   map[string]map[*Panel]bool
	dirOf   map[*Panel]string
	pending map[*Panel]bool
	last    map[*Panel]time.Time
}

var watcher = &panelWatcher{byDir: map[string]map[*Panel]bool{}, dirOf: map[*Panel]string{},
	pending: map[*Panel]bool{}, last: map[*Panel]time.Time{}}

// start makes the one watcher (under mu).
func (pw *panelWatcher) start() bool {
	if pw.w != nil {
		return true
	}
	w, err := fsnotify.NewWatcher()
	if err != nil {
		return false
	}
	pw.w = w
	go pw.loop(w)
	return true
}

func (pw *panelWatcher) loop(w *fsnotify.Watcher) {
	tick := time.NewTicker(watchCheck)
	defer tick.Stop()
	for {
		select {
		case <-tick.C:
			pw.mu.Lock()
			dirs := make([]string, 0, len(pw.byDir))
			for d := range pw.byDir {
				dirs = append(dirs, d)
			}
			pw.mu.Unlock()
			for _, d := range dirs {
				if _, err := os.Stat(d); err != nil {
					pw.changed(d) // gone: the panel goes to the nearest one left
				}
			}
		case _, ok := <-w.Errors:
			if !ok {
				return
			}
		case ev, ok := <-w.Events:
			if !ok {
				return
			}
			pw.changed(dirOfEvent(ev.Name))
			pw.changed(ev.Name) // the folder shown itself (removed, moved)
		}
	}
}

// dirOfEvent: the folder an event is in.
func dirOfEvent(name string) string {
	for i := len(name) - 1; i > 0; i-- {
		if os.IsPathSeparator(name[i]) {
			return name[:i]
		}
	}
	return name
}

func (pw *panelWatcher) changed(dir string) {
	pw.mu.Lock()
	defer pw.mu.Unlock()
	for p := range pw.byDir[dir] {
		if pw.pending[p] {
			continue
		}
		pw.pending[p] = true
		wait := 200 * time.Millisecond // a burst of changes comes as one
		if d := watchPause - time.Since(pw.last[p]); d > wait {
			wait = d
		}
		p := p
		time.AfterFunc(wait, func() { p.changedOutside(dir) })
	}
}

// set makes the panel watch dir ("" stops).
func (pw *panelWatcher) set(p *Panel, dir string) {
	pw.mu.Lock()
	defer pw.mu.Unlock()
	old := pw.dirOf[p]
	if old == dir {
		return
	}
	if old != "" {
		delete(pw.byDir[old], p)
		if len(pw.byDir[old]) == 0 {
			delete(pw.byDir, old)
			if pw.w != nil {
				pw.w.Remove(old)
			}
		}
		delete(pw.dirOf, p)
	}
	if dir == "" || !pw.start() {
		return
	}
	if pw.byDir[dir] == nil {
		if err := pw.w.Add(dir); err != nil {
			return
		}
		pw.byDir[dir] = map[*Panel]bool{}
	}
	pw.byDir[dir][p] = true
	pw.dirOf[p] = dir
}

// syncWatch watches the folder of the panel's tab, if it is on this
// computer (not a flat view, an archive or a server).
func (p *Panel) syncWatch() {
	if p == nil || len(p.tabs) == 0 {
		return
	}
	want := ""
	t := p.tab()
	if _, local := t.fs.(*vfs.Local); local && !t.flat && t.err == nil {
		want = t.fs.(vfs.LocalPather).LocalPath(t.path)
	}
	watcher.set(p, want)
}

// stopWatch ends the panel's watching (TwinFM quits).
func (p *Panel) stopWatch() { watcher.set(p, "") }

// changedOutside reads the folder again if the panel still shows it.
func (p *Panel) changedOutside(dir string) {
	uiDo(func() {
		watcher.mu.Lock()
		delete(watcher.pending, p)
		watcher.last[p] = time.Now()
		same := watcher.dirOf[p] == dir
		watcher.mu.Unlock()
		t := p.tab()
		lp, ok := t.fs.(vfs.LocalPather)
		if !same || !ok || lp.LocalPath(t.path) != dir || t.loading {
			return
		}
		if _, err := os.Stat(dir); err != nil {
			// the folder itself is gone: show the nearest one left
			up := t.path
			for up != vfs.SlashParent(up) {
				up = vfs.SlashParent(up)
				if _, err := os.Stat(lp.LocalPath(up)); err == nil {
					break
				}
			}
			p.navigate(t.fs, up, nil, "")
			return
		}
		p.load(t, "")
	})
}

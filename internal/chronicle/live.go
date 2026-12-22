package chronicle

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"

	"github.com/fsnotify/fsnotify"
)

// MaxWatches is how many folders are watched live at most; above it
// only the looks every few minutes find the changes.
var MaxWatches = 200000

// settle is how long writes to a file are gathered into one change, and
// how long a removal waits for the name it may have moved to.
var settle = 1500 * time.Millisecond

// ErrTooMany: too many folders to watch live.
var ErrTooMany = errors.New("too many folders to watch live")

type pend struct {
	path string
	rec  rec
	at   time.Time
}

type liveWatch struct {
	r       *Recorder
	w       *fsnotify.Watcher
	mu      sync.Mutex
	roots   []string
	exclude []string
	ignore  []string
	removed []pend               // removals waiting for a pair
	writes  map[string]time.Time // last write, gathered
	lost    []pend               // written, then removed before it settled
	born    map[string]time.Time // created live: their writes are not changes
	done    chan struct{}
	running bool
}

func (l *liveWatch) on() bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.running
}

// StartLive records changes as they happen (Linux and Windows; not macOS,
// where it would hold a file open for each file).
func (r *Recorder) StartLive() error {
	if runtime.GOOS != "linux" && runtime.GOOS != "windows" {
		return errNoLive
	}
	r.StopLive()
	r.mu.Lock()
	roots, exclude, ign := append([]string(nil), r.roots...), append([]string(nil), r.exclude...), append([]string(nil), r.ignore...)
	r.mu.Unlock()
	w, err := fsnotify.NewWatcher()
	if err != nil {
		return err
	}
	l := &liveWatch{r: r, w: w, roots: roots, exclude: exclude, ignore: ign, writes: map[string]time.Time{}, born: map[string]time.Time{}, done: make(chan struct{}), running: true}
	n := 0
	for _, root := range roots {
		if err := l.addTree(root, &n); err != nil {
			w.Close()
			return err
		}
	}
	r.mu.Lock()
	r.live = l
	r.mu.Unlock()
	go l.loop()
	return nil
}

// StopLive ends the live watch.
func (r *Recorder) StopLive() {
	r.mu.Lock()
	l := r.live
	r.live = nil
	r.mu.Unlock()
	if l != nil {
		l.mu.Lock()
		l.running = false
		l.mu.Unlock()
		close(l.done)
		l.w.Close()
	}
}

func (l *liveWatch) rootOf(p string) string {
	for _, root := range l.roots {
		if p == root || under(p, root) {
			return root
		}
	}
	return ""
}

func (l *liveWatch) addTree(dir string, n *int) error {
	root := l.rootOf(dir)
	return filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			if d != nil && d.IsDir() && p != dir {
				return filepath.SkipDir
			}
			return nil
		}
		if !d.IsDir() {
			return nil
		}
		if p != root && (excluded(l.exclude, root, p, d.Name()) || ignored(l.ignore, p)) {
			return filepath.SkipDir
		}
		*n++
		if *n > MaxWatches {
			return ErrTooMany
		}
		l.w.Add(p) // a folder that cannot be watched is left to the looks
		return nil
	})
}

func (l *liveWatch) skip(p string) bool {
	root := l.rootOf(p)
	if root == "" || ignored(l.ignore, p) {
		return true
	}
	rel, _ := filepath.Rel(root, p)
	parts := strings.Split(rel, string(filepath.Separator))
	acc := root
	for _, part := range parts[:len(parts)-1] {
		acc = filepath.Join(acc, part)
		if excluded(l.exclude, root, acc, part) {
			return true
		}
	}
	return false
}

func (l *liveWatch) loop() {
	tick := time.NewTicker(settle / 3)
	defer tick.Stop()
	for {
		select {
		case <-l.done:
			return
		case ev, ok := <-l.w.Events:
			if !ok {
				return
			}
			l.event(ev)
		case err, ok := <-l.w.Errors:
			if !ok {
				return
			}
			if errors.Is(err, fsnotify.ErrEventOverflow) { // too much at once: a look finds it
				go l.r.Scan(context.Background())
			}
		case <-tick.C:
			l.flush(false)
		}
	}
}

func (l *liveWatch) event(ev fsnotify.Event) {
	p := filepath.Clean(ev.Name)
	if l.skip(p) || strings.Contains(filepath.Base(p), ".twinfm-part-") {
		return
	}
	now := time.Now()
	switch {
	case ev.Has(fsnotify.Create):
		l.created(p, now)
	case ev.Has(fsnotify.Write):
		l.mu.Lock()
		if _, ok := l.born[p]; !ok {
			l.writes[p] = now
		}
		l.mu.Unlock()
	case ev.Has(fsnotify.Remove), ev.Has(fsnotify.Rename):
		l.r.mu.Lock()
		x, ok := l.r.stateOf(p)
		l.r.mu.Unlock()
		if !ok {
			return // not known: made and gone between looks
		}
		l.mu.Lock()
		l.removed = append(l.removed, pend{path: p, rec: x, at: now})
		if t, ok := l.writes[p]; ok {
			l.lost = append(l.lost, pend{path: p, rec: x, at: t})
			delete(l.writes, p)
		}
		l.mu.Unlock()
	}
}

func (l *liveWatch) created(p string, now time.Time) {
	fi, err := os.Lstat(p)
	if err != nil {
		return
	}
	x := recOf(fi)
	if x.dir && excluded(l.exclude, l.rootOf(p), p, fi.Name()) {
		return
	}
	// the other end of a move?
	l.mu.Lock()
	var from *pend
	for i := range l.removed {
		o := l.removed[i]
		// a reused inode is not a move: a moved file keeps size and time too
		sameFile := o.rec.size == x.size && o.rec.mtime == x.mtime
		if o.rec.dir == x.dir && ((x.ino != 0 && o.rec.ino == x.ino && (x.dir || sameFile)) || (x.ino == 0 && sameFile)) {
			from = &o
			l.removed = append(l.removed[:i], l.removed[i+1:]...)
			break
		}
	}
	waiting := false // removed a moment ago: made again, not already known
	for _, o := range l.removed {
		waiting = waiting || o.path == p
	}
	if from == nil && !x.dir {
		l.born[p] = now
	}
	l.mu.Unlock()

	r := l.r
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.live != l {
		return
	}
	tx, err := r.db.Begin()
	if err != nil {
		return
	}
	defer tx.Rollback()
	root := l.rootOf(p)
	if from != nil {
		moveState(tx, from.path, p, root, x)
		insert(tx, []Event{{Time: now, Kind: Moved, Path: p, From: from.path, Size: x.size, Dir: x.dir, Live: true}})
	} else {
		if _, known := stateIn(tx, p); known && !waiting {
			// already told: found in a folder made a moment ago, before
			// the watch on that folder told of it too
			putState(tx, p, root, x)
			tx.Commit()
			return
		}
		putState(tx, p, root, x)
		evs := []Event{{Time: now, Kind: Created, Path: p, Size: x.size, Dir: x.dir, Live: true}}
		if x.dir { // what came with it (a folder copied or unpacked)
			n := 0
			l.addTree(p, &n)
			filepath.WalkDir(p, func(q string, d fs.DirEntry, err error) error {
				if err != nil || q == p {
					return nil
				}
				if d.IsDir() && excluded(l.exclude, root, q, d.Name()) {
					return filepath.SkipDir
				}
				fi, err := d.Info()
				if err != nil {
					return nil
				}
				y := recOf(fi)
				putState(tx, q, root, y)
				evs = append(evs, Event{Time: now, Kind: Created, Path: q, Size: y.size, Dir: y.dir, Live: true})
				return nil
			})
		}
		insert(tx, evs)
	}
	if tx.Commit() == nil {
		r.told()
	}
}

// flush records the writes that settled and the removals not paired.
func (l *liveWatch) flush(all bool) {
	now := time.Now()
	l.mu.Lock()
	var gone []pend
	keep := l.removed[:0]
	for _, o := range l.removed {
		if all || now.Sub(o.at) >= settle {
			gone = append(gone, o)
		} else {
			keep = append(keep, o)
		}
	}
	l.removed = keep
	changed := map[string]time.Time{}
	for p, t := range l.writes {
		if all || now.Sub(t) >= settle {
			changed[p] = t
			delete(l.writes, p)
		}
	}
	for p, t := range l.born {
		if now.Sub(t) >= settle {
			delete(l.born, p)
			changed[p] = time.Time{} // its final size, not a change
		}
	}
	lost := l.lost
	l.lost = nil
	l.mu.Unlock()
	if len(gone) == 0 && len(changed) == 0 && len(lost) == 0 {
		return
	}
	r := l.r
	r.mu.Lock()
	defer r.mu.Unlock()
	tx, err := r.db.Begin()
	if err != nil {
		return
	}
	defer tx.Rollback()
	var evs []Event
	grew := false // a created line got its final size
	for _, o := range lost {
		evs = append(evs, Event{Time: o.at, Kind: Changed, Path: o.path, Size: o.rec.size, Live: true})
	}
	for _, o := range gone {
		if _, err := os.Lstat(o.path); err == nil {
			continue // put back meanwhile (an editor saving by rename)
		}
		deleteState(tx, o.path)
		evs = append(evs, Event{Time: o.at, Kind: Deleted, Path: o.path, Size: o.rec.size, Dir: o.rec.dir, Live: true})
	}
	for p, t := range changed {
		fi, err := os.Lstat(p)
		if err != nil {
			continue
		}
		x := recOf(fi)
		old, known := stateIn(tx, p)
		if x.dir {
			// Windows tells of a write to a folder when what is in it
			// changes: no change of its own, as the looks see it, and an
			// unknown folder (node_modules…) is one left out
			if known {
				putState(tx, p, l.rootOf(p), x)
			}
			continue
		}
		putState(tx, p, l.rootOf(p), x)
		if !t.IsZero() && known && old != x {
			evs = append(evs, Event{Time: t, Kind: Changed, Path: p, Size: x.size, Live: true})
		}
		if t.IsZero() && known && old.size != x.size {
			// a file just made, written after: its "created" line gets the
			// size it ended with (it was told at once, often empty)
			if res, err := tx.Exec(`UPDATE events SET size = ? WHERE rowid = (SELECT rowid FROM events WHERE path = ? AND kind = ? AND live = 1 ORDER BY t DESC LIMIT 1)`, x.size, p, string(Created)); err == nil {
				if n, _ := res.RowsAffected(); n > 0 {
					grew = true
				}
			}
		}
	}
	insert(tx, evs)
	if tx.Commit() == nil && (len(evs) > 0 || grew) {
		r.told()
	}
}

func (r *Recorder) stateOf(p string) (rec, bool) {
	var x rec
	var ino int64
	err := r.db.QueryRow(`SELECT size, mtime, ino, dir FROM state WHERE path = ?`, p).Scan(&x.size, &x.mtime, &ino, &x.dir)
	x.ino = uint64(ino)
	return x, err == nil
}

// Package chronicle keeps a journal of what happens in some folders:
// files created, changed, deleted and moved, with when. It compares the
// folders with their state kept from the last time (at start, so what
// happened while TwinFM was closed is found too, and every few minutes),
// and where the system tells of changes at once (Linux, Windows) it
// records them as they happen.
//
// A change found by comparing has the file's own time when it has one (a
// change: its modification time); a deletion found so is only known to
// be between two looks, and says so (After).
package chronicle

import (
	"context"
	"database/sql"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"sync"
	"time"

	_ "modernc.org/sqlite"
)

// Kind of a change.
type Kind string

const (
	Created Kind = "created"
	Changed Kind = "changed"
	Deleted Kind = "deleted"
	Moved   Kind = "moved"
)

// Event is one change.
type Event struct {
	Time  time.Time // when; for one found by a look, see After
	After time.Time // not zero: it happened between After and Time
	Kind  Kind
	Path  string // on this computer
	From  string // Moved: where it was
	Size  int64
	Dir   bool
	Live  bool // seen as it happened
}

// DefaultExclude are folders whose churn says nothing to a person.
var DefaultExclude = []string{".cache", "node_modules", ".git", "__pycache__", ".Trash", ".local/share/Trash", "$RECYCLE.BIN", "System Volume Information", ".thumbnails"}

// Keep is how long events are kept.
var Keep = 90 * 24 * time.Hour

// Recorder writes the journal.
type Recorder struct {
	db *sql.DB

	mu      sync.Mutex // one writer
	roots   []string
	exclude []string
	ignore  []string // its own files, and others' (TwinFM's version store)

	live *liveWatch

	// OnLive, set before StartLive, hears that the live watch recorded
	// something (a window showing the journal reads it again). It is
	// called on a goroutine of its own.
	OnLive func()
}

// told lets OnLive hear of a live record.
func (r *Recorder) told() {
	if f := r.OnLive; f != nil {
		go f()
	}
}

// Open opens (or makes) the journal file.
func Open(path string) (*Recorder, error) {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return nil, err
	}
	// made private before SQLite opens it: its -wal and -shm files take
	// its permissions (file names are private)
	f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, err
	}
	f.Close()
	for _, x := range []string{path, path + "-wal", path + "-shm"} {
		os.Chmod(x, 0o600)
	}
	db, err := sql.Open("sqlite", "file:"+filepath.ToSlash(path)+"?_pragma=journal_mode(WAL)&_pragma=busy_timeout(5000)&_pragma=synchronous(NORMAL)")
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	for _, q := range []string{
		`CREATE TABLE IF NOT EXISTS events (t INTEGER, after INTEGER, kind TEXT, path TEXT, frm TEXT, size INTEGER, dir INTEGER, live INTEGER)`,
		`CREATE INDEX IF NOT EXISTS events_t ON events(t)`,
		`CREATE TABLE IF NOT EXISTS state (path TEXT PRIMARY KEY, root TEXT, size INTEGER, mtime INTEGER, ino INTEGER, dir INTEGER)`,
		`CREATE INDEX IF NOT EXISTS state_root ON state(root)`,
		`CREATE TABLE IF NOT EXISTS roots (root TEXT PRIMARY KEY, last INTEGER)`,
	} {
		if _, err := db.Exec(q); err != nil {
			db.Close()
			return nil, err
		}
	}
	path, _ = filepath.Abs(path)
	return &Recorder{db: db, ignore: []string{path, path + "-wal", path + "-shm", path + "-journal"}}, nil
}

// Close stops watching and closes the journal.
func (r *Recorder) Close() error {
	r.StopLive()
	return r.db.Close()
}

// SetRoots sets the folders watched and the folder names left out. A
// root no longer watched loses its kept state (its events stay).
func (r *Recorder) SetRoots(roots, exclude []string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.roots = nil
	for _, x := range roots {
		r.roots = append(r.roots, filepath.Clean(x))
	}
	r.exclude = append([]string(nil), exclude...)
	rows, err := r.db.Query(`SELECT root FROM roots`)
	if err != nil {
		return err
	}
	var gone []string
	for rows.Next() {
		var x string
		rows.Scan(&x)
		if !contains(r.roots, x) {
			gone = append(gone, x)
		}
	}
	rows.Close()
	for _, x := range gone {
		r.db.Exec(`DELETE FROM state WHERE root = ?`, x)
		r.db.Exec(`DELETE FROM roots WHERE root = ?`, x)
	}
	return nil
}

func contains(l []string, s string) bool {
	for _, x := range l {
		if x == s {
			return true
		}
	}
	return false
}

// excluded tells whether a folder is left out (its name, or its path
// under the root, is in the list).
func excluded(exclude []string, root, p string, name string) bool {
	rel, _ := filepath.Rel(root, p)
	rel = filepath.ToSlash(rel)
	for _, x := range exclude {
		if strings.Contains(x, "/") {
			if rel == x || strings.HasPrefix(rel, x+"/") {
				return true
			}
		} else if strings.EqualFold(name, x) {
			return true
		}
	}
	return false
}

type rec struct {
	size  int64
	mtime int64
	ino   uint64
	dir   bool
}

func recOf(fi fs.FileInfo) rec {
	r := rec{size: fi.Size(), mtime: fi.ModTime().UnixNano(), ino: inode(fi), dir: fi.IsDir()}
	if r.dir {
		r.size = 0
	}
	return r
}

// Scan compares each folder with its kept state and records what changed
// (nothing the first time: that look only keeps the state).
func (r *Recorder) Scan(ctx context.Context) (int, error) {
	r.mu.Lock()
	roots, exclude, ign := append([]string(nil), r.roots...), append([]string(nil), r.exclude...), append([]string(nil), r.ignore...)
	r.mu.Unlock()
	total := 0
	for _, root := range roots {
		n, err := r.scanRoot(ctx, root, exclude, ign)
		total += n
		if err != nil {
			return total, err
		}
	}
	r.mu.Lock()
	r.db.Exec(`DELETE FROM events WHERE t < ?`, time.Now().Add(-Keep).UnixNano())
	r.mu.Unlock()
	return total, nil
}

// Ignore leaves out files and folders that change by themselves, as
// TwinFM's own (the journal's file is left out already).
func (r *Recorder) Ignore(paths ...string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, p := range paths {
		if p, err := filepath.Abs(p); err == nil {
			r.ignore = append(r.ignore, p)
		}
	}
}

// foldCase: names on Windows and macOS are the same in any case, so a
// folder chosen as c:\users\… still leaves out C:\Users\…'s own files.
var foldCase = runtime.GOOS == "windows" || runtime.GOOS == "darwin"

func ignored(ign []string, p string) bool {
	if foldCase {
		p = strings.ToLower(p)
	}
	for _, x := range ign {
		if foldCase {
			x = strings.ToLower(x)
		}
		if p == x || under(p, x) {
			return true
		}
	}
	return false
}

func walk(ctx context.Context, root string, exclude, ign []string) (map[string]rec, error) {
	now := map[string]rec{}
	err := filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if err != nil {
			if p == root {
				return err
			}
			if d != nil && d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		if p == root {
			return nil
		}
		if d.IsDir() && excluded(exclude, root, p, d.Name()) {
			return filepath.SkipDir
		}
		if ignored(ign, p) {
			if d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		fi, err := d.Info()
		if err != nil {
			return nil
		}
		now[p] = recOf(fi)
		return nil
	})
	return now, err
}

func (r *Recorder) scanRoot(ctx context.Context, root string, exclude, ign []string) (int, error) {
	started := time.Now()
	now, err := walk(ctx, root, exclude, ign)
	if err != nil {
		return 0, err
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if !contains(r.roots, root) { // taken away meanwhile
		return 0, nil
	}
	var last int64
	first := r.db.QueryRow(`SELECT last FROM roots WHERE root = ?`, root).Scan(&last) != nil
	old := map[string]rec{}
	rows, err := r.db.Query(`SELECT path, size, mtime, ino, dir FROM state WHERE root = ?`, root)
	if err != nil {
		return 0, err
	}
	for rows.Next() {
		var p string
		var x rec
		var ino int64
		rows.Scan(&p, &x.size, &x.mtime, &ino, &x.dir)
		x.ino = uint64(ino)
		if !ignored(ign, p) { // left out since: not told as deleted
			old[p] = x
		}
	}
	rows.Close()

	var evs []Event
	if !first {
		evs = diff(old, now, time.Unix(0, last), started)
	}
	tx, err := r.db.Begin()
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	if err := insert(tx, evs); err != nil {
		return 0, err
	}
	// the state as seen now
	del, _ := tx.Prepare(`DELETE FROM state WHERE path = ?`)
	put, _ := tx.Prepare(`INSERT OR REPLACE INTO state (path, root, size, mtime, ino, dir) VALUES (?, ?, ?, ?, ?, ?)`)
	for p := range old {
		if _, ok := now[p]; !ok {
			del.Exec(p)
		}
	}
	for p, x := range now {
		if o, ok := old[p]; !ok || o != x {
			put.Exec(p, root, x.size, x.mtime, int64(x.ino), x.dir)
		}
	}
	del.Close()
	put.Close()
	if _, err := tx.Exec(`INSERT OR REPLACE INTO roots (root, last) VALUES (?, ?)`, root, started.UnixNano()); err != nil {
		return 0, err
	}
	return len(evs), tx.Commit()
}

func insert(tx *sql.Tx, evs []Event) error {
	if len(evs) == 0 {
		return nil
	}
	st, err := tx.Prepare(`INSERT INTO events (t, after, kind, path, frm, size, dir, live) VALUES (?, ?, ?, ?, ?, ?, ?, ?)`)
	if err != nil {
		return err
	}
	defer st.Close()
	for _, e := range evs {
		var after int64
		if !e.After.IsZero() {
			after = e.After.UnixNano()
		}
		if _, err := st.Exec(e.Time.UnixNano(), after, string(e.Kind), e.Path, e.From, e.Size, e.Dir, e.Live); err != nil {
			return err
		}
	}
	return nil
}

func under(p, dir string) bool {
	return strings.HasPrefix(p, dir+string(filepath.Separator))
}

// diff makes the events between two states, seen at last and at now.
func diff(old, now map[string]rec, last, at time.Time) []Event {
	var gone, came []string
	for p := range old {
		if _, ok := now[p]; !ok {
			gone = append(gone, p)
		}
	}
	for p := range now {
		if _, ok := old[p]; !ok {
			came = append(came, p)
		}
	}
	sort.Strings(gone)
	sort.Strings(came)
	var evs []Event

	// moves: the same file (inode) at a new path, or, with no inodes, the
	// same size and time; a moved folder stands for what is in it
	byIno := map[uint64][]string{}
	for _, p := range came {
		if x := now[p]; x.ino != 0 {
			byIno[x.ino] = append(byIno[x.ino], p)
		}
	}
	moved := map[string]string{} // new -> old
	usedNew := map[string]bool{}
	for _, p := range gone {
		o := old[p]
		var cands []string
		if o.ino != 0 {
			cands = byIno[o.ino]
		} else if o.size > 0 || o.dir {
			for _, q := range came {
				n := now[q]
				if n.ino == 0 && n.dir == o.dir && n.size == o.size && n.mtime == o.mtime && filepath.Base(q) == filepath.Base(p) {
					cands = append(cands, q)
				}
			}
		}
		// a file keeps its size and time when moved; a new one may get the
		// inode a deleted one had (ext4 hands them out again), so the
		// inode alone does not make a move
		for _, q := range cands {
			if !usedNew[q] && now[q].dir == o.dir && (o.dir || (now[q].size == o.size && now[q].mtime == o.mtime)) {
				moved[q], usedNew[q] = p, true
				break
			}
		}
	}
	// what moved with its folder is not told again
	var movedDirs [][2]string
	for q, p := range moved {
		if now[q].dir {
			movedDirs = append(movedDirs, [2]string{p, q})
		}
	}
	inMovedDir := func(oldP, newP string) bool {
		for _, d := range movedDirs {
			if under(oldP, d[0]) && under(newP, d[1]) && strings.TrimPrefix(oldP, d[0]) == strings.TrimPrefix(newP, d[1]) {
				return true
			}
		}
		return false
	}
	oldMoved := map[string]bool{}
	for q, p := range moved {
		oldMoved[p] = true
		if inMovedDir(p, q) {
			continue
		}
		x := now[q]
		evs = append(evs, Event{Time: at, After: last, Kind: Moved, Path: q, From: p, Size: x.size, Dir: x.dir})
	}
	// deleted: a folder stands for what was in it
	var goneDirs []string
	for _, p := range gone {
		if oldMoved[p] {
			continue
		}
		skip := false
		for _, d := range goneDirs {
			if under(p, d) {
				skip = true
				break
			}
		}
		if skip {
			continue
		}
		o := old[p]
		if o.dir {
			goneDirs = append(goneDirs, p)
		}
		evs = append(evs, Event{Time: at, After: last, Kind: Deleted, Path: p, Size: o.size, Dir: o.dir})
	}
	for _, p := range came {
		if usedNew[p] {
			continue
		}
		x := now[p]
		e := Event{Time: at, After: last, Kind: Created, Path: p, Size: x.size, Dir: x.dir}
		if mt := time.Unix(0, x.mtime); !x.dir && mt.After(last) && !mt.After(at) {
			e.Time, e.After = mt, time.Time{} // written then
		}
		evs = append(evs, e)
	}
	for p, x := range now {
		o, ok := old[p]
		if !ok || x.dir || o.dir {
			continue
		}
		if x.size != o.size || x.mtime != o.mtime {
			e := Event{Time: time.Unix(0, x.mtime), Kind: Changed, Path: p, Size: x.size}
			if !e.Time.After(last) || e.Time.After(at) { // a time set back or ahead: say only when it was seen
				e.Time, e.After = at, last
			}
			evs = append(evs, e)
		}
	}
	return evs
}

// Filter chooses events.
type Filter struct {
	From, To time.Time
	Text     string // in the path, or a pattern of the name (*.pdf)
	Kinds    []Kind // none: all
	Under    string // only below this folder
	Limit    int    // 0: 20000
}

// Query gives the events of a period, newest first.
func (r *Recorder) Query(f Filter) ([]Event, error) {
	if f.Limit <= 0 {
		f.Limit = 20000
	}
	to := f.To
	if to.IsZero() {
		to = time.Now().Add(time.Hour)
	}
	rows, err := r.db.Query(`SELECT t, after, kind, path, frm, size, dir, live FROM events WHERE t >= ? AND t <= ? ORDER BY t DESC`,
		f.From.UnixNano(), to.UnixNano())
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	text := strings.ToLower(strings.TrimSpace(f.Text))
	pattern := strings.ContainsAny(text, "*?[")
	var out []Event
	for rows.Next() {
		var e Event
		var t, after int64
		var kind string
		if err := rows.Scan(&t, &after, &kind, &e.Path, &e.From, &e.Size, &e.Dir, &e.Live); err != nil {
			return nil, err
		}
		e.Time, e.Kind = time.Unix(0, t), Kind(kind)
		if after != 0 {
			e.After = time.Unix(0, after)
		}
		if len(f.Kinds) > 0 && !kindIn(f.Kinds, e.Kind) {
			continue
		}
		if f.Under != "" && !under(e.Path, filepath.Clean(f.Under)) && !(e.From != "" && under(e.From, filepath.Clean(f.Under))) {
			continue
		}
		if text != "" {
			if pattern {
				ok, _ := filepath.Match(text, strings.ToLower(filepath.Base(e.Path)))
				if !ok {
					continue
				}
			} else if !strings.Contains(strings.ToLower(e.Path), text) && !strings.Contains(strings.ToLower(e.From), text) {
				continue
			}
		}
		out = append(out, e)
		if len(out) >= f.Limit {
			break
		}
	}
	return out, rows.Err()
}

func kindIn(ks []Kind, k Kind) bool {
	for _, x := range ks {
		if x == k {
			return true
		}
	}
	return false
}

// Status is what the journal knows.
type Status struct {
	Files    int       // in the folders watched
	LastScan time.Time // the oldest of the folders' last looks
	Events   int
	Live     bool
}

func (r *Recorder) Status() Status {
	var s Status
	r.db.QueryRow(`SELECT COUNT(*) FROM state`).Scan(&s.Files)
	r.db.QueryRow(`SELECT COUNT(*) FROM events`).Scan(&s.Events)
	var last sql.NullInt64
	r.db.QueryRow(`SELECT MIN(last) FROM roots`).Scan(&last)
	if last.Valid {
		s.LastScan = time.Unix(0, last.Int64)
	}
	r.mu.Lock()
	s.Live = r.live != nil && r.live.on()
	r.mu.Unlock()
	return s
}

// Forget empties the journal (the state stays: nothing is found again).
func (r *Recorder) Forget() error {
	r.mu.Lock()
	defer r.mu.Unlock()
	_, err := r.db.Exec(`DELETE FROM events`)
	return err
}

var errNoLive = errors.New("not on this system")

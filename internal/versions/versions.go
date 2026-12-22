// Package versions keeps earlier versions of the files in some folders:
// every few minutes the files changed since the last look are copied
// into a store (each content once, compressed), so an earlier state of a
// file, or a deleted file, can be seen and brought back.
package versions

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/klauspost/compress/zstd"
	_ "modernc.org/sqlite"
)

// DefaultExclude: folders whose files are not kept.
var DefaultExclude = []string{".cache", "node_modules", ".git", "__pycache__", ".Trash", ".local/share/Trash", "$RECYCLE.BIN", "System Volume Information", ".thumbnails"}

// Version is one kept state of a file; a deletion has Deleted and no
// content.
type Version struct {
	ID      int64
	Path    string
	Time    time.Time // when it was kept
	MTime   time.Time // the file's modification time
	Size    int64
	Hash    string
	Deleted bool
}

// Policy says what is kept.
type Policy struct {
	MaxFile int64         // larger files are not kept; 0 = 100 MiB
	Keep    time.Duration // versions older than this go; 0 = 365 days
	Space   int64         // the store's most bytes; older versions go first; 0 = no limit
}

func (p Policy) maxFile() int64 {
	if p.MaxFile > 0 {
		return p.MaxFile
	}
	return 100 << 20
}

func (p Policy) keep() time.Duration {
	if p.Keep > 0 {
		return p.Keep
	}
	return 365 * 24 * time.Hour
}

// Store is the folder where the versions are kept.
type Store struct {
	dir string
	db  *sql.DB

	mu      sync.Mutex
	roots   []string
	exclude []string
	policy  Policy
	last    time.Time
	skipped int // files too large at the last look
}

// Open opens (or makes) a store in dir, readable only by its user: it
// holds copies of the files.
func Open(dir string) (*Store, error) {
	dir, err := filepath.Abs(dir)
	if err != nil {
		return nil, err
	}
	if err := os.MkdirAll(filepath.Join(dir, "blobs"), 0o700); err != nil {
		return nil, err
	}
	os.Chmod(dir, 0o700)
	path := filepath.Join(dir, "versions.db")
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
		`CREATE TABLE IF NOT EXISTS versions (id INTEGER PRIMARY KEY, path TEXT, root TEXT, t INTEGER, mtime INTEGER, size INTEGER, hash TEXT, deleted INTEGER)`,
		`CREATE INDEX IF NOT EXISTS versions_path ON versions(path, t)`,
		`CREATE TABLE IF NOT EXISTS current (path TEXT PRIMARY KEY, root TEXT, mtime INTEGER, size INTEGER, deleted INTEGER)`,
		`CREATE INDEX IF NOT EXISTS current_root ON current(root)`,
		`CREATE TABLE IF NOT EXISTS blobs (hash TEXT PRIMARY KEY, stored INTEGER, packed INTEGER)`,
	} {
		if _, err := db.Exec(q); err != nil {
			db.Close()
			return nil, err
		}
	}
	return &Store{dir: dir, db: db}, nil
}

// Dir is the store's folder.
func (s *Store) Dir() string { return s.dir }

func (s *Store) Close() error { return s.db.Close() }

// Set says which folders are kept and how.
func (s *Store) Set(roots, exclude []string, p Policy) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.roots = nil
	for _, r := range roots {
		if a, err := filepath.Abs(r); err == nil {
			s.roots = append(s.roots, filepath.Clean(a))
		}
	}
	s.exclude, s.policy = exclude, p
}

// Root is the folder kept that holds p ("" for none).
func (s *Store) Root(p string) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, r := range s.roots {
		if p == r || under(p, r) {
			return r
		}
	}
	return ""
}

// samePath: names on Windows and macOS are the same in any case, so the
// store under a folder chosen as c:\users\… is still known as its own.
func samePath(a, b string) bool {
	if runtime.GOOS == "windows" || runtime.GOOS == "darwin" {
		return strings.EqualFold(a, b)
	}
	return a == b
}

func under(p, dir string) bool {
	return strings.HasPrefix(p, dir+string(filepath.Separator))
}

func excluded(exclude []string, root, p, name string) bool {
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

// packed: the formats already compressed are kept as they are.
func packed(name string) bool {
	switch strings.ToLower(filepath.Ext(name)) {
	case ".jpg", ".jpeg", ".png", ".gif", ".webp", ".heic", ".avif", ".mp4", ".mkv", ".mov", ".webm", ".avi", ".mp3", ".m4a", ".ogg", ".opus", ".flac",
		".zip", ".gz", ".tgz", ".bz2", ".xz", ".zst", ".7z", ".rar", ".jar", ".apk", ".docx", ".xlsx", ".pptx", ".odt", ".ods", ".odp", ".epub", ".pdf":
		return false
	}
	return true
}

func (s *Store) blobPath(hash string) string {
	return filepath.Join(s.dir, "blobs", hash[:2], hash)
}

// put copies a file into the store; its hash, or an error. changed: the
// file was written while being read (to be kept the next time).
func (s *Store) put(p string, fi fs.FileInfo) (hash string, changed bool, err error) {
	f, err := os.Open(p)
	if err != nil {
		return "", false, err
	}
	defer f.Close()
	tmp, err := os.CreateTemp(filepath.Join(s.dir, "blobs"), ".part-*")
	if err != nil {
		return "", false, err
	}
	defer os.Remove(tmp.Name())
	h := sha256.New()
	pack := packed(p)
	var w io.Writer = tmp
	var enc *zstd.Encoder
	if pack {
		enc, _ = zstd.NewWriter(tmp, zstd.WithEncoderLevel(zstd.SpeedDefault), zstd.WithEncoderConcurrency(1))
		w = enc
	}
	if _, err := io.Copy(io.MultiWriter(w, h), f); err != nil {
		tmp.Close()
		return "", false, err
	}
	if enc != nil {
		if err := enc.Close(); err != nil {
			tmp.Close()
			return "", false, err
		}
	}
	if err := tmp.Close(); err != nil {
		return "", false, err
	}
	if after, err := os.Stat(p); err != nil || after.Size() != fi.Size() || !after.ModTime().Equal(fi.ModTime()) {
		return "", true, nil
	}
	hash = hex.EncodeToString(h.Sum(nil))
	var one int
	if s.db.QueryRow(`SELECT 1 FROM blobs WHERE hash = ?`, hash).Scan(&one) == nil {
		return hash, false, nil // kept already
	}
	dst := s.blobPath(hash)
	os.MkdirAll(filepath.Dir(dst), 0o700)
	st, _ := os.Stat(tmp.Name())
	if err := os.Rename(tmp.Name(), dst); err != nil {
		return "", false, err
	}
	s.db.Exec(`INSERT OR REPLACE INTO blobs (hash, stored, packed) VALUES (?, ?, ?)`, hash, st.Size(), pack)
	return hash, false, nil
}

type cur struct {
	mtime, size int64
	deleted     bool
}

// Look keeps the files changed since the last look, and marks the ones
// gone. It gives how many versions it kept.
func (s *Store) Look(ctx context.Context) (int, error) {
	s.mu.Lock()
	roots, exclude, pol := append([]string(nil), s.roots...), append([]string(nil), s.exclude...), s.policy
	s.mu.Unlock()
	total, skipped := 0, 0
	var firstErr error
	for _, root := range roots {
		n, sk, err := s.lookRoot(ctx, root, exclude, pol)
		total += n
		skipped += sk
		if err != nil {
			if ctx.Err() != nil {
				return total, err
			}
			if firstErr == nil {
				firstErr = fmt.Errorf("%s: %w", root, err)
			}
		}
	}
	s.mu.Lock()
	s.last, s.skipped = time.Now(), skipped
	s.mu.Unlock()
	s.Prune(time.Now())
	return total, firstErr
}

func (s *Store) lookRoot(ctx context.Context, root string, exclude []string, pol Policy) (int, int, error) {
	if fi, err := os.Stat(root); err != nil || !fi.IsDir() {
		// not there (a disk not plugged in): nothing is told deleted
		if err == nil {
			err = errors.New("not a folder")
		}
		return 0, 0, err
	}
	old := map[string]cur{}
	rows, err := s.db.Query(`SELECT path, mtime, size, deleted FROM current WHERE root = ?`, root)
	if err != nil {
		return 0, 0, err
	}
	for rows.Next() {
		var p string
		var c cur
		rows.Scan(&p, &c.mtime, &c.size, &c.deleted)
		old[p] = c
	}
	rows.Close()

	seen := map[string]bool{}
	n, skipped := 0, 0
	now := time.Now()
	err = filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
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
		if d.IsDir() {
			if p != root && (excluded(exclude, root, p, d.Name()) || samePath(p, s.dir)) {
				return filepath.SkipDir
			}
			return nil
		}
		if !d.Type().IsRegular() {
			return nil
		}
		fi, err := d.Info()
		if err != nil {
			return nil
		}
		if fi.Size() > pol.maxFile() {
			skipped++
			return nil
		}
		seen[p] = true
		if c, ok := old[p]; ok && !c.deleted && c.size == fi.Size() && c.mtime == fi.ModTime().UnixNano() {
			return nil
		}
		hash, changed, err := s.put(p, fi)
		if err != nil || changed {
			delete(seen, p) // not read: not told deleted either
			if _, ok := old[p]; ok {
				seen[p] = true
			}
			return nil
		}
		tx, err := s.db.Begin()
		if err != nil {
			return err
		}
		tx.Exec(`INSERT INTO versions (path, root, t, mtime, size, hash, deleted) VALUES (?, ?, ?, ?, ?, ?, 0)`, p, root, now.UnixNano(), fi.ModTime().UnixNano(), fi.Size(), hash)
		tx.Exec(`INSERT OR REPLACE INTO current (path, root, mtime, size, deleted) VALUES (?, ?, ?, ?, 0)`, p, root, fi.ModTime().UnixNano(), fi.Size())
		if err := tx.Commit(); err != nil {
			return err
		}
		n++
		return nil
	})
	if err != nil {
		return n, skipped, err
	}
	tx, err := s.db.Begin()
	if err != nil {
		return n, skipped, err
	}
	defer tx.Rollback()
	for p, c := range old {
		if c.deleted || seen[p] {
			continue
		}
		if _, err := os.Lstat(p); err == nil {
			continue // there, but left out now (too large, excluded): not deleted
		}
		tx.Exec(`INSERT INTO versions (path, root, t, mtime, size, hash, deleted) VALUES (?, ?, ?, 0, 0, '', 1)`, p, root, now.UnixNano())
		tx.Exec(`UPDATE current SET deleted = 1 WHERE path = ?`, p)
		n++
	}
	return n, skipped, tx.Commit()
}

// KeepFile keeps the present state of one file now (before it is
// replaced by an earlier version, say).
func (s *Store) KeepFile(p string) error {
	root := s.Root(p)
	if root == "" {
		return nil
	}
	fi, err := os.Stat(p)
	if err != nil || !fi.Mode().IsRegular() {
		return nil
	}
	var c cur
	if s.db.QueryRow(`SELECT mtime, size, deleted FROM current WHERE path = ?`, p).Scan(&c.mtime, &c.size, &c.deleted) == nil &&
		!c.deleted && c.size == fi.Size() && c.mtime == fi.ModTime().UnixNano() {
		return nil
	}
	hash, changed, err := s.put(p, fi)
	if err != nil {
		return err
	}
	if changed {
		return fmt.Errorf("%s is being written", filepath.Base(p))
	}
	now := time.Now()
	_, err = s.db.Exec(`INSERT INTO versions (path, root, t, mtime, size, hash, deleted) VALUES (?, ?, ?, ?, ?, ?, 0)`, p, root, now.UnixNano(), fi.ModTime().UnixNano(), fi.Size(), hash)
	if err == nil {
		_, err = s.db.Exec(`INSERT OR REPLACE INTO current (path, root, mtime, size, deleted) VALUES (?, ?, ?, ?, 0)`, p, root, fi.ModTime().UnixNano(), fi.Size())
	}
	return err
}

func scanVersions(rows *sql.Rows) ([]Version, error) {
	defer rows.Close()
	var out []Version
	for rows.Next() {
		var v Version
		var t, mt int64
		if err := rows.Scan(&v.ID, &v.Path, &t, &mt, &v.Size, &v.Hash, &v.Deleted); err != nil {
			return nil, err
		}
		v.Time = time.Unix(0, t)
		if mt != 0 {
			v.MTime = time.Unix(0, mt)
		}
		out = append(out, v)
	}
	return out, rows.Err()
}

const cols = `id, path, t, mtime, size, hash, deleted`

// Versions are a file's versions, the newest first.
func (s *Store) Versions(p string) ([]Version, error) {
	rows, err := s.db.Query(`SELECT `+cols+` FROM versions WHERE path = ? ORDER BY t DESC, id DESC`, p)
	if err != nil {
		return nil, err
	}
	return scanVersions(rows)
}

// Deleted are the files deleted in a folder (and below it), each with
// its last version, the latest deleted first.
func (s *Store) Deleted(dir string) ([]Version, error) {
	pre := dir + string(filepath.Separator)
	rows, err := s.db.Query(`SELECT `+cols+` FROM versions v WHERE deleted = 0 AND substr(path, 1, ?) = ?
		AND path IN (SELECT path FROM current WHERE deleted = 1)
		AND id = (SELECT max(id) FROM versions w WHERE w.path = v.path AND w.deleted = 0)`, len([]rune(pre)), pre)
	if err != nil {
		return nil, err
	}
	vs, err := scanVersions(rows)
	if err != nil {
		return nil, err
	}
	gone := map[string]time.Time{}
	rows, err = s.db.Query(`SELECT path, max(t) FROM versions WHERE deleted = 1 AND substr(path, 1, ?) = ? GROUP BY path`, len([]rune(pre)), pre)
	if err == nil {
		for rows.Next() {
			var p string
			var t int64
			rows.Scan(&p, &t)
			gone[p] = time.Unix(0, t)
		}
		rows.Close()
	}
	for i := range vs { // Time: when it was found gone
		vs[i].Time = gone[vs[i].Path]
	}
	sort.Slice(vs, func(i, j int) bool { return vs[i].Time.After(vs[j].Time) })
	return vs, nil
}

// Open reads a version's content.
func (s *Store) Open(v Version) (io.ReadCloser, error) {
	if v.Deleted || v.Hash == "" {
		return nil, errors.New("a deletion has no content")
	}
	var pack bool
	if err := s.db.QueryRow(`SELECT packed FROM blobs WHERE hash = ?`, v.Hash).Scan(&pack); err != nil {
		return nil, fmt.Errorf("the version's content is not in the store: %w", err)
	}
	f, err := os.Open(s.blobPath(v.Hash))
	if err != nil {
		return nil, err
	}
	if !pack {
		return f, nil
	}
	d, err := zstd.NewReader(f, zstd.WithDecoderConcurrency(1))
	if err != nil {
		f.Close()
		return nil, err
	}
	return &zreader{d: d, f: f}, nil
}

type zreader struct {
	d *zstd.Decoder
	f *os.File
}

func (z *zreader) Read(b []byte) (int, error) { return z.d.Read(b) }
func (z *zreader) Close() error               { z.d.Close(); return z.f.Close() }

// Restore writes a version to a file (its own path, or another): the
// file there is kept first, so the restore can be undone; the content is
// checked against its hash before it replaces anything.
func (s *Store) Restore(v Version, to string) error {
	if err := s.KeepFile(to); err != nil {
		return err
	}
	r, err := s.Open(v)
	if err != nil {
		return err
	}
	defer r.Close()
	if err := os.MkdirAll(filepath.Dir(to), 0o755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(to), "."+filepath.Base(to)+".twinfm-part-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	h := sha256.New()
	if _, err := io.Copy(io.MultiWriter(tmp, h), r); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if hex.EncodeToString(h.Sum(nil)) != v.Hash {
		return errors.New("the kept copy is damaged: nothing was replaced")
	}
	if fi, err := os.Stat(to); err == nil {
		os.Chmod(tmp.Name(), fi.Mode().Perm())
	} else {
		os.Chmod(tmp.Name(), 0o644)
	}
	if !v.MTime.IsZero() {
		os.Chtimes(tmp.Name(), time.Now(), v.MTime)
	}
	if err := os.Rename(tmp.Name(), to); err != nil {
		return err
	}
	if s.Root(to) != "" { // what is there now is this version: not kept again
		if fi, err := os.Stat(to); err == nil {
			s.db.Exec(`INSERT OR REPLACE INTO current (path, root, mtime, size, deleted) VALUES (?, ?, ?, ?, 0)`, to, s.Root(to), fi.ModTime().UnixNano(), fi.Size())
		}
	}
	return nil
}

// Status of the store.
type Status struct {
	Files    int   // files with versions
	Versions int   // versions kept
	Stored   int64 // bytes in the store
	Last     time.Time
	Skipped  int // files too large, at the last look
}

func (s *Store) Status() Status {
	var st Status
	s.db.QueryRow(`SELECT count(*) FROM current WHERE deleted = 0`).Scan(&st.Files)
	s.db.QueryRow(`SELECT count(*) FROM versions WHERE deleted = 0`).Scan(&st.Versions)
	s.db.QueryRow(`SELECT coalesce(sum(stored), 0) FROM blobs`).Scan(&st.Stored)
	s.mu.Lock()
	st.Last, st.Skipped = s.last, s.skipped
	s.mu.Unlock()
	return st
}

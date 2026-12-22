package versions

import (
	"fmt"
	"os"
	"sort"
	"time"
)

type vrow struct {
	id      int64
	path    string
	t       int64
	hash    string
	deleted bool
}

// thin decides which versions of one file stay: all of the last day, the
// last of each day for a month, the last of each week after, none older
// than keep; the newest copy of a file still there always stays.
func thin(vs []vrow, now time.Time, keep time.Duration) (drop []vrow) {
	sort.Slice(vs, func(i, j int) bool { return vs[i].t > vs[j].t || vs[i].t == vs[j].t && vs[i].id > vs[j].id })
	gone := len(vs) > 0 && vs[0].deleted
	newest := true // the newest copy (not a deletion)
	seen := map[string]bool{}
	for i, v := range vs {
		t := time.Unix(0, v.t)
		age := now.Sub(t)
		if v.deleted {
			if i == 0 && age <= keep {
				continue // the file is gone: say since when
			}
			drop = append(drop, v)
			continue
		}
		if newest {
			newest = false
			if !gone || age <= keep {
				continue
			}
		}
		if age > keep {
			drop = append(drop, v)
			continue
		}
		if age <= 24*time.Hour {
			continue
		}
		var bucket string
		if age <= 30*24*time.Hour {
			bucket = t.Format("d2006-01-02")
		} else {
			y, w := t.ISOWeek()
			bucket = fmt.Sprintf("w%d-%d", y, w)
		}
		if seen[bucket] {
			drop = append(drop, v)
		} else {
			seen[bucket] = true
		}
	}
	return drop
}

// Prune thins the versions and keeps the store under its space.
func (s *Store) Prune(now time.Time) error {
	s.mu.Lock()
	pol := s.policy
	s.mu.Unlock()
	rows, err := s.db.Query(`SELECT id, path, t, hash, deleted FROM versions`)
	if err != nil {
		return err
	}
	byPath := map[string][]vrow{}
	refs := map[string]int{}
	for rows.Next() {
		var v vrow
		rows.Scan(&v.id, &v.path, &v.t, &v.hash, &v.deleted)
		byPath[v.path] = append(byPath[v.path], v)
		if v.hash != "" {
			refs[v.hash]++
		}
	}
	rows.Close()
	var drop []vrow
	for _, vs := range byPath {
		drop = append(drop, thin(vs, now, pol.keep())...)
	}
	dropped := map[int64]bool{}
	for _, v := range drop {
		dropped[v.id] = true
		if v.hash != "" {
			refs[v.hash]--
		}
	}
	if pol.Space > 0 {
		size := map[string]int64{}
		var total int64
		if rows, err := s.db.Query(`SELECT hash, stored FROM blobs`); err == nil {
			for rows.Next() {
				var h string
				var n int64
				rows.Scan(&h, &n)
				size[h] = n
				if refs[h] > 0 {
					total += n
				}
			}
			rows.Close()
		}
		if total > pol.Space { // the oldest go first, never a file's newest copy
			var cand []vrow
			for _, vs := range byPath {
				first := true
				for _, v := range vs { // newest first (sorted by thin)
					if v.deleted || dropped[v.id] {
						continue
					}
					if first {
						first = false
						continue
					}
					cand = append(cand, v)
				}
			}
			sort.Slice(cand, func(i, j int) bool { return cand[i].t < cand[j].t })
			for _, v := range cand {
				if total <= pol.Space {
					break
				}
				drop = append(drop, v)
				dropped[v.id] = true
				if refs[v.hash]--; refs[v.hash] == 0 {
					total -= size[v.hash]
				}
			}
		}
	}
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for _, v := range drop {
		tx.Exec(`DELETE FROM versions WHERE id = ?`, v.id)
	}
	// a file gone with nothing left of it is forgotten
	tx.Exec(`DELETE FROM current WHERE deleted = 1 AND path NOT IN (SELECT path FROM versions WHERE deleted = 0)`)
	tx.Exec(`DELETE FROM versions WHERE deleted = 1 AND path NOT IN (SELECT path FROM versions WHERE deleted = 0)`)
	if err := tx.Commit(); err != nil {
		return err
	}
	return s.gc()
}

// gc removes the contents no version refers to.
func (s *Store) gc() error {
	rows, err := s.db.Query(`SELECT hash FROM blobs WHERE hash NOT IN (SELECT hash FROM versions WHERE hash != '')`)
	if err != nil {
		return err
	}
	var hs []string
	for rows.Next() {
		var h string
		rows.Scan(&h)
		hs = append(hs, h)
	}
	rows.Close()
	for _, h := range hs {
		if err := os.Remove(s.blobPath(h)); err == nil || os.IsNotExist(err) {
			s.db.Exec(`DELETE FROM blobs WHERE hash = ?`, h)
		}
	}
	return nil
}

// Forget removes the versions of a file (or a folder's files), and their
// contents.
func (s *Store) Forget(p string) error {
	pre := p + string(os.PathSeparator)
	n := len([]rune(pre))
	if _, err := s.db.Exec(`DELETE FROM versions WHERE path = ? OR substr(path, 1, ?) = ?`, p, n, pre); err != nil {
		return err
	}
	s.db.Exec(`DELETE FROM current WHERE path = ? OR substr(path, 1, ?) = ?`, p, n, pre)
	return s.gc()
}

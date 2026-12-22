package chronicle

import (
	"database/sql"
	"path/filepath"
	"strings"
	"unicode/utf8"
)

func putState(tx *sql.Tx, p, root string, x rec) {
	tx.Exec(`INSERT OR REPLACE INTO state (path, root, size, mtime, ino, dir) VALUES (?, ?, ?, ?, ?, ?)`, p, root, x.size, x.mtime, int64(x.ino), x.dir)
}

func stateIn(tx *sql.Tx, p string) (rec, bool) {
	var x rec
	var ino int64
	err := tx.QueryRow(`SELECT size, mtime, ino, dir FROM state WHERE path = ?`, p).Scan(&x.size, &x.mtime, &ino, &x.dir)
	x.ino = uint64(ino)
	return x, err == nil
}

// below is the condition of the paths below a folder: their beginning
// compared exactly (LIKE would ignore case), in characters as SQLite counts.
const below = `substr(path, 1, ?) = ?`

func belowArgs(dir string) []any {
	pre := dir + string(filepath.Separator)
	return []any{utf8.RuneCountInString(pre), pre}
}

// deleteState forgets a path and, for a folder, what was in it.
func deleteState(tx *sql.Tx, p string) {
	tx.Exec(`DELETE FROM state WHERE path = ?`, p)
	tx.Exec(`DELETE FROM state WHERE `+below, belowArgs(p)...)
}

// moveState moves a path's state, and a folder's contents, to a new path.
func moveState(tx *sql.Tx, from, to, root string, x rec) {
	tx.Exec(`DELETE FROM state WHERE path = ?`, from)
	putState(tx, to, root, x)
	if !x.dir {
		return
	}
	rows, err := tx.Query(`SELECT path FROM state WHERE `+below, belowArgs(from)...)
	if err != nil {
		return
	}
	var ps []string
	for rows.Next() {
		var q string
		rows.Scan(&q)
		ps = append(ps, q)
	}
	rows.Close()
	for _, q := range ps {
		tx.Exec(`UPDATE OR REPLACE state SET path = ?, root = ? WHERE path = ?`, to+strings.TrimPrefix(q, from), root, q)
	}
}

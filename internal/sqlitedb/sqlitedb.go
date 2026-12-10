// Package sqlitedb reads SQLite databases, never writing to them.
package sqlitedb

import (
	"context"
	"database/sql"
	"fmt"
	"net/url"
	"path/filepath"
	"strings"
	"time"
	"unicode/utf8"

	_ "modernc.org/sqlite" // the driver, pure Go
)

// Magic is how every SQLite database file starts.
const Magic = "SQLite format 3\x00"

// DB is a database opened read-only.
type DB struct {
	db *sql.DB
}

// Object is a table or a view.
type Object struct {
	Name string
	Type string // table, view
	Rows int64  // -1 when not counted (views)
	SQL  string // its CREATE statement
}

// Open opens the file read-only: writes fail (query_only), and the file
// is never created.
func Open(path string) (*DB, error) {
	p := filepath.ToSlash(path)
	if !strings.HasPrefix(p, "/") {
		p = "/" + p // C:/x → /C:/x
	}
	u := url.URL{Scheme: "file", Path: p,
		RawQuery: "mode=ro&_pragma=query_only(1)&_pragma=busy_timeout(3000)"}
	db, err := sql.Open("sqlite", u.String())
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	if err := db.Ping(); err != nil {
		db.Close()
		return nil, err
	}
	var n int
	if err := db.QueryRow("SELECT count(*) FROM sqlite_master").Scan(&n); err != nil {
		db.Close()
		return nil, fmt.Errorf("not a database: %w", err)
	}
	return &DB{db: db}, nil
}

// Close closes it.
func (d *DB) Close() error { return d.db.Close() }

// Objects lists the tables (with their row counts) and the views.
func (d *DB) Objects(ctx context.Context) ([]Object, error) {
	rows, err := d.db.QueryContext(ctx, `SELECT name, type, coalesce(sql, '') FROM sqlite_master
		WHERE type IN ('table', 'view') AND name NOT LIKE 'sqlite_%' ORDER BY type, name`)
	if err != nil {
		return nil, err
	}
	var out []Object
	for rows.Next() {
		var o Object
		if err := rows.Scan(&o.Name, &o.Type, &o.SQL); err != nil {
			rows.Close()
			return nil, err
		}
		o.Rows = -1
		out = append(out, o)
	}
	rows.Close()
	for i := range out {
		if out[i].Type == "table" {
			d.db.QueryRowContext(ctx, "SELECT count(*) FROM "+Quote(out[i].Name)).Scan(&out[i].Rows)
		}
	}
	return out, nil
}

// Schema is every CREATE statement, for reading (or for Claude).
func (d *DB) Schema(ctx context.Context) (string, error) {
	rows, err := d.db.QueryContext(ctx, `SELECT sql FROM sqlite_master WHERE sql IS NOT NULL
		AND name NOT LIKE 'sqlite_%' ORDER BY CASE type WHEN 'table' THEN 0 WHEN 'view' THEN 1 ELSE 2 END, name`)
	if err != nil {
		return "", err
	}
	defer rows.Close()
	var sb strings.Builder
	for rows.Next() {
		var s string
		rows.Scan(&s)
		sb.WriteString(strings.TrimSpace(s) + ";\n\n")
	}
	return sb.String(), rows.Err()
}

// Result is the answer of a query: at most the limit of rows asked.
type Result struct {
	Cols    []string
	Rows    [][]string
	More    bool // there were more rows than the limit
	Elapsed time.Duration
}

// Query runs a statement (only reading works) and formats every value.
func (d *DB) Query(ctx context.Context, query string, limit int) (*Result, error) {
	start := time.Now()
	rows, err := d.db.QueryContext(ctx, query)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	cols, err := rows.Columns()
	if err != nil {
		return nil, err
	}
	res := &Result{Cols: cols}
	vals := make([]any, len(cols))
	ptrs := make([]any, len(cols))
	for i := range vals {
		ptrs[i] = &vals[i]
	}
	for rows.Next() {
		if len(res.Rows) == limit {
			res.More = true
			break
		}
		if err := rows.Scan(ptrs...); err != nil {
			return nil, err
		}
		row := make([]string, len(cols))
		for i, v := range vals {
			row[i] = Format(v)
		}
		res.Rows = append(res.Rows, row)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	res.Elapsed = time.Since(start)
	return res, nil
}

// Format writes a value for a table cell.
func Format(v any) string {
	switch t := v.(type) {
	case nil:
		return "NULL"
	case []byte:
		if utf8.Valid(t) && !strings.ContainsRune(string(t), 0) {
			return string(t)
		}
		return fmt.Sprintf("<blob %d B>", len(t))
	case time.Time:
		if t.Hour() == 0 && t.Minute() == 0 && t.Second() == 0 && t.Nanosecond() == 0 {
			return t.Format("2006-01-02") // a DATE column
		}
		return t.Format("2006-01-02 15:04:05")
	case float64:
		return fmt.Sprint(t)
	}
	return fmt.Sprint(v)
}

// Quote quotes an identifier.
func Quote(name string) string { return `"` + strings.ReplaceAll(name, `"`, `""`) + `"` }

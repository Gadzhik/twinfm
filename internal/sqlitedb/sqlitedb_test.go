package sqlitedb

import (
	"context"
	"database/sql"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

// Make creates a small database for tests (writable, unlike Open).
func makeDB(t *testing.T, path string) {
	tmp := filepath.Join(filepath.Dir(path), "make.db") // a plain DSN cannot hold "?"
	defer os.Rename(tmp, path)
	db, err := sql.Open("sqlite", tmp)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	for _, s := range []string{
		`CREATE TABLE "order items" (id INTEGER PRIMARY KEY, name TEXT, price REAL, pic BLOB)`,
		`INSERT INTO "order items" (name, price, pic) VALUES ('tea', 2.5, x'00ff'), ('cake', NULL, NULL), ('milk', 1, NULL)`,
		`CREATE VIEW cheap AS SELECT name FROM "order items" WHERE price < 2`,
	} {
		if _, err := db.Exec(s); err != nil {
			t.Fatal(err)
		}
	}
}

func TestFormat(t *testing.T) {
	d := time.Date(2025, 10, 28, 0, 0, 0, 0, time.UTC)
	if Format(d) != "2025-10-28" || Format(d.Add(90*time.Minute)) != "2025-10-28 01:30:00" || Format(nil) != "NULL" {
		t.Fatal(Format(d), Format(d.Add(90*time.Minute)))
	}
}

func TestDB(t *testing.T) {
	name := "shop #1?.db"
	if runtime.GOOS == "windows" {
		name = "shop #1.db" // no "?" in Windows names
	}
	path := filepath.Join(t.TempDir(), name)
	makeDB(t, path)
	d, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	ctx := context.Background()
	objs, err := d.Objects(ctx)
	if err != nil || len(objs) != 2 {
		t.Fatal(objs, err)
	}
	if objs[0].Name != "order items" || objs[0].Rows != 3 || objs[1].Type != "view" || objs[1].Rows != -1 {
		t.Fatalf("%+v", objs)
	}
	res, err := d.Query(ctx, `SELECT * FROM "order items" ORDER BY id`, 2)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Join(res.Cols, ",") != "id,name,price,pic" || len(res.Rows) != 2 || !res.More {
		t.Fatalf("%+v", res)
	}
	if got := strings.Join(res.Rows[0], "|"); got != "1|tea|2.5|<blob 2 B>" {
		t.Errorf("row 0: %s", got)
	}
	if res.Rows[1][2] != "NULL" {
		t.Errorf("NULL: %q", res.Rows[1][2])
	}
	// never writes
	if _, err := d.Query(ctx, `DELETE FROM "order items"`, 10); err == nil {
		t.Error("DELETE ran")
	}
	if _, err := d.Query(ctx, `CREATE TABLE x (a)`, 10); err == nil {
		t.Error("CREATE ran")
	}
	res, _ = d.Query(ctx, `SELECT count(*) FROM "order items"`, 10)
	if res.Rows[0][0] != "3" {
		t.Errorf("rows after the attempts: %s", res.Rows[0][0])
	}
	if s, _ := d.Schema(ctx); !strings.Contains(s, "CREATE VIEW cheap") || !strings.Contains(s, `CREATE TABLE "order items"`) {
		t.Errorf("schema %s", s)
	}
	// a missing file is not created
	missing := filepath.Join(t.TempDir(), "none.db")
	if _, err := Open(missing); err == nil {
		t.Error("opened a missing file")
	}
	if _, err := os.Stat(missing); err == nil {
		t.Error("missing file created")
	}
	// not a database
	txt := filepath.Join(t.TempDir(), "a.db")
	os.WriteFile(txt, []byte("hello, this is text and not SQLite at all ......................................................"), 0o644)
	if _, err := Open(txt); err == nil {
		t.Error("text opened as a database")
	}
}

// A database another program holds a write lock on is read from a copy;
// the copy is removed on Close.
func TestOpenLocked(t *testing.T) {
	path := filepath.Join(t.TempDir(), "busy.db")
	w, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	w.SetMaxOpenConns(1)
	// the open transaction writes more than the cache holds, so its pages
	// already are in the file and only the journal can undo them
	for _, s := range []string{`CREATE TABLE t (x)`, `INSERT INTO t VALUES (1), (2)`, `PRAGMA cache_size = 1`, `BEGIN EXCLUSIVE`,
		`INSERT INTO t SELECT randomblob(500) FROM (WITH RECURSIVE n(i) AS (SELECT 1 UNION ALL SELECT i+1 FROM n WHERE i < 3000) SELECT i FROM n)`} {
		if _, err := w.Exec(s); err != nil {
			t.Fatal(s, err)
		}
	}
	d, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	if !d.Copy {
		t.Error("not marked as a copy")
	}
	objs, err := d.Objects(context.Background())
	if err != nil || len(objs) != 1 || objs[0].Rows != 2 { // the open transaction is not seen
		t.Errorf("objects %+v %v", objs, err)
	}
	tmp := d.tmp
	d.Close()
	if _, err := os.Stat(tmp); !os.IsNotExist(err) {
		t.Errorf("copy left in %s", tmp)
	}
	w.Exec(`ROLLBACK`)
}

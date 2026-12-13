package ui

import (
	"database/sql"
	"path/filepath"
	"strings"
	"testing"

	"twinfm/internal/ai"
	"twinfm/internal/ai/aitest"
)

func TestSQLiteView(t *testing.T) {
	t.Setenv("ANTHROPIC_API_KEY", "test")
	srv := aitest.New(`{"sql":"SELECT name AS \"Name\" FROM users WHERE age > 30 ORDER BY name","explanation":"Users older than 30."}`)
	defer srv.Close()
	ai.TestOptions = srv.Options()
	defer func() { ai.TestOptions = nil }()

	dir := t.TempDir()
	db, err := sql.Open("sqlite", filepath.Join(dir, "app.db"))
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range []string{
		`CREATE TABLE users (id INTEGER PRIMARY KEY, name TEXT, age INT)`,
		`INSERT INTO users (name, age) VALUES ('Ann', 41), ('Bob', 25), ('Cid', 33)`,
		`CREATE TABLE notes (id INTEGER PRIMARY KEY, body TEXT)`,
	} {
		if _, err := db.Exec(s); err != nil {
			t.Fatal(err)
		}
	}
	db.Close()

	a := duApp(t, dir)
	a.cfg.AISendOK = true
	cursorOn(t, a.panels[0], "app.db")
	uiDoWait(func() { a.view() })
	var v *sqlView
	waitFor(t, func() bool {
		uiDoWait(func() {
			if d := a.panels[1].doc; d != nil {
				v, _ = d.owner.(*sqlView)
			}
		})
		return v != nil
	})
	rows := func() (n int, cols string) {
		uiDoWait(func() {
			if v.res != nil {
				n, cols = len(v.res.Rows), strings.Join(v.res.Cols, ",")
			}
		})
		return
	}
	// the first table opens by itself: notes (empty), then users, once
	// the list of tables has come (it is read in the background)
	waitFor(t, func() bool {
		found := false
		for i, o := range v.objs {
			if o.Name == "users" {
				v.tables.Select(i)
				found = true
			}
		}
		return found
	})
	waitFor(t, func() bool { n, c := rows(); return n == 3 && c == "id,name,age" })

	// writing is refused, the rows stay
	uiDoWait(func() { v.query.SetText("DELETE FROM users"); v.run() })
	waitFor(t, func() bool {
		var s string
		uiDoWait(func() { s = v.status.Text })
		return strings.Contains(strings.ToLower(s), "readonly") || strings.Contains(strings.ToLower(s), "read-only") || strings.Contains(s, "query_only") || strings.Contains(strings.ToLower(s), "attempt to write")
	})

	// typing goes to the query field
	uiDoWait(func() { v.openTable(); v.frame.onRune('w') })
	if v.query.Text != "w" {
		t.Errorf("typed %q", v.query.Text)
	}
	// a question in plain words: Claude gets the schema, not the rows
	uiDoWait(func() { v.query.SetText("who is older than 30?"); v.askSQL() })
	waitFor(t, func() bool { n, c := rows(); return n == 2 && c == "Name" })
	req := srv.Requests()[0].Text()
	if !strings.Contains(req, "CREATE TABLE users") || !strings.Contains(req, "who is older than 30?") || strings.Contains(req, "Ann") {
		t.Errorf("request:\n%s", req)
	}
	var status string
	uiDoWait(func() { status = v.status.Text })
	if !strings.Contains(status, "Users older than 30.") {
		t.Errorf("status %q", status)
	}
	uiDoWait(func() { v.copyResult(); status = v.status.Text; v.frame.Close() })
	if !strings.Contains(status, "2") {
		t.Errorf("copy: %q", status)
	}
}

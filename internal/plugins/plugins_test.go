package plugins

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

type fakeHost struct {
	panel    PanelInfo
	messages []string
	texts    []string
	clip     string
	prompt   string
	refresh  int
	selected []string
}

func (h *fakeHost) Panel(other bool) PanelInfo                     { return h.panel }
func (h *fakeHost) Message(title, text string)                     { h.messages = append(h.messages, text) }
func (h *fakeHost) ShowText(title, text string, md bool)           { h.texts = append(h.texts, text) }
func (h *fakeHost) Prompt(title, label, def string) (string, bool) { return h.prompt, h.prompt != "" }
func (h *fakeHost) Confirm(title, text string) bool                { return true }
func (h *fakeHost) Refresh()                                       { h.refresh++ }
func (h *fakeHost) Navigate(path string) error                     { return nil }
func (h *fakeHost) Select(names []string)                          { h.selected = names }
func (h *fakeHost) Status(text string)                             {}
func (h *fakeHost) SetClipboard(text string)                       { h.clip = text }

func TestLoadRunPreview(t *testing.T) {
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, "good.js"), []byte(`
		twinfm.plugin({name: "Good", version: "2"});
		twinfm.command({id: "hello", title: "Say hello", keys: "Ctrl+Alt+H", run: function(ctx) {
			console.log("running in", ctx.panel.dir);
			twinfm.message("hello " + ctx.panel.selected.length);
			twinfm.setClipboard(ctx.panel.selected.map(function(p){ return twinfm.path.base(p); }).join(","));
		}});
		twinfm.previewer({extensions: [".up"], preview: function(f) { return {text: twinfm.fs.readText(f.path).toUpperCase()}; }});
		twinfm.previewer({extensions: ["skip"], preview: function(f) { return null; }});
	`), 0o644)
	os.WriteFile(filepath.Join(dir, "broken.js"), []byte(`twinfm.command({title: "x", run: 5});`), 0o644)
	os.WriteFile(filepath.Join(dir, "syntax.js"), []byte(`function (`), 0o644)
	os.WriteFile(filepath.Join(dir, "off.js"), []byte(`twinfm.command({title: "Off", run: function(){}});`), 0o644)
	os.WriteFile(filepath.Join(dir, "loop.js"), []byte(`
		twinfm.previewer({extensions: ["loop"], preview: function(f) { while (true) {} }});
	`), 0o644)

	h := &fakeHost{panel: PanelInfo{Dir: dir, Local: true, Selected: []string{filepath.Join(dir, "a.txt"), filepath.Join(dir, "b.txt")}}}
	m := &Manager{Dir: dir, Host: h}
	if err := m.Load(map[string]bool{"off": true}); err != nil {
		t.Fatal(err)
	}
	byKey := map[string]*Plugin{}
	for _, p := range m.Plugins {
		byKey[p.Key()] = p
	}
	if byKey["good"].Name != "Good" || byKey["good"].Version != "2" || byKey["good"].Err != nil {
		t.Fatalf("good: %+v", byKey["good"])
	}
	if byKey["broken"].Err == nil || !strings.Contains(byKey["broken"].Err.Error(), "function") {
		t.Fatalf("broken: %v", byKey["broken"].Err)
	}
	if byKey["syntax"].Err == nil || !byKey["off"].Disabled {
		t.Fatal("syntax error / disabled not reported")
	}
	cmds := m.Commands()
	if len(cmds) != 1 || cmds[0].ID != "good/hello" || cmds[0].Keys != "Ctrl+Alt+H" {
		t.Fatalf("commands %+v", cmds)
	}
	if err := m.Run(cmds[0]); err != nil {
		t.Fatal(err)
	}
	if len(h.messages) != 1 || h.messages[0] != "hello 2" || h.clip != "a.txt,b.txt" {
		t.Fatalf("host %+v", h)
	}
	if l := byKey["good"].Log(); len(l) != 1 || !strings.Contains(l[0], "running in") {
		t.Fatalf("log %v", l)
	}

	f := filepath.Join(dir, "x.up")
	os.WriteFile(f, []byte("abc"), 0o644)
	res, ok, err := m.Preview(context.Background(), f)
	if err != nil || !ok || res.Text != "ABC" {
		t.Fatalf("preview %+v %v %v", res, ok, err)
	}
	skip := filepath.Join(dir, "y.skip")
	os.WriteFile(skip, []byte("x"), 0o644)
	if _, ok, _ := m.Preview(context.Background(), skip); ok {
		t.Fatal("declined preview used")
	}
	if m.HasPreviewer("z.txt") {
		t.Fatal("unexpected previewer")
	}
	// an endless previewer is stopped by cancellation
	lp := filepath.Join(dir, "z.loop")
	os.WriteFile(lp, nil, 0o644)
	ctx, cancel := context.WithCancel(context.Background())
	go cancel()
	if _, _, err := m.Preview(ctx, lp); err == nil {
		t.Fatal("endless preview not stopped")
	}
	// and the runtime still works afterwards
	if _, ok, err := m.Preview(context.Background(), f); err != nil || !ok {
		t.Fatal("runtime unusable after interrupt", err)
	}
}

func TestExamples(t *testing.T) {
	dir := t.TempDir()
	added, err := InstallExamples(dir)
	if err != nil || len(added) < 3 {
		t.Fatal(added, err)
	}
	data := t.TempDir()
	csv := filepath.Join(data, "t.csv")
	os.WriteFile(csv, []byte("name,qty\n\"a, b\",1\nc,2\n"), 0o644)
	js := filepath.Join(data, "t.json")
	os.WriteFile(js, []byte(`{"b":1,"a":[1,2]}`), 0o644)
	txt := filepath.Join(data, "t.txt")
	os.WriteFile(txt, []byte("one two\nthree\n"), 0o644)
	h := &fakeHost{panel: PanelInfo{Dir: data, Local: true, Selected: []string{txt}}, prompt: "new.md"}
	m := &Manager{Dir: dir, Host: h}
	m.Load(nil)
	for _, p := range m.Plugins {
		if p.Err != nil {
			t.Fatalf("%s: %v", p.Key(), p.Err)
		}
	}
	res, ok, err := m.Preview(context.Background(), csv)
	if err != nil || !ok || !strings.Contains(res.Markdown, "| a, b | 1 |") || !strings.Contains(res.Markdown, "2 rows, 2 columns") {
		t.Fatalf("csv %q %v", res.Markdown, err)
	}
	res, _, err = m.Preview(context.Background(), js)
	if err != nil || !strings.Contains(res.Text, "\n  \"a\": [") {
		t.Fatalf("json %q %v", res.Text, err)
	}
	for _, c := range m.Commands() {
		switch c.ID {
		case "file-stats/count":
			if err := m.Run(c); err != nil || len(h.texts) != 1 || !strings.Contains(h.texts[0], "| t.txt | 3 | 3 |") {
				t.Fatalf("count: %v %q", err, h.texts)
			}
		case "file-stats/new-file":
			if err := m.Run(c); err != nil || h.selected[0] != "new.md" {
				t.Fatalf("new file: %v", err)
			}
			if _, err := os.Stat(filepath.Join(data, "new.md")); err != nil {
				t.Fatal(err)
			}
		}
	}
	// installing again keeps the user's edits
	os.WriteFile(filepath.Join(dir, "csv-preview.js"), []byte("// mine"), 0o644)
	if added, _ := InstallExamples(dir); len(added) != 0 {
		t.Fatal("examples overwritten")
	}
}

// TestEnvPreview: the .env example hides secrets, keeps the rest.
func TestEnvPreview(t *testing.T) {
	dir := t.TempDir()
	if _, err := InstallExamples(dir); err != nil {
		t.Fatal(err)
	}
	data := t.TempDir()
	env := filepath.Join(data, ".env")
	os.WriteFile(env, []byte("# app\nPORT=8080\nAPI_KEY=abc123secret\nexport DB_PASSWORD=\"p w\"\nDATABASE=postgres://u:hunter2@db:5432/x\nNOTE=ghp_0123456789\n"), 0o644)
	m := &Manager{Dir: dir, Host: &fakeHost{}}
	m.Load(nil)
	res, ok, err := m.Preview(context.Background(), env)
	if err != nil || !ok {
		t.Fatal(ok, err)
	}
	for _, bad := range []string{"abc123secret", "p w", "hunter2", "ghp_0123456789"} {
		if strings.Contains(res.Text, bad) {
			t.Errorf("%q shown:\n%s", bad, res.Text)
		}
	}
	for _, want := range []string{"PORT", "= 8080", "postgres://u:••••••••@db:5432/x", "# app", "5 variables, 4 hidden"} {
		if !strings.Contains(res.Text, want) {
			t.Errorf("no %q:\n%s", want, res.Text)
		}
	}
}

// examplesManager loads the example plugins against host h.
func examplesManager(t *testing.T, h *fakeHost) *Manager {
	t.Helper()
	dir := t.TempDir()
	if _, err := InstallExamples(dir); err != nil {
		t.Fatal(err)
	}
	m := &Manager{Dir: dir, Host: h}
	m.Load(nil)
	for _, p := range m.Plugins {
		if p.Err != nil {
			t.Fatalf("%s: %v", p.Key(), p.Err)
		}
	}
	return m
}

func previewOf(t *testing.T, m *Manager, name, content string) string {
	t.Helper()
	f := filepath.Join(t.TempDir(), name)
	os.WriteFile(f, []byte(content), 0o644)
	res, ok, err := m.Preview(context.Background(), f)
	if err != nil || !ok {
		t.Fatalf("%s: %v %v", name, ok, err)
	}
	return res.Text + res.Markdown
}

func wantAll(t *testing.T, what, got string, want ...string) {
	t.Helper()
	for _, w := range want {
		if !strings.Contains(got, w) {
			t.Errorf("%s: no %q in\n%s", what, w, got)
		}
	}
}

func TestMoreExamples(t *testing.T) {
	m := examplesManager(t, &fakeHost{})

	log := "2026-12-01 10:00:00 INFO start\n2026-12-01 10:00:01 ERROR timeout after 31 ms\n" +
		"2026-12-01 10:00:02 WARN slow disk\n2026-12-01 10:00:03 ERROR timeout after 52 ms\nplain line\n2026-12-01 10:05:00 DEBUG done\n"
	wantAll(t, "log", previewOf(t, m, "app.log", log), "6 lines, 2026-12-01 10:00:00 … 2026-12-01 10:05:00",
		"ERROR 2, WARN 1, INFO 1, DEBUG 1", "     2  2: 2026-12-01 10:00:01 ERROR timeout after 31 ms", "4: 2026-12-01 10:00:03 ERROR timeout")

	srt := "\ufeff1\n00:00:01,000 --> 00:00:03,500\n<i>Hello</i> there\n\n2\n00:00:03,000 --> 00:00:03,500\nThis line is far too long to be read in half a second\n\n3\n00:01:00,000 --> 00:01:02,000\nBye\n"
	wantAll(t, "srt", previewOf(t, m, "film.srt", srt), "3 lines, 00:01:02 long", "too fast to read (over 21 characters a second): 1",
		"overlapping: 1", "00:00:01  Hello there   [overlaps the next]", "00:01:00  Bye")
	wantAll(t, "vtt", previewOf(t, m, "film.vtt", "WEBVTT\n\n00:05.000 --> 00:07.000\nHi\n"), "1 lines, 00:00:07 long", "00:00:05  Hi")

	har := `{"log":{"entries":[
		{"time":120,"request":{"method":"GET","url":"https://example.com/","headers":[{"name":"Cookie","value":"sid=1"}]},"response":{"status":200,"content":{"size":2048},"headers":[]}},
		{"time":900,"request":{"method":"POST","url":"https://api.example.com/login","headers":[],"postData":{"text":"user=a&password=b"}},"response":{"status":302,"content":{"size":0},"headers":[{"name":"Set-Cookie","value":"x"}]}},
		{"time":30,"request":{"method":"GET","url":"https://cdn.example.net/a.js","headers":[]},"response":{"status":0,"content":{"size":-1},"headers":[]}}]}}`
	wantAll(t, "har", previewOf(t, m, "site.har", har), "3 requests, 2.0 KB, 1 s in all", "2xx 1, 3xx 1, failed 1",
		"WARNING: holds cookie (1), set-cookie (1), a password in a form (1)", "Hosts: example.com 1",
		"POST    302       0 B    900 ms  https://api.example.com/login")

	// a CSV cell is text: no picture, no link
	csv := previewOf(t, m, "t.csv", "a,b\n![x](https://evil.example/p.png),<img src=x>\n")
	if strings.Contains(csv, "](") || strings.Contains(csv, "<img") {
		t.Errorf("csv: %s", csv)
	}
}

func TestDevTools(t *testing.T) {
	data := t.TempDir()
	os.MkdirAll(filepath.Join(data, "src"), 0o755)
	os.MkdirAll(filepath.Join(data, "node_modules", "x"), 0o755)
	os.WriteFile(filepath.Join(data, "src", "main.go"), []byte("package main\n// TODO: handle errors\nfunc main() {} // FIXME(bob) leak\n"), 0o644)
	os.WriteFile(filepath.Join(data, "node_modules", "x", "i.js"), []byte("// TODO not mine\n"), 0o644)
	crlf := filepath.Join(data, "a.txt")
	os.WriteFile(crlf, []byte("one\r\ntwo\r\n"), 0o644)
	cp1251 := filepath.Join(data, "b.txt")
	os.WriteFile(cp1251, []byte("\xcf\xf0\xe8\xe2\xe5\xf2\r\n"), 0o644) // "Привет" in CP1251
	h := &fakeHost{panel: PanelInfo{Dir: data, Local: true}, prompt: "lf"}
	m := examplesManager(t, h)
	run := func(id string) {
		t.Helper()
		c := m.Command(id)
		if c == nil {
			t.Fatal("no command", id)
		}
		if err := m.Run(c); err != nil {
			t.Fatal(id, err)
		}
	}
	run("dev-tools/todo")
	if len(h.texts) != 1 {
		t.Fatal(h.texts)
	}
	wantAll(t, "todo", h.texts[0], "2 in 3 files: TODO 1, FIXME 1", filepath.Join("src", "main.go")+":2: TODO handle errors", ":3: FIXME bob) leak")
	if strings.Contains(h.texts[0], "not mine") {
		t.Error("node_modules searched")
	}

	h.panel.Cursor, h.panel.Selected = crlf, []string{crlf, cp1251}
	run("dev-tools/line-endings")
	if b, _ := os.ReadFile(crlf); string(b) != "one\ntwo\n" {
		t.Errorf("%q", b)
	}
	if b, _ := os.ReadFile(cp1251); string(b) != "\xcf\xf0\xe8\xe2\xe5\xf2\r\n" {
		t.Errorf("a CP1251 file changed: %q", b)
	}
	if len(h.messages) != 1 || !strings.Contains(h.messages[0], "b.txt (not UTF-8)") {
		t.Errorf("%q", h.messages)
	}
}

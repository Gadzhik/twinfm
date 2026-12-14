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

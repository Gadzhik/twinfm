package ui

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/test"

	"twinfm/internal/config"
	"twinfm/internal/vfs"
)

// flat writes the tree as "path=kind:value" lines, in order.
func flat(n *tnode) string {
	var sb strings.Builder
	var walk func(n *tnode)
	walk = func(n *tnode) {
		p := n.path
		if p == "" {
			p = "."
		}
		sb.WriteString(p + "=" + string(n.kind))
		if !n.branch() {
			sb.WriteString(":" + n.value)
		}
		sb.WriteString("\n")
		for _, c := range n.children {
			walk(c)
		}
	}
	walk(n)
	return sb.String()
}

func TestParseStructured(t *testing.T) {
	for _, tc := range []struct{ kind, in, want string }{
		{"json", `{"zeta": 1, "alpha": [true, null, "x"], "a b": {"c": 2.50}}`,
			".=o\n.zeta=n:1\n.alpha=a\n.alpha[0]=b:true\n.alpha[1]=z:null\n.alpha[2]=s:x\n.[\"a b\"]=o\n.[\"a b\"].c=n:2.50\n"},
		{"yaml", "name: app\nports:\n  - 80\n  - 443\nbase: &b {debug: false}\ndev: *b\n",
			".=o\n.name=s:app\n.ports=a\n.ports[0]=n:80\n.ports[1]=n:443\n.base=o\n.base.debug=b:false\n.dev=o\n.dev.debug=b:false\n"},
		{"yaml", "a: 1\n---\nb: ~\n",
			".=a\n.[0]=o\n.[0].a=n:1\n.[1]=o\n.[1].b=z:null\n"},
		{"toml", "title = \"x\"\nzz = 1\n[server]\nport = 8080\nhost = \"h\"\n[[peer]]\nname = \"p1\"\n[[peer]]\nname = \"p2\"\n",
			".=o\n.title=s:x\n.zz=n:1\n.server=o\n.server.port=n:8080\n.server.host=s:h\n.peer=a\n.peer[0]=o\n.peer[0].name=s:p1\n.peer[1]=o\n.peer[1].name=s:p2\n"},
	} {
		root, err := parseStructured(tc.kind, []byte(tc.in))
		if err != nil {
			t.Fatalf("%s: %v", tc.kind, err)
		}
		if got := flat(root); got != tc.want {
			t.Errorf("%s:\n%s\nwant\n%s", tc.kind, got, tc.want)
		}
	}
	for kind, bad := range map[string]string{"json": `{"a": }`, "yaml": "a: [1, 2", "toml": "a = "} {
		if _, err := parseStructured(kind, []byte(bad)); err == nil {
			t.Errorf("%s: %q accepted", kind, bad)
		}
	}
	if _, err := parseStructured("json", []byte(`{} {}`)); err == nil {
		t.Error("two JSON values accepted")
	}
	if structuredKind("Cargo.toml") != "toml" || structuredKind("x.YML") != "yaml" || structuredKind("a.txt") != "" {
		t.Error("structuredKind")
	}
}

func TestViewerTree(t *testing.T) {
	fa := test.NewTempApp(t)
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, "pkg.json"), []byte(`{"name": "x", "scripts": {"build": "go build", "test": "go test"}, "tags": ["a"]}`), 0o644)
	os.WriteFile(filepath.Join(dir, "bad.json"), []byte(`{"name": `), 0o644)
	local := vfs.NewLocal()
	cfg := config.LoadFrom(filepath.Join(t.TempDir(), "c.json"))
	cfg.Left = config.PanelState{Tabs: []config.TabState{{Path: vfs.FromOS(dir)}}}
	cfg.Right = cfg.Left
	var a *App
	uiDoWait(func() { a = newApp(fa, cfg) })
	open := func(name string) *viewer {
		p := local.Join(vfs.FromOS(dir), name)
		e, _ := local.Stat(p)
		data, trunc, _ := readHead(local, p, e)
		var v *viewer
		uiDoWait(func() { v = a.showViewer(local, p, e, data, trunc) })
		return v
	}
	v := open("pkg.json")
	if v.mode != "tree" {
		t.Fatalf("JSON opens in %q mode", v.mode)
	}
	key := func(k fyne.KeyName) { uiDoWait(func() { v.tree.TypedKey(&fyne.KeyEvent{Name: k}) }) }
	cur := func() (p string) { uiDoWait(func() { p = v.tree.byID[v.tree.cur].path }); return }
	key(fyne.KeyDown) // name
	key(fyne.KeyDown) // scripts (open: small)
	key(fyne.KeyDown) // scripts.build
	if cur() != ".scripts.build" {
		t.Fatalf("cursor at %q", cur())
	}
	uiDoWait(func() { v.tree.TypedShortcut(&fyne.ShortcutCopy{}) })
	if !strings.HasSuffix(v.status.Text, ".scripts.build") { // the test window's clipboard keeps nothing
		t.Errorf("copy: %q", v.status.Text)
	}
	key(fyne.KeyLeft) // to the parent
	key(fyne.KeyLeft) // closes it
	key(fyne.KeyDown)
	if cur() != ".tags" {
		t.Errorf("after closing scripts: %q", cur())
	}
	uiDoWait(func() { v.tree.TypedRune('t') })
	if v.mode != "text" {
		t.Fatalf("T: %q", v.mode)
	}
	uiDoWait(func() { v.typedRune('r') })
	if v.mode != "tree" {
		t.Fatalf("R: %q", v.mode)
	}
	key(fyne.KeyEscape)
	if !v.w.closed {
		t.Error("Esc did not close")
	}
	v = open("bad.json")
	if v.mode != "text" || !strings.Contains(v.status.Text, "JSON") {
		t.Errorf("broken JSON: mode %q, status %q", v.mode, v.status.Text)
	}
	uiDoWait(func() { v.w.Close() })
}

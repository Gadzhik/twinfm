package ui

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"fyne.io/fyne/v2"

	"twinfm/internal/vfs"
)

// The secrets window lists what is found, tests hidden by default, and
// shows the file in the panel.
func TestSecretsView(t *testing.T) {
	dir := t.TempDir()
	// put together at run time: no token's shape whole in this file
	token := strings.Join([]string{"gh", "p_", "aB3dE5fG7hJ9kL1mN3pQ5rS7tU9vW1xY3zA5"}, "")
	os.MkdirAll(filepath.Join(dir, "conf"), 0o755)
	os.MkdirAll(filepath.Join(dir, "testdata"), 0o755)
	os.WriteFile(filepath.Join(dir, "conf", "app.env"), []byte("PORT=8080\nGITHUB_TOKEN="+token+"\n"), 0o600)
	os.WriteFile(filepath.Join(dir, "testdata", "fake.env"), []byte("TOKEN="+token+"\n"), 0o600)
	a := duApp(t, dir)
	uiDoWait(func() { a.runAction("secrets") })
	var v *secretsView
	waitFor(t, func() bool {
		ok := false
		uiDoWait(func() {
			if d := a.panels[1].doc; d != nil {
				v, _ = d.owner.(*secretsView)
				ok = v != nil && !v.busy
			}
		})
		return ok
	})
	uiDoWait(func() {
		if len(v.all) != 2 || len(v.shown) != 1 || v.hidden != 1 {
			t.Fatalf("all %+v shown %+v", v.all, v.shown)
		}
		f := v.shown[0]
		if f.Path != "conf/app.env" || f.Line != 2 || f.Rule != "GitHub token" || strings.Contains(f.Shown, token) {
			t.Errorf("%+v", f)
		}
		if !strings.Contains(v.summary.Text, "Found: 1 (1 by their own format)") || !strings.Contains(v.summary.Text, "1 in tests and examples hidden") {
			t.Errorf("summary %q", v.summary.Text)
		}
		r := newSecretRow()
		r.set(f)
		if !strings.Contains(r.where.Text, "conf/app.env:2") || !strings.Contains(r.what.Text, "GitHub token: ghp_aB3d… (40 characters)") {
			t.Errorf("row %q %q", r.where.Text, r.what.Text)
		}
		v.hideTests.SetChecked(false)
		if len(v.shown) != 2 {
			t.Errorf("with tests: %d", len(v.shown))
		}
		v.sel = 0
		v.reveal()
	})
	uiDoWait(func() {
		p := a.panels[0]
		if !strings.HasSuffix(p.tab().path, "conf") {
			t.Errorf("panel at %s", p.tab().path)
		}
	})
}

// Nothing found: said so, and Esc closes the window (no scan runs).
func TestSecretsViewNone(t *testing.T) {
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, "a.txt"), []byte("nothing here\n"), 0o644)
	a := duApp(t, dir)
	uiDoWait(func() { a.runAction("secrets") })
	var v *secretsView
	waitFor(t, func() bool {
		ok := false
		uiDoWait(func() {
			if d := a.panels[1].doc; d != nil {
				v, _ = d.owner.(*secretsView)
				ok = v != nil && !v.busy
			}
		})
		return ok
	})
	uiDoWait(func() {
		if len(v.shown) != 0 || !strings.Contains(v.summary.Text, "Found: 0") {
			t.Errorf("%q", v.summary.Text)
		}
		v.key(&fyne.KeyEvent{Name: fyne.KeyEscape})
		if a.panels[1].doc != nil {
			t.Error("Esc did not close it")
		}
	})
}

// The history's paths, from the work tree's root, made relative to the
// folder scanned; others left out.
func TestSecretsUnderRoot(t *testing.T) {
	repo := t.TempDir()
	v := &secretsView{fs: vfs.NewLocal(), repo: repo, root: vfs.FromOS(filepath.Join(repo, "sub", "dir"))}
	for p, want := range map[string]string{"sub/dir/a.env": "a.env", "sub/dir/x/b.env": "x/b.env", "sub/other.env": "", "sub/dirty/c.env": ""} {
		got, ok := v.underRoot(p)
		if got != want || ok != (want != "") {
			t.Errorf("%s: %q %v", p, got, ok)
		}
	}
	v.root = vfs.FromOS(repo)
	if got, ok := v.underRoot("a/b.env"); !ok || got != "a/b.env" {
		t.Errorf("at the root: %q", got)
	}
}

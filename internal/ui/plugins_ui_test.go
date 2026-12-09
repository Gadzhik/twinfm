package ui

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/test"

	"twinfm/internal/config"
	"twinfm/internal/vfs"
)

func TestPluginsInUI(t *testing.T) {
	fa := test.NewTempApp(t)
	left, right := t.TempDir(), t.TempDir()
	os.WriteFile(filepath.Join(left, "a.txt"), []byte("A"), 0o644)
	os.WriteFile(filepath.Join(left, "data.xyz"), []byte("hello"), 0o644)
	cfg := config.LoadFrom(filepath.Join(t.TempDir(), "c.json"))
	cfg.Left = config.PanelState{Tabs: []config.TabState{{Path: vfs.FromOS(left)}}}
	cfg.Right = config.PanelState{Tabs: []config.TabState{{Path: vfs.FromOS(right)}}}
	os.MkdirAll(cfg.PluginDir(), 0o755)
	os.WriteFile(filepath.Join(cfg.PluginDir(), "t.js"), []byte(`
		twinfm.plugin({name: "Test plugin", version: "0.1"});
		twinfm.command({id: "mk", title: "Make list", keys: "Ctrl+Alt+K", run: function(ctx) {
			var names = ctx.panel.files.map(function(f){ return f.name; }).join(",");
			twinfm.fs.writeText(twinfm.path.join(ctx.panel.dir, "list.out"), names);
			twinfm.refresh();
			twinfm.select(["list.out"]);
			twinfm.showMarkdown("Result", "# Done\n" + names);
		}});
		twinfm.command({id: "boom", title: "Boom", keys: "F5", run: function() { throw new Error("kaboom"); }});
		twinfm.previewer({extensions: ["xyz"], preview: function(f) { return {markdown: "**" + twinfm.fs.readText(f.path) + "**", title: "XYZ"}; }});
	`), 0o644)
	os.WriteFile(filepath.Join(cfg.PluginDir(), "bad.js"), []byte(`syntax error here(`), 0o644)

	var a *App
	uiDoWait(func() { a = newApp(fa, cfg); a.win.Resize(fyne.NewSize(1200, 700)); a.win.Show(); a.panels[0].focus() })
	l, r := a.panels[0], a.panels[1]
	waitLoaded(t, l)
	waitLoaded(t, r)

	// keys: the plugin's own key is bound, a taken one (F5 = copy) is not
	uiDoWait(func() {
		if a.bindings["Ctrl+Alt+K"] != "plugin:t/mk" || a.bindings["F5"] != "copy" {
			t.Errorf("bindings: %q %q", a.bindings["Ctrl+Alt+K"], a.bindings["F5"])
		}
		found := false
		for _, m := range a.win.MainMenu().Items {
			if m.Label == "Plugins" {
				for _, it := range m.Items {
					if strings.HasPrefix(it.Label, "Make list") {
						found = true
					}
				}
			}
		}
		if !found {
			t.Error("command not in the Plugins menu")
		}
	})

	// run: writes a file, refreshes, selects it, shows Markdown in the other panel
	uiDoWait(func() { a.runAction("plugin:t/mk") })
	waitFor(t, func() bool {
		ok := false
		uiDoWait(func() { ok = l.tab().sel["list.out"] && r.doc != nil })
		return ok
	})
	b, _ := os.ReadFile(filepath.Join(left, "list.out"))
	if string(b) != "a.txt,data.xyz" {
		t.Fatalf("list.out = %q", b)
	}
	uiDoWait(func() {
		if r.doc.title != "Result" {
			t.Errorf("doc %q", r.doc.title)
		}
		r.doc.Close()
	})

	// errors from a command land in a message box, not a crash
	uiDoWait(func() { a.runPlugin(a.pluginCommand("plugin:t/boom")) })
	waitFor(t, func() bool {
		n := 0
		uiDoWait(func() { n = len(a.win.Canvas().Overlays().List()) })
		return n > 0
	})
	uiDoWait(func() {
		a.win.Canvas().Overlays().Top().Hide()
		a.win.Canvas().Overlays().Remove(a.win.Canvas().Overlays().Top())
	})

	// F3 on a file a plugin previews opens on the plugin's view
	e, _ := a.local.Stat(vfs.FromOS(filepath.Join(left, "data.xyz")))
	uiDoWait(func() { a.openViewer(a.local, vfs.FromOS(filepath.Join(left, "data.xyz")), e) })
	waitFor(t, func() bool {
		ok := false
		uiDoWait(func() {
			if r.doc != nil {
				if v, isV := r.doc.owner.(*viewer); isV && v.mode == "plugin" {
					ok = strings.Contains(v.title.Text, "XYZ")
				}
			}
		})
		return ok
	})
	uiDoWait(func() { r.doc.Close() })

	// the manager lists both plugins; disabling one removes its commands
	uiDoWait(func() { a.showPlugins() })
	uiDoWait(func() {
		if a.pluginsView == nil || len(a.pluginsView.box.Objects) != 2 {
			t.Fatalf("manager: %v", a.pluginsView)
		}
		for _, p := range a.plugins.Plugins {
			if p.Key() == "bad" && p.Err == nil {
				t.Error("syntax error not reported")
			}
		}
		a.cfg.PluginsOff = []string{"t"}
		a.reloadPlugins()
		if _, ok := a.bindings["Ctrl+Alt+K"]; ok {
			t.Error("disabled plugin still bound")
		}
		a.pluginsView.frame.Close()
	})
	time.Sleep(50 * time.Millisecond)
}

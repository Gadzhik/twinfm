package ui

import (
	"bytes"
	"image"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/test"

	"twinfm/internal/config"
	"twinfm/internal/platform"
	"twinfm/internal/vfs"
)

func waitLoaded(t *testing.T, p *Panel) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		done := false
		fyne.DoAndWait(func() { done = !p.tab().loading && p.tab().all != nil })
		if done {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("panel did not load")
}

func key(a *App, k fyne.KeyName) {
	fyne.DoAndWait(func() {
		f := a.win.Canvas().Focused()
		if f == nil {
			panic("nothing focused")
		}
		f.TypedKey(&fyne.KeyEvent{Name: k})
	})
}

func TestKeyboardNavigation(t *testing.T) {
	fa := test.NewTempApp(t)
	dir := t.TempDir()
	for _, d := range []string{"alpha", "beta"} {
		os.MkdirAll(filepath.Join(dir, d), 0o755)
	}
	os.WriteFile(filepath.Join(dir, "alpha", "inner.txt"), []byte("x"), 0o644)
	os.WriteFile(filepath.Join(dir, "file.txt"), []byte("hello"), 0o644)
	cfg := config.LoadFrom(filepath.Join(t.TempDir(), "c.json"))
	root := vfs.FromOS(dir)
	cfg.Left = config.PanelState{Tabs: []config.TabState{{Path: root}}}
	cfg.Right = config.PanelState{Tabs: []config.TabState{{Path: root}}}

	var a *App
	fyne.DoAndWait(func() {
		a = newApp(fa, cfg)
		a.win.Show()
		a.panels[0].focus()
	})
	l, r := a.panels[0], a.panels[1]
	waitLoaded(t, l)
	waitLoaded(t, r)

	if a.win.Canvas().Focused() != l.list {
		t.Fatalf("left list is not focused: %T", a.win.Canvas().Focused())
	}
	// items: .., alpha, beta, file.txt
	if n := len(l.tab().items); n != 4 {
		t.Fatalf("items = %d", n)
	}
	key(a, fyne.KeyDown) // -> alpha
	key(a, fyne.KeyReturn)
	waitLoaded(t, l)
	if l.tab().path != root+"/alpha" {
		t.Fatalf("enter dir: path=%s", l.tab().path)
	}
	key(a, fyne.KeyBackspace)
	waitLoaded(t, l)
	if l.tab().path != root {
		t.Fatalf("backspace: path=%s", l.tab().path)
	}
	if e, _ := l.tab().current(); e.Name != "alpha" {
		t.Fatalf("cursor should return to alpha, got %s", e.Name)
	}
	// Insert selects and moves down
	key(a, fyne.KeyInsert)
	if !l.tab().sel["alpha"] {
		t.Fatal("insert did not select")
	}
	if e, _ := l.tab().current(); e.Name != "beta" {
		t.Fatalf("insert did not move: %s", e.Name)
	}
	// Tab switches panel
	key(a, fyne.KeyTab)
	if a.activePanel() != r || a.win.Canvas().Focused() != r.list {
		t.Fatal("tab did not switch to right panel")
	}
	key(a, fyne.KeyTab)
	if a.activePanel() != l {
		t.Fatal("tab did not switch back")
	}
	// quick filter
	fyne.DoAndWait(func() { l.list.TypedRune('f'); l.list.TypedRune('i') })
	if n := len(l.tab().items); n != 2 { // .. + file.txt
		t.Fatalf("filter items = %d", n)
	}
	key(a, fyne.KeyEscape)
	if n := len(l.tab().items); n != 4 {
		t.Fatalf("filter not cleared: %d", n)
	}
	// history back/forward
	fyne.DoAndWait(func() { l.navigate(a.local, root+"/beta", nil, "") })
	waitLoaded(t, l)
	fyne.DoAndWait(func() { l.back() })
	waitLoaded(t, l)
	if l.tab().path != root {
		t.Fatalf("back: %s", l.tab().path)
	}
	// tabs
	fyne.DoAndWait(func() { a.newTab() })
	waitLoaded(t, l)
	if len(l.tabs) != 2 || l.active != 1 {
		t.Fatalf("new tab: %d active %d", len(l.tabs), l.active)
	}
	fyne.DoAndWait(func() { l.closeTab(1) })
	if len(l.tabs) != 1 {
		t.Fatal("close tab")
	}

	// Ctrl+G thumbnails: a real PNG gets a generated thumbnail, arrows move in the grid
	{
		img := image.NewNRGBA(image.Rect(0, 0, 400, 200))
		var buf bytes.Buffer
		png.Encode(&buf, img)
		os.WriteFile(filepath.Join(dir, "pic.png"), buf.Bytes(), 0o644)
		fyne.DoAndWait(func() { l.reload() })
		waitLoaded(t, l)
		fyne.DoAndWait(func() { a.win.Resize(fyne.NewSize(1400, 800)); l.focus(); a.toggleThumbs() })
		if !l.tab().thumbs || l.list.grid.Hidden || !l.list.listBox.Hidden {
			t.Fatal("thumbnail mode not active")
		}
		var e vfs.Entry
		var full string
		fyne.DoAndWait(func() {
			for _, it := range l.tab().items {
				if it.Name == "pic.png" {
					e, full = it, l.tab().fs.Join(l.tab().path, it.Name)
				}
			}
		})
		deadline := time.Now().Add(3 * time.Second)
		for {
			got, ok := thumbs.get(l.tab().fs, full, e, func() {})
			if ok && got != nil {
				if got.Bounds().Dx() != thumbPx || got.Bounds().Dy() != thumbPx/2 {
					t.Fatalf("thumb size %v", got.Bounds())
				}
				break
			}
			if time.Now().After(deadline) {
				t.Fatal("thumbnail not generated")
			}
			time.Sleep(20 * time.Millisecond)
		}
		fyne.DoAndWait(func() { l.setCursor(0) })
		key(a, fyne.KeyRight)
		if l.tab().cursor != 1 {
			t.Fatalf("right in grid: cursor %d", l.tab().cursor)
		}
		key(a, fyne.KeyLeft)
		if l.tab().cursor != 0 || l.tab().path != root {
			t.Fatal("left in grid should move, not go up")
		}
		fyne.DoAndWait(func() { a.toggleThumbs() })
		if l.tab().thumbs || l.list.listBox.Hidden {
			t.Fatal("back to list failed")
		}
	}

	// Ctrl+Q quick view: right panel previews the left cursor item
	fyne.DoAndWait(func() {
		l.focus()
		for i, it := range l.tab().items {
			if it.Name == "file.txt" {
				l.setCursor(i)
			}
		}
	})
	fyne.DoAndWait(func() { a.toggleQuickView() })
	if a.qvTarget != r || r.normal.Visible() || !r.qv.box.Visible() {
		t.Fatal("quick view not shown in right panel")
	}
	deadline := time.Now().Add(2 * time.Second)
	for {
		var txt string
		fyne.DoAndWait(func() {
			if len(r.qv.body.Objects) == 1 {
				if cv, ok := r.qv.body.Objects[0].(*codeView); ok {
					for _, l := range cv.lines {
						txt += string(l.text) + "\n"
					}
				}
			}
		})
		if strings.Contains(txt, "hello") {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("quick view did not show file content, got %q", txt)
		}
		time.Sleep(20 * time.Millisecond)
	}
	// folder preview: a picture two levels down shows up as a thumbnail grid
	{
		os.MkdirAll(filepath.Join(dir, "alpha", "shots"), 0o755)
		var buf bytes.Buffer
		png.Encode(&buf, image.NewNRGBA(image.Rect(0, 0, 50, 50)))
		os.WriteFile(filepath.Join(dir, "alpha", "shots", "s.png"), buf.Bytes(), 0o644)
		fyne.DoAndWait(func() {
			for i, it := range l.tab().items {
				if it.Name == "alpha" {
					l.setCursor(i)
				}
			}
		})
		deadline := time.Now().Add(3 * time.Second)
		for {
			found := false
			fyne.DoAndWait(func() {
				if len(r.qv.body.Objects) == 1 {
					if b, ok := r.qv.body.Objects[0].(*fyne.Container); ok {
						for _, o := range b.Objects {
							if sc, ok := o.(*container.Scroll); ok {
								if g, ok := sc.Content.(*fyne.Container); ok && len(g.Objects) == 1 {
									found = true
								}
							}
						}
					}
				}
			})
			if found {
				break
			}
			if time.Now().After(deadline) {
				t.Fatal("folder preview did not show the picture thumbnail")
			}
			time.Sleep(20 * time.Millisecond)
		}
	}
	fyne.DoAndWait(func() { a.toggleQuickView() })
	if a.qvTarget != nil || !r.normal.Visible() {
		t.Fatal("quick view not closed")
	}

	// sync window opens and compares without crashing (both panels on the same dir)
	fyne.DoAndWait(func() { a.showSync() })
	time.Sleep(200 * time.Millisecond)
	fyne.DoAndWait(func() {
		for _, w := range fa.Driver().AllWindows() {
			if w.Title() == "Synchronize directories" {
				w.Close()
			}
		}
	})

	// F9 toggles the embedded terminal under the panels
	key(a, fyne.KeyF9)
	if !a.term.shown || a.center.Objects[0] != a.vsplit || a.win.Canvas().Focused() != a.term.current().term {
		t.Fatal("F9 did not show and focus the terminal")
	}
	fyne.DoAndWait(func() { a.term.toggle() }) // F9 pressed inside the terminal
	if a.term.shown || a.center.Objects[0] != a.split || a.win.Canvas().Focused() != l.list {
		t.Fatal("second F9 did not hide the terminal")
	}
	// mouse: the F9 button toggles by visibility, even though clicking moved focus away
	fyne.DoAndWait(func() { a.term.toggleVisible() })
	if !a.term.shown {
		t.Fatal("F9 button did not show the terminal")
	}
	fyne.DoAndWait(func() { l.focus(); a.term.toggleVisible() })
	if a.term.shown {
		t.Fatal("second F9 button click did not hide the terminal")
	}
	// tabs: a second shell opens in its own tab; closing a tab keeps the pane
	fyne.DoAndWait(func() { a.term.newSession(platform.Shells()[0].Name) })
	if len(a.term.sessions) != 2 || len(a.term.tabs.Items) != 2 || a.term.current() != a.term.sessions[1] {
		t.Fatalf("new terminal tab: %d sessions, %d tabs", len(a.term.sessions), len(a.term.tabs.Items))
	}
	fyne.DoAndWait(func() {
		s := a.term.sessions[1]
		a.term.tabs.Remove(s.item)
		a.term.removeSession(s, false)
	})
	if len(a.term.sessions) != 1 || !a.term.shown {
		t.Fatal("closing one tab should keep the other")
	}
	fyne.DoAndWait(func() { a.term.close() })
}

func TestShellCd(t *testing.T) {
	cases := []struct{ path, dir, want string }{
		{"/bin/bash", "/a b/it's", ` cd -- '/a b/it'\''s'`},
		{"/usr/bin/fish", "/x/it's", ` cd -- '/x/it\'s'`},
		{`C:\Windows\System32\cmd.exe`, `C:\Users`, `cd /d "C:\Users"`},
		{"pwsh.exe", `C:\It's`, `Set-Location -LiteralPath 'C:\It''s'`},
	}
	for _, c := range cases {
		if got := (platform.Shell{Path: c.path}).CdCommand(c.dir); got != c.want {
			t.Errorf("%s: %q want %q", c.path, got, c.want)
		}
	}
}

func typeRune(a *App, r rune) {
	fyne.DoAndWait(func() { a.win.Canvas().Focused().TypedRune(r) })
}

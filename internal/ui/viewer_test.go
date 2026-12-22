package ui

import (
	"fmt"
	"image"
	"image/png"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
	"twinfm/internal/media"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/driver/desktop"
	"fyne.io/fyne/v2/test"
	"fyne.io/fyne/v2/widget"

	"twinfm/internal/config"
	"twinfm/internal/vfs"
)

func TestHighlight(t *testing.T) {
	test.NewTempApp(t)
	lines, lang := highlight("main.go", "package main\n\nfunc main() {\n\tprintln(\"hi\")\n}\n")
	if lang != "Go" || len(lines) != 5 {
		t.Fatalf("lang %q, %d lines", lang, len(lines))
	}
	if len(lines[0].spans) == 0 {
		t.Fatal("keyword not coloured")
	}
	if string(lines[3].text) != "    println(\"hi\")" {
		t.Fatalf("tab not expanded: %q", string(lines[3].text))
	}
	if _, lang := highlight("notes.txt", "just text"); lang != "" {
		t.Fatalf("plain text got lexer %q", lang)
	}
}

func TestCodeViewFind(t *testing.T) {
	test.NewTempApp(t)
	cv := newCodeView()
	w := test.NewWindow(cv)
	defer w.Close()
	w.Resize(fyne.NewSize(400, 300))
	cv.SetText("a.txt", "Alpha beta\nalpha ALPHA\nnothing\n", false)
	if n := cv.Find("alpha", true); n != 3 {
		t.Fatalf("icase matches %d", n)
	}
	if n := cv.Find("alpha", false); n != 1 {
		t.Fatalf("case-sensitive matches %d", n)
	}
	cv.Find("alpha", true)
	cv.Next(1)
	cv.Next(1)
	if c, tot := cv.MatchInfo(); c != 2 || tot != 3 {
		t.Fatalf("match %d/%d", c, tot)
	}
	cv.Next(-1)
	cv.Next(-1)
	if c, _ := cv.MatchInfo(); c != 3 {
		t.Fatalf("wrap-around backwards gave %d", c)
	}
	// soft wrap splits long lines into visual rows
	long := ""
	for i := 0; i < 300; i++ {
		long += "x"
	}
	cv.SetText("a.txt", long, false)
	if len(cv.rows) < 2 {
		t.Fatalf("no wrap: %d rows", len(cv.rows))
	}
	cv.SetWrap(false)
	if len(cv.rows) != 1 || !cv.hbar.Visible() {
		t.Fatalf("no-wrap: %d rows, hbar %v", len(cv.rows), cv.hbar.Visible())
	}
}

func TestEditEntryFormatting(t *testing.T) {
	test.NewTempApp(t)
	e := newEditEntry()
	w := test.NewWindow(e)
	defer w.Close()
	e.SetText("hello world")
	e.setOffset(5)
	e.wrapSel("**", "**", "bold")
	if e.Text != "hello**bold** world" {
		t.Fatalf("insert: %q", e.Text)
	}
	e.SetText("one\ntwo")
	e.setOffset(5)
	e.linePrefix("- ", nil)
	if e.Text != "one\n- two" {
		t.Fatalf("prefix: %q", e.Text)
	}
	e.linePrefix("- ", nil)
	if e.Text != "one\ntwo" {
		t.Fatalf("toggle off: %q", e.Text)
	}
	e.linePrefix("- [ ] ", []string{"- "})
	if e.Text != "one\n- [ ] two" {
		t.Fatalf("task: %q", e.Text)
	}
	// Ctrl+S reaches the window even while the entry has focus
	saved := false
	e.on(&docFrame{shortcuts: map[string]func(){}}, "Ctrl+S", func() { saved = true })
	w.Canvas().Focus(e)
	e.TypedShortcut(&desktop.CustomShortcut{KeyName: fyne.KeyS, Modifier: fyne.KeyModifierControl})
	if !saved {
		t.Fatal("Ctrl+S swallowed by the entry")
	}
	// Ctrl+End / Ctrl+Home go to the end / start of the document
	e.SetText("first line\nsecond line\nthird")
	e.setOffset(3)
	e.TypedShortcut(&desktop.CustomShortcut{KeyName: fyne.KeyEnd, Modifier: fyne.KeyModifierControl})
	if got, want := e.offset(), len([]rune(e.Text)); got != want {
		t.Fatalf("Ctrl+End: offset %d, want %d", got, want)
	}
	e.TypedShortcut(&desktop.CustomShortcut{KeyName: fyne.KeyHome, Modifier: fyne.KeyModifierControl})
	if got := e.offset(); got != 0 {
		t.Fatalf("Ctrl+Home: offset %d", got)
	}
}

func TestViewerModes(t *testing.T) {
	fa := test.NewTempApp(t)
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, "readme.md"), []byte("# Title\n\nSome **bold** text and [other](other.md).\n"), 0o644)
	os.WriteFile(filepath.Join(dir, "other.md"), []byte("# Other\n"), 0o644)
	for _, n := range []string{"a.png", "b.png", "c.png"} {
		f, _ := os.Create(filepath.Join(dir, n))
		png.Encode(f, image.NewRGBA(image.Rect(0, 0, 4, 3)))
		f.Close()
	}
	local := vfs.NewLocal()
	cfg := config.LoadFrom(filepath.Join(t.TempDir(), "c.json"))
	cfg.Left = config.PanelState{Tabs: []config.TabState{{Path: vfs.FromOS(dir)}}}
	cfg.Right = cfg.Left
	var cfgApp *App
	uiDoWait(func() { cfgApp = newApp(fa, cfg) })
	root := vfs.FromOS(dir)

	open := func(name string) *viewer {
		p := local.Join(root, name)
		e, _ := local.Stat(p)
		data, trunc, err := readHead(local, p, e)
		if err != nil {
			t.Fatal(err)
		}
		var v *viewer
		uiDoWait(func() { v = cfgApp.showViewer(local, p, e, data, trunc) })
		return v
	}

	v := open("readme.md")
	if v.mode != "md" {
		t.Fatalf("markdown opens in %q mode", v.mode)
	}
	uiDoWait(func() { v.typedRune('t') })
	if v.mode != "text" || len(v.cv.lines) != 3 {
		t.Fatalf("source mode: %s, %d lines", v.mode, len(v.cv.lines))
	}
	// relative link opens the other document in the same window
	uiDoWait(func() { v.setMode("md"); v.followLink("other.md") })
	waitFor(t, func() bool { return vfs.Base(v.path) == "other.md" })
	uiDoWait(func() { v.w.Close() })

	v = open("b.png")
	waitFor(t, func() bool { return len(v.images) == 3 })
	if v.imgIdx != 1 {
		t.Fatalf("b.png index %d", v.imgIdx)
	}
	uiDoWait(func() { v.typedKey(&fyne.KeyEvent{Name: fyne.KeyRight}) })
	waitFor(t, func() bool { return vfs.Base(v.path) == "c.png" })
	uiDoWait(func() { v.typedKey(&fyne.KeyEvent{Name: fyne.KeyRight}) })
	waitFor(t, func() bool { return vfs.Base(v.path) == "a.png" }) // wraps around
	uiDoWait(func() { v.w.Close() })
}

func waitFor(t *testing.T, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second) // the whole suite at once is slow
	for time.Now().Before(deadline) {
		ok := false
		uiDoWait(func() { ok = cond() })
		if ok {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("condition not met in time")
}

func TestDocsInPanels(t *testing.T) {
	fa := test.NewTempApp(t)
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, "a.txt"), []byte("hello"), 0o644)
	os.WriteFile(filepath.Join(dir, "b.md"), []byte("# Doc\n\ntext\n"), 0o644)
	cfg := config.LoadFrom(filepath.Join(t.TempDir(), "c.json"))
	cfg.Left = config.PanelState{Tabs: []config.TabState{{Path: vfs.FromOS(dir)}}}
	cfg.Right = cfg.Left
	var a *App
	uiDoWait(func() { a = newApp(fa, cfg); a.win.Show(); a.panels[0].focus() })
	l, r := a.panels[0], a.panels[1]
	waitLoaded(t, l)
	cursorTo := func(name string) {
		uiDoWait(func() {
			for i, it := range l.tab().items {
				if it.Name == name {
					l.setCursor(i)
				}
			}
		})
	}

	// F3: the viewer opens in the other panel and takes the keyboard
	cursorTo("a.txt")
	key(a, fyne.KeyF3)
	waitFor(t, func() bool {
		var ok bool
		uiDoWait(func() { ok = r.doc != nil && a.win.Canvas().Focused() == r.doc })
		return ok
	})
	if r.normal.Visible() || a.win.Canvas().Focused() != r.doc {
		t.Fatal("viewer not shown in the right panel with focus")
	}
	if a.win.Canvas().Focused() == nil {
		t.Fatal("nothing focused")
	}
	key(a, fyne.KeyTab) // back to the list, viewer stays
	if a.win.Canvas().Focused() != l.list || r.doc == nil {
		t.Fatal("Tab did not switch to the file list")
	}
	key(a, fyne.KeyTab)
	key(a, fyne.KeyF11) // maximize over both panels: reading mode
	if a.center.Objects[0] != r.doc || a.reading == nil {
		t.Fatal("F11 did not maximize into reading mode")
	}
	readingMode(t, a, r.doc)
	key(a, fyne.KeyEscape) // out of reading
	if a.reading != nil || r.doc == nil || len(a.mainBox.Objects) != 3 || a.win.MainMenu() == nil {
		t.Fatal("Esc did not leave reading mode, the viewer open")
	}
	key(a, fyne.KeyEscape)
	if r.doc != nil || !r.normal.Visible() || a.center.Objects[0] != a.split || a.win.Canvas().Focused() != l.list {
		t.Fatal("Esc did not close the viewer and return to the list")
	}

	// F4 on Markdown: editor here, live preview in the other panel
	cursorTo("b.md")
	key(a, fyne.KeyF4)
	waitFor(t, func() bool { return l.doc != nil && r.doc != nil })
	ed, ok := a.win.Canvas().Focused().(*editEntry)
	if !ok {
		t.Fatal("editor not focused")
	}
	uiDoWait(func() { ed.SetText("# Changed\n") })
	// Ctrl+1: edit only, the right panel returns to the list
	uiDoWait(func() {
		ed.TypedShortcut(&desktop.CustomShortcut{KeyName: fyne.Key1, Modifier: fyne.KeyModifierControl})
	})
	if r.doc != nil || !r.normal.Visible() {
		t.Fatal("edit mode kept the preview")
	}
	// Esc with unsaved changes asks; Enter on the dialog discards
	key(a, fyne.KeyEscape)
	if _, ok := a.win.Canvas().Focused().(*keyCatcher); !ok {
		t.Fatal("no unsaved-changes question")
	}
	key(a, fyne.KeyReturn)
	if l.doc != nil || a.win.Canvas().Focused() != l.list {
		t.Fatal("editor not closed")
	}
	if b, _ := os.ReadFile(filepath.Join(dir, "b.md")); string(b) != "# Doc\n\ntext\n" {
		t.Fatalf("file changed: %q", b)
	}
}

func TestEditorArgv(t *testing.T) {
	sh, _ := exec.LookPath("sh")
	if sh == "" {
		t.Skip("no sh")
	}
	prog, args, err := editorArgv("sh -c 'x y'", "/tmp/a b.txt")
	if err != nil || prog != sh || len(args) != 3 || args[1] != "x y" || args[2] != "/tmp/a b.txt" {
		t.Fatalf("%v %q %v", prog, args, err)
	}
	_, args, _ = editorArgv("sh --file=%f -x", "/f")
	if args[0] != "--file=/f" || len(args) != 2 {
		t.Fatalf("%q", args)
	}
	if _, _, err := editorArgv("no-such-editor-xyz", "f"); err == nil {
		t.Fatal("missing editor accepted")
	}
	if !isGUIEditor("code --wait") || isGUIEditor("nvim") || isGUIEditor("emacs -nw") {
		t.Fatal("gui guess")
	}
}

func TestPanelTerminalEditor(t *testing.T) {
	if _, err := exec.LookPath("sh"); err != nil || runtime.GOOS == "windows" {
		t.Skip("needs sh")
	}
	fa := test.NewTempApp(t)
	dir := t.TempDir()
	file := filepath.Join(dir, "x.txt")
	os.WriteFile(file, []byte("old"), 0o644)
	cfg := config.LoadFrom(filepath.Join(t.TempDir(), "c.json"))
	cfg.Left = config.PanelState{Tabs: []config.TabState{{Path: vfs.FromOS(dir)}}}
	cfg.Right = cfg.Left
	// a fake "editor": writes the file and exits
	cfg.Editor = "sh -c 'echo new > \"$0\"'"
	cfg.EditorMode = "panel"
	var a *App
	uiDoWait(func() { a = newApp(fa, cfg); a.win.Show(); a.panels[0].focus() })
	l := a.panels[0]
	waitLoaded(t, l)
	uiDoWait(func() {
		for i, it := range l.tab().items {
			if it.Name == "x.txt" {
				l.setCursor(i)
			}
		}
	})
	key(a, fyne.KeyF4)
	waitFor(t, func() bool {
		b, _ := os.ReadFile(file)
		return string(b) == "new\n"
	})
	waitFor(t, func() bool { return l.doc == nil }) // the frame closes when the editor exits
}

func TestMediaPreview(t *testing.T) {
	fa := test.NewTempApp(t)
	dir := t.TempDir()
	if err := media.WriteTestPDF(filepath.Join(dir, "doc.pdf"), []string{"First page", "Needle on two", "Three"}); err != nil {
		t.Fatal(err)
	}
	os.WriteFile(filepath.Join(dir, "z.txt"), []byte("text"), 0o644)
	cfg := config.LoadFrom(filepath.Join(t.TempDir(), "c.json"))
	cfg.Left = config.PanelState{Tabs: []config.TabState{{Path: vfs.FromOS(dir)}}}
	cfg.Right = cfg.Left
	var a *App
	uiDoWait(func() { a = newApp(fa, cfg); a.win.Resize(fyne.NewSize(1200, 800)); a.win.Show(); a.panels[0].focus() })
	l, r := a.panels[0], a.panels[1]
	waitLoaded(t, l)
	cursorTo := func(name string) {
		uiDoWait(func() {
			for i, it := range l.tab().items {
				if it.Name == name {
					l.setCursor(i)
				}
			}
		})
	}

	// quick view shows the PDF pages; moving on closes the document
	cursorTo("doc.pdf")
	uiDoWait(a.toggleQuickView)
	waitFor(t, func() bool { return r.qv.media != nil && r.qv.media.pv != nil })
	m := r.qv.media
	if m.pv.pages != 3 || !strings.Contains(r.qv.info.Text, "3 pages") {
		t.Fatalf("pages %d, info %q", m.pv.pages, r.qv.info.Text)
	}
	cursorTo("z.txt")
	waitFor(t, func() bool { return r.qv.media == nil })
	if m.pdf.Pages() != 0 {
		t.Fatal("PDF left open")
	}
	uiDoWait(a.closeQuickView)

	// F3: pages, keys turn them, T shows searchable text
	cursorTo("doc.pdf")
	key(a, fyne.KeyF3)
	waitFor(t, func() bool {
		var ok bool
		uiDoWait(func() { ok = r.doc != nil && a.win.Canvas().Focused() == r.doc })
		return ok
	})
	v := r.doc.owner.(*viewer)
	if v.mode != "media" || v.med.pv == nil {
		t.Fatalf("mode %q", v.mode)
	}
	key(a, fyne.KeyPageDown)
	if v.med.pv.page != 1 {
		t.Fatalf("PgDn did not turn the page: focused %T same=%v, pages %d mode %s page %d", a.win.Canvas().Focused(), a.win.Canvas().Focused() == r.doc, v.med.pv.pages, v.mode, v.med.pv.page)
	}
	key(a, fyne.KeyEnd)
	if v.med.pv.page != 2 {
		t.Fatal("End")
	}
	typeRune(a, 't')
	if v.mode != "text" || !strings.Contains(v.medText, "Needle on two") {
		t.Fatalf("text mode %q: %q", v.mode, v.medText)
	}
	typeRune(a, 'p')
	if v.mode != "media" {
		t.Fatal("P did not return to pages")
	}
	pdf := v.med
	key(a, fyne.KeyEscape)
	if r.doc != nil || pdf.pdf.Pages() != 0 {
		t.Fatal("viewer not closed or PDF left open")
	}
}

// A match far down must end up inside the visible part of the list
// (rows are lineH plus the list's padding apart).
func TestCodeViewFindScrollsToMatch(t *testing.T) {
	test.NewTempApp(t)
	cv := newCodeView()
	w := test.NewWindow(cv)
	defer w.Close()
	w.Resize(fyne.NewSize(600, 400))
	var b strings.Builder
	for i := 1; i <= 300; i++ {
		fmt.Fprintf(&b, "line %d: the quick brown fox\n", i)
	}
	cv.SetText("a.txt", b.String(), false)
	for _, line := range []int{250, 40, 299} {
		if n := cv.Find(fmt.Sprintf("line %d:", line), true); n != 1 {
			t.Fatalf("matches %d", n)
		}
		cv.Next(1)
		y := float32(cv.rowFor(line-1, 0)) * cv.pitch()
		top, h := cv.list.GetScrollOffset(), cv.list.Size().Height
		if y < top || y+cv.lineH > top+h {
			t.Fatalf("line %d at y=%v, view %v..%v", line, y, top, top+h)
		}
	}
}

// After a click on a button nothing has the keyboard (Fyne buttons drop the
// focus); keys must still reach the viewer shown in the active panel.
func TestDocKeysAfterFocusLost(t *testing.T) {
	fa := test.NewTempApp(t)
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, "a.txt"), []byte("hello\nhello\n"), 0o644)
	cfg := config.LoadFrom(filepath.Join(t.TempDir(), "c.json"))
	cfg.Left = config.PanelState{Tabs: []config.TabState{{Path: vfs.FromOS(dir)}}}
	cfg.Right = cfg.Left
	var a *App
	uiDoWait(func() { a = newApp(fa, cfg); a.win.Show(); a.panels[0].focus() })
	l, r := a.panels[0], a.panels[1]
	waitLoaded(t, l)
	uiDoWait(func() {
		for i, it := range l.tab().items {
			if it.Name == "a.txt" {
				l.setCursor(i)
			}
		}
	})
	key(a, fyne.KeyF3)
	waitFor(t, func() bool {
		var ok bool
		uiDoWait(func() { ok = r.doc != nil && a.win.Canvas().Focused() == r.doc })
		return ok
	})
	// a click on the current mode clears the radio group: the mode is
	// selected again and the viewer gets the keyboard back
	var sel, want string
	var focused bool
	uiDoWait(func() {
		v := r.doc.owner.(*viewer)
		a.win.Canvas().Focus(nil)
		v.modeSel.Selected = ""
		v.modeSel.OnChanged("")
		sel, want = v.modeSel.Selected, v.labelFor(v.mode)
		focused = a.win.Canvas().Focused() == r.doc
	})
	if sel == "" || sel != want || !focused {
		t.Fatalf("mode radio: selected %q (want %q), viewer focused %v", sel, want, focused)
	}
	// what a button click does, then Escape at window level
	uiDoWait(func() {
		a.win.Canvas().Focus(nil)
		a.win.Canvas().OnTypedKey()(&fyne.KeyEvent{Name: fyne.KeyEscape})
	})
	var open bool
	uiDoWait(func() { open = r.doc != nil })
	if open {
		t.Fatal("Escape did not reach the viewer after it lost the focus")
	}
	if a.win.Canvas().Focused() != l.list {
		t.Fatal("focus did not go back to the file list")
	}
}

// readingMode: the window's bars and the viewer's header are hidden, and
// float back while the mouse is at the top or the bottom edge; Ctrl+= and
// Ctrl+- change the text's size, which is kept.
func readingMode(t *testing.T, a *App, f *docFrame) {
	t.Helper()
	v := f.owner.(*viewer)
	if len(a.mainBox.Objects) != 1 || a.win.MainMenu() != nil || v.header.Visible() && v.reading.top.Visible() {
		t.Fatal("the bars are still there in reading mode")
	}
	c := a.win.Canvas()
	sz := c.Size()
	if v.reading.box.Size() != sz {
		t.Fatalf("the reading layer is %v, the window %v: its edges are not the window's", v.reading.box.Size(), sz)
	}
	move := func(x, y float32) { uiDoWait(func() { test.MoveMouse(c, fyne.NewPos(x, y)) }) }
	move(sz.Width/2, sz.Height/2)
	if v.reading.top.Visible() || v.reading.bottom.Visible() {
		t.Fatal("a bar is out with the mouse on the text")
	}
	move(sz.Width/2, 1)
	if !v.reading.top.Visible() || v.reading.bottom.Visible() {
		t.Fatal("the top bar did not come at the top edge")
	}
	move(sz.Width/2+5, 20) // on the bar: it stays
	if !v.reading.top.Visible() {
		t.Fatal("the top bar went while the mouse was on it")
	}
	move(sz.Width/2, sz.Height/2)
	if v.reading.top.Visible() {
		t.Fatal("the top bar stayed after the mouse left it")
	}
	move(sz.Width/2, sz.Height-1)
	if !v.reading.bottom.Visible() {
		t.Fatal("the bottom bar did not come at the bottom edge")
	}
	move(sz.Width/2, sz.Height/2)
	if v.reading.bottom.Visible() {
		t.Fatal("the bottom bar stayed")
	}
	// Ctrl+F: the find bar is in the top bar, which stays out
	uiDoWait(func() {
		f.TypedShortcut(&desktop.CustomShortcut{KeyName: fyne.KeyF, Modifier: fyne.KeyModifierControl})
	})
	move(sz.Width/2, sz.Height/2+3)
	if !v.reading.top.Visible() || !v.findBar.Visible() {
		t.Fatal("the find bar is not seen in reading mode")
	}
	uiDoWait(v.hideFind)
	if v.reading.top.Visible() {
		t.Fatal("the top bar stayed after the find bar closed")
	}
	// the text's size
	before := v.zoom.size
	uiDoWait(func() {
		f.TypedShortcut(&desktop.CustomShortcut{KeyName: fyne.KeyEqual, Modifier: fyne.KeyModifierControl})
	})
	uiDoWait(func() {
		f.TypedShortcut(&desktop.CustomShortcut{KeyName: fyne.KeyEqual, Modifier: fyne.KeyModifierControl})
	})
	uiDoWait(func() {
		f.TypedShortcut(&desktop.CustomShortcut{KeyName: fyne.KeyMinus, Modifier: fyne.KeyModifierControl})
	})
	if v.zoom.size != before+1 || v.cv.textSize != before+1 || a.cfg.EditorTextSize != before+1 {
		t.Fatalf("text size %v (code view %v, kept %v), want %v", v.zoom.size, v.cv.textSize, a.cfg.EditorTextSize, before+1)
	}
	uiDoWait(func() {
		f.TypedShortcut(&desktop.CustomShortcut{KeyName: fyne.Key0, Modifier: fyne.KeyModifierControl})
	})
	if v.zoom.size != defaultTextSize {
		t.Fatalf("Ctrl+0 gave %v", v.zoom.size)
	}
}

// After Ctrl+S the title no longer says the text is changed.
func TestEditorSavedMark(t *testing.T) {
	dir := t.TempDir()
	put(t, filepath.Join(dir, "notes.txt"), []byte("one\n"))
	a := duApp(t, dir)
	p := a.panels[0]
	uiDoWait(func() { a.setActive(p) })
	waitLoaded(t, p)
	uiDoWait(func() { a.showEditor(a.local, vfs.FromOS(filepath.Join(dir, "notes.txt")), "one\n") })
	var w *docFrame
	waitFor(t, func() bool { uiDoWait(func() { w = p.doc }); return w != nil })
	title := func() (s string) {
		var walk func(o fyne.CanvasObject)
		walk = func(o fyne.CanvasObject) {
			switch x := o.(type) {
			case *widget.Label:
				if strings.HasPrefix(x.Text, "Edit — ") {
					s = x.Text
				}
			case *fyne.Container:
				for _, c := range x.Objects {
					walk(c)
				}
			}
		}
		uiDoWait(func() { walk(w.body) })
		return s
	}
	ed := w.focusObj.(*editEntry)
	uiDoWait(func() { ed.SetText("one\ntwo\n") })
	if !strings.HasSuffix(title(), " *") {
		t.Fatal("not marked as changed:", title())
	}
	uiDoWait(func() { ed.shortcuts["Ctrl+S"]() })
	waitFor(t, func() bool { b, _ := os.ReadFile(filepath.Join(dir, "notes.txt")); return string(b) == "one\ntwo\n" })
	if tt := title(); strings.HasSuffix(tt, " *") || tt == "" {
		t.Fatal("still marked as changed after saving:", tt)
	}
}

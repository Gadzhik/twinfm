package ui

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/driver/desktop"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"

	"twinfm/internal/ai"
	"twinfm/internal/ai/aitest"
	"twinfm/internal/containers"
	"twinfm/internal/containers/containerstest"
	"twinfm/internal/ops"
	"twinfm/internal/semindex"
	"twinfm/internal/vfs"
	"twinfm/internal/vms"
)

// A local model on this computer: no consent dialog, the answer streams
// in, the reasoning stays out, and the interface calls it by its name.
func TestLocalModelAsk(t *testing.T) {
	srv := aitest.NewLocal("")
	defer srv.Close()
	srv.LMStudio = true
	srv.Reply = func(aitest.Request) (string, string, int) {
		return "It is a **README**.", "the user asks what it is", 0
	}
	dir := t.TempDir()
	put(t, dir+"/README.md", []byte("# Aurora\n"))
	a := duApp(t, dir)
	a.cfg.AIProvider, a.cfg.AILocalURL = "local", srv.API()
	defer func() { aiName = "Claude" }()
	var v *askView
	uiDoWait(func() { v = a.showAsk("README.md", "<file>…</file>", "1 file") })
	uiDoWait(func() { v.input.SetText("what is it?"); v.ask() })
	waitFor(t, func() bool {
		var last string
		uiDoWait(func() { last = v.last })
		return last == "It is a **README**."
	})
	var overlays int
	uiDoWait(func() { overlays = len(a.win.Canvas().Overlays().List()) })
	if overlays != 0 {
		t.Errorf("%d dialogs: a local model needs no consent", overlays)
	}
	req := srv.Requests()[0]
	if req.Body["model"] != "qwen/qwen3.5-9b" || !strings.Contains(req.Text(), "what is it?") {
		t.Errorf("request %v", req.Body)
	}
	if aiName != "qwen3.5-9b" || trAI("Ask Claude") != "Ask qwen3.5-9b" {
		t.Errorf("name %q", aiName)
	}
	// follow-up questions go to the same model
	uiDoWait(func() { v.input.SetText("and then?"); v.ask() })
	waitFor(t, func() bool { return len(srv.Requests()) == 2 })
}

// A server that is not running is said at once, before any question.
func TestLocalModelDown(t *testing.T) {
	srv := aitest.NewLocal("x")
	url := srv.API()
	srv.Close()
	dir := t.TempDir()
	a := duApp(t, dir)
	a.cfg.AIProvider, a.cfg.AILocalURL = "local", url
	defer func() { aiName = "Claude" }()
	ran, gaveUp := false, false
	uiDoWait(func() { a.withAI("x", 1, func(c *ai.Client) { ran = true }, func() { gaveUp = true }) })
	waitFor(t, func() bool {
		var n int
		uiDoWait(func() { n = len(a.win.Canvas().Overlays().List()) })
		return n == 1
	})
	if ran || !gaveUp {
		t.Errorf("ran %v gave up %v", ran, gaveUp)
	}
}

func pngFile(t *testing.T, path string, w, h int) {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for x := 0; x < w; x++ {
		img.Set(x, h/2, color.RGBA{255, 0, 0, 255})
	}
	var b bytes.Buffer
	if err := png.Encode(&b, img); err != nil {
		t.Fatal(err)
	}
	put(t, path, b.Bytes())
}

// Pictures go to a model that sees them, made smaller; a batch of
// pictures can be renamed by what they show.
func TestLocalModelPictures(t *testing.T) {
	dir := t.TempDir()
	pngFile(t, filepath.Join(dir, "IMG_0001.png"), 3000, 2000)
	pngFile(t, filepath.Join(dir, "IMG_0002.png"), 40, 40)
	f := vfs.NewLocal()
	item := func(n string) ops.Item {
		p := vfs.FromOS(filepath.Join(dir, n))
		e, _ := f.Stat(p)
		return ops.Item{Path: p, Entry: e}
	}
	text, what, images, err := askMaterial(context.Background(), f, []ops.Item{item("IMG_0001.png")})
	if err != nil || len(images) != 1 || !strings.Contains(text, "picture 1 of those attached") || what != "1 file" {
		t.Fatalf("material %v %q %q %d", err, text, what, len(images))
	}
	cfg, _, err := image.DecodeConfig(bytes.NewReader(images[0]))
	if err != nil || cfg.Width != askPicSide || cfg.Height != 683 {
		t.Fatalf("picture %v %+v", err, cfg)
	}

	srv := aitest.NewLocal(`{"renames":[{"old":"IMG_0001.png","new":"red line.png"},{"old":"IMG_0002.png","new":"red dot.png"}],"note":""}`)
	defer srv.Close()
	srv.LMStudio = true
	a := duApp(t, dir)
	a.cfg.AIProvider, a.cfg.AILocalURL = "local", srv.API() // the loaded model sees pictures
	defer func() { aiName = "Claude" }()
	items := []ops.Item{item("IMG_0001.png"), item("IMG_0002.png")}
	var got []string
	uiDoWait(func() {
		a.askAIRename(f, items, []vfs.Entry{items[0].Entry, items[1].Entry}, "by what they show", func(n []string, _ string) { got = n })
	})
	waitFor(t, func() bool {
		var n []string
		uiDoWait(func() { n = got })
		return n != nil
	})
	if strings.Join(got, ",") != "red line.png,red dot.png" {
		t.Fatalf("names %v", got)
	}
	r := srv.Requests()[0]
	if r.Body["model"] != "qwen/qwen3.5-9b" {
		t.Errorf("model %v", r.Body["model"])
	}
	parts := r.Body["messages"].([]any)[1].(map[string]any)["content"].([]any)
	if len(parts) != 3 {
		t.Errorf("%d parts, want the text and 2 pictures", len(parts))
	}
}

// Alt+Shift+I opens quick view with a summary of the file under the
// cursor; moving on summarizes the next one, and coming back is cached.
func TestLocalModelSummary(t *testing.T) {
	srv := aitest.NewLocal("")
	defer srv.Close()
	srv.LMStudio = true
	srv.Reply = func(r aitest.Request) (string, string, int) {
		if strings.Contains(r.Text(), "alpha") {
			return "Notes about **alpha**.", "", 0
		}
		return "Notes about beta.", "", 0
	}
	dir := t.TempDir()
	put(t, filepath.Join(dir, "a.txt"), []byte("alpha project notes\n"))
	put(t, filepath.Join(dir, "b.txt"), []byte("beta\n"))
	a := duApp(t, dir)
	a.cfg.AIProvider, a.cfg.AILocalURL = "local", srv.API()
	defer func() { aiName = "Claude" }()
	cursorOn(t, a.panels[0], "a.txt")
	uiDoWait(a.summarize)
	sumText := func() string {
		var s string
		uiDoWait(func() {
			if a.qvTarget != nil {
				s = a.qvTarget.qv.sum.text.String()
			}
		})
		return s
	}
	waitFor(t, func() bool { return strings.Contains(sumText(), "Notes about alpha") })
	cursorOn(t, a.panels[0], "b.txt")
	waitFor(t, func() bool { return strings.Contains(sumText(), "Notes about beta") })
	cursorOn(t, a.panels[0], "a.txt")
	waitFor(t, func() bool { return strings.Contains(sumText(), "Notes about alpha") })
	if n := len(srv.Requests()); n != 2 {
		t.Errorf("%d requests: the summary of a.txt should come from the cache", n)
	}
	if prompt := srv.Requests()[0].Body["messages"].([]any)[0].(map[string]any)["content"]; !strings.Contains(fmt.Sprint(prompt), "Reply in English") {
		t.Errorf("system %v", prompt)
	}
}

// A script written from a task is saved in the folder only when asked,
// never over an existing file.
func TestWriteScript(t *testing.T) {
	srv := aitest.NewLocal(`{"file_name":"sort-photos.ps1","script":"$src = '.'\nWrite-Host 'sorting'\n","explanation":"Sorts photos.","risk":"changes","note":""}`)
	defer srv.Close()
	srv.LMStudio = true
	dir := t.TempDir()
	a := duApp(t, dir)
	a.cfg.AIProvider, a.cfg.AILocalURL = "local", srv.API()
	defer func() { aiName = "Claude" }()
	var sd *scriptDialog
	uiDoWait(func() { a.askScript("sort my photos by month", scriptLangs[0]) })
	waitFor(t, func() bool {
		var ok bool
		uiDoWait(func() { ok = len(a.win.Canvas().Overlays().List()) == 1 })
		return ok
	})
	if !strings.Contains(srv.Requests()[0].Text(), "Language: PowerShell (.ps1)") {
		t.Errorf("request %q", srv.Requests()[0].Text())
	}
	if _, err := os.Stat(filepath.Join(dir, "sort-photos.ps1")); err == nil {
		t.Fatal("saved before asked")
	}
	// the dialog again, to press its buttons
	uiDoWait(func() {
		dismissTop(a.win)
		sd = a.showScript("sort", scriptLangs[0], a.local, vfs.FromOS(dir), aiScript{FileName: "sort-photos.ps1", Script: "$src = '.'\nWrite-Host 'sorting'\n", Risk: "changes"}, nil)
	})
	uiDoWait(func() { sd.save.OnTapped() })
	b, err := os.ReadFile(filepath.Join(dir, "sort-photos.ps1"))
	if err != nil || string(b) != "$src = '.'\r\nWrite-Host 'sorting'\r\n" {
		t.Fatalf("saved %q %v", b, err)
	}
	// the same name again: refused, the file stays
	uiDoWait(func() {
		sd = a.showScript("sort", scriptLangs[0], a.local, vfs.FromOS(dir), aiScript{FileName: "sort-photos.ps1", Script: "other", Risk: "changes"}, nil)
		sd.save.OnTapped()
	})
	if b2, _ := os.ReadFile(filepath.Join(dir, "sort-photos.ps1")); string(b2) != string(b) {
		t.Error("an existing file was overwritten")
	}
	if got := scriptLangs[1].run("my script.py"); !strings.HasSuffix(got, `"my script.py"`) {
		t.Errorf("run %q", got)
	}
}

func TestCheckPlan(t *testing.T) {
	have := map[string]bool{"a.jpg": true, "b.jpg": true, "old": true, "old/x.txt": true, "keep.txt": true}
	ops := checkPlan([]orgOp{
		{Op: "mkdir", To: "2024"},
		{Op: "move", From: "a.jpg", To: "2024/a.jpg"},
		{Op: "move", From: "b.jpg", To: "2025/b.jpg"},     // folder not made: made first
		{Op: "move", From: "../secret", To: "s"},          // outside
		{Op: "copy", From: "keep.txt", To: "old/x.txt"},   // overwrite
		{Op: "rename", From: "keep.txt", To: "old/k.txt"}, // rename across folders
		{Op: "rename", From: "keep.txt", To: "kept.txt"},
		{Op: "trash", From: "old", To: ""},
		{Op: "move", From: "old/x.txt", To: "x.txt"}, // went to the trash
		{Op: "move", From: "C:/Windows/notepad.exe", To: "n"},
		{Op: "format", From: "", To: "c"},
	}, have, true)
	want := []bool{true, true, true, true, false, false, false, true, true, false, false, false}
	if ops[2].Op != "mkdir" || ops[2].To != "2025" || ops[3].To != "2025/b.jpg" {
		t.Errorf("the missing folder was not made first: %+v %+v", ops[2], ops[3])
	}
	for i, o := range ops {
		if (o.problem == "") != want[i] {
			t.Errorf("%d %s %s→%s: problem %q", i, o.Op, o.From, o.To, o.problem)
		}
	}
	// a move onto a folder goes into it; the folder's contents move along
	ops = checkPlan([]orgOp{
		{Op: "mkdir", To: "2024"},
		{Op: "move", From: "a.jpg", To: "2024"},
		{Op: "move", From: "old", To: "2024"},
		{Op: "move", From: "2024/old/x.txt", To: "x.txt"},
	}, map[string]bool{"a.jpg": true, "old": true, "old/": true, "old/x.txt": true}, true)
	for i, o := range ops {
		if o.problem != "" {
			t.Errorf("%d: %s", i, o.problem)
		}
	}
	if ops[1].To != "2024/a.jpg" || ops[2].To != "2024/old" {
		t.Errorf("into folder: %q %q", ops[1].To, ops[2].To)
	}
	if ops := checkPlan([]orgOp{{Op: "trash", From: "a.jpg"}}, have, false); ops[0].problem == "" {
		t.Error("trash allowed off local disk")
	}
}

// A plan is shown with the bad operations unticked and done only on the
// button; the result is on disk.
func TestOrganize(t *testing.T) {
	plan := `{"operations":[{"op":"mkdir","from":"","to":"2024","why":"year"},{"op":"move","from":"a.jpg","to":"2024/a.jpg","why":"2024"},{"op":"move","from":"b.jpg","to":"../b.jpg","why":"bad"}],"summary":"By year.","note":""}`
	srv := aitest.NewLocal(plan)
	defer srv.Close()
	srv.LMStudio = true
	dir := t.TempDir()
	put(t, filepath.Join(dir, "a.jpg"), []byte("a"))
	put(t, filepath.Join(dir, "b.jpg"), []byte("b"))
	a := duApp(t, dir)
	a.cfg.AIProvider, a.cfg.AILocalURL = "local", srv.API()
	defer func() { aiName = "Claude" }()
	uiDoWait(func() { a.askOrganize(a.local, vfs.FromOS(dir), "photos by year") })
	waitFor(t, func() bool {
		var n int
		uiDoWait(func() { n = len(a.win.Canvas().Overlays().List()) })
		return n == 1 && len(srv.Requests()) == 1
	})
	if !strings.Contains(srv.Requests()[0].Text(), "a.jpg\t1\t") {
		t.Errorf("listing %q", srv.Requests()[0].Text())
	}
	if _, err := os.Stat(filepath.Join(dir, "2024")); err == nil {
		t.Fatal("done before asked")
	}
	var od *orgDialog
	uiDoWait(func() {
		dismissTop(a.win)
		var p orgPlan
		_ = json.Unmarshal([]byte(plan), &p)
		od = a.showOrganize(a.local, vfs.FromOS(dir), "photos by year", p, map[string]bool{"a.jpg": true, "b.jpg": true})
	})
	uiDoWait(func() {
		if od.checks[2].Checked || !od.checks[2].Disabled() {
			t.Error("the bad move is ticked")
		}
		// Ctrl+Enter does the ticked ones, though Ctrl+Enter is a panel key too
		a.canvasShortcut(&desktop.CustomShortcut{KeyName: fyne.KeyReturn, Modifier: fyne.KeyModifierControl})
	})
	waitFor(t, func() bool { _, err := os.Stat(filepath.Join(dir, "2024", "a.jpg")); return err == nil })
	if _, err := os.Stat(filepath.Join(dir, "b.jpg")); err != nil {
		t.Error("b.jpg moved")
	}
}

// Search by meaning indexes the folder with the embedding model and finds
// the closest file; Enter on a result shows it in the panel.
func TestSearchByMeaning(t *testing.T) {
	cache := t.TempDir()
	t.Setenv("LOCALAPPDATA", cache) // the user cache dir on Windows
	t.Setenv("XDG_CACHE_HOME", cache)
	srv := aitest.NewLocal("")
	defer srv.Close()
	srv.LMStudio = true
	dir := t.TempDir()
	put(t, filepath.Join(dir, "zoo.txt"), []byte("zebra zoo buzz"))
	put(t, filepath.Join(dir, "fruit.md"), []byte("apple banana"))
	a := duApp(t, dir)
	a.cfg.AIProvider, a.cfg.AILocalURL = "local", srv.API()
	defer func() { aiName = "Claude" }()
	uiDoWait(a.searchByMeaning)
	var v *semView
	waitFor(t, func() bool {
		uiDoWait(func() {
			if d := a.panels[1].doc; d != nil {
				v, _ = d.owner.(*semView)
			}
		})
		return v != nil
	})
	waitFor(t, func() bool {
		var ok bool
		uiDoWait(func() { ok = v.ready })
		return ok
	})
	if r := srv.Requests()[0]; r.Body["model"] != "text-embedding-nomic" || !strings.Contains(fmt.Sprint(r.Body["input"]), "search_document: File: ") {
		t.Errorf("embedding request %v", r.Body)
	}
	uiDoWait(func() { v.query.SetText("zzz zebra"); v.search() })
	waitFor(t, func() bool {
		var h []string
		uiDoWait(func() {
			for _, x := range v.hits {
				h = append(h, x.Rel)
			}
		})
		return len(h) == 2 && h[0] == "zoo.txt"
	})
	if matches, _ := filepath.Glob(filepath.Join(cache, "*", "semindex", "*.gob")); len(matches) == 0 {
		if m2, _ := filepath.Glob(filepath.Join(cache, "twinfm", "semindex", "*.gob")); len(m2) == 0 {
			t.Error("index not kept in the cache")
		}
	}
	// ↓ marks the second, Enter shows it
	uiDoWait(func() {
		v.query.TypedKey(&fyne.KeyEvent{Name: fyne.KeyDown})
		v.query.TypedKey(&fyne.KeyEvent{Name: fyne.KeyDown})
		if v.sel != 1 {
			t.Errorf("marked %d", v.sel)
		}
		v.query.TypedKey(&fyne.KeyEvent{Name: fyne.KeyUp})
		v.query.onEnter()
	})
	waitFor(t, func() bool {
		var n string
		uiDoWait(func() {
			if e, ok := a.panels[0].tab().current(); ok {
				n = e.Name
			}
		})
		return n == "zoo.txt"
	})
}

// The virtual machines view lists, filters as you type and asks before
// stopping.
func TestVMsView(t *testing.T) {
	old := vmList
	defer func() { vmList = old }()
	vmList = func(context.Context) ([]vms.VM, map[string]error) {
		return []vms.VM{{Kind: vms.WSL, Name: "kali-linux", State: "Running", Info: "WSL 2"}, {Kind: vms.WSL, Name: "Ubuntu", State: "Stopped", Default: true}},
			map[string]error{vms.HyperV: vms.ErrNeedsAdmin}
	}
	a := duApp(t, t.TempDir())
	var v *vmView
	uiDoWait(func() { v = a.showVMs() })
	waitFor(t, func() bool {
		var n int
		uiDoWait(func() { n = len(v.items) })
		return n == 2
	})
	uiDoWait(func() {
		if !strings.Contains(v.status.Text, "Ctrl+H") {
			t.Errorf("status %q", v.status.Text)
		}
		for _, r := range "ubu" {
			v.frame.onRune(r)
		}
		if len(v.items) != 1 || v.items[0].Name != "Ubuntu" {
			t.Errorf("filter %+v", v.items)
		}
		v.setFilter("kali")
		v.startStop() // running: asks first
	})
	var n int
	uiDoWait(func() { n = len(a.win.Canvas().Overlays().List()); dismissTop(a.win) })
	if n != 1 {
		t.Error("stopped without asking")
	}
	uiDoWait(func() { v.frame.Close() })
}

func TestContainerAddress(t *testing.T) {
	e, ref, dir := splitContainerAddress("docker://web/etc/nginx")
	if e != "docker" || ref != "web" || dir != "/etc/nginx" {
		t.Errorf("%s %s %s", e, ref, dir)
	}
	if _, ref, dir := splitContainerAddress("podman://db"); ref != "db" || dir != "/" {
		t.Errorf("%s %s", ref, dir)
	}
	list := []containers.Container{{ID: "aaa111bbb", Name: "web"}, {ID: "ccc222", Name: "db"}}
	if c, ok := findContainer(list, "db"); !ok || c.ID != "ccc222" {
		t.Error("by name")
	}
	if c, ok := findContainer(list, "aaa111"); !ok || c.Name != "web" {
		t.Error("by ID start")
	}
	if _, ok := findContainer(list, "a"); ok {
		t.Error("too short an ID matched")
	}
}

// A stopped container typed in the address bar says so.
func TestContainerAddressStopped(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("FAKE_DOCKER_DIR", dir)
	exe, _ := os.Executable()
	containers.TestPath = exe
	defer func() { containers.TestPath = "" }()
	if err := containerstest.Setup(dir, []containerstest.Ctr{{ID: "bbb222", Name: "db", Image: "postgres", State: "exited"}}); err != nil {
		t.Fatal(err)
	}
	a := duApp(t, t.TempDir())
	uiDoWait(func() { a.navigateAddress(a.panels[0], "docker://db/var") })
	waitFor(t, func() bool {
		var n int
		uiDoWait(func() { n = len(a.win.Canvas().Overlays().List()) })
		return n == 1
	})
	if a.panels[0].tab().fs.Scheme() == "container" {
		t.Error("opened a stopped container")
	}
}

// When Ollama keeps most of the model in main memory the settings' Test
// says why it is slow.
func TestSlowHint(t *testing.T) {
	srv := aitest.NewLocal("hi")
	defer srv.Close()
	srv.Ollama = true
	if h := slowHint(srv.API(), "", "qwen/qwen3.5-9b"); !strings.Contains(h, "80%") || !strings.Contains(h, "4096") {
		t.Errorf("hint %q", h)
	}
	defer func(o string) { slowHintOS = o }(slowHintOS)
	slowHintOS = "linux"
	if h := slowHint(srv.API(), "", "qwen/qwen3.5-9b"); !strings.Contains(h, "systemctl edit ollama") || !strings.Contains(h, "OLLAMA_CONTEXT_LENGTH") {
		t.Errorf("no Linux advice in %q", h)
	}
	slowHintOS = "windows"
	if h := slowHint(srv.API(), "", "qwen/qwen3.5-9b"); strings.Contains(h, "systemctl") {
		t.Errorf("Linux advice on Windows: %q", h)
	}
	if h := slowHint(srv.API(), "", "other"); h != "" {
		t.Errorf("hint for a model not loaded: %q", h)
	}
}

// With a local model the AI buttons and titles carry its name, but the
// settings item still names both choices.
func TestLocalNames(t *testing.T) {
	defer func() { aiName = "Claude" }()
	aiName = "qwen3.5-9b"
	if s := trAI("Ask Claude about the selection…"); !strings.Contains(s, "qwen3.5-9b") {
		t.Error(s)
	}
	for _, act := range defaultActions() {
		if act.ID == "ai_settings" && !strings.Contains(tr(act.Title), "Claude") {
			t.Error("settings title")
		}
	}
}

func TestTaskLang(t *testing.T) {
	for task, want := range map[string]string{
		"put the photos into folders by year":    "English",
		"разложи фотографии по годам":            "Russian",
		"разложи IMG_2024 по папкам":             "Russian",
		"ordne die Fotos nach Jahr, bitte schön": langName(),
	} {
		if got := taskLang(task); got != want {
			t.Errorf("taskLang(%q) = %q, want %q", task, got, want)
		}
	}
}

func TestHitSegments(t *testing.T) {
	words := queryWords("where do I pay the monthly rent")
	h := semindex.Hit{Rel: "docs/rent-contract.txt", Score: 0.7, Snippet: "Apartment rental agreement. The tenant pays 900 EUR on the 5th of every month."}
	var lit []string
	var all strings.Builder
	for _, s := range hitSegments(h, words) {
		ts := s.(*widget.TextSegment)
		all.WriteString(ts.Text)
		if ts.Style.ColorName == theme.ColorNamePrimary && ts.Style.SizeName != "" {
			lit = append(lit, ts.Text)
		}
	}
	if got := strings.Join(lit, ","); got != "rental,pays,month" {
		t.Errorf("lit %q", got)
	}
	if all.String() != h.Rel+"   70%"+h.Snippet {
		t.Errorf("text %q", all.String())
	}
	if got := strings.Join(queryWords("где договор аренды квартиры"), ","); got != "договор,аренды,квартиры" {
		t.Errorf("ru words %q", got)
	}
	if !matchesWord("аренду", queryWords("аренда")) || matchesWord("arena", queryWords("rent")) {
		t.Error("ru stem or false match")
	}
}

// A guide from a folder: the chapters come in the README's order, the
// order can be changed, and the build runs as a job with temperature 0.
func TestGuide(t *testing.T) {
	srv := aitest.NewLocal("")
	defer srv.Close()
	srv.LMStudio = true
	srv.Reply = func(r aitest.Request) (string, string, int) {
		if _, ok := r.Body["response_format"]; ok {
			return `{"terms":[],"intro":"Intro.","leads":[]}`, "", 0
		}
		return r.Text(), "", 0 // an "untranslated" piece: marked, not lost
	}
	dir := t.TempDir()
	put(t, filepath.Join(dir, "README.md"), []byte("# Tool\n\nFirst read [setup](docs/setup.md).\n"))
	put(t, filepath.Join(dir, "docs", "setup.md"), []byte("# Setup\n\nRun `tool init` once.\n"))
	put(t, filepath.Join(dir, "docs", "a-extra.md"), []byte("# Extra\n\nMore notes.\n"))
	items, _, err := guideItems(context.Background(), dir, "")
	if err != nil {
		t.Fatal(err)
	}
	if got := chapterLine(items[0]) + " " + chapterLine(items[1]) + " " + chapterLine(items[2]); got != "README.md docs/setup.md docs/a-extra.md" {
		t.Fatalf("order %s", got)
	}
	a := duApp(t, dir)
	a.cfg.AIProvider, a.cfg.AILocalURL = "local", srv.API()
	defer func() { aiName = "Claude" }()
	var g *guideChapters
	uiDoWait(func() {
		g = a.showGuideChapters(dir, guideRequest{name: "Tool book"}, items, "")
		g.move(2, -1) // Extra before Setup
		g.items[0].On = false
	})
	if chapterLine(g.items[1]) != "docs/a-extra.md" {
		t.Fatal("move")
	}
	uiDoWait(func() { g.build.OnTapped() })
	guideMD := filepath.Join(dir, "Guide-tool-book", "guide.en.md")
	// the job is over when the panel shows the guide's folder
	waitFor(t, func() bool {
		var at string
		uiDoWait(func() { at = a.activePanel().tab().path })
		return strings.HasSuffix(filepath.ToSlash(at), "Guide-tool-book")
	})
	b, _ := os.ReadFile(guideMD)
	s := string(b)
	if strings.Contains(s, "First read") || strings.Index(s, "More notes") > strings.Index(s, "tool init") || strings.Index(s, "More notes") < 0 {
		t.Errorf("guide:\n%s", s)
	}
	for _, r := range srv.Requests() {
		if r.Body["temperature"] != float64(0) {
			t.Errorf("temperature %v", r.Body["temperature"])
			break
		}
	}
}

// Ctrl+Enter with no dialog still opens what is under the cursor, as it
// did before it became a window shortcut.
func TestCtrlEnterInPanel(t *testing.T) {
	dir := t.TempDir()
	os.Mkdir(filepath.Join(dir, "sub"), 0o755)
	a := duApp(t, dir)
	cursorOn(t, a.panels[0], "sub")
	uiDoWait(func() {
		a.canvasShortcut(&desktop.CustomShortcut{KeyName: fyne.KeyReturn, Modifier: fyne.KeyModifierControl})
	})
	waitFor(t, func() bool {
		var p string
		uiDoWait(func() { p = a.panels[0].tab().path })
		return strings.HasSuffix(p, "sub")
	})
}

// Search by meaning picks a model that knows other languages first, even
// when an English one is loaded.
func TestPickLocalEmbeddings(t *testing.T) {
	list := []ai.ModelInfo{
		{ID: "ministral-3:14b", Kind: "vlm", Loaded: true},
		{ID: "nomic-embed-text:latest", Kind: "embeddings", Loaded: true},
		{ID: "bge-m3:latest", Kind: "embeddings"},
	}
	if m := pickLocal(list, "embeddings"); m != "bge-m3:latest" {
		t.Errorf("embeddings: %s", m)
	}
	if m := pickLocal(list[:2], "embeddings"); m != "nomic-embed-text:latest" {
		t.Errorf("only an English one: %s", m)
	}
	if m := pickLocal(list, "chat"); m != "ministral-3:14b" {
		t.Errorf("chat: %s", m)
	}
}

// "Answer without thinking" in the AI settings goes into every request.
func TestLocalNoThinkSetting(t *testing.T) {
	srv := aitest.NewLocal("")
	defer srv.Close()
	srv.LMStudio = true
	srv.Reply = func(aitest.Request) (string, string, int) { return "ok", "", 0 }
	a := duApp(t, t.TempDir())
	a.cfg.AIProvider, a.cfg.AILocalURL = "local", srv.API()
	defer func() { aiName = "Claude" }()
	for _, on := range []bool{false, true} {
		a.cfg.AILocalNoThink = on
		c := a.aiClientFor("chat")
		if _, err := c.Ask(context.Background(), "s", []ai.Turn{{User: true, Text: "hi"}}, "", nil); err != nil {
			t.Fatal(err)
		}
		rs := srv.Requests()
		got, has := rs[len(rs)-1].Body["reasoning_effort"]
		if on != has || (on && got != "none") {
			t.Errorf("setting %v: reasoning_effort %v %v", on, got, has)
		}
	}
}

// Renaming by content asks twice: what each picture shows, then the
// names from that. A model that says back only "picture 1 of the
// attached" as what a picture shows (ministral-3-14b did, for all five)
// has said nothing: its first names stand, with no second request built
// on the label.
func TestRenameSeenIsNotTheLabel(t *testing.T) {
	for _, s := range []string{"picture 1 of the attached", "Picture 2 of the attached pictures.", " image #3 ", "photo 4", ""} {
		if got := seenText(s); got != "" {
			t.Errorf("%q gave %q", s, got)
		}
	}
	if got := seenText("picture 1 of the attached: a red line on white"); got != "a red line on white" {
		t.Errorf("%q", got)
	}
	if got := seenText("a picture of 2 foxes"); got != "a picture of 2 foxes" {
		t.Errorf("%q", got)
	}
	entries := []vfs.Entry{{Name: "IMG_0001.png"}, {Name: "IMG_0002.png"}}
	facts := numberPictures([]string{"", "taken 2025-07-14 18:05"})
	turn := ai.Turn{User: true, Text: aiRenameMaterialWith(entries, facts, "by what they show"), Images: [][]byte{{1}, {2}}}
	for _, tc := range []struct {
		seen1, seen2 string
		asked        int
		names        string
	}{
		{"picture 1 of the attached", "picture 2 of the attached", 1, "first-1.png,first-2.png"},
		{"a red line", "picture 2 of the attached", 1, "first-1.png,first-2.png"},
		{"a red line", "a red dot", 2, "red-line.png,red-dot.png"},
	} {
		srv := aitest.NewLocal("")
		srv.Reply = func(r aitest.Request) (string, string, int) {
			if len(srv.Requests()) == 1 {
				return fmt.Sprintf(`{"renames":[{"old":"IMG_0001.png","seen":%q,"new":"first-1.png"},{"old":"IMG_0002.png","seen":%q,"new":"first-2.png"}],"note":""}`, tc.seen1, tc.seen2), "", 0
			}
			return `{"renames":[{"old":"IMG_0001.png","seen":"","new":"red-line.png"},{"old":"IMG_0002.png","seen":"","new":"red-dot.png"}],"note":""}`, "", 0
		}
		c := ai.NewLocal(ai.LocalConfig{URL: srv.API(), Model: "m"})
		out, err := askRename(context.Background(), c, aiRenamePrompt, entries, facts, turn, "by what they show")
		reqs := srv.Requests()
		srv.Close()
		if err != nil || len(reqs) != tc.asked || strings.Join(applyAIRename(entries, out), ",") != tc.names {
			t.Errorf("%q: %v, %d requests, %v", tc.seen1+"/"+tc.seen2, err, len(reqs), applyAIRename(entries, out))
			continue
		}
		if tc.asked == 2 {
			text := reqs[1].Text()
			if !strings.Contains(text, "IMG_0001.png\t0\t") || !strings.Contains(text, "its picture shows: a red line") ||
				!strings.Contains(text, "taken 2025-07-14 18:05; its picture shows: a red dot") || strings.Contains(text, "of the attached") {
				t.Errorf("second request:\n%s", text)
			}
		}
	}
}

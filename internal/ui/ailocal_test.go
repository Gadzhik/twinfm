package ui

import (
	"bytes"
	"context"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"path/filepath"
	"strings"
	"testing"

	"twinfm/internal/ai"
	"twinfm/internal/ai/aitest"
	"twinfm/internal/ops"
	"twinfm/internal/vfs"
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

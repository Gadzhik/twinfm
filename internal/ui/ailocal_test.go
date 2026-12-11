package ui

import (
	"strings"
	"testing"

	"twinfm/internal/ai"
	"twinfm/internal/ai/aitest"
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

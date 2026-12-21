package ui

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/widget"

	"twinfm/internal/ai/aitest"
)

// The knowledge base goes with a question: the rules of its work whole,
// the reference pieces nearest to the question (found with the embedding
// model too), and the answer says which went along.
func TestKnowledgeInAsk(t *testing.T) {
	kdir := knowledgeDir()
	t.Cleanup(func() {
		ents, _ := os.ReadDir(kdir)
		for _, e := range ents {
			os.Remove(filepath.Join(kdir, e.Name()))
		}
	})
	put(t, filepath.Join(kdir, "osint-rules.md"), []byte("---\nuse: rules\nfor: osint\n---\nName the tool behind each fact.\n"))
	put(t, filepath.Join(kdir, "rename.md"), []byte("---\nuse: rules\nfor: rename\n---\nUse dashes.\n"))
	put(t, filepath.Join(kdir, "tools.md"), []byte("# Phone numbers\nThe carrier comes from the numbering plan; the number may have moved.\n\n# Photos\nExiftool reads GPS.\n"))

	srv := aitest.NewLocal("")
	defer srv.Close()
	srv.LMStudio = true
	srv.Reply = func(aitest.Request) (string, string, int) {
		return "From the numbering plan [knowledge: tools.md § Phone numbers].", "", 0
	}
	dir := t.TempDir()
	a := duApp(t, dir)
	a.cfg.AIProvider, a.cfg.AILocalURL = "local", srv.API()
	defer func() { aiName = "Claude" }()
	var v *askView
	uiDoWait(func() {
		v = a.showAsk("OSINT — +44 20 7946 0000", "phone: +44 20 7946 0000\n", "what was found")
		v.topics = []string{"osint", "phone"}
		v.input.SetText("Which carrier has this phone number?")
		v.ask()
	})
	waitFor(t, func() bool {
		var last string
		uiDoWait(func() { last = v.last })
		return last != ""
	})
	var chat aitest.Request
	embeds := 0
	for _, r := range srv.Requests() {
		if _, ok := r.Body["messages"]; ok {
			chat = r
		} else if _, ok := r.Body["input"]; ok {
			embeds++
		}
	}
	raw, _ := json.Marshal(chat.Body["messages"])
	var msgs []struct{ Role, Content string }
	_ = json.Unmarshal(raw, &msgs)
	sys := ""
	if len(msgs) > 0 && msgs[0].Role == "system" {
		sys = msgs[0].Content
	}
	if !strings.Contains(sys, "Name the tool behind each fact.") || strings.Contains(sys, "Use dashes") ||
		!strings.Contains(sys, `source="tools.md § Phone numbers"`) || !strings.Contains(sys, "not material about what is investigated") {
		t.Errorf("request:\n%s", sys)
	}
	if embeds == 0 {
		t.Error("the embedding model was not asked")
	}
	var note string
	uiDoWait(func() {
		for _, o := range v.log.Objects[len(v.log.Objects)-1].(*fyne.Container).Objects {
			if l, ok := o.(*widget.Label); ok && strings.HasPrefix(l.Text, "Knowledge base: ") {
				note = l.Text
			}
		}
	})
	if !strings.Contains(note, "osint-rules.md") || !strings.Contains(note, "tools.md § Phone numbers") || !strings.Contains(note, "words and meaning") {
		t.Errorf("note %q", note)
	}
	if got := strings.Join(v.knowledge.Sources(), "|"); !strings.HasPrefix(got, "osint-rules.md|tools.md § Phone numbers") || v.knowledge.ByMeans != "words and meaning" {
		t.Errorf("knowledge %s by %s (%v)", got, v.knowledge.ByMeans, v.knowledge.Err)
	}
}

// Every AI work takes the rules meant for it, and only those; the panel's
// status line says what went along.
func TestKnowledgeSystem(t *testing.T) {
	kdir := knowledgeDir()
	t.Cleanup(func() {
		ents, _ := os.ReadDir(kdir)
		for _, e := range ents {
			os.Remove(filepath.Join(kdir, e.Name()))
		}
	})
	put(t, filepath.Join(kdir, "script.md"), []byte("---\nuse: rules\nfor: script\n---\nUse set -euo pipefail.\n"))
	put(t, filepath.Join(kdir, "commit.md"), []byte("---\nuse: rules\nfor: commit\n---\nSubject under 60 characters.\n"))
	a := duApp(t, t.TempDir())
	got := a.knowledgeSystem(context.Background(), "script", "BASE", "list big files")
	if !strings.HasPrefix(got, "BASE\n\n") || !strings.Contains(got, "set -euo pipefail") || strings.Contains(got, "60 characters") {
		t.Errorf("script:\n%s", got)
	}
	waitFor(t, func() bool {
		var s string
		uiDoWait(func() { s = a.activePanel().status.Text })
		return s == "Knowledge base: script.md"
	})
	if got := a.knowledgeSystem(context.Background(), "sql", "BASE", "x"); got != "BASE" {
		t.Errorf("sql: %q", got)
	}
}

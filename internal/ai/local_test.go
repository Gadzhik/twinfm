package ai

import (
	"context"
	"errors"
	"net"
	"os"
	"strings"
	"testing"
	"unicode/utf8"

	"twinfm/internal/ai/aitest"
)

func TestLocalAsk(t *testing.T) {
	srv := aitest.NewLocal("")
	defer srv.Close()
	srv.Reply = func(aitest.Request) (string, string, int) {
		return "Hello there, friend", "the user greets me", 0
	}
	c := NewLocal(LocalConfig{URL: srv.API(), Model: "qwen/qwen3.5-9b", Key: "k"})
	thought := 0
	c.OnThinking = func() { thought++ }
	done := 0
	c.OnDone = func() { done++ }
	var streamed strings.Builder
	got, err := c.Ask(context.Background(), "Be brief.", []Turn{{User: true, Text: "hi", Images: [][]byte{[]byte("\x89PNG....")}}}, "high", func(s string) { streamed.WriteString(s) })
	if err != nil {
		t.Fatal(err)
	}
	if got != "Hello there, friend" || streamed.String() != got || thought != 1 || done != 1 {
		t.Fatalf("got %q streamed %q thought %d done %d", got, streamed.String(), thought, done)
	}
	r := srv.Requests()[0]
	if r.Body["model"] != "qwen/qwen3.5-9b" || r.Body["stream"] != true || r.Header.Get("Authorization") != "Bearer k" {
		t.Errorf("request %v %v", r.Body, r.Header)
	}
	msgs := r.Body["messages"].([]any)
	if m := msgs[0].(map[string]any); m["role"] != "system" || m["content"] != "Be brief." {
		t.Errorf("system %v", m)
	}
	parts := msgs[1].(map[string]any)["content"].([]any)
	img := parts[1].(map[string]any)["image_url"].(map[string]any)["url"].(string)
	if !strings.HasPrefix(img, "data:image/png;base64,") {
		t.Errorf("image %q", img)
	}
	if c.Name() != "qwen3.5-9b" || !c.Local() {
		t.Errorf("name %q", c.Name())
	}
}

func TestLocalThinkTags(t *testing.T) {
	srv := aitest.NewLocal("<think>\nlet me see… 2+2</think>\n\nIt is 4.")
	defer srv.Close()
	c := NewLocal(LocalConfig{URL: srv.API(), Model: "m"})
	thought := false
	c.OnThinking = func() { thought = true }
	var streamed strings.Builder
	got, err := c.Ask(context.Background(), "", []Turn{{User: true, Text: "2+2?"}}, "", func(s string) { streamed.WriteString(s) })
	if err != nil {
		t.Fatal(err)
	}
	if got != "It is 4." || strings.Contains(streamed.String(), "think") || !thought {
		t.Fatalf("got %q streamed %q thought %v", got, streamed.String(), thought)
	}
	if v, _ := visibleText("We are to say hi.\n</think>\n\nHi there"); v != "Hi there" {
		t.Errorf("lone closing tag: %q", v)
	}
	if v, open := visibleText("a<think>b"); v != "a" || !open {
		t.Errorf("open think: %q %v", v, open)
	}
}

func TestLocalJSON(t *testing.T) {
	srv := aitest.NewLocal("Sure! ```json\n{\"command\": \"ls -l\"}\n```")
	defer srv.Close()
	c := NewLocal(LocalConfig{URL: srv.API(), Model: "m"})
	schema := map[string]any{"type": "object", "properties": map[string]any{"command": map[string]any{"type": "string"}}}
	var out struct{ Command string }
	if err := c.AskJSON(context.Background(), "sys", []Turn{{User: true, Text: "list"}}, "medium", schema, &out); err != nil {
		t.Fatal(err)
	}
	if out.Command != "ls -l" {
		t.Fatalf("out %+v", out)
	}
	rf := srv.Requests()[0].Body["response_format"].(map[string]any)
	if rf["type"] != "json_schema" {
		t.Errorf("response_format %v", rf)
	}

	// a server refusing json_schema gets json_object
	srv.NoSchema = true
	out.Command = ""
	if err := c.AskJSON(context.Background(), "sys", []Turn{{User: true, Text: "list"}}, "", schema, &out); err != nil || out.Command != "ls -l" {
		t.Fatalf("fallback: %v %+v", err, out)
	}
	rs := srv.Requests()
	if rf := rs[len(rs)-1].Body["response_format"].(map[string]any); rf["type"] != "json_object" {
		t.Errorf("fallback format %v", rf)
	}

	// not JSON: asked once more
	n := 0
	srv.NoSchema = false
	srv.Reply = func(aitest.Request) (string, string, int) {
		n++
		if n == 1 {
			return "I think the command is ls", "", 0
		}
		return `{"command":"dir"}`, "", 0
	}
	if err := c.AskJSON(context.Background(), "", []Turn{{User: true, Text: "list"}}, "", schema, &out); err != nil || out.Command != "dir" || n != 2 {
		t.Fatalf("repair: %v %+v %d", err, out, n)
	}
}

func TestLocalErrors(t *testing.T) {
	srv := aitest.NewLocal("x")
	defer srv.Close()
	c := NewLocal(LocalConfig{URL: srv.API(), Model: "m"})
	ask := func() error {
		_, err := c.Ask(context.Background(), "", []Turn{{User: true, Text: "x"}}, "", nil)
		return err
	}
	srv.StreamError = "request (12536 tokens) exceeds the available context size (8192 tokens), try increasing it"
	if err := ask(); !errors.Is(err, ErrTooLong) {
		t.Errorf("context: %v", err)
	}
	srv.StreamError = ""
	srv.Reply = func(aitest.Request) (string, string, int) { return "", "", 404 }
	if err := ask(); !errors.Is(err, ErrNoModel) {
		t.Errorf("404: %v", err)
	}
	// nothing listening
	l, _ := net.Listen("tcp", "127.0.0.1:0")
	addr := l.Addr().String()
	l.Close()
	down := NewLocal(LocalConfig{URL: "http://" + addr, Model: "m"})
	if _, err := down.Ask(context.Background(), "", []Turn{{User: true, Text: "x"}}, "", nil); !errors.Is(err, ErrLocalDown) {
		t.Errorf("down: %v", err)
	}
}

func TestLocalModelsAndEmbed(t *testing.T) {
	srv := aitest.NewLocal("")
	defer srv.Close()
	srv.LMStudio = true
	ms, err := ListModels(context.Background(), srv.API(), "")
	if err != nil || len(ms) != 2 || ms[0].Kind != "vlm" || !ms[0].Loaded || ms[0].Context != 16384 || ms[1].Kind != "embeddings" {
		t.Fatalf("lm studio: %v %+v", err, ms)
	}
	srv.LMStudio, srv.Ollama = false, true
	ms, err = ListModels(context.Background(), srv.API(), "")
	if err != nil || len(ms) != 2 || ms[0].Kind != "vlm" || !ms[0].Loaded || ms[0].Context != 4096 || ms[1].Kind != "embeddings" {
		t.Fatalf("ollama: %v %+v", err, ms)
	}
	srv.Ollama = false
	ms, _ = ListModels(context.Background(), srv.API(), "")
	if len(ms) != 2 || ms[0].Kind != "" || ms[1].Kind != "embeddings" {
		t.Fatalf("plain: %+v", ms)
	}
	c := NewLocal(LocalConfig{URL: srv.API(), Model: "text-embedding-nomic"})
	vs, err := c.Embed(context.Background(), []string{"abc", "zzz"})
	if err != nil || len(vs) != 2 || vs[0][0] != 1 || vs[1][25] != 3 {
		t.Fatalf("embed %v %v", err, vs)
	}
}

func TestNormalizeURL(t *testing.T) {
	for in, want := range map[string]string{
		"":                            LMStudioURL,
		"localhost:1234":              "http://localhost:1234/v1",
		"http://127.0.0.1:11434/":     "http://127.0.0.1:11434/v1",
		"http://gpu-box:8000/v1/":     "http://gpu-box:8000/v1",
		"https://x.example/openai/v1": "https://x.example/openai/v1",
	} {
		if got := NormalizeURL(in); got != want {
			t.Errorf("%q → %q, want %q", in, got, want)
		}
	}
	if !IsLoopback("http://localhost:1234") || !IsLoopback("127.0.0.1:11434") || !IsLoopback("http://[::1]:1/v1") || IsLoopback("http://192.168.1.5:1234") {
		t.Error("loopback")
	}
	c := NewLocal(LocalConfig{URL: "x", Model: "m", Context: 8192})
	if b := c.InputBudget(); b < 10000 || b > 20000 {
		t.Errorf("budget %d", b)
	}
}

// TestLiveLocal runs against a real server: TWINFM_LIVE_LOCAL=<url>
// TWINFM_LIVE_MODEL=<model> go test -run TestLiveLocal ./internal/ai
func TestLiveLocal(t *testing.T) {
	base, model := os.Getenv("TWINFM_LIVE_LOCAL"), os.Getenv("TWINFM_LIVE_MODEL")
	if base == "" {
		t.Skip("TWINFM_LIVE_LOCAL not set")
	}
	ms, err := ListModels(context.Background(), base, "")
	if err != nil {
		t.Fatal(err)
	}
	for _, m := range ms {
		t.Logf("model %+v", m)
	}
	c := NewLocal(LocalConfig{URL: base, Model: model})
	c.OnThinking = func() { t.Log("thinking…") }
	got, err := c.Ask(context.Background(), "Answer in one short sentence.", []Turn{{User: true, Text: "What is a dual-pane file manager?"}}, "", nil)
	t.Logf("ask: %q %v", got, err)
	var out struct {
		Command string `json:"command"`
		Danger  string `json:"danger"`
	}
	schema := map[string]any{"type": "object", "additionalProperties": false, "required": []string{"command", "danger"},
		"properties": map[string]any{"command": map[string]any{"type": "string"}, "danger": map[string]any{"type": "string", "enum": []string{"read", "change", "danger"}}}}
	err = c.AskJSON(context.Background(), "You turn tasks into one PowerShell command.", []Turn{{User: true, Text: "show the 5 biggest files here"}}, "", schema, &out)
	t.Logf("json: %+v %v", out, err)
	if emb := os.Getenv("TWINFM_LIVE_EMBED"); emb != "" {
		vs, err := NewLocal(LocalConfig{URL: base, Model: emb}).Embed(context.Background(), []string{"rent contract", "holiday photos"})
		if err == nil {
			t.Logf("embed: %d vectors of %d", len(vs), len(vs[0]))
		} else {
			t.Logf("embed: %v", err)
		}
	}
}

func TestLocalFit(t *testing.T) {
	srv := aitest.NewLocal("ok")
	defer srv.Close()
	c := NewLocal(LocalConfig{URL: srv.API(), Model: "m", Context: 4096})
	dropped := 0
	c.OnTrim = func(n int) { dropped = n }
	material := "<material>" + strings.Repeat("строка файла\n", 3000) + "</material>\n\nWHAT IS THIS?"
	if _, err := c.Ask(context.Background(), "sys", []Turn{{User: true, Text: material}}, "", nil); err != nil {
		t.Fatal(err)
	}
	sent := srv.Requests()[0].Text()
	if dropped == 0 || len(sent) > c.InputBudget()+500 || !strings.HasSuffix(strings.TrimSpace(sent), "WHAT IS THIS?") ||
		!strings.HasPrefix(sent, "<material>строка") || !strings.Contains(sent, "do not fit into the model's context") || !utf8.ValidString(sent) {
		t.Fatalf("dropped %d, sent %d chars (budget %d): %q…%q", dropped, len(sent), c.InputBudget(), sent[:40], sent[len(sent)-40:])
	}
	// small requests are left alone
	dropped = 0
	if _, err := c.Ask(context.Background(), "sys", []Turn{{User: true, Text: "hi"}}, "", nil); err != nil || dropped != 0 {
		t.Fatal(err, dropped)
	}
}

// A translation asks for no thinking and a limit; a server that does not
// know reasoning_effort is asked again without it.
func TestLocalNoThinking(t *testing.T) {
	srv := aitest.NewLocal("")
	defer srv.Close()
	srv.Reply = func(r aitest.Request) (string, string, int) {
		if r.Body["reasoning_effort"] != nil {
			return "unknown field: reasoning_effort", "", 400
		}
		return "Привет", "", 0
	}
	c := NewLocal(LocalConfig{URL: srv.API(), Model: "m"})
	c.SetNoThinking(true)
	c.SetMaxTokens(500)
	got, err := c.Ask(context.Background(), "", []Turn{{User: true, Text: "Hello"}}, "", nil)
	if err != nil || got != "Привет" {
		t.Fatalf("%q %v", got, err)
	}
	rs := srv.Requests()
	if len(rs) != 2 || rs[0].Body["reasoning_effort"] != "none" || rs[0].Body["max_tokens"] != float64(500) || rs[1].Body["reasoning_effort"] != nil {
		t.Errorf("requests %v", rs)
	}
}

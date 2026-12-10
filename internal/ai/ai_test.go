package ai

import (
	"context"
	"errors"
	"strings"
	"testing"

	"twinfm/internal/ai/aitest"
)

func TestAsk(t *testing.T) {
	srv := aitest.New("Add the parser for config files")
	defer srv.Close()
	TestOptions = srv.Options()
	defer func() { TestOptions = nil }()

	c := New("", "")
	var streamed strings.Builder
	got, err := c.Ask(context.Background(), "You write commit messages.",
		[]Turn{{User: true, Text: "diff here"}}, "low", func(s string) { streamed.WriteString(s) })
	if err != nil {
		t.Fatal(err)
	}
	if got != "Add the parser for config files" || streamed.String() != got {
		t.Fatalf("reply %q, streamed %q", got, streamed.String())
	}
	r := srv.Requests()[0]
	if r.Body["model"] != DefaultModel {
		t.Errorf("model %v", r.Body["model"])
	}
	if oc, _ := r.Body["output_config"].(map[string]any); oc["effort"] != "low" {
		t.Errorf("output_config %v", r.Body["output_config"])
	}
	if r.Body["fallbacks"] != "default" || !strings.Contains(r.Header.Get("anthropic-beta"), "server-side-fallback-2026-07-01") {
		t.Errorf("fallbacks %v, beta %q", r.Body["fallbacks"], r.Header.Get("anthropic-beta"))
	}
	if _, ok := r.Body["thinking"]; ok {
		t.Error("thinking sent: Opus 5.5 rejects anything but adaptive")
	}
	if !strings.Contains(r.Text(), "diff here") {
		t.Errorf("messages %v", r.Body["messages"])
	}

	// a model without server-side fallbacks gets none
	if _, err := New("", "claude-haiku-5-5").Ask(context.Background(), "", []Turn{{User: true, Text: "x"}}, "", nil); err != nil {
		t.Fatal(err)
	}
	if r := srv.Requests()[1]; r.Body["fallbacks"] != nil || r.Header.Get("anthropic-beta") != "" {
		t.Errorf("haiku: fallbacks %v beta %q", r.Body["fallbacks"], r.Header.Get("anthropic-beta"))
	}
}

func TestAskErrors(t *testing.T) {
	srv := aitest.New("")
	defer srv.Close()
	TestOptions = srv.Options()
	defer func() { TestOptions = nil }()
	for status, want := range map[int]error{401: ErrAuth, 429: ErrLimit, 529: ErrBusy} {
		srv.Reply = func(aitest.Request) (string, string, int) { return "", "", status }
		_, err := New("", "").Ask(context.Background(), "", []Turn{{User: true, Text: "x"}}, "", nil)
		if !errors.Is(err, want) {
			t.Errorf("status %d: %v", status, err)
		}
	}
	srv.Reply = func(aitest.Request) (string, string, int) { return "no", "refusal", 0 }
	if _, err := New("", "").Ask(context.Background(), "", []Turn{{User: true, Text: "x"}}, "", nil); !errors.Is(err, ErrRefused) {
		t.Errorf("refusal: %v", err)
	}
}

func TestAskJSON(t *testing.T) {
	srv := aitest.New(`{"command":"du -sh *","risk":"safe"}`)
	defer srv.Close()
	TestOptions = srv.Options()
	defer func() { TestOptions = nil }()
	schema := map[string]any{"type": "object", "properties": map[string]any{"command": map[string]any{"type": "string"}},
		"required": []string{"command"}, "additionalProperties": false}
	var out struct{ Command, Risk string }
	if err := New("", "").AskJSON(context.Background(), "", []Turn{{User: true, Text: "sizes"}}, "low", schema, &out); err != nil {
		t.Fatal(err)
	}
	if out.Command != "du -sh *" || out.Risk != "safe" {
		t.Fatalf("%+v", out)
	}
	f, _ := srv.Requests()[0].Body["output_config"].(map[string]any)["format"].(map[string]any)
	if f["type"] != "json_schema" || f["schema"] == nil {
		t.Fatalf("format %v", f)
	}
	srv.Reply = func(aitest.Request) (string, string, int) { return "not json", "", 0 }
	if err := New("", "").AskJSON(context.Background(), "", []Turn{{User: true, Text: "x"}}, "", schema, &out); err == nil {
		t.Fatal("bad JSON accepted")
	}
}

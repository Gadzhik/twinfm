package aitest

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
)

// Local is a fake OpenAI-compatible server, as LM Studio or Ollama serve
// it: chat completions streamed as SSE, models, embeddings.
type Local struct {
	*httptest.Server
	mu   sync.Mutex
	reqs []Request
	// Reply answers a chat request: the content, the reasoning streamed
	// before it (reasoning_content), and an HTTP status (0 = 200).
	Reply func(Request) (content, reasoning string, status int)
	// NoSchema makes response_format json_schema answer 400, as some
	// servers do.
	NoSchema bool
	// StreamError sends an SSE error event instead of an answer (LM
	// Studio does so when the context is exceeded).
	StreamError string
	// LMStudio adds LM Studio's /api/v0/models; Ollama adds /api/ps and
	// /api/show.
	LMStudio, Ollama bool
	Models           []string
}

// NewLocal starts a fake local server replying with reply.
func NewLocal(reply string) *Local {
	s := &Local{Reply: func(Request) (string, string, int) { return reply, "", 0 }, Models: []string{"qwen/qwen3.5-9b", "text-embedding-nomic"}}
	s.Server = httptest.NewServer(http.HandlerFunc(s.serve))
	return s
}

// URL of the API ("…/v1").
func (s *Local) API() string { return s.URL + "/v1" }

// Requests returns the chat and embedding requests received so far.
func (s *Local) Requests() []Request {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]Request(nil), s.reqs...)
}

func (s *Local) serve(w http.ResponseWriter, r *http.Request) {
	raw, _ := io.ReadAll(r.Body)
	req := Request{Header: r.Header.Clone()}
	_ = json.Unmarshal(raw, &req.Body)
	w.Header().Set("Content-Type", "application/json")
	switch r.URL.Path {
	case "/v1/models":
		var data []map[string]any
		for _, m := range s.Models {
			data = append(data, map[string]any{"id": m, "object": "model"})
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"data": data})
		return
	case "/api/v0/models":
		if !s.LMStudio {
			http.NotFound(w, r)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"data": []any{
			map[string]any{"id": "qwen/qwen3.5-9b", "type": "vlm", "state": "loaded", "max_context_length": 262144, "loaded_context_length": 16384},
			map[string]any{"id": "text-embedding-nomic", "type": "embeddings", "state": "not-loaded", "max_context_length": 2048},
		}})
		return
	case "/api/ps":
		if !s.Ollama {
			http.NotFound(w, r)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"models": []any{map[string]any{"name": "qwen/qwen3.5-9b", "context_length": 4096, "size": 10 << 30, "size_vram": 2 << 30}}})
		return
	case "/api/show":
		if !s.Ollama {
			http.NotFound(w, r)
			return
		}
		caps := []string{"completion", "vision"}
		if strings.Contains(fmt.Sprint(req.Body["model"]), "embed") {
			caps = []string{"embedding"}
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"capabilities": caps, "model_info": map[string]any{"qwen35.context_length": 262144}})
		return
	}
	s.mu.Lock()
	s.reqs = append(s.reqs, req)
	reply, noSchema, streamErr := s.Reply, s.NoSchema, s.StreamError
	s.mu.Unlock()
	if r.URL.Path == "/v1/embeddings" {
		in, _ := req.Body["input"].([]any)
		var data []map[string]any
		for i, x := range in {
			data = append(data, map[string]any{"index": i, "embedding": Vector(fmt.Sprint(x))})
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"data": data})
		return
	}
	if r.URL.Path != "/v1/chat/completions" {
		http.NotFound(w, r)
		return
	}
	if rf, _ := req.Body["response_format"].(map[string]any); noSchema && rf["type"] == "json_schema" {
		w.WriteHeader(http.StatusBadRequest)
		fmt.Fprint(w, `{"error":"response_format json_schema is not supported"}`)
		return
	}
	content, reasoning, status := reply(req)
	if status != 0 && status != http.StatusOK {
		w.WriteHeader(status)
		msg, _ := json.Marshal(strings.TrimSpace(fmt.Sprintf("fake %d %s", status, content)))
		fmt.Fprintf(w, `{"error":{"message":%s}}`, msg)
		return
	}
	w.Header().Set("Content-Type", "text/event-stream")
	if streamErr != "" {
		fmt.Fprintf(w, "event: error\ndata: {\"error\":{\"message\":%q}}\n\n", streamErr)
		return
	}
	chunk := func(field, text string) {
		b, _ := json.Marshal(map[string]any{"choices": []any{map[string]any{"index": 0, "delta": map[string]any{field: text}}}})
		fmt.Fprintf(w, "data: %s\n\n", b)
	}
	for _, p := range pieces(reasoning) {
		chunk("reasoning_content", p)
	}
	for _, p := range pieces(content) {
		chunk("content", p)
	}
	fmt.Fprint(w, "data: [DONE]\n\n")
}

// pieces splits a text into small pieces, as a stream sends it.
func pieces(s string) []string {
	var out []string
	r := []rune(s)
	for i := 0; i < len(r); i += 4 {
		out = append(out, string(r[i:min(i+4, len(r))]))
	}
	return out
}

// Vector is the fake embedding of a text: counts of a few letters, so
// texts sharing words are close.
func Vector(s string) []float32 {
	v := make([]float32, 26)
	for _, c := range strings.ToLower(s) {
		if c >= 'a' && c <= 'z' {
			v[c-'a']++
		}
	}
	return v
}

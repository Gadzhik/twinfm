// Package aitest is a fake Anthropic Messages API for tests: it answers
// streaming requests with a reply the test chooses.
package aitest

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"

	"github.com/anthropics/anthropic-sdk-go/v2/option"
)

// Request is what the fake server received.
type Request struct {
	Header http.Header
	Body   map[string]any
}

// Text returns the text of all messages, joined.
func (r Request) Text() string {
	var sb strings.Builder
	msgs, _ := r.Body["messages"].([]any)
	for _, m := range msgs {
		if r, _ := m.(map[string]any)["role"].(string); r == "system" {
			continue
		}
		if t, ok := m.(map[string]any)["content"].(string); ok { // the OpenAI form
			sb.WriteString(t)
			sb.WriteString("\n")
			continue
		}
		blocks, _ := m.(map[string]any)["content"].([]any)
		for _, b := range blocks {
			if t, ok := b.(map[string]any)["text"].(string); ok {
				sb.WriteString(t)
				sb.WriteString("\n")
			}
		}
	}
	return sb.String()
}

// Server is a running fake.
type Server struct {
	*httptest.Server
	mu   sync.Mutex
	reqs []Request
	// Reply answers a request: the text, and a stop reason ("" = end_turn).
	// An HTTP status other than 0 or 200 answers with that error instead.
	Reply func(Request) (text, stop string, status int)
}

// Requests returns the requests received so far.
func (s *Server) Requests() []Request {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]Request(nil), s.reqs...)
}

// Options point a client at the fake.
func (s *Server) Options() []option.RequestOption {
	return []option.RequestOption{option.WithBaseURL(s.URL), option.WithAPIKey("test-key"), option.WithMaxRetries(0)}
}

// New starts a fake that replies with reply.
func New(reply string) *Server {
	s := &Server{Reply: func(Request) (string, string, int) { return reply, "", 0 }}
	s.Server = httptest.NewServer(http.HandlerFunc(s.serve))
	return s
}

func (s *Server) serve(w http.ResponseWriter, r *http.Request) {
	raw, _ := io.ReadAll(r.Body)
	req := Request{Header: r.Header.Clone()}
	_ = json.Unmarshal(raw, &req.Body)
	s.mu.Lock()
	s.reqs = append(s.reqs, req)
	reply := s.Reply
	s.mu.Unlock()
	text, stop, status := reply(req)
	if status != 0 && status != http.StatusOK {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		typ := map[int]string{401: "authentication_error", 429: "rate_limit_error", 529: "overloaded_error"}[status]
		if typ == "" {
			typ = "api_error"
		}
		fmt.Fprintf(w, `{"type":"error","error":{"type":%q,"message":"fake %d"}}`, typ, status)
		return
	}
	if stop == "" {
		stop = "end_turn"
	}
	w.Header().Set("Content-Type", "text/event-stream")
	ev := func(name string, data any) {
		b, _ := json.Marshal(data)
		fmt.Fprintf(w, "event: %s\ndata: %s\n\n", name, b)
	}
	model, _ := req.Body["model"].(string)
	ev("message_start", map[string]any{"type": "message_start", "message": map[string]any{
		"id": "msg_fake", "type": "message", "role": "assistant", "model": model, "content": []any{},
		"stop_reason": nil, "usage": map[string]any{"input_tokens": 10, "output_tokens": 0}}})
	ev("content_block_start", map[string]any{"type": "content_block_start", "index": 0,
		"content_block": map[string]any{"type": "text", "text": ""}})
	// a few pieces, as a real stream would send them
	words := strings.SplitAfter(text, " ")
	for i := 0; i < len(words); i += 3 {
		piece := strings.Join(words[i:min(i+3, len(words))], "")
		ev("content_block_delta", map[string]any{"type": "content_block_delta", "index": 0,
			"delta": map[string]any{"type": "text_delta", "text": piece}})
	}
	ev("content_block_stop", map[string]any{"type": "content_block_stop", "index": 0})
	ev("message_delta", map[string]any{"type": "message_delta", "delta": map[string]any{"stop_reason": stop},
		"usage": map[string]any{"output_tokens": 5}})
	ev("message_stop", map[string]any{"type": "message_stop"})
}

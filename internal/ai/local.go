package ai

// A local model: LM Studio, Ollama, llama.cpp, vLLM, Jan… all serve the
// OpenAI-compatible API (/v1/chat/completions, /v1/models,
// /v1/embeddings). It is spoken here with net/http alone.

import (
	"bufio"
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync/atomic"
	"time"
	"unicode/utf8"
)

// Errors of local servers.
var (
	ErrLocalDown = errors.New("the local model server is not running")
	ErrNoModel   = errors.New("the model is not on the local server")
	ErrTooLong   = errors.New("the request does not fit into the model's context")
)

// Presets of local servers.
const (
	LMStudioURL = "http://127.0.0.1:1234/v1"
	OllamaURL   = "http://127.0.0.1:11434/v1"
)

// LocalConfig points at a local server.
type LocalConfig struct {
	URL     string // base of the OpenAI-compatible API, ".../v1"
	Model   string
	Key     string // optional (vLLM, a proxy)
	Context int    // tokens; 0: ask the server, else 8192
}

type localBackend struct {
	base, key string
	http      *http.Client
	// temperature, when set (>= 0), goes into every chat request: 0 for
	// translation, where the same text must give the same words
	temperature float64
	// noThinking asks reasoning models to answer at once
	// (reasoning_effort "none"): translation needs no thoughts, and some
	// models think for thousands of tokens over a page. Dropped if the
	// server refuses it.
	noThinking atomic.Bool
	maxTokens  int // 0: no limit
}

// NewLocal makes a client for a local server.
func NewLocal(cfg LocalConfig) *Client {
	return &Client{Model: cfg.Model, local: newLocalBackend(cfg.URL, cfg.Key), context: cfg.Context}
}

func newLocalBackend(base, key string) *localBackend {
	d := &net.Dialer{Timeout: 5 * time.Second}
	return &localBackend{base: NormalizeURL(base), key: key, temperature: -1,
		http: &http.Client{Transport: &http.Transport{DialContext: d.DialContext, Proxy: nil}}}
}

// NormalizeURL makes "localhost:1234" or "http://host:11434" the API base
// "http://host:port/v1".
func NormalizeURL(s string) string {
	s = strings.TrimRight(strings.TrimSpace(s), "/")
	if s == "" {
		return LMStudioURL
	}
	if !strings.Contains(s, "://") {
		s = "http://" + s
	}
	if u, err := url.Parse(s); err == nil && (u.Path == "" || u.Path == "/") {
		s += "/v1"
	}
	return s
}

// IsLoopback tells whether the URL stays on this computer.
func IsLoopback(base string) bool {
	u, err := url.Parse(NormalizeURL(base))
	if err != nil {
		return false
	}
	h := u.Hostname()
	if h == "localhost" {
		return true
	}
	ip := net.ParseIP(h)
	return ip != nil && ip.IsLoopback()
}

// root is the server without the /v1 (LM Studio's and Ollama's own API).
func (b *localBackend) root() string {
	return strings.TrimSuffix(b.base, "/v1")
}

func (b *localBackend) do(ctx context.Context, method, u string, body any) (*http.Response, error) {
	var rd io.Reader
	if body != nil {
		js, err := json.Marshal(body)
		if err != nil {
			return nil, err
		}
		rd = bytes.NewReader(js)
	}
	req, err := http.NewRequestWithContext(ctx, method, u, rd)
	if err != nil {
		return nil, err
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if b.key != "" {
		req.Header.Set("Authorization", "Bearer "+b.key)
	}
	resp, err := b.http.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		var op *net.OpError
		if errors.As(err, &op) {
			return nil, fmt.Errorf("%w at %s", ErrLocalDown, b.base)
		}
		return nil, err
	}
	return resp, nil
}

// apiError turns an error answer (or an error event) into an error.
func apiError(status int, body []byte, model string) error {
	msg := strings.TrimSpace(string(body))
	var e struct {
		Error any `json:"error"`
	}
	if json.Unmarshal(body, &e) == nil && e.Error != nil {
		switch v := e.Error.(type) {
		case string:
			msg = v
		case map[string]any:
			if m, ok := v["message"].(string); ok {
				msg = m
			}
		}
	}
	low := strings.ToLower(msg)
	switch {
	case strings.Contains(low, "context") && (strings.Contains(low, "exceed") || strings.Contains(low, "too long") || strings.Contains(low, "context length") || strings.Contains(low, "context size")):
		return fmt.Errorf("%w: %s", ErrTooLong, msg)
	case status == http.StatusNotFound || strings.Contains(low, "not found") && strings.Contains(low, "model"):
		return fmt.Errorf("%w: %s (%s)", ErrNoModel, model, msg)
	case status == http.StatusUnauthorized || status == http.StatusForbidden:
		return fmt.Errorf("%w: %s", ErrAuth, msg)
	}
	if status != 0 {
		return fmt.Errorf("local server: %d %s", status, msg)
	}
	return fmt.Errorf("local server: %s", msg)
}

// formatMode is how JSON is asked for; servers that refuse one get the next.
type formatMode int

const (
	fmtSchema formatMode = iota // response_format json_schema
	fmtObject                   // response_format json_object
	fmtPrompt                   // the schema in the system prompt only
)

type chatMsg struct {
	Role    string `json:"role"`
	Content any    `json:"content"`
}

func localMessages(system string, turns []Turn) []chatMsg {
	var msgs []chatMsg
	if system != "" {
		msgs = append(msgs, chatMsg{"system", system})
	}
	for _, t := range turns {
		role := "assistant"
		if t.User {
			role = "user"
		}
		if len(t.Images) == 0 {
			msgs = append(msgs, chatMsg{role, t.Text})
			continue
		}
		parts := []map[string]any{{"type": "text", "text": t.Text}}
		for _, img := range t.Images {
			parts = append(parts, map[string]any{"type": "image_url", "image_url": map[string]any{
				"url": "data:" + imageType(img) + ";base64," + base64.StdEncoding.EncodeToString(img)}})
		}
		msgs = append(msgs, chatMsg{role, parts})
	}
	return msgs
}

// imageType guesses the media type of a picture from its first bytes.
func imageType(b []byte) string {
	switch {
	case bytes.HasPrefix(b, []byte("\x89PNG")):
		return "image/png"
	case bytes.HasPrefix(b, []byte("GIF8")):
		return "image/gif"
	case len(b) > 12 && string(b[8:12]) == "WEBP":
		return "image/webp"
	}
	return "image/jpeg"
}

// chat sends one request and streams the visible text to onText.
func (b *localBackend) chat(ctx context.Context, model string, msgs []chatMsg, schema map[string]any, mode formatMode, onText func(string), onThinking func()) (string, error) {
	body := map[string]any{"model": model, "messages": msgs, "stream": true}
	if b.temperature >= 0 {
		body["temperature"] = b.temperature
	}
	if b.noThinking.Load() {
		body["reasoning_effort"] = "none"
	}
	if n, ok := ctx.Value(maxTokensKey{}).(int); ok && n > 0 {
		body["max_tokens"] = n
	} else if b.maxTokens > 0 {
		body["max_tokens"] = b.maxTokens
	}
	if schema != nil {
		switch mode {
		case fmtSchema:
			body["response_format"] = map[string]any{"type": "json_schema",
				"json_schema": map[string]any{"name": "reply", "strict": true, "schema": schema}}
		case fmtObject:
			body["response_format"] = map[string]any{"type": "json_object"}
		}
	}
	resp, err := b.do(ctx, http.MethodPost, b.base+"/chat/completions", body)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		raw, _ := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
		if resp.StatusCode == http.StatusBadRequest && b.noThinking.Load() && strings.Contains(strings.ToLower(string(raw)), "reasoning") {
			b.noThinking.Store(false) // this server does not know it: ask as usual
			return b.chat(ctx, model, msgs, schema, mode, onText, onThinking)
		}
		return "", &statusErr{resp.StatusCode, apiError(resp.StatusCode, raw, model)}
	}
	var raw strings.Builder
	sent := 0
	thinking := false
	sc := bufio.NewScanner(resp.Body)
	sc.Buffer(make([]byte, 64<<10), 16<<20)
	event := ""
	for sc.Scan() {
		line := sc.Text()
		if v, ok := strings.CutPrefix(line, "event:"); ok {
			event = strings.TrimSpace(v)
			continue
		}
		data, ok := strings.CutPrefix(line, "data:")
		if !ok {
			continue
		}
		data = strings.TrimSpace(data)
		if data == "[DONE]" {
			break
		}
		if event == "error" || strings.HasPrefix(data, `{"error"`) {
			return "", apiError(0, []byte(data), model)
		}
		var ch struct {
			Choices []struct {
				Delta struct {
					Content   string `json:"content"`
					Reasoning string `json:"reasoning_content"`
					Reason2   string `json:"reasoning"`
				} `json:"delta"`
			} `json:"choices"`
		}
		if json.Unmarshal([]byte(data), &ch) != nil || len(ch.Choices) == 0 {
			continue
		}
		d := ch.Choices[0].Delta
		if (d.Reasoning != "" || d.Reason2 != "") && !thinking {
			thinking = true
			if onThinking != nil {
				onThinking()
			}
		}
		if d.Content == "" {
			continue
		}
		raw.WriteString(d.Content)
		vis, open := visibleText(raw.String())
		if open && !thinking {
			thinking = true
			if onThinking != nil {
				onThinking()
			}
		}
		if onText != nil && len(vis) > sent && strings.HasPrefix(vis, vis[:sent]) {
			onText(vis[sent:])
			sent = len(vis)
		}
	}
	if err := sc.Err(); err != nil {
		if ctx.Err() != nil {
			return "", ctx.Err()
		}
		return "", err
	}
	vis, _ := visibleText(raw.String())
	return strings.TrimSpace(vis), nil
}

type statusErr struct {
	status int
	err    error
}

func (e *statusErr) Error() string { return e.err.Error() }
func (e *statusErr) Unwrap() error { return e.err }

// visibleText drops <think>…</think> blocks (reasoning models put their
// thoughts there); open tells that one is still open.
func visibleText(s string) (vis string, open bool) {
	// some servers drop the opening tag: thoughts end at a lone </think>
	if j := strings.Index(s, "</think>"); j >= 0 {
		if i := strings.Index(s, "<think>"); i < 0 || i > j {
			s = s[j+len("</think>"):]
		}
	}
	var sb strings.Builder
	for {
		i := strings.Index(s, "<think>")
		if i < 0 {
			sb.WriteString(s)
			break
		}
		sb.WriteString(s[:i])
		j := strings.Index(s[i:], "</think>")
		if j < 0 {
			open = true
			break
		}
		s = s[i+j+len("</think>"):]
	}
	return strings.TrimLeft(sb.String(), "\n"), open
}

func (b *localBackend) ask(ctx context.Context, model, system string, turns []Turn, onText func(string), onThinking func()) (string, error) {
	return b.chat(ctx, model, localMessages(system, turns), nil, fmtSchema, onText, onThinking)
}

// askJSON asks for JSON following schema, stepping down the ways of
// asking when the server refuses one, and once more when the reply does
// not decode.
func (b *localBackend) askJSON(ctx context.Context, model, system string, turns []Turn, schema map[string]any, out any, onThinking func()) error {
	js, _ := json.Marshal(schema)
	sys := strings.TrimSpace(system + "\n\nReply with only a JSON object that follows this JSON schema, nothing else:\n" + string(js))
	msgs := localMessages(sys, turns)
	var text string
	var err error
	for mode := fmtSchema; mode <= fmtPrompt; mode++ {
		text, err = b.chat(ctx, model, msgs, schema, mode, nil, onThinking)
		var se *statusErr
		if err == nil || !errors.As(err, &se) || se.status != http.StatusBadRequest || errors.Is(err, ErrTooLong) {
			break
		}
	}
	if err != nil {
		return err
	}
	derr := decodeJSON(text, out)
	if derr == nil {
		return nil
	}
	msgs = append(msgs, chatMsg{"assistant", text},
		chatMsg{"user", "That is not a valid JSON object for the schema (" + derr.Error() + "). Reply with only the JSON object."})
	text, err = b.chat(ctx, model, msgs, schema, fmtPrompt, nil, onThinking)
	if err != nil {
		return err
	}
	if err := decodeJSON(text, out); err != nil {
		return fmt.Errorf("the model's reply is not the JSON asked for: %w", err)
	}
	return nil
}

// decodeJSON finds the JSON object in a reply (fences and words around it
// are common with small models) and decodes it.
func decodeJSON(text string, out any) error {
	text, _ = visibleText(text)
	i, j := strings.Index(text, "{"), strings.LastIndex(text, "}")
	if i < 0 || j < i {
		return errors.New("no JSON object")
	}
	return json.Unmarshal([]byte(text[i:j+1]), out)
}

// ModelInfo describes a model of a local server.
type ModelInfo struct {
	ID      string
	Kind    string // "llm", "vlm" (sees pictures), "embeddings"; "" unknown
	Loaded  bool
	Context int // the context it is loaded with, or its maximum; 0 unknown
	// InRAM is the share of a loaded model kept in main memory instead
	// of the graphics card's (Ollama says it): much of it makes it slow.
	InRAM float64
}

// ListModels asks the server which models it has: LM Studio's and
// Ollama's own API say more than the OpenAI one.
func ListModels(ctx context.Context, base, key string) ([]ModelInfo, error) {
	b := newLocalBackend(base, key)
	if ms, err := b.lmStudioModels(ctx); err == nil && len(ms) > 0 {
		return ms, nil
	}
	resp, err := b.do(ctx, http.MethodGet, b.base+"/models", nil)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if resp.StatusCode != http.StatusOK {
		return nil, apiError(resp.StatusCode, raw, "")
	}
	var list struct {
		Data []struct {
			ID string `json:"id"`
		} `json:"data"`
	}
	if err := json.Unmarshal(raw, &list); err != nil {
		return nil, err
	}
	ollama := b.ollamaLoaded(ctx)
	var out []ModelInfo
	for _, m := range list.Data {
		mi := ModelInfo{ID: m.ID}
		if ollama != nil {
			b.ollamaShow(ctx, &mi)
			if l, ok := ollama[m.ID]; ok {
				mi.Loaded, mi.Context, mi.InRAM = true, l.context, l.inRAM
			}
		}
		if mi.Kind == "" && strings.Contains(strings.ToLower(m.ID), "embed") {
			mi.Kind = "embeddings"
		}
		out = append(out, mi)
	}
	return out, nil
}

func (b *localBackend) getJSON(ctx context.Context, u string, out any) error {
	resp, err := b.do(ctx, http.MethodGet, u, nil)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("%d", resp.StatusCode)
	}
	return json.NewDecoder(io.LimitReader(resp.Body, 4<<20)).Decode(out)
}

func (b *localBackend) lmStudioModels(ctx context.Context) ([]ModelInfo, error) {
	var r struct {
		Data []struct {
			ID     string `json:"id"`
			Type   string `json:"type"`
			State  string `json:"state"`
			Max    int    `json:"max_context_length"`
			Loaded int    `json:"loaded_context_length"`
		} `json:"data"`
	}
	if err := b.getJSON(ctx, b.root()+"/api/v0/models", &r); err != nil {
		return nil, err
	}
	var out []ModelInfo
	for _, m := range r.Data {
		mi := ModelInfo{ID: m.ID, Kind: m.Type, Loaded: m.State == "loaded", Context: m.Max}
		if m.Loaded > 0 {
			mi.Context = m.Loaded
		}
		out = append(out, mi)
	}
	return out, nil
}

type ollamaModel struct {
	context int
	inRAM   float64
}

// ollamaLoaded returns Ollama's loaded models with their context and how
// much of each is in main memory, or nil when the server is not Ollama.
func (b *localBackend) ollamaLoaded(ctx context.Context) map[string]ollamaModel {
	var r struct {
		Models []struct {
			Name    string `json:"name"`
			Size    int64  `json:"size"`
			VRAM    int64  `json:"size_vram"`
			Context int    `json:"context_length"`
		} `json:"models"`
	}
	if b.getJSON(ctx, b.root()+"/api/ps", &r) != nil {
		return nil
	}
	m := map[string]ollamaModel{}
	for _, x := range r.Models {
		l := ollamaModel{context: x.Context}
		if x.Size > 0 && x.VRAM < x.Size {
			l.inRAM = float64(x.Size-x.VRAM) / float64(x.Size)
		}
		m[x.Name] = l
	}
	return m
}

func (b *localBackend) ollamaShow(ctx context.Context, mi *ModelInfo) {
	resp, err := b.do(ctx, http.MethodPost, b.root()+"/api/show", map[string]any{"model": mi.ID})
	if err != nil {
		return
	}
	defer resp.Body.Close()
	var r struct {
		Capabilities []string       `json:"capabilities"`
		Info         map[string]any `json:"model_info"`
	}
	if resp.StatusCode != http.StatusOK || json.NewDecoder(io.LimitReader(resp.Body, 8<<20)).Decode(&r) != nil {
		return
	}
	mi.Kind = "llm"
	for _, c := range r.Capabilities {
		switch c {
		case "vision":
			mi.Kind = "vlm"
		case "embedding":
			mi.Kind = "embeddings"
		}
	}
	for k, v := range r.Info {
		if strings.HasSuffix(k, ".context_length") {
			if f, ok := v.(float64); ok {
				mi.Context = int(f)
			}
		}
	}
}

// Embed turns texts into vectors with an embedding model.
func (b *localBackend) embed(ctx context.Context, model string, texts []string) ([][]float32, error) {
	resp, err := b.do(ctx, http.MethodPost, b.base+"/embeddings", map[string]any{"model": model, "input": texts})
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 256<<20))
	if resp.StatusCode != http.StatusOK {
		return nil, apiError(resp.StatusCode, raw, model)
	}
	var r struct {
		Data []struct {
			Index     int       `json:"index"`
			Embedding []float32 `json:"embedding"`
		} `json:"data"`
	}
	if err := json.Unmarshal(raw, &r); err != nil {
		return nil, err
	}
	if len(r.Data) != len(texts) {
		return nil, fmt.Errorf("local server: %d vectors for %d texts", len(r.Data), len(texts))
	}
	out := make([][]float32, len(texts))
	for i, d := range r.Data {
		idx := d.Index
		if idx < 0 || idx >= len(out) {
			idx = i
		}
		out[idx] = d.Embedding
	}
	return out, nil
}

// trimNote marks where material was left out to fit the context.
const trimNote = "\n…\n(%d characters are left out here: they do not fit into the model's context)\n…\n"

// fit shortens the longest turn (the material, as a rule) when the
// conversation does not fit into a local model's context, keeping its
// beginning and its end (where the question is). It returns how many
// characters were left out.
func (c *Client) fit(system string, turns []Turn) ([]Turn, int) {
	budget := c.InputBudget() - len(system)
	total, big := 0, 0
	for i, t := range turns {
		total += len(t.Text)
		if len(t.Text) > len(turns[big].Text) {
			big = i
		}
	}
	over := total - budget
	if over <= 0 || len(turns) == 0 {
		return turns, 0
	}
	s := turns[big].Text
	tail := min(2000, len(s)/4)
	head := len(s) - tail - over - len(trimNote) - 10
	if head < 0 {
		head = 0
	}
	for head > 0 && !utf8.RuneStart(s[head]) {
		head--
	}
	cutEnd := len(s) - tail
	for cutEnd < len(s) && !utf8.RuneStart(s[cutEnd]) {
		cutEnd++
	}
	dropped := cutEnd - head
	out := append([]Turn(nil), turns...)
	out[big].Text = s[:head] + fmt.Sprintf(trimNote, dropped) + s[cutEnd:]
	return out, dropped
}

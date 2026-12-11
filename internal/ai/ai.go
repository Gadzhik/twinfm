// Package ai talks to Claude through the Anthropic API, or to a local
// model (LM Studio, Ollama…) through the OpenAI-compatible API (local.go).
//
// Credentials, first match wins: the key given to New (TwinFM keeps it in
// the system keyring), then what the SDK finds by itself: ANTHROPIC_API_KEY,
// ANTHROPIC_AUTH_TOKEN, or the profile of `ant auth login`.
package ai

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"

	"github.com/anthropics/anthropic-sdk-go/v2"
	"github.com/anthropics/anthropic-sdk-go/v2/option"
)

// DefaultModel is used when the settings name none.
const DefaultModel = "claude-opus-5-5"

// Models offered in the settings, best first.
var Models = []string{"claude-opus-5-5", "claude-sonnet-5-5", "claude-haiku-5-5"}

// TestOptions are added to every client (tests point it at a fake server).
var TestOptions []option.RequestOption

// Errors callers can tell apart.
var (
	ErrAuth    = errors.New("no valid Anthropic credentials")
	ErrRefused = errors.New("Claude declined the request")
	ErrLimit   = errors.New("rate limit or spend limit reached")
	ErrBusy    = errors.New("the Anthropic API is overloaded")
)

// Turn is one message of a conversation; a user's may carry pictures
// (JPEG or PNG bytes).
type Turn struct {
	User   bool
	Text   string
	Images [][]byte
}

// Client sends requests to one model: Claude, or a local one.
type Client struct {
	c       anthropic.Client
	Model   string
	local   *localBackend
	context int // tokens of a local model; 0 unknown
	// OnThinking (may be nil) is told when a model starts reasoning
	// before it answers (local reasoning models think for a while).
	OnThinking func()
	// OnTrim (may be nil) is told how many characters were left out to
	// fit a local model's context.
	OnTrim func(dropped int)
	// OnDone (may be nil) is told when a local model's answer is over,
	// so a "thinking…" note can be taken away.
	OnDone func()
}

func (c *Client) done() {
	if c.OnDone != nil {
		c.OnDone()
	}
}

// Local tells whether the client talks to a local server.
func (c *Client) Local() bool { return c.local != nil }

// Name is what the UI calls the model: Claude, or the local model's name
// without its publisher ("qwen/qwen3.5-9b" → "qwen3.5-9b").
func (c *Client) Name() string {
	if c.local == nil {
		return "Claude"
	}
	n := c.Model
	if i := strings.LastIndex(n, "/"); i >= 0 {
		n = n[i+1:]
	}
	if n == "" {
		return "local model"
	}
	return n
}

// InputBudget is about how many characters of material fit into one
// request, leaving room for the instructions and the reply.
func (c *Client) InputBudget() int {
	if c.local == nil {
		return 600_000
	}
	n := c.context
	if n <= 0 {
		n = 8192
	}
	// ~3 characters a token; a quarter for the reply, 1000 tokens for the
	// instructions and the chat template
	b := (n*3/4 - 1000) * 3
	return max(b, 2000)
}

func (c *Client) fitted(system string, turns []Turn) []Turn {
	turns, dropped := c.fit(system, turns)
	if dropped > 0 && c.OnTrim != nil {
		c.OnTrim(dropped)
	}
	return turns
}

// SetContext sets the local model's context in tokens (0 unknown).
func (c *Client) SetContext(n int) { c.context = n }

// SetNoThinking asks a local reasoning model to answer without thinking
// first, where the server supports it (LM Studio, Ollama: reasoning_effort
// "none").
func (c *Client) SetNoThinking(on bool) {
	if c.local != nil {
		c.local.noThinking.Store(on)
	}
}

// SetMaxTokens limits a local model's answer (0: no limit), so a model
// that repeats itself stops.
// WithMaxTokens limits the answer of the requests made with ctx, for
// clients shared by goroutines (SetMaxTokens is the client's own limit).
func WithMaxTokens(ctx context.Context, n int) context.Context {
	return context.WithValue(ctx, maxTokensKey{}, n)
}

type maxTokensKey struct{}

func (c *Client) SetMaxTokens(n int) {
	if c.local != nil {
		c.local.maxTokens = n
	}
}

// SetTemperature fixes a local model's sampling temperature (0: the most
// likely words, as translation wants); the Claude backend keeps its own.
func (c *Client) SetTemperature(t float64) {
	if c.local != nil {
		c.local.temperature = t
	}
}

// Embed turns texts into vectors (local servers only).
func (c *Client) Embed(ctx context.Context, texts []string) ([][]float32, error) {
	if c.local == nil {
		return nil, errors.New("embeddings need a local model server")
	}
	return c.local.embed(ctx, c.Model, texts)
}

// New makes a client; apiKey "" leaves the credentials to the SDK.
func New(apiKey, model string) *Client {
	if model == "" {
		model = DefaultModel
	}
	opts := []option.RequestOption{}
	if apiKey != "" {
		opts = append(opts, option.WithAPIKey(apiKey))
	}
	opts = append(opts, TestOptions...)
	return &Client{c: anthropic.NewClient(opts...), Model: model}
}

// fallbackModels can re-serve a refused request with server-side fallbacks.
var fallbackModels = map[string]bool{
	"claude-opus-5-5": true, "claude-opus-5": true, "claude-sonnet-5-5": true,
	"claude-fable-5-2": true, "claude-fable-5-1": true,
}

// Ask sends the conversation and streams the reply: onText (may be nil)
// gets each piece of text as it arrives. effort is low, medium or high.
// It returns the whole reply.
func (c *Client) Ask(ctx context.Context, system string, turns []Turn, effort string, onText func(string)) (string, error) {
	return c.ask(ctx, system, turns, effort, nil, onText)
}

// AskJSON asks for a reply that follows the JSON schema (structured
// outputs) and decodes it into out.
func (c *Client) AskJSON(ctx context.Context, system string, turns []Turn, effort string, schema map[string]any, out any) error {
	if c.local != nil {
		defer c.done()
		return c.local.askJSON(ctx, c.Model, system, c.fitted(system, turns), schema, out, c.OnThinking)
	}
	text, err := c.ask(ctx, system, turns, effort, schema, nil)
	if err != nil {
		return err
	}
	if err := json.Unmarshal([]byte(text), out); err != nil {
		return fmt.Errorf("Claude's reply is not the JSON asked for: %w", err)
	}
	return nil
}

func (c *Client) ask(ctx context.Context, system string, turns []Turn, effort string, schema map[string]any, onText func(string)) (string, error) {
	if c.local != nil {
		defer c.done()
		return c.local.ask(ctx, c.Model, system, c.fitted(system, turns), onText, c.OnThinking)
	}
	msgs := make([]anthropic.BetaMessageParam, 0, len(turns))
	for _, t := range turns {
		b := anthropic.NewBetaTextBlock(t.Text)
		if t.User {
			blocks := []anthropic.BetaContentBlockParamUnion{}
			for _, img := range t.Images {
				blocks = append(blocks, anthropic.NewBetaImageBlock(anthropic.BetaBase64ImageSourceParam{
					Data: base64.StdEncoding.EncodeToString(img), MediaType: anthropic.BetaBase64ImageSourceMediaType(imageType(img))}))
			}
			msgs = append(msgs, anthropic.NewBetaUserMessage(append(blocks, b)...))
		} else {
			msgs = append(msgs, anthropic.BetaMessageParam{OfAssistant: &anthropic.BetaAssistantMessageParam{
				Content: []anthropic.BetaContentBlockParamUnion{b}}})
		}
	}
	p := anthropic.BetaMessageNewParams{
		Model:     anthropic.Model(c.Model),
		MaxTokens: 64000,
		Messages:  msgs,
		// follow-up questions resend the files: the cache makes them cheap
		CacheControl: anthropic.NewBetaCacheControlEphemeralParam(),
	}
	if system != "" {
		p.System = []anthropic.BetaTextBlockParam{{Text: system}}
	}
	if effort != "" {
		p.OutputConfig.Effort = anthropic.BetaOutputConfigEffort(effort)
	}
	if schema != nil {
		p.OutputConfig.Format = anthropic.BetaJSONOutputFormatParam{Schema: schema}
	}
	if fallbackModels[c.Model] {
		// a request a safety classifier declines is re-served by a model
		// the API picks for the category, instead of just stopping
		p.Betas = []anthropic.AnthropicBeta{anthropic.AnthropicBetaServerSideFallback2026_07_01}
		p.Fallbacks = anthropic.BetaFallbacksParamOfDefault()
	}
	stream := c.c.Beta.Messages.NewStreaming(ctx, p)
	defer stream.Close()
	msg := anthropic.BetaMessage{}
	for stream.Next() {
		ev := stream.Current()
		if err := msg.Accumulate(ev); err != nil {
			return "", err
		}
		if onText == nil {
			continue
		}
		if d, ok := ev.AsAny().(anthropic.BetaRawContentBlockDeltaEvent); ok {
			if t, ok := d.Delta.AsAny().(anthropic.BetaTextDelta); ok {
				onText(t.Text)
			}
		}
	}
	if err := stream.Err(); err != nil {
		return "", friendly(err)
	}
	if msg.StopReason == anthropic.BetaStopReasonRefusal {
		return "", ErrRefused
	}
	var sb strings.Builder
	for _, b := range msg.Content {
		if t, ok := b.AsAny().(anthropic.BetaTextBlock); ok {
			sb.WriteString(t.Text)
		}
	}
	return strings.TrimSpace(sb.String()), nil
}

// friendly turns API errors into the errors above, keeping the details.
func friendly(err error) error {
	var apierr *anthropic.Error
	if !errors.As(err, &apierr) {
		return err
	}
	switch {
	case apierr.StatusCode == http.StatusUnauthorized || apierr.StatusCode == http.StatusForbidden:
		return fmt.Errorf("%w: %v", ErrAuth, err)
	case apierr.StatusCode == http.StatusTooManyRequests || apierr.StatusCode == http.StatusPaymentRequired:
		return fmt.Errorf("%w: %v", ErrLimit, err)
	case apierr.StatusCode == 529 || apierr.Type() == "overloaded_error":
		return fmt.Errorf("%w: %v", ErrBusy, err)
	}
	return err
}

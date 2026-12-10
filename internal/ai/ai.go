// Package ai talks to Claude through the Anthropic API.
//
// Credentials, first match wins: the key given to New (TwinFM keeps it in
// the system keyring), then what the SDK finds by itself: ANTHROPIC_API_KEY,
// ANTHROPIC_AUTH_TOKEN, or the profile of `ant auth login`.
package ai

import (
	"context"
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

// Turn is one message of a conversation.
type Turn struct {
	User bool
	Text string
}

// Client sends requests to one model.
type Client struct {
	c     anthropic.Client
	Model string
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
	msgs := make([]anthropic.BetaMessageParam, 0, len(turns))
	for _, t := range turns {
		b := anthropic.NewBetaTextBlock(t.Text)
		if t.User {
			msgs = append(msgs, anthropic.NewBetaUserMessage(b))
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

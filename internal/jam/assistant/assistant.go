// Package assistant is the session assistant's client: one stateless request
// to a session's assistant model per call — the duty's fixed instruction and
// the call's input — on the provider its assistant spec names, with the
// spec's credential, within the duty's timeout. Every call is recorded as an
// assistant session event of the session, and every failure (a timeout, a
// transport or provider error, an answer the duty can't parse) is an error,
// never a guess, so a duty fails open. It never logs a credential or a
// message body. See metafore/books/architecture/usage/jam/session-assistant.md.
package assistant

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"time"

	"github.com/aethons-tools/cove/internal/jam/assistantspec"
)

// ErrNoAssistant is Call's error when the session has no assistant spec, or
// its spec doesn't turn the duty on: nothing is called or recorded.
var ErrNoAssistant = errors.New("assistant: the session has no assistant for this duty")

// CredResolver returns a credential's value by name (jam.CredResolver).
// Implementations never put the value in an error.
type CredResolver interface {
	Resolve(name string) (string, error)
}

// Client calls sessions' assistants. Specs, Creds and Record are required.
type Client struct {
	// Specs resolves a session's assistant spec at each call (nil = none).
	Specs func(actorID string) (*assistantspec.Spec, error)
	Creds CredResolver
	// Record stores raw, a call's event, as a session event of actorID
	// observed at at.
	Record func(actorID string, at time.Time, raw []byte) error
	HTTP   *http.Client     // nil = http.DefaultClient
	Log    *slog.Logger     // nil = slog.Default()
	Now    func() time.Time // nil = time.Now
	// BaseURL replaces every provider's scheme and host (tests); "" = the
	// provider's own.
	BaseURL string
}

// Request is one call: Duty is one of the assistantspec duties, Instruction
// its fixed instruction (the same for every session, so the provider can
// cache it), and Input what this call is about.
type Request struct {
	Duty        string
	Instruction string
	Input       string
	MaxTokens   int // 0 = defaultMaxTokens
}

// defaultMaxTokens bounds an answer: a duty's answer is short, but a model
// that thinks spends its thinking from the same budget.
const defaultMaxTokens = 4096

// Usage is a call's tokens, as the provider reports them.
type Usage struct {
	InputTokens   int64 `json:"input_tokens"`
	OutputTokens  int64 `json:"output_tokens"`
	CacheRead     int64 `json:"cache_read_input_tokens"`
	CacheCreation int64 `json:"cache_creation_input_tokens"`
}

// event is a call's session event.
type event struct {
	Type    string          `json:"type"`    // "cove"
	Subtype string          `json:"subtype"` // "assistant"
	Duty    string          `json:"duty"`
	Result  json.RawMessage `json:"result,omitempty"`
	Usage   Usage           `json:"usage"`
	CostUSD float64         `json:"cost_usd"`
	MS      int64           `json:"ms"`
	Error   string          `json:"error,omitempty"`
}

// Call makes req for actorID's session and returns parse's reading of the
// answer's text. Any failure is an error, logged at WARN with the session and
// the duty; parse's own error makes the answer unparseable. Whatever the
// outcome, a call that was made is recorded (Client.Record) with its result
// or error, tokens, cost and duration. ErrNoAssistant is neither logged nor
// recorded.
func Call[T any](ctx context.Context, c *Client, actorID string, req Request, parse func(answer string) (T, error)) (T, error) {
	var zero T
	now := c.now()
	start := now()
	spec, err := c.Specs(actorID)
	if err == nil && (spec == nil || !dutyOn(spec.Duties, req.Duty)) {
		return zero, ErrNoAssistant
	}
	ev := event{Type: "cove", Subtype: "assistant", Duty: req.Duty}
	var out T
	if err != nil {
		err = fmt.Errorf("resolving the assistant spec: %w", err)
	} else {
		var text string
		text, ev.Usage, err = c.ask(ctx, *spec, req)
		ev.CostUSD = Cost(spec.Model.ID, ev.Usage)
		if err == nil {
			if out, err = parse(text); err != nil {
				err = errors.New("unparseable answer")
			} else if ev.Result, err = json.Marshal(out); err != nil {
				err = errors.New("unrecordable result")
			}
		}
	}
	ev.MS = now().Sub(start).Milliseconds()
	if err != nil {
		ev.Result, ev.Error = nil, err.Error()
		c.log().Warn("assistant call failed", "session", actorID, "duty", req.Duty, "error", ev.Error)
	}
	if raw, merr := json.Marshal(ev); merr == nil {
		if rerr := c.Record(actorID, start, raw); rerr != nil {
			c.log().Warn("assistant call not recorded", "session", actorID, "duty", req.Duty, "error", rerr.Error())
		}
	}
	if err != nil {
		return zero, err
	}
	return out, nil
}

// dutyOn reports whether duties turns duty on.
func dutyOn(d assistantspec.Duties, duty string) bool {
	switch duty {
	case assistantspec.DutyTriage:
		return d.Triage
	case assistantspec.DutyFocus:
		return d.Focus
	case assistantspec.DutyLinks:
		return d.Links
	}
	return false
}

func (c *Client) now() func() time.Time {
	if c.Now != nil {
		return c.Now
	}
	return time.Now
}

func (c *Client) log() *slog.Logger {
	if c.Log != nil {
		return c.Log
	}
	return slog.Default()
}

func (c *Client) http() *http.Client {
	if c.HTTP != nil {
		return c.HTTP
	}
	return http.DefaultClient
}

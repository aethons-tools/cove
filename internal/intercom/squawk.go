// Package intercom is Jam's durable, append-only squawk Log: one envelope
// (Squawk{From, To[], Body, …}) for all comms, backed by Postgres in serve (an
// in-memory Log serves tests). A Target's Reach (Internal/External) decides whether it's delivered
// in-band (a cove reads its inbox) or later rendered onto a human surface by an
// adapter. This package is stdlib-only and imports nothing from internal/jam;
// Jam consumes it. Single-node (the serve process is the sole writer).
package intercom

import (
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"time"
)

// Target addresses a participant or conduit.
//
//	actor:<coveID>  — an internal Jam cove (Reach Internal; delivered in-band)
//	human:<name>    — an external human (Reach External; rendered by an adapter)
//	channel:<name>  — a shared conduit (a ticket thread, a chat channel)
type Target struct {
	Kind string `json:"kind"`
	Ref  string `json:"ref"`
}

func (t Target) String() string { return t.Kind + ":" + t.Ref }

func validKind(k string) bool { return k == "actor" || k == "human" || k == "channel" }

func (t Target) valid() bool { return validKind(t.Kind) && t.Ref != "" }

// LegacySquawk is one immutable Log entry.
type LegacySquawk struct {
	Seq     int64     `json:"seq"` // monotonic append order; assigned at Append, 0 before
	ID      string    `json:"id"`
	From    Target    `json:"from"`
	To      []Target  `json:"to"`
	Body    string    `json:"body"`
	At      time.Time `json:"at"`
	Project string    `json:"project,omitempty"`
	ReplyTo string    `json:"reply_to,omitempty"`
	// ContentType says how Body is meant to be read: ContentMarkdown (the
	// default, assigned by Prepare when empty) or ContentPlain, which every
	// surface shows literally — never interpreted as markdown.
	ContentType string `json:"content_type"`
}

// The squawk content types (MIME). Markdown is the default; plain text is the
// opt-out for text that would render badly as markdown.
const (
	ContentMarkdown = "text/markdown"
	ContentPlain    = "text/plain"
)

// ValidContentType reports whether ct is an allowed content type ("" counts,
// meaning the default).
func ValidContentType(ct string) bool {
	return ct == "" || ct == ContentMarkdown || ct == ContentPlain
}

func (m LegacySquawk) validate() error {
	if m.Body == "" {
		return fmt.Errorf("intercom: empty body")
	}
	if !m.From.valid() {
		return fmt.Errorf("intercom: invalid from %q", m.From.String())
	}
	if len(m.To) == 0 {
		return fmt.Errorf("intercom: empty to")
	}
	if !ValidContentType(m.ContentType) {
		return fmt.Errorf("intercom: unsupported content type %q", m.ContentType)
	}
	for _, t := range m.To {
		if !t.valid() {
			return fmt.Errorf("intercom: invalid to %q", t.String())
		}
	}
	return nil
}

// Reach classifies a Target for delivery.
type Reach int

const (
	Internal Reach = iota // delivered in-band (a cove reads its inbox); never touches an adapter
	External              // rendered onto a surface by an adapter
)

// Classify is the structural reach rule, correct for every target kind that
// exists today: actor → Internal, human → External, channel → External (a
// channel may be rendered on an external surface, such as Discord). Per-channel
// internal/external resolution — for a future agent-only channel — is deferred
// to when such a channel type exists (it will take a directory lookup then).
func Classify(t Target) Reach {
	if t.Kind == "actor" {
		return Internal
	}
	return External
}

// newID returns a time-sortable, unique id: zero-padded UnixNano + a random
// suffix, so append order equals lexical id order.
func newID(at time.Time) string {
	b := make([]byte, 8)
	_, _ = rand.Read(b)
	return fmt.Sprintf("%020d-%s", at.UnixNano(), hex.EncodeToString(b))
}

// Package assistantspec holds the assistant-spec wire types — the named
// description of a session assistant, the small model Jam runs beside a
// session — and its one validator (Validate). It is a leaf (it imports only
// the modelspec leaf, for the provider-env rules); internal/jam aliases these
// types and owns storage and the Jam meaning of a principal.
package assistantspec

import "time"

// Spec is a named description of a session assistant: the model Jam calls
// for it, the credential (BY NAME — never a value) and provider it calls it
// with, and which of its duties are on. A model-spec names at most one
// (modelspec.Spec.Assistant). It never carries a secret value.
type Spec struct {
	Name      string    `json:"name"                    yaml:"name"`
	Model     Model     `json:"model"                   yaml:"model"`
	Principal Principal `json:"principal"               yaml:"principal"`
	Provider  string    `json:"provider"                yaml:"provider"` // anthropic | vertex | bedrock
	// ProviderEnv is non-secret provider settings (e.g. the Vertex region),
	// under the same rules as a model-spec's claude.provider-env.
	ProviderEnv map[string]string `json:"provider-env,omitempty"   yaml:"provider-env,omitempty"`
	Duties      Duties            `json:"duties"                   yaml:"duties"`
	Timeouts    Timeouts          `json:"timeouts,omitzero"        yaml:"timeouts,omitempty"`
	Note        string            `json:"note,omitempty"           yaml:"note,omitempty"`
	// OperatorNotes is free markdown for operators only.
	OperatorNotes string `json:"operator_notes,omitempty" yaml:"operator-notes,omitempty"`
}

// Model is the model Jam calls.
type Model struct {
	ID string `json:"id" yaml:"id"`
}

// Principal names the credential Jam calls the model with: a serve-config
// credential name, never the subscription pool.
type Principal struct {
	Credential string `json:"credential" yaml:"credential"`
}

// The duties an assistant can have.
const (
	DutyTriage = "triage" // decide whether an inbound message wakes the session
	DutyFocus  = "focus"  // keep the session's focus line current
	DutyLinks  = "links"  // mark up references in the session's outbound messages
)

// Duties says which duties are on; at least one is.
type Duties struct {
	Triage bool `json:"triage,omitempty" yaml:"triage,omitempty"`
	Focus  bool `json:"focus,omitempty"  yaml:"focus,omitempty"`
	Links  bool `json:"links,omitempty"  yaml:"links,omitempty"`
}

// Any reports whether at least one duty is on.
func (d Duties) Any() bool { return d.Triage || d.Focus || d.Links }

// Timeouts bound each duty's call, as durations ("3s"); empty is the duty's
// default (DefaultTimeout).
type Timeouts struct {
	Triage string `json:"triage,omitempty" yaml:"triage,omitempty"`
	Focus  string `json:"focus,omitempty"  yaml:"focus,omitempty"`
	Links  string `json:"links,omitempty"  yaml:"links,omitempty"`
}

// The bounds of a duty's timeout.
const (
	MinTimeout = 500 * time.Millisecond
	MaxTimeout = 10 * time.Second
)

// DefaultTimeout is a duty's timeout when the spec sets none: 10s for focus,
// 3s for triage and links (a message waits on those).
func DefaultTimeout(duty string) time.Duration {
	if duty == DutyFocus {
		return 10 * time.Second
	}
	return 3 * time.Second
}

// Timeout is duty's timeout: the spec's, else DefaultTimeout. A value
// Validate would refuse reads as the default.
func (s Spec) Timeout(duty string) time.Duration {
	raw := map[string]string{DutyTriage: s.Timeouts.Triage, DutyFocus: s.Timeouts.Focus, DutyLinks: s.Timeouts.Links}[duty]
	if d, err := time.ParseDuration(raw); err == nil && d >= MinTimeout && d <= MaxTimeout {
		return d
	}
	return DefaultTimeout(duty)
}

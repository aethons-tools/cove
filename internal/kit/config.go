// Package kit holds the kit-facing types Jam shares across packages: a studio
// kit's secret demands (SecretConfig, IsReservedSecretName), its MCP servers
// (mcp.go), and the tracker blocks Jam's runtime.requisitioner reads
// (LinearTracker, GitHubTracker, GitLabTracker, StateMap), which a project.yml requisitioner
// block also holds.
package kit

import (
	"fmt"
	"net"
	"net/url"
	"strings"

	"github.com/aethons-tools/cove/internal/ticketkey"
)

// SecretConfig is a kit's *demand* for a secret (keyed by its env var name in a
// secrets map): a name plus a human description of its purpose. How the value is
// produced is a machine-side concern (see internal/usersecret) — a kit never
// carries a resolver command.
type SecretConfig struct {
	Description string `yaml:"description" json:"description"`
}

// LinearTracker wires the Requisitioner to one Linear team.
type LinearTracker struct {
	Team             string `yaml:"team,omitempty" json:"team,omitempty"`
	PollInterval     string `yaml:"poll-interval,omitempty" json:"poll_interval,omitempty"`
	ClassLabelPrefix string `yaml:"class-label-prefix,omitempty" json:"class_label_prefix,omitempty"`
	// DispatchLabelPrefix gates which ready issues the Requisitioner
	// raises a cove for: only issues carrying a label with this prefix. Defaults
	// to "dispatch:" (presence-only; the value after the prefix is unused).
	DispatchLabelPrefix string   `yaml:"dispatch-label-prefix,omitempty" json:"dispatch_label_prefix,omitempty"`
	States              StateMap `yaml:"states,omitempty" json:"states,omitzero"`
	// Secrets is still parsed so an existing serve config keeps its shape; Jam
	// does not read it (the tracker token comes from the requisitioner's connection).
	Secrets map[string]SecretConfig `yaml:"secrets,omitempty" json:"-"`
}

// GitHubTracker wires the Requisitioner to one GitHub repo's Issues. Unlike
// Linear, Done is not a lifecycle role — a closed issue IS done — so States
// reuses StateMap but only the five non-terminal roles (ready, in-progress,
// in-review, needs-input, blocked) are required; States.Done is ignored.
type GitHubTracker struct {
	Repo             string `yaml:"repo,omitempty" json:"repo,omitempty"` // "owner/name"; required (githubissues.NewJam validates it)
	PollInterval     string `yaml:"poll-interval,omitempty" json:"poll_interval,omitempty"`
	ClassLabelPrefix string `yaml:"class-label-prefix,omitempty" json:"class_label_prefix,omitempty"`
	// DispatchLabelPrefix gates which ready issues the Requisitioner raises a
	// studio for (presence-only; default "dispatch:", applied by
	// githubissues.NewJam).
	DispatchLabelPrefix string   `yaml:"dispatch-label-prefix,omitempty" json:"dispatch_label_prefix,omitempty"`
	States              StateMap `yaml:"states,omitempty" json:"states,omitzero"`
	// Secrets is still parsed so an existing serve config keeps its shape; Jam
	// does not read it (the tracker token comes from the requisitioner's connection).
	Secrets map[string]SecretConfig `yaml:"secrets,omitempty" json:"-"`
}

// GitLabTracker wires the Requisitioner to one GitLab project's Issues. As
// with GitHub, a closed issue is done: States needs only the five
// non-terminal labels, and States.Done is ignored. Check validates it.
type GitLabTracker struct {
	// URL is the GitLab instance; "" = DefaultGitLabURL.
	URL string `yaml:"url,omitempty" json:"url,omitempty"`
	// Project is the project's full path, "group/name" or
	// "group/subgroup/name"; required.
	Project             string   `yaml:"project,omitempty" json:"project,omitempty"`
	ClassLabelPrefix    string   `yaml:"class-label-prefix,omitempty" json:"class_label_prefix,omitempty"`
	DispatchLabelPrefix string   `yaml:"dispatch-label-prefix,omitempty" json:"dispatch_label_prefix,omitempty"`
	States              StateMap `yaml:"states,omitempty" json:"states,omitzero"`
}

// DefaultGitLabURL is a GitLabTracker's URL when it sets none.
const DefaultGitLabURL = "https://gitlab.com"

// BaseURL is the tracker's instance URL, with the default applied.
func (g GitLabTracker) BaseURL() string {
	if u := strings.TrimSpace(g.URL); u != "" {
		return u
	}
	return DefaultGitLabURL
}

// Host is the instance's host, lowercased, with its port unless it is the
// scheme's default (so https://gitlab.com:443 is gitlab.com); an IPv6 host
// keeps its brackets ([::1]:8443). "" when the URL does not parse.
func (g GitLabTracker) Host() string {
	u, err := url.Parse(g.BaseURL())
	if err != nil {
		return ""
	}
	host, port := strings.ToLower(u.Hostname()), u.Port()
	if port == "" || u.Scheme == "https" && port == "443" || u.Scheme == "http" && port == "80" {
		if strings.Contains(host, ":") {
			return "[" + host + "]"
		}
		return host
	}
	return net.JoinHostPort(host, port)
}

// Check validates the block; field prefixes its refusals (e.g.
// "requisitioner.gitlab"). The url is an http or https URL with a host and
// no userinfo, query or fragment (its refusal never echoes it); the
// project a full path (ticketkey.ValidProject), and the five non-terminal
// state labels are set.
func (g GitLabTracker) Check(field string) error {
	if err := CheckGitLabURL(field+".url", g.URL); err != nil {
		return err
	}
	if err := ticketkey.ValidProject(strings.TrimSpace(g.Project)); err != nil {
		return fmt.Errorf("%s.project: %w", field, err)
	}
	for _, s := range []struct{ name, label string }{
		{"ready", g.States.Ready}, {"in-progress", g.States.InProgress}, {"in-review", g.States.InReview},
		{"needs-input", g.States.NeedsInput}, {"blocked", g.States.Blocked},
	} { // done = the issue is closed: no label
		if strings.TrimSpace(s.label) == "" {
			return fmt.Errorf("%s.states.%s is required", field, s.name)
		}
	}
	return nil
}

// CheckGitLabURL validates a GitLab instance's URL (field names it in the
// refusal, which never echoes it): "" (gitlab.com), or an http or https URL
// with a host and no userinfo, query or fragment.
func CheckGitLabURL(field, raw string) error {
	if raw == "" {
		return nil
	}
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return fmt.Errorf("%s must be an http or https URL", field)
	}
	if u.User != nil || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" {
		// a userinfo token would sit in project.yml and be echoed back
		return fmt.Errorf("%s must not carry a user, password, query or fragment (the token is the connection's cred)", field)
	}
	return nil
}

// StateMap binds the lifecycle roles to a tracker's real state names (Linear)
// or status labels (GitHub, GitLab).
type StateMap struct {
	Ready      string `yaml:"ready,omitempty" json:"ready,omitempty"`
	InProgress string `yaml:"in-progress,omitempty" json:"in_progress,omitempty"`
	InReview   string `yaml:"in-review,omitempty" json:"in_review,omitempty"`
	Done       string `yaml:"done,omitempty" json:"done,omitempty"`
	NeedsInput string `yaml:"needs-input,omitempty" json:"needs_input,omitempty"`
	Blocked    string `yaml:"blocked,omitempty" json:"blocked,omitempty"`
}

// reservedSecretNames are well-known subsystem secret names a studio kit may
// not declare as a general secret demand (internal/studio rejects them).
var reservedSecretNames = map[string]bool{
	"GOOGLE_APPLICATION_CREDENTIALS_JSON": true,
}

// IsReservedSecretName reports whether n is a reserved subsystem secret name.
// Exported so other packages (internal/studio build-arg validation) can reject
// collisions without duplicating the set.
func IsReservedSecretName(n string) bool { return reservedSecretNames[n] }

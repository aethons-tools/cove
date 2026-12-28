package jam

// The tracker blocks a project's requisitioner block held before its
// cutover (work-cutover.md): Jam no longer reads a tracker, and serve
// refuses to start while a project still names one, so it reads them only
// to name what it refuses.

import (
	"github.com/aethons-tools/cove/internal/kit"
)

// LinearBlock wires the Requisitioner to one Linear team.
type LinearBlock struct {
	Team             string `yaml:"team,omitempty" json:"team,omitempty"`
	PollInterval     string `yaml:"poll-interval,omitempty" json:"poll_interval,omitempty"`
	ClassLabelPrefix string `yaml:"class-label-prefix,omitempty" json:"class_label_prefix,omitempty"`
	// DispatchLabelPrefix gates which ready issues the Requisitioner
	// raises a cove for: only issues carrying a label with this prefix. Defaults
	// to "dispatch:" (presence-only; the value after the prefix is unused).
	DispatchLabelPrefix string   `yaml:"dispatch-label-prefix,omitempty" json:"dispatch_label_prefix,omitempty"`
	States              StateMap `yaml:"states,omitempty" json:"states,omitzero"`
}

// GitHubBlock wires the Requisitioner to one GitHub repo's Issues. Unlike
// Linear, Done is not a lifecycle role — a closed issue IS done — so States
// reuses StateMap but only the five non-terminal roles (ready, in-progress,
// in-review, needs-input, blocked) are required; States.Done is ignored.
type GitHubBlock struct {
	Repo             string `yaml:"repo,omitempty" json:"repo,omitempty"` // "owner/name"
	PollInterval     string `yaml:"poll-interval,omitempty" json:"poll_interval,omitempty"`
	ClassLabelPrefix string `yaml:"class-label-prefix,omitempty" json:"class_label_prefix,omitempty"`
	// DispatchLabelPrefix gates which ready issues the Requisitioner raised a
	// studio for (presence-only; default "dispatch:").
	DispatchLabelPrefix string   `yaml:"dispatch-label-prefix,omitempty" json:"dispatch_label_prefix,omitempty"`
	States              StateMap `yaml:"states,omitempty" json:"states,omitzero"`
}

// GitLabBlock wires the Requisitioner to one GitLab project's Issues. As
// with GitHub, a closed issue is done: States needs only the five
// non-terminal labels, and States.Done is ignored.
type GitLabBlock struct {
	// URL is the GitLab instance; "" = kit.DefaultGitLabURL.
	URL string `yaml:"url,omitempty" json:"url,omitempty"`
	// Project is the project's full path, "group/name" or
	// "group/subgroup/name"; required.
	Project             string   `yaml:"project,omitempty" json:"project,omitempty"`
	ClassLabelPrefix    string   `yaml:"class-label-prefix,omitempty" json:"class_label_prefix,omitempty"`
	DispatchLabelPrefix string   `yaml:"dispatch-label-prefix,omitempty" json:"dispatch_label_prefix,omitempty"`
	States              StateMap `yaml:"states,omitempty" json:"states,omitzero"`
}

// BaseURL is the tracker's instance URL, with the default applied.
func (g GitLabBlock) BaseURL() string { return kit.GitLabBaseURL(g.URL) }

// Host is the instance's host as kit.GitLabHost gives it.
func (g GitLabBlock) Host() string { return kit.GitLabHost(g.URL) }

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

package webhook

import (
	"cmp"
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/aethons-tools/cove/internal/signal"
	"github.com/aethons-tools/cove/internal/ticketkey"
)

// glPayload is the part of a GitLab Merge Request or Pipeline Hook a signal
// can hold; the rest is never decoded.
type glPayload struct {
	Project *struct {
		PathWithNamespace string `json:"path_with_namespace"`
	} `json:"project"`
	ObjectAttributes struct {
		IID        int    `json:"iid"`
		Action     string `json:"action"`
		UpdatedAt  string `json:"updated_at"`
		Ref        string `json:"ref"`
		SHA        string `json:"sha"`
		Status     string `json:"status"`
		CreatedAt  string `json:"created_at"`
		FinishedAt string `json:"finished_at"`
	} `json:"object_attributes"`
	MergeRequest *struct {
		IID int `json:"iid"`
	} `json:"merge_request"`
}

// glMergeRequestActions are a Merge Request Hook's actions as the gitlab
// block spells them; GitLab sends approval and approved (and unapproval and
// unapproved) for the same change.
var glMergeRequestActions = map[string]string{
	"open": "opened", "update": "updated", "approval": "approved", "approved": "approved",
	"unapproval": "unapproved", "unapproved": "unapproved", "merge": "merged", "close": "closed", "reopen": "reopened",
}

// reduceGitLab reduces a GitLab Merge Request Hook or Pipeline Hook to its
// gitlab block (signal-format.md#the-blocks), which names its merge request
// by mr. Any other hook, an Issue Hook and a Note Hook among them, publishes
// nothing: Jam reads no tracker.
func reduceGitLab(h http.Header, body []byte) (signal.Signal, bool, error) {
	hook := strings.TrimSpace(h.Get("X-Gitlab-Event"))
	if hook == "" {
		return signal.Signal{}, false, fmt.Errorf("%w: no X-Gitlab-Event", ErrPayload)
	}
	hook = strings.TrimPrefix(hook, "Confidential ")
	switch hook {
	case "Merge Request Hook", "Pipeline Hook":
	default:
		return signal.Signal{}, false, nil
	}
	var p glPayload
	if err := json.Unmarshal(body, &p); err != nil {
		return signal.Signal{}, false, fmt.Errorf("%w: %v", ErrPayload, err)
	}
	if p.Project == nil || ticketkey.ValidProject(p.Project.PathWithNamespace) != nil {
		return signal.Signal{}, false, fmt.Errorf("%w: no project", ErrPayload)
	}
	a := p.ObjectAttributes
	g := &signal.GitLab{Project: strings.ToLower(p.Project.PathWithNamespace)}
	at := a.UpdatedAt
	switch hook {
	case "Merge Request Hook":
		if a.IID < 1 {
			return signal.Signal{}, false, fmt.Errorf("%w: no merge request", ErrPayload)
		}
		g.Event, g.MR = "merge_request", glMR(g.Project, a.IID)
		g.Action = cmp.Or(glMergeRequestActions[a.Action], a.Action)
	case "Pipeline Hook":
		if a.SHA == "" {
			return signal.Signal{}, false, fmt.Errorf("%w: no pipeline sha", ErrPayload)
		}
		g.Event, g.SHA, g.Status = "pipeline", a.SHA, a.Status
		g.Ref = strings.TrimPrefix(a.Ref, "refs/heads/")
		if mr := p.MergeRequest; mr != nil && mr.IID > 0 {
			g.MR = glMR(g.Project, mr.IID)
		}
		at = cmp.Or(a.FinishedAt, a.CreatedAt)
	}
	id, err := glDelivery(h)
	if err != nil {
		return signal.Signal{}, false, err
	}
	return signal.Signal{ID: id, GitLab: g, At: glTime(at)}, true, nil
}

// glMR is a merge request's key: its project's full path, !, and its iid,
// acme/ops/app!7.
func glMR(project string, iid int) string {
	return project + "!" + strconv.Itoa(iid)
}

// glDelivery is the signal id for a GitLab webhook: its Idempotency-Key,
// the same across retries, or on an older GitLab its X-Gitlab-Event-UUID.
func glDelivery(h http.Header) (string, error) {
	if strings.TrimSpace(h.Get("Idempotency-Key")) != "" {
		return delivery(signal.SourceGitLab, h, "Idempotency-Key")
	}
	return delivery(signal.SourceGitLab, h, "X-Gitlab-Event-UUID")
}

// glTime parses a GitLab payload time: RFC 3339, or the
// "2006-01-02 15:04:05 UTC" a note hook sends. The zero time when neither.
func glTime(s string) time.Time {
	if t := firstTime(s); !t.IsZero() {
		return t
	}
	if t, err := time.Parse("2006-01-02 15:04:05 MST", s); err == nil {
		return t
	}
	return time.Time{}
}

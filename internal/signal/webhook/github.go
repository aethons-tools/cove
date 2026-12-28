package webhook

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"

	"github.com/aethons-tools/cove/internal/signal"
)

// ghPayload is the part of a GitHub webhook a signal can hold; the rest is
// never decoded.
type ghPayload struct {
	Action     string `json:"action"`
	Number     int    `json:"number"`
	Ref        string `json:"ref"`
	After      string `json:"after"`
	SHA        string `json:"sha"`
	State      string `json:"state"`
	UpdatedAt  string `json:"updated_at"`
	Repository *struct {
		FullName string `json:"full_name"`
	} `json:"repository"`
	PullRequest *ghPull `json:"pull_request"`
	Issue       *struct {
		Number      int       `json:"number"`
		PullRequest *struct{} `json:"pull_request"`
	} `json:"issue"`
	Review *struct {
		State       string `json:"state"`
		SubmittedAt string `json:"submitted_at"`
	} `json:"review"`
	Comment *struct {
		UpdatedAt string `json:"updated_at"`
	} `json:"comment"`
	HeadCommit *struct {
		Timestamp string `json:"timestamp"`
	} `json:"head_commit"`
	CheckSuite *ghCheck `json:"check_suite"`
	CheckRun   *struct {
		ghCheck
		CompletedAt string   `json:"completed_at"`
		StartedAt   string   `json:"started_at"`
		CheckSuite  *ghCheck `json:"check_suite"`
	} `json:"check_run"`
}

type ghPull struct {
	Number    int    `json:"number"`
	State     string `json:"state"`
	Merged    bool   `json:"merged"`
	UpdatedAt string `json:"updated_at"`
	Head      struct {
		Ref string `json:"ref"`
		SHA string `json:"sha"`
	} `json:"head"`
}

type ghCheck struct {
	HeadBranch   string   `json:"head_branch"`
	HeadSHA      string   `json:"head_sha"`
	Status       string   `json:"status"`
	Conclusion   string   `json:"conclusion"`
	UpdatedAt    string   `json:"updated_at"`
	PullRequests []ghPull `json:"pull_requests"`
}

// reduceGitHub reduces a GitHub webhook to its github block
// (signal-format.md#the-blocks).
func reduceGitHub(h http.Header, body []byte) (signal.Signal, bool, error) {
	event := strings.TrimSpace(h.Get("X-GitHub-Event"))
	if event == "" {
		return signal.Signal{}, false, fmt.Errorf("%w: no X-GitHub-Event", ErrPayload)
	}
	if event == "ping" || event == "issues" {
		return signal.Signal{}, false, nil // an issue names nothing Jam reads: Jam reads no tracker
	}
	var p ghPayload
	if err := json.Unmarshal(body, &p); err != nil {
		return signal.Signal{}, false, fmt.Errorf("%w: %v", ErrPayload, err)
	}
	if p.Repository == nil || p.Repository.FullName == "" {
		// An organization or app event: no repository to name.
		return signal.Signal{}, false, nil
	}
	id, err := delivery(signal.SourceGitHub, h, "X-GitHub-Delivery")
	if err != nil {
		return signal.Signal{}, false, err
	}
	g := &signal.GitHub{Repo: p.Repository.FullName, Event: event, Action: p.Action}
	s := signal.Signal{ID: id, GitHub: g}
	pull := func(pr *ghPull) {
		g.Number, g.Ref, g.SHA = pr.Number, pr.Head.Ref, pr.Head.SHA
	}
	check := func(c *ghCheck) {
		g.Ref, g.SHA = c.HeadBranch, c.HeadSHA
		if c.Conclusion != "" {
			g.Conclusion = c.Conclusion
		} else {
			g.State = c.Status
		}
		for _, pr := range c.PullRequests {
			g.Numbers = append(g.Numbers, pr.Number)
		}
	}
	switch event {
	case "pull_request":
		if pr := p.PullRequest; pr != nil {
			pull(pr)
			g.State = pr.State
			if pr.Merged {
				g.State = "merged"
			}
			s.At = firstTime(pr.UpdatedAt)
		}
	case "pull_request_review":
		if pr := p.PullRequest; pr != nil {
			pull(pr)
		}
		if r := p.Review; r != nil {
			g.State = r.State
			s.At = firstTime(r.SubmittedAt)
		}
	case "pull_request_review_comment":
		if pr := p.PullRequest; pr != nil {
			pull(pr)
		}
		if c := p.Comment; c != nil {
			s.At = firstTime(c.UpdatedAt)
		}
	case "issue_comment":
		// A comment on a pull request's conversation; one on an issue
		// names nothing Jam reads: Jam reads no tracker.
		i := p.Issue
		if i == nil || i.PullRequest == nil {
			return signal.Signal{}, false, nil
		}
		g.Number = i.Number
		if c := p.Comment; c != nil {
			s.At = firstTime(c.UpdatedAt)
		}
	case "push":
		g.Ref = trimRef(p.Ref)
		g.SHA = p.After
		if hc := p.HeadCommit; hc != nil {
			s.At = firstTime(hc.Timestamp)
		}
	case "check_suite":
		if c := p.CheckSuite; c != nil {
			check(c)
			s.At = firstTime(c.UpdatedAt)
		}
	case "check_run":
		if c := p.CheckRun; c != nil {
			check(&c.ghCheck)
			if c.CheckSuite != nil {
				g.Ref = c.CheckSuite.HeadBranch
			}
			s.At = firstTime(c.CompletedAt, c.StartedAt)
		}
	case "status":
		// GitHub's status payload names no pull requests, so numbers
		// stays empty: a consumer matches the sha.
		g.SHA, g.State = p.SHA, p.State
		s.At = firstTime(p.UpdatedAt)
	default:
		// Any other repository event names its repository, event and
		// action, and a number when it has one.
		g.Number = p.Number
	}
	return s, true, nil
}

// trimRef is a git ref without refs/heads/ or refs/tags/.
func trimRef(ref string) string {
	for _, p := range []string{"refs/heads/", "refs/tags/"} {
		if r, ok := strings.CutPrefix(ref, p); ok {
			return r
		}
	}
	return ref
}

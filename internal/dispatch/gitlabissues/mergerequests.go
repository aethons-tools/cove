package gitlabissues

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/aethons-tools/cove/internal/ticketkey"
)

// Merge requests, their approvals, and their head pipeline, as the PR
// watcher reads them
// (metafore/books/architecture/usage/jam/pr-watcher.md#what-it-reads, as
// request COV-744 adds it): any project on the instance the token can
// read, not only the tracker's.

// ErrNoMergeRequest is a merge request GitLab doesn't show the token: none
// with that iid, or a project it can't read.
var ErrNoMergeRequest = errors.New("gitlabissues: no such merge request")

// ErrNoPipeline is a pipeline GitLab doesn't show the token: none with that
// id, or a project it can't read (a fork's, say). Unlike ErrNoMergeRequest,
// the merge request is still readable.
var ErrNoPipeline = errors.New("gitlabissues: no such pipeline")

// The states of a merge request; GitLab's opened and locked are open.
const (
	MergeRequestOpen   = "open"
	MergeRequestMerged = "merged"
	MergeRequestClosed = "closed"
)

// User is a GitLab account.
type User struct {
	ID       int64
	Username string
}

// MergeRequest is a merge request's state: open, merged or closed, and By
// who merged or closed it (zero while open, or when GitLab names nobody).
// SHA is its head commit, and Pipeline the head pipeline GitLab names for
// it (nil: none).
type MergeRequest struct {
	IID      int
	Title    string
	State    string
	By       User
	WebURL   string
	SHA      string
	Pipeline *Pipeline
}

// Pipeline is a pipeline: its project's id, its commit, its status
// (created, waiting_for_resource, preparing, pending, running, success,
// failed, canceling, canceled, skipped, manual, scheduled, …), and its page.
type Pipeline struct {
	ID        int64
	ProjectID int64
	SHA       string
	Status    string
	WebURL    string
}

// Job is one job of a pipeline, its latest run (a retried one is left out).
type Job struct {
	Name         string
	Status       string
	AllowFailure bool
}

// NewReader builds a Client that reads merge requests only, on the GitLab
// instance at baseURL (no tracker project). No network call is made.
func NewReader(baseURL, token string, httpc *http.Client) (*Client, error) {
	api, err := apiURL(baseURL)
	if err != nil {
		return nil, err
	}
	if token == "" {
		return nil, fmt.Errorf("gitlabissues: empty token")
	}
	if httpc == nil {
		httpc = http.DefaultClient
	}
	return &Client{http: httpc, token: token, api: api}, nil
}

// WebURL is the instance's URL, as its merge requests' pages start.
func (c *Client) WebURL() string { return strings.TrimSuffix(c.api, "/api/v4") }

type glUser struct {
	ID       int64  `json:"id"`
	Username string `json:"username"`
}

func (u *glUser) user() User {
	if u == nil {
		return User{}
	}
	return User{ID: u.ID, Username: u.Username}
}

type glPipeline struct {
	ID        int64  `json:"id"`
	ProjectID int64  `json:"project_id"`
	SHA       string `json:"sha"`
	Status    string `json:"status"`
	WebURL    string `json:"web_url"`
}

func (p glPipeline) pipeline() Pipeline {
	return Pipeline{ID: p.ID, ProjectID: p.ProjectID, SHA: p.SHA, Status: p.Status, WebURL: p.WebURL}
}

// getMR GETs u into out, a 404 as missing.
func (c *Client) getMR(ctx context.Context, u string, missing error, out any) error {
	code, h, raw, err := c.send(ctx, http.MethodGet, u, nil)
	if err != nil {
		return err
	}
	if rl := rateLimit(code, h, time.Now()); rl != nil {
		return rl
	}
	if code == http.StatusNotFound {
		return fmt.Errorf("gitlabissues: GET %s: %w", u, missing)
	}
	if code != http.StatusOK {
		return fmt.Errorf("gitlabissues: GET %s: http %d: %s", u, code, c.bodyText(raw))
	}
	return json.Unmarshal(raw, out)
}

// mrURL is the API URL of path under merge request iid of project (its
// full path).
func (c *Client) mrURL(project string, iid int, path string) (string, error) {
	if err := ticketkey.ValidProject(project); err != nil {
		return "", fmt.Errorf("gitlabissues: %w", err)
	}
	return c.api + "/projects/" + url.PathEscape(project) + "/merge_requests/" + strconv.Itoa(iid) + path, nil
}

// MergeRequest reads merge request iid of project (its full path).
func (c *Client) MergeRequest(ctx context.Context, project string, iid int) (MergeRequest, error) {
	u, err := c.mrURL(project, iid, "")
	if err != nil {
		return MergeRequest{}, err
	}
	var mr struct {
		IID          int         `json:"iid"`
		Title        string      `json:"title"`
		State        string      `json:"state"` // opened, closed, locked, merged
		WebURL       string      `json:"web_url"`
		SHA          string      `json:"sha"`
		MergeUser    *glUser     `json:"merge_user"`
		MergedBy     *glUser     `json:"merged_by"` // deprecated for merge_user
		ClosedBy     *glUser     `json:"closed_by"`
		HeadPipeline *glPipeline `json:"head_pipeline"`
	}
	if err := c.getMR(ctx, u, ErrNoMergeRequest, &mr); err != nil {
		return MergeRequest{}, err
	}
	out := MergeRequest{IID: mr.IID, Title: mr.Title, State: MergeRequestOpen, WebURL: mr.WebURL, SHA: mr.SHA}
	switch mr.State {
	case "merged":
		out.State, out.By = MergeRequestMerged, mr.MergeUser.user()
		if out.By.ID == 0 {
			out.By = mr.MergedBy.user()
		}
	case "closed":
		out.State, out.By = MergeRequestClosed, mr.ClosedBy.user()
	}
	if p := mr.HeadPipeline; p != nil && p.ID > 0 {
		pl := p.pipeline()
		out.Pipeline = &pl
	}
	return out, nil
}

// MergeRequestApprovers lists the users who approve merge request iid of
// project now.
func (c *Client) MergeRequestApprovers(ctx context.Context, project string, iid int) ([]User, error) {
	u, err := c.mrURL(project, iid, "/approvals")
	if err != nil {
		return nil, err
	}
	var a struct {
		ApprovedBy []struct {
			User *glUser `json:"user"`
		} `json:"approved_by"`
	}
	if err := c.getMR(ctx, u, ErrNoMergeRequest, &a); err != nil {
		return nil, err
	}
	var out []User
	for _, b := range a.ApprovedBy {
		if b.User != nil && b.User.ID != 0 {
			out = append(out, b.User.user())
		}
	}
	return out, nil
}

// pipelineURL is the API URL of path under pipeline id of project (its
// numeric id or its full path).
func (c *Client) pipelineURL(project string, id int64, path string) (string, error) {
	if _, err := strconv.ParseInt(project, 10, 64); err != nil {
		if err := ticketkey.ValidProject(project); err != nil {
			return "", fmt.Errorf("gitlabissues: %w", err)
		}
	}
	return c.api + "/projects/" + url.PathEscape(project) + "/pipelines/" + strconv.FormatInt(id, 10) + path, nil
}

// Pipeline reads pipeline id of project (its numeric id or full path).
func (c *Client) Pipeline(ctx context.Context, project string, id int64) (Pipeline, error) {
	u, err := c.pipelineURL(project, id, "")
	if err != nil {
		return Pipeline{}, err
	}
	var p glPipeline
	if err := c.getMR(ctx, u, ErrNoPipeline, &p); err != nil {
		return Pipeline{}, err
	}
	return p.pipeline(), nil
}

// PipelineJobs lists the jobs of pipeline id of project (its numeric id or
// full path), every page up to the page cap.
func (c *Client) PipelineJobs(ctx context.Context, project string, id int64) ([]Job, error) {
	u, err := c.pipelineURL(project, id, "/jobs?"+url.Values{"per_page": {"100"}}.Encode())
	if err != nil {
		return nil, err
	}
	var out []Job
	_, err = c.getPages(ctx, u, func(raw []byte) error {
		var page []struct {
			Name         string `json:"name"`
			Status       string `json:"status"`
			AllowFailure bool   `json:"allow_failure"`
		}
		if err := json.Unmarshal(raw, &page); err != nil {
			return err
		}
		for _, j := range page {
			out = append(out, Job{Name: j.Name, Status: j.Status, AllowFailure: j.AllowFailure})
		}
		return nil
	})
	return out, err
}

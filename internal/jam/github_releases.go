package jam

// github_releases.go: putting a file on a GitHub pre-release with a repos:
// entry's publish connection (books.md, "Publishing a public book"). It reads
// the credential and passes the connection's rate-limit gate as GitHubCommits
// does, but never uses the entry's read-only connection: contents: write also
// allows pushing commits and tags.

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/aethons-tools/cove/internal/tracker"
)

// ReleaseAssets puts a file on a release of a project's repository.
type ReleaseAssets interface {
	// PutReleaseAsset makes sure repo has a pre-release tagged tag (creating it on the default branch,
	// with a body saying Jam publishes it), and replaces its asset name with data.
	PutReleaseAsset(ctx context.Context, repo ProjectRepo, tag, name string, data []byte) error
}

// GitHubError is GitHub's refusal of a call: its status and message.
type GitHubError struct {
	Status  int
	Message string
}

func (e *GitHubError) Error() string {
	return fmt.Sprintf("github: HTTP %d: %s", e.Status, e.Message)
}

// GitHubReleases is ReleaseAssets on GitHub's API, with the credential of the
// repos: entry's publish connection, through its gate.
type GitHubReleases struct {
	Store   Store
	Creds   CredResolver
	Gates   *tracker.Gates // each connection's rate-limit gate; nil: none
	API     string         // "" = https://api.github.com
	Uploads string         // "" = https://uploads.github.com
	HTTP    *http.Client   // nil = a client with a 30s timeout
}

type ghRelease struct {
	ID     int64 `json:"id"`
	Assets []struct {
		ID   int64  `json:"id"`
		Name string `json:"name"`
	} `json:"assets"`
}

// PutReleaseAsset implements ReleaseAssets: it GETs the release tagged tag,
// creating it as a pre-release on a 404 (so releases/latest never answers
// it), deletes its asset name, and uploads data in its place.
func (g *GitHubReleases) PutReleaseAsset(ctx context.Context, repo ProjectRepo, tag, name string, data []byte) error {
	if repo.Publish == "" {
		return errNoPublish
	}
	c, ok := g.Store.GetConnection(repo.Publish)
	if !ok || c.Status != StatusLive || c.Kind != "github" {
		return fmt.Errorf("the repos: entry %s's publish connection %s is %w", repo.Repo, repo.Publish, errRepoConnection)
	}
	tok, err := g.Creds.Resolve(c.CredName)
	if err != nil {
		return fmt.Errorf("resolving %s's credential: %w", c.Name, err)
	}
	put := func(ctx context.Context) error { return g.put(ctx, repo.Repo, tag, name, data, tok) }
	if g.Gates == nil {
		return put(ctx)
	}
	return g.Gates.For(string(c.ID)).TryDo(ctx, tracker.PriorityBooks, tracker.KindGitHub, put)
}

func (g *GitHubReleases) put(ctx context.Context, repo, tag, name string, data []byte, tok string) error {
	var rel ghRelease
	err := g.call(ctx, tok, http.MethodGet, g.api()+"/repos/"+repo+"/releases/tags/"+url.PathEscape(tag), "", nil, &rel)
	if ge, ok := errors.AsType[*GitHubError](err); ok && ge.Status == http.StatusNotFound {
		rel = ghRelease{}
		body, _ := json.Marshal(map[string]any{
			"tag_name":   tag,
			"name":       "Help manual (published by Jam)",
			"prerelease": true,
			"body":       "Jam publishes the public books' exports here, one asset a book. Don't edit or delete it.",
		})
		err = g.call(ctx, tok, http.MethodPost, g.api()+"/repos/"+repo+"/releases", "application/json", body, &rel)
	}
	if err != nil {
		return err
	}
	for _, a := range rel.Assets {
		if a.Name != name {
			continue
		}
		if err := g.call(ctx, tok, http.MethodDelete, fmt.Sprintf("%s/repos/%s/releases/assets/%d", g.api(), repo, a.ID), "", nil, nil); err != nil {
			return err
		}
	}
	up := fmt.Sprintf("%s/repos/%s/releases/%d/assets?name=%s", g.uploads(), repo, rel.ID, url.QueryEscape(name))
	return g.call(ctx, tok, http.MethodPost, up, "application/json", data, nil)
}

func (g *GitHubReleases) api() string {
	if g.API == "" {
		return "https://api.github.com"
	}
	return strings.TrimRight(g.API, "/")
}

func (g *GitHubReleases) uploads() string {
	if g.Uploads == "" {
		return "https://uploads.github.com"
	}
	return strings.TrimRight(g.Uploads, "/")
}

// call sends one request with token tok. A rate limit is a
// *tracker.RateLimitError; another refusal is a *GitHubError.
func (g *GitHubReleases) call(ctx context.Context, tok, method, u, contentType string, body []byte, out any) error {
	var rd io.Reader
	if body != nil {
		rd = bytes.NewReader(body)
	}
	req, err := http.NewRequestWithContext(ctx, method, u, rd)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+tok)
	req.Header.Set("Accept", "application/vnd.github+json")
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	hc := g.HTTP
	if hc == nil {
		hc = &http.Client{Timeout: 30 * time.Second}
	}
	resp, err := hc.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode/100 != 2 {
		raw, _ := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
		if resp.StatusCode == http.StatusForbidden || resp.StatusCode == http.StatusTooManyRequests {
			if rl := tracker.GitHubRateLimit(resp.StatusCode, resp.Header, raw, time.Now()); rl != nil {
				return rl
			}
		}
		var m struct {
			Message string `json:"message"`
		}
		_ = json.Unmarshal(raw, &m)
		if m.Message == "" {
			m.Message = http.StatusText(resp.StatusCode)
		}
		return &GitHubError{Status: resp.StatusCode, Message: m.Message}
	}
	if out == nil {
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 1<<20))
		return nil
	}
	return json.NewDecoder(io.LimitReader(resp.Body, 16<<20)).Decode(out)
}

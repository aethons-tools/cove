package jam

// github_branch_files.go: committing a file to a branch of a repos: entry's
// repository with its publish connection (books.md, "Publishing a public
// book"). It reads the credential and passes the connection's rate-limit gate
// as a tracker call does, but never uses the entry's read-only connection:
// contents: write also allows pushing to main.
//
// A branch, not a release asset: a repository with immutable releases locks a
// release once it's published, so no release can be refreshed in place.

import (
	"bytes"
	"context"
	"encoding/base64"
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

// BranchFiles puts a file on a branch of a project's repository.
type BranchFiles interface {
	// PutBranchFile commits data as the file name at the root of repo's
	// branch, creating the branch when it's missing; the branch's other
	// files stay. An unchanged file makes no commit.
	PutBranchFile(ctx context.Context, repo ProjectRepo, branch, name string, data []byte) error
}

// GitHubError is GitHub's refusal of a call: the call ("POST /repos/…"), its
// status, and its message with the details GitHub gave.
type GitHubError struct {
	Call    string
	Status  int
	Message string
}

func (e *GitHubError) Error() string {
	if e.Call == "" {
		return fmt.Sprintf("github: HTTP %d: %s", e.Status, e.Message)
	}
	return fmt.Sprintf("github: %s: HTTP %d: %s", e.Call, e.Status, e.Message)
}

// GitHubBranchFiles is BranchFiles on GitHub's git data API, with the
// credential of the repos: entry's publish connection, through its gate.
type GitHubBranchFiles struct {
	Store Store
	Creds CredResolver
	Gates *tracker.Gates // each connection's rate-limit gate; nil: none
	API   string         // "" = https://api.github.com
	HTTP  *http.Client   // nil = a client with a 30s timeout
}

// branchPutTries is how many times PutBranchFile builds its commit when the
// branch moves under it (another book's publish won the race).
const branchPutTries = 3

// PutBranchFile implements BranchFiles.
func (g *GitHubBranchFiles) PutBranchFile(ctx context.Context, repo ProjectRepo, branch, name string, data []byte) error {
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
	put := func(ctx context.Context) error {
		var err error
		for range branchPutTries {
			if err = g.put(ctx, repo.Repo, branch, name, data, tok); !errors.Is(err, errBranchMoved) {
				return err
			}
		}
		return err
	}
	if g.Gates == nil {
		return put(ctx)
	}
	return g.Gates.For(string(c.ID)).TryDo(ctx, tracker.PriorityBooks, tracker.KindGitHub, put)
}

// errBranchMoved is a ref update GitHub refused because the branch is no
// longer where put read it.
var errBranchMoved = errors.New("the branch moved")

type ghSHA struct {
	SHA string `json:"sha"`
}

// put reads branch's head, commits a tree that is the head's with name set to
// data on top of it, and moves the branch there without force, so a publish
// that raced it fails as errBranchMoved instead of dropping its file.
func (g *GitHubBranchFiles) put(ctx context.Context, repo, branch, name string, data []byte, tok string) error {
	base := g.api() + "/repos/" + repo + "/git"
	var head struct {
		Object ghSHA `json:"object"`
	}
	err := g.call(ctx, tok, http.MethodGet, base+"/ref/heads/"+url.PathEscape(branch), "", nil, &head)
	exists := err == nil
	if ge, ok := errors.AsType[*GitHubError](err); ok && ge.Status == http.StatusNotFound {
		err = nil
	}
	if err != nil {
		return err
	}
	var parentTree string
	if exists {
		var commit struct {
			Tree ghSHA `json:"tree"`
		}
		if err := g.call(ctx, tok, http.MethodGet, base+"/commits/"+head.Object.SHA, "", nil, &commit); err != nil {
			return err
		}
		parentTree = commit.Tree.SHA
	}
	var blob ghSHA
	if err := g.post(ctx, tok, base+"/blobs", map[string]any{"content": base64.StdEncoding.EncodeToString(data), "encoding": "base64"}, &blob); err != nil {
		return err
	}
	treeReq := map[string]any{"tree": []map[string]any{{"path": name, "mode": "100644", "type": "blob", "sha": blob.SHA}}}
	if parentTree != "" {
		treeReq["base_tree"] = parentTree
	}
	var tr ghSHA
	if err := g.post(ctx, tok, base+"/trees", treeReq, &tr); err != nil {
		return err
	}
	if tr.SHA == parentTree {
		return nil
	}
	parents := []string{}
	if exists {
		parents = append(parents, head.Object.SHA)
	}
	var commit ghSHA
	msg := "Publish " + name + "\n\nJam publishes the public books' exports here, one file a book. Don't push to this branch."
	if err := g.post(ctx, tok, base+"/commits", map[string]any{"message": msg, "tree": tr.SHA, "parents": parents}, &commit); err != nil {
		return err
	}
	if exists {
		body, _ := json.Marshal(map[string]any{"sha": commit.SHA, "force": false})
		err = g.call(ctx, tok, http.MethodPatch, base+"/refs/heads/"+url.PathEscape(branch), "application/json", body, nil)
	} else {
		err = g.post(ctx, tok, base+"/refs", map[string]any{"ref": "refs/heads/" + branch, "sha": commit.SHA}, nil)
	}
	if ge, ok := errors.AsType[*GitHubError](err); ok && refMoved(ge) {
		return fmt.Errorf("%w: %w", errBranchMoved, err)
	}
	return err
}

// refMoved is whether GitHub refused a ref update because the ref isn't
// where put read it: not a fast-forward, created meanwhile, or deleted
// meanwhile. Another 422, such as a ruleset's, isn't worth a retry.
func refMoved(ge *GitHubError) bool {
	if ge.Status != http.StatusUnprocessableEntity {
		return false
	}
	m := strings.ToLower(ge.Message)
	return strings.Contains(m, "fast forward") || strings.Contains(m, "already exists") || strings.Contains(m, "does not exist")
}

// post sends v as JSON.
func (g *GitHubBranchFiles) post(ctx context.Context, tok, u string, v, out any) error {
	body, err := json.Marshal(v)
	if err != nil {
		return err
	}
	return g.call(ctx, tok, http.MethodPost, u, "application/json", body, out)
}

func (g *GitHubBranchFiles) api() string {
	if g.API == "" {
		return "https://api.github.com"
	}
	return strings.TrimRight(g.API, "/")
}

// call sends one request with token tok. A rate limit is a
// *tracker.RateLimitError; another refusal is a *GitHubError.
func (g *GitHubBranchFiles) call(ctx context.Context, tok, method, u, contentType string, body []byte, out any) error {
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
			Message string            `json:"message"`
			Errors  []json.RawMessage `json:"errors"`
		}
		_ = json.Unmarshal(raw, &m)
		if m.Message == "" {
			m.Message = http.StatusText(resp.StatusCode)
		}
		if d := ghErrorDetails(m.Errors); d != "" {
			m.Message += " (" + d + ")"
		}
		return &GitHubError{Call: method + " " + strings.TrimPrefix(u, g.api()), Status: resp.StatusCode, Message: m.Message}
	}
	if out == nil {
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 1<<20))
		return nil
	}
	return json.NewDecoder(io.LimitReader(resp.Body, 16<<20)).Decode(out)
}

// ghErrorDetails joins the entries of a GitHub error's errors list, which
// says what a 422 "Validation Failed" rejected: each a string, or an object
// with a message or a resource, field and code.
func ghErrorDetails(errs []json.RawMessage) string {
	var out []string
	for _, raw := range errs {
		var str string
		if json.Unmarshal(raw, &str) == nil {
			out = append(out, str)
			continue
		}
		var e struct {
			Resource string `json:"resource"`
			Field    string `json:"field"`
			Code     string `json:"code"`
			Message  string `json:"message"`
		}
		if json.Unmarshal(raw, &e) != nil {
			continue
		}
		if e.Message != "" {
			out = append(out, e.Message)
			continue
		}
		var parts []string
		for _, p := range []string{e.Resource, e.Field, e.Code} {
			if p != "" {
				parts = append(parts, p)
			}
		}
		if len(parts) > 0 {
			out = append(out, strings.Join(parts, " "))
		}
	}
	return strings.Join(out, "; ")
}

// errRepoConnection is a repos: entry whose connection isn't a live github
// connection: a configuration problem, not GitHub's.
var errRepoConnection = errors.New("not a live github connection")

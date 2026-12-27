package jam

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/aethons-tools/cove/internal/books"
	"github.com/aethons-tools/cove/internal/books/anchors"
	"github.com/aethons-tools/cove/internal/signal"
	"github.com/aethons-tools/cove/internal/tracker"
)

// MaxBooksImportBytes caps an import's bundle (books.md, "The import").
const MaxBooksImportBytes = 64 << 20

// CommitChecker answers where a commit stands in a project's repository,
// which an import checks before it replaces the project's books.
type CommitChecker interface {
	// OnDefaultBranch reports whether commit is on repo's default branch.
	OnDefaultBranch(ctx context.Context, repo ProjectRepo, commit string) (bool, error)
	// Descends reports whether commit is base or a descendant of it.
	Descends(ctx context.Context, repo ProjectRepo, base, commit string) (bool, error)
}

// BooksImport serves POST /squawks/books/import: a session's import of a
// checkout's metafore/ into its project's books, requests, and map
// (metafore/books/architecture/usage/jam/books.md, "The import"). An import
// replaces the project's records in one go, or, refused, changes nothing.
type BooksImport struct {
	store   Store
	books   books.Store
	commits CommitChecker
	bus     signal.Bus // nil: no books signal
	locks   *BooksLocks
	log     *slog.Logger

	// Requests, when set, tells the conversation of each request an import
	// converted from protophor's format what didn't convert as written
	// (BookRequests.TellConverted).
	Requests *BookRequests
}

// NewBooksImport returns the import route's handler. bus, when set, takes a
// `books` signal for each import that changes a project's records. locks
// is the projects' books locks, shared with the other writers of the books
// (nil: the import's own).
func NewBooksImport(store Store, bs books.Store, commits CommitChecker, bus signal.Bus, locks *BooksLocks, log *slog.Logger) *BooksImport {
	if log == nil {
		log = slog.Default()
	}
	if locks == nil {
		locks = &BooksLocks{}
	}
	return &BooksImport{store: store, books: bs, commits: commits, bus: bus, locks: locks, log: log}
}

// BooksImportResult is a successful import's answer.
type BooksImportResult struct {
	Commit   string `json:"commit"`
	Changed  bool   `json:"changed"`
	Books    int    `json:"books"`
	Requests int    `json:"requests"`
	Map      bool   `json:"map"`
	// Notes says what didn't convert as written, when the import was in
	// protophor's format and Jam converted it to marks.
	Notes []string `json:"notes,omitempty"`
}

// booksImportRefusal is a refused import's answer, with the findings of a
// 422.
type booksImportRefusal struct {
	Error    string          `json:"error"`
	Findings []books.Finding `json:"findings,omitempty"`
}

// Handle serves POST /squawks/books/import for inst's session.
func (b *BooksImport) Handle(w http.ResponseWriter, r *http.Request, inst Instance) {
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", "POST")
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	refuse := func(code int, findings []books.Finding, format string, args ...any) {
		writeJSON(w, code, booksImportRefusal{Error: fmt.Sprintf(format, args...), Findings: findings})
	}
	p, ok := b.store.GetProject(orDefaultProject(inst.Project))
	if !ok || p.Status == StatusRemoved {
		refuse(http.StatusForbidden, nil, "no project %q", inst.Project)
		return
	}
	if !slices.Contains(ImportersFor(b.store, string(p.ID)), inst.Role) {
		refuse(http.StatusForbidden, nil, "role %s may not import project %s's books: its books.importers doesn't list it", inst.Role, p.Name)
		return
	}
	if len(p.Repos) == 0 {
		refuse(http.StatusConflict, nil, "project %s has no repos: entry to check the commit against", p.Name)
		return
	}
	repo := p.Repos[0]

	var bundle books.Bundle
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, MaxBooksImportBytes)).Decode(&bundle); err != nil {
		if _, ok := errors.AsType[*http.MaxBytesError](err); ok {
			refuse(http.StatusRequestEntityTooLarge, nil, "the import is over %d MiB", MaxBooksImportBytes>>20)
			return
		}
		refuse(http.StatusBadRequest, nil, "invalid bundle: %v", err)
		return
	}
	set, findings, err := books.SetOf(bundle)
	if err != nil {
		refuse(http.StatusBadRequest, nil, "invalid bundle: %v", err)
		return
	}
	if len(findings) > 0 {
		refuse(http.StatusUnprocessableEntity, findings, "the books or the map aren't valid")
		return
	}
	// A checkout in protophor's format converts to marks
	// (books-requests.md, "From protophor's format"); one whose request
	// can't be converted is refused, so the books are never half in each.
	var unconverted []anchors.Problem // what didn't convert as written
	original := set
	if books.NeedsConversion(set) {
		converted, problems := books.ConvertSet(set)
		unconverted = problems
		var refused []books.Finding
		for _, pr := range problems {
			if pr.Code == "bad-request" {
				refused = append(refused, books.Finding{Level: pr.Level, Code: pr.Code, Request: pr.Req, File: anchors.RequestsDir + "/" + pr.Req + "/" + anchors.RequestYML, Message: pr.Message})
			}
		}
		if len(refused) > 0 {
			refuse(http.StatusUnprocessableEntity, refused, "requests in protophor's format that Jam can't convert to marks")
			return
		}
		if books.NeedsConversion(converted) {
			refuse(http.StatusUnprocessableEntity, nil, "Jam can't convert the books from protophor's format to marks: some of it is left")
			return
		}
		set = converted
	}

	ctx := r.Context()
	// checkFailed refuses an import whose commit couldn't be checked: 409
	// when the repos: entry's connection can't be used, 429 with
	// Retry-After while its rate limit holds, else 502.
	checkFailed := func(err error) {
		if errors.Is(err, errRepoConnection) {
			refuse(http.StatusConflict, nil, "%v", err)
			return
		}
		if rl, ok := errors.AsType[*tracker.RateLimitError](err); ok {
			wait := rl.RetryAfter.Round(time.Second)
			if wait < rl.RetryAfter {
				wait += time.Second
			}
			w.Header().Set("Retry-After", strconv.Itoa(int(wait/time.Second)))
			refuse(http.StatusTooManyRequests, nil, "could not check commit %s against %s: %s's rate limit lifts in %s, at %s: try again then",
				set.Commit, repo.Repo, rl.Service, wait, time.Now().Add(wait).UTC().Format(time.RFC3339))
			return
		}
		b.log.Warn("books import: checking the commit failed", "project", p.Name, "repo", repo.Repo, "commit", set.Commit, "error", err.Error())
		refuse(http.StatusBadGateway, nil, "could not check commit %s against %s: %v", set.Commit, repo.Repo, err)
	}
	on, err := b.commits.OnDefaultBranch(ctx, repo, set.Commit)
	if err != nil {
		checkFailed(err)
		return
	}
	if !on {
		refuse(http.StatusConflict, nil, "commit %s is not on the default branch of %s", set.Commit, repo.Repo)
		return
	}
	// Jam's own Check, not the bundle's, goes with the set
	// (books-requests.md, "Check in Go").
	checked, states := books.Check(set)
	for i, rq := range set.Requests {
		if st, ok := states[rq.ID]; ok {
			set.Requests[i].Check = &st
		}
	}
	// The commit is checked against the last import's without the
	// project's lock, as that asks GitHub; the lock is taken to store, and
	// the store goes ahead only if the last import's commit is still the
	// one checked against. If another import landed meanwhile, the check
	// runs again against it.
	changed, stored := false, false
	for range maxEditTries {
		last, err := b.lastCommit(ctx, p)
		if err != nil {
			refuse(http.StatusInternalServerError, nil, "could not read the last import")
			return
		}
		if last != "" && last != set.Commit {
			ok, err := b.commits.Descends(ctx, repo, last, set.Commit)
			if err != nil {
				checkFailed(err)
				return
			}
			if !ok {
				refuse(http.StatusConflict, nil, "commit %s doesn't descend from the last import's commit, %s", set.Commit, last)
				return
			}
		}
		unlock, err := b.locks.Lock(ctx, string(p.ID))
		if err != nil {
			refuse(http.StatusServiceUnavailable, nil, "stopped %v", err)
			return
		}
		now, err := b.lastCommit(ctx, p)
		if err != nil { // lastCommit logged it
			unlock()
			refuse(http.StatusInternalServerError, nil, "could not read the last import")
			return
		}
		if now != last {
			unlock()
			continue
		}
		// One step, so a Check that fails to store leaves the import
		// unstored too, and its retry is a change that signals.
		changed, err = b.books.ReplaceChecked(ctx, string(p.ID), set, checked, states)
		unlock()
		if err != nil {
			b.log.Error("books import: storing failed", "project", p.Name, "commit", set.Commit, "error", err.Error())
			refuse(http.StatusInternalServerError, nil, "could not store the import")
			return
		}
		stored = true
		break
	}
	if !stored {
		refuse(http.StatusConflict, nil, "other imports kept landing while commit %s's was checked: try it again", set.Commit)
		return
	}
	b.log.Info("books imported", "project", p.Name, "session", inst.ActorID, "commit", set.Commit, "changed", changed)
	if changed && b.bus != nil {
		b.bus.Publish(signal.Signal{V: signal.Version, ID: "books:" + string(p.ID) + ":" + set.Commit, At: time.Now(), Source: signal.SourceBooks,
			Books: &signal.Books{Project: string(p.ID), Commit: set.Commit}})
	}
	var notes []string
	for _, pr := range unconverted {
		notes = append(notes, pr.Message)
	}
	if len(unconverted) > 0 {
		b.log.Warn("books import: converted to marks, not all as written", "project", p.Name, "commit", set.Commit, "notes", strings.Join(notes, "; "))
		if b.Requests != nil {
			b.Requests.TellConverted(p, original, unconverted)
		}
	}
	writeJSON(w, http.StatusOK, BooksImportResult{Commit: set.Commit, Changed: changed, Books: len(set.Books), Requests: len(set.Requests), Map: set.Map != nil, Notes: notes})
}

// lastCommit is the commit of p's last import: "" for none yet, or when an
// admin cleared it after the default branch's history was rewritten
// (books.md, "The import"). A failure is logged.
func (b *BooksImport) lastCommit(ctx context.Context, p Project) (string, error) {
	last, err := b.books.Commit(ctx, string(p.ID))
	if errors.Is(err, books.ErrNotFound) {
		return "", nil
	}
	if err != nil {
		b.log.Error("books import: reading the last import's commit failed", "project", p.Name, "error", err.Error())
	}
	return last, err
}

// GitHubCommits is the CommitChecker on GitHub's API: it reads a repo's
// default branch and compares commits with the credential of the repos:
// entry's connection, through the connection's rate-limit gate.
type GitHubCommits struct {
	Store Store
	Creds CredResolver
	Gates *tracker.Gates // each connection's rate-limit gate; nil: none
	API   string         // "" = https://api.github.com
	HTTP  *http.Client   // nil = a client with a 30s timeout
	Log   *slog.Logger   // nil = slog.Default()
}

func (g *GitHubCommits) log() *slog.Logger {
	if g.Log == nil {
		return slog.Default()
	}
	return g.Log
}

// errRepoConnection is a repos: entry whose connection isn't a live github
// connection: a configuration problem, not GitHub's.
var errRepoConnection = errors.New("not a live github connection")

// errNoCommit is a commit or ref GitHub doesn't have.
var errNoCommit = errors.New("github: no such commit")

// OnDefaultBranch implements CommitChecker.
func (g *GitHubCommits) OnDefaultBranch(ctx context.Context, repo ProjectRepo, commit string) (bool, error) {
	branch, err := g.DefaultBranch(ctx, repo)
	if err != nil {
		return false, err
	}
	return g.Descends(ctx, repo, commit, branch)
}

// DefaultBranch is what OnDefaultBranch uses: GitHub's repository's default_branch.
func (g *GitHubCommits) DefaultBranch(ctx context.Context, repo ProjectRepo) (string, error) {
	var r struct {
		DefaultBranch string `json:"default_branch"`
	}
	if err := g.get(ctx, repo, "", &r); err != nil {
		if errors.Is(err, errNoCommit) {
			return "", fmt.Errorf("github: no repository %s", repo.Repo)
		}
		return "", err
	}
	if r.DefaultBranch == "" {
		return "", fmt.Errorf("github: %s has no default branch", repo.Repo)
	}
	return r.DefaultBranch, nil
}

// Descends implements CommitChecker: GitHub's compare of base...commit is
// ahead or identical. A commit GitHub doesn't have descends from nothing.
func (g *GitHubCommits) Descends(ctx context.Context, repo ProjectRepo, base, commit string) (bool, error) {
	var c struct {
		Status string `json:"status"`
	}
	err := g.get(ctx, repo, "/compare/"+base+"..."+commit+"?per_page=1", &c)
	if errors.Is(err, errNoCommit) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return c.Status == "ahead" || c.Status == "identical", nil
}

// get GETs path under repo's API URL with its connection's credential,
// through the connection's gate at tracker.PriorityBooks. A rate limit is a
// *tracker.RateLimitError, which closes the gate; while the gate is closed,
// get answers one at once rather than wait, as an import is a session's
// call and the merge check retries on its own.
func (g *GitHubCommits) get(ctx context.Context, repo ProjectRepo, path string, out any) error {
	c, ok := g.Store.GetConnection(repo.Connection)
	if !ok || c.Status != StatusLive || c.Kind != "github" {
		return fmt.Errorf("the repos: entry's connection %s is %w", repo.Connection, errRepoConnection)
	}
	tok, err := g.Creds.Resolve(c.CredName)
	if err != nil {
		return fmt.Errorf("resolving %s's credential: %w", c.Name, err)
	}
	if g.Gates == nil {
		return g.send(ctx, repo, path, tok, out)
	}
	return g.Gates.For(string(c.ID)).TryDo(ctx, tracker.PriorityBooks, tracker.KindGitHub, func(ctx context.Context) error {
		return g.send(ctx, repo, path, tok, out)
	})
}

// send is get's request, with the connection's token.
func (g *GitHubCommits) send(ctx context.Context, repo ProjectRepo, path, tok string, out any) error {
	api := g.API
	if api == "" {
		api = "https://api.github.com"
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, strings.TrimRight(api, "/")+"/repos/"+repo.Repo+path, nil)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+tok)
	req.Header.Set("Accept", "application/vnd.github+json")
	hc := g.HTTP
	if hc == nil {
		hc = &http.Client{Timeout: 30 * time.Second}
	}
	resp, err := hc.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusForbidden || resp.StatusCode == http.StatusTooManyRequests {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
		if rl := tracker.GitHubRateLimit(resp.StatusCode, resp.Header, body, time.Now()); rl != nil {
			return rl
		}
	}
	switch {
	case resp.StatusCode == http.StatusNotFound || resp.StatusCode == http.StatusUnprocessableEntity:
		// GitHub answers 404 for a commit it doesn't have.
		return errNoCommit
	case resp.StatusCode/100 != 2:
		return fmt.Errorf("github: HTTP %d", resp.StatusCode)
	}
	return json.NewDecoder(io.LimitReader(resp.Body, 16<<20)).Decode(out)
}

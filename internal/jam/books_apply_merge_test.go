package jam

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/aethons-tools/cove/internal/books"
	"github.com/aethons-tools/cove/internal/books/anchors"
	"github.com/aethons-tools/cove/internal/ident"
	"github.com/aethons-tools/cove/internal/metafore/status"
	"github.com/aethons-tools/cove/internal/signal"
	"github.com/aethons-tools/cove/internal/tracker"
)

// fakeRepoFiles is a repository's pull request files, the commits on its
// default branch that change a manifest, and files at commits. Every
// commit is on the default branch unless offDefault.
type fakeRepoFiles struct {
	pulls       map[int][]string
	files       map[string]string // commit + ":" + path
	commits     []string          // the commits that change docs/help/.manifest, oldest first
	reads       []string          // the paths FileAt read
	fail        error             // PullFiles's error, while set
	listFail    error             // ManifestCommits's error, while set
	pullReads   int               // PullFiles calls
	afters      []string          // ManifestCommits's afters
	branchReads int               // DefaultBranch calls
	offDefault  bool
}

// calls is how many GitHub calls f has answered.
func (f *fakeRepoFiles) calls() int {
	return f.pullReads + len(f.afters) + len(f.reads) + f.branchReads
}

func (f *fakeRepoFiles) DefaultBranch(context.Context, ProjectRepo) (string, error) {
	f.branchReads++
	return "main", nil
}

const (
	mergeCommit = "c0ffee00c0ffee00c0ffee00c0ffee00c0ffee00"
	mergePR     = "https://github.com/acme/app/pull/5"
)

func (f *fakeRepoFiles) PullFiles(_ context.Context, _ ProjectRepo, n int) ([]string, error) {
	f.pullReads++
	if f.fail != nil {
		return nil, f.fail
	}
	return f.pulls[n], nil
}

func (f *fakeRepoFiles) ManifestCommits(_ context.Context, _ ProjectRepo, file, after string) ([]string, error) {
	f.afters = append(f.afters, after)
	if f.listFail != nil {
		return nil, f.listFail
	}
	if file != "docs/help/.manifest" || len(f.commits) == 0 {
		return nil, nil
	}
	i := slices.Index(f.commits, after)
	if i < 0 {
		return f.commits[len(f.commits)-1:], nil
	}
	return slices.Clone(f.commits[i+1:]), nil
}

func (f *fakeRepoFiles) OnDefaultBranch(context.Context, ProjectRepo, string) (bool, error) {
	return !f.offDefault, nil
}

func (f *fakeRepoFiles) FileAt(_ context.Context, _ ProjectRepo, commit, file string) ([]byte, error) {
	f.reads = append(f.reads, file)
	b, ok := f.files[commit+":"+file]
	if !ok {
		return nil, ErrNoRepoFile
	}
	return []byte(b), nil
}

// projectAs is a Store whose project p is as given.
type projectAs struct {
	Store
	p Project
}

func (s projectAs) GetProject(name string) (Project, bool) {
	if name == s.p.Name || name == string(s.p.ID) {
		return s.p, true
	}
	return s.Store.GetProject(name)
}

// GetConnection answers con_gh as the github connection gh.
func (s projectAs) GetConnection(id ident.ID) (Connection, bool) {
	if id == "con_gh" {
		return Connection{ID: id, Kind: "github", Name: "gh", Status: StatusLive}, true
	}
	return s.Store.GetConnection(id)
}

// mergeFixture is a reqFixture whose ACME-7 changes help/start.md, whose
// help book has its copy in acme/app at docs/help, and whose project reads
// acme/app with connection con_gh. ACME-7's unit has pull request 5.
type mergeFixture struct {
	*reqFixture
	repo  *fakeRepoFiles
	p     Project
	start string // start.md's hash with ACME-7 applied
}

func newMergeFixture(t *testing.T, state books.State) *mergeFixture {
	t.Helper()
	return newMergeFixtureOp(t, state, func(f *reqFixture) { f.change("ACME-7", "Hello.", "Hi.") })
}

// removesStart writes ACME-7 removing help/start.md.
func removesStart(f *reqFixture) {
	rev := anchors.PageRevisionID(f.page())
	f.write("ACME-7", func(e *books.RequestEdit) {
		e.Config = []byte("title: Seven\nchangelog: Says hi\nremoves:\n  help/start.md: " + rev + "\n")
	})
}

// newMergeFixtureOp is newMergeFixture with ACME-7 written by write; start
// is set only when ACME-7's export writes one file.
func newMergeFixtureOp(t *testing.T, state books.State, write func(*reqFixture)) *mergeFixture {
	t.Helper()
	f := &mergeFixture{reqFixture: newReqFixture(t), repo: &fakeRepoFiles{pulls: map[int][]string{}, files: map[string]string{}}}
	ctx := context.Background()
	f.p = f.project
	f.p.Repos = []ProjectRepo{{Repo: "acme/app", Connection: "con_gh"}}
	f.p.Books.Copies = map[string]BookCopy{"help": {Repo: "acme/app", Path: "docs/help"}}
	f.rq.Store = projectAs{Store: f.store, p: f.p}
	f.rq.Repos = f.repo
	f.create()
	write(f.reqFixture)
	f.ok(f.ticket, "/requests/ACME-7/propose", "")
	if state != books.Proposed {
		if _, err := f.rq.Approve(ctx, f.project, f.alicePerson(), "ACME-7", f.state("ACME-7").Version); err != nil {
			t.Fatal(err)
		}
		// What book_export answers for ACME-7 while it is approved or building.
		exp, err := (&BooksExport{books: f.books}).request(ctx, string(f.project.ID), f.p.Name, "ACME-7", f.p.Books.Copies)
		if err != nil || len(exp) != 1 {
			t.Fatalf("export = %+v, %v", exp, err)
		}
		if len(exp[0].Files) == 1 {
			f.start = exp[0].Files[0].Hash
		}
	}
	if state == books.Building {
		if _, err := f.books.SetRequestState(ctx, string(f.project.ID), "ACME-7", books.Building); err != nil {
			t.Fatal(err)
		}
	}
	for len(f.sigs) > 0 { // the moves' books signals
		<-f.sigs
	}
	return f
}

// merge has pull request 5 change files, with docs/help/.manifest holding
// lines at the merge commit, and the PR watcher observe it merged.
func (f *mergeFixture) merge(changed []string, lines ...string) {
	f.t.Helper()
	f.repo.pulls[5] = changed
	f.repo.files[mergeCommit+":docs/help/.manifest"] = "# " + books.ManifestHeader("acme", "help") + "\n" + strings.Join(lines, "\n") + "\n"
	ctx, now := context.Background(), time.Now()
	evs := []UnitEvent{
		NewUnitEvent(UnitSourceJam, now, UnitReportedData{State: ReportInReview, PR: mergePR}),
		NewUnitEvent("github", now, PRObservedData{URL: mergePR, Number: 5, Title: "Build", State: PRMerged, MergeCommit: mergeCommit}),
	}
	if _, err := f.units.Append(ctx, f.unit.ID, evs...); err != nil {
		f.t.Fatal(err)
	}
	f.rq.unitChanged(ctx, f.unit.ID)
}

// due makes pull request 5's merge due for its next check, as time passes.
func (f *mergeFixture) due() {
	f.rq.mu.Lock()
	defer f.rq.mu.Unlock()
	for _, c := range f.rq.merges {
		c.next = time.Time{}
	}
}

// count is how many of the work log's entries contain text.
func (f *mergeFixture) count(text string) int {
	n := 0
	for _, m := range f.log() {
		if strings.Contains(m.Body, text) {
			n++
		}
	}
	return n
}

var changedManifest = []string{"src/main.go", "docs/help/start.md", "docs/help/.manifest"}

func TestPRMergedAppliesAMatch(t *testing.T) {
	f := newMergeFixture(t, books.Building)
	ctx := context.Background()
	f.merge(changedManifest, "nav.md sha256:"+strings.Repeat("a", 64)+" 1 -", "start.md "+f.start+" 2 ACME-7")
	if got := f.state("ACME-7").State; got != books.Applied {
		t.Fatalf("ACME-7 is %s; want applied (work log %+v)", got, f.log())
	}
	if page := f.page(); strings.Contains(page, "ACME-7") || !strings.Contains(page, "Hi.") {
		t.Errorf("start.md = %q; want ACME-7's text in place", page)
	}
	revs, _ := f.books.Revisions(ctx, string(f.project.ID), "help", "start.md")
	if last := revs[len(revs)-1]; last.Request != "ACME-7" || last.Commit != mergeCommit {
		t.Errorf("last revision = %+v; want ACME-7's, at the merge commit", last)
	}
	f.signalled()
	if !f.posted("Jam applied request ACME-7, as pull request #5 merged") {
		t.Errorf("work log = %+v; want the apply", f.log())
	}
	// The merge isn't checked again: a sweep, or another signal, says nothing more.
	n := len(f.log())
	f.rq.sweepMerges(ctx)
	f.rq.unitChanged(ctx, f.unit.ID)
	if len(f.log()) != n {
		t.Errorf("work log = %+v; want nothing more said", f.log())
	}
}

func TestPRMergedLeavesAMismatch(t *testing.T) {
	f := newMergeFixture(t, books.Building)
	f.merge(changedManifest, "start.md sha256:"+strings.Repeat("b", 64)+" 2 ACME-7")
	if got := f.state("ACME-7").State; got != books.Building {
		t.Fatalf("ACME-7 is %s; want building", got)
	}
	if page := f.page(); !strings.Contains(page, "req=ACME-7") {
		t.Errorf("start.md = %q; want ACME-7's anchor kept", page)
	}
	if !f.posted("Jam didn't apply request ACME-7 when pull request #5 merged") || !f.posted("docs/help/.manifest's hash for start.md is sha256:bbbb") {
		t.Errorf("work log = %+v; want why", f.log())
	}
}

func TestPRMergedAppliesAnApprovedRequest(t *testing.T) {
	f := newMergeFixture(t, books.Approved)
	f.merge(changedManifest, "start.md "+f.start+" 2 ACME-7")
	if got := f.state("ACME-7").State; got != books.Applied {
		t.Errorf("ACME-7 is %s, work log %+v; want applied", got, f.log())
	}
}

func TestPRMergedLeavesARequestNotApproved(t *testing.T) {
	f := newMergeFixture(t, books.Proposed)
	f.merge(changedManifest, "start.md sha256:"+strings.Repeat("a", 64)+" 2 ACME-7")
	if got := f.state("ACME-7").State; got != books.Proposed {
		t.Fatalf("ACME-7 is %s; want proposed", got)
	}
	if !f.posted("it's proposed, not approved or building") {
		t.Errorf("work log = %+v; want why", f.log())
	}
}

func TestPRMergedNamingNoRequest(t *testing.T) {
	f := newMergeFixture(t, books.Building)
	n := len(f.log())
	f.merge(changedManifest, "start.md sha256:"+strings.Repeat("c", 64)+" 1 -")
	if got := f.state("ACME-7").State; got != books.Building || len(f.log()) != n {
		t.Errorf("ACME-7 is %s, work log %+v; want it left building, nothing said", got, f.log())
	}
}

// A pull request that doesn't change a copy's manifest isn't read further.
func TestPRMergedNotChangingAManifest(t *testing.T) {
	f := newMergeFixture(t, books.Building)
	f.merge([]string{"src/main.go"}, "start.md "+f.start+" 2 ACME-7")
	if got := f.state("ACME-7").State; got != books.Building || len(f.repo.reads) != 0 {
		t.Errorf("ACME-7 is %s after reading %v; want no manifest read", got, f.repo.reads)
	}
}

// Only the lines of files the pull request changed name requests: a line
// naming a request for a file it left alone isn't taken.
func TestPRMergedTakesOnlyChangedFiles(t *testing.T) {
	f := newMergeFixture(t, books.Building)
	f.merge([]string{"docs/help/nav.md", "docs/help/.manifest"}, "nav.md sha256:"+strings.Repeat("d", 64)+" 2 -", "start.md "+f.start+" 2 ACME-7")
	if got := f.state("ACME-7").State; got != books.Building || f.posted("pull request #5") {
		t.Errorf("ACME-7 is %s, work log %+v; want it left as it is, nothing said", got, f.log())
	}
}

// A rebase-merge's merge commit is the PR's last commit, which may change
// no manifest line: the PR's files, not the commit's parent, say what it
// built, so a request exported in an earlier commit of the PR applies.
func TestPRMergedReadsOnlyTheMergeCommit(t *testing.T) {
	f := newMergeFixture(t, books.Building)
	f.merge(changedManifest, "start.md "+f.start+" 2 ACME-7")
	if got := f.state("ACME-7").State; got != books.Applied {
		t.Fatalf("ACME-7 is %s; want applied", got)
	}
	for _, r := range f.repo.reads {
		if r != "docs/help/.manifest" {
			t.Errorf("read %s; want only the manifest, at the merge commit", r)
		}
	}
}

// notReady has Check give ACME-7 not ready, until the next Check.
func (f *mergeFixture) notReady() {
	f.t.Helper()
	if err := f.books.SetCheck(context.Background(), string(f.project.ID), nil, map[string]status.Request{"ACME-7": {}}); err != nil {
		f.t.Fatal(err)
	}
}

// A merge that found a building request not ready checks it again, and
// applies it once Check gives it ready, saying so.
func TestPRMergedAppliesOnceReady(t *testing.T) {
	f := newMergeFixture(t, books.Building)
	ctx := context.Background()
	f.notReady()
	f.merge(changedManifest, "start.md "+f.start+" 2 ACME-7")
	if !f.posted("Check doesn't give it ready") {
		t.Fatalf("work log = %+v; want why", f.log())
	}
	f.rq.recheck(ctx, f.p)
	f.rq.sweepMerges(ctx)
	if got := f.state("ACME-7").State; got != books.Building {
		t.Fatalf("ACME-7 is %s before the merge's wait is over; want building", got)
	}
	f.due()
	f.rq.sweepMerges(ctx)
	if got := f.state("ACME-7").State; got != books.Applied || f.count("Jam applied request ACME-7") != 1 {
		t.Errorf("ACME-7 is %s, work log %+v; want applied, and said", got, f.log())
	}
}

func TestPRMergedOffTheDefaultBranch(t *testing.T) {
	f := newMergeFixture(t, books.Building)
	f.repo.offDefault = true
	f.merge(changedManifest, "start.md "+f.start+" 2 ACME-7")
	if got := f.state("ACME-7").State; got != books.Building || !f.posted("the default branch doesn't have the merge") {
		t.Errorf("ACME-7 is %s, work log %+v; want it left building, and why", got, f.log())
	}
}

// A check that fails is tried again only by the sweep, once its wait is
// over, and said once in the request's conversation after mergeSayAfter
// failures; a check that then succeeds applies the request.
func TestPRMergedRetriesAFailedCheck(t *testing.T) {
	f := newMergeFixture(t, books.Building)
	ctx := context.Background()
	f.repo.fail = errors.New("github: HTTP 502")
	f.merge(changedManifest, "start.md "+f.start+" 2 ACME-7")
	for range 5 {
		f.rq.unitChanged(ctx, f.unit.ID)
		f.rq.sweepMerges(ctx)
	}
	if f.repo.pullReads != 1 {
		t.Fatalf("PullFiles read %d times before the wait was over; want once", f.repo.pullReads)
	}
	for range mergeSayAfter - 1 {
		if f.posted("couldn't check") {
			t.Fatalf("work log = %+v; want nothing said before %d failures", f.log(), mergeSayAfter)
		}
		f.due()
		f.rq.sweepMerges(ctx)
	}
	f.due()
	f.rq.sweepMerges(ctx)
	if got := f.state("ACME-7").State; got != books.Building || f.count("couldn't check whether pull request #5") != 1 {
		t.Fatalf("ACME-7 is %s, work log %+v; want it building, the failure said once", got, f.log())
	}
	f.rq.mu.Lock()
	c := *f.rq.merges[mergeKey(f.pr())]
	f.rq.mu.Unlock()
	if wait := time.Until(c.next); wait < 3*mergeRetry {
		t.Errorf("next check in %s after %d tries; want the wait to have grown", wait, c.tries)
	}
	f.repo.fail = nil
	f.due()
	f.rq.sweepMerges(ctx)
	if got := f.state("ACME-7").State; got != books.Applied {
		t.Errorf("ACME-7 is %s after a sweep; want applied", got)
	}
}

// A merge whose manifest Jam can't read as one is settled: it is said once,
// at once, in the request's conversation, and never checked again.
func TestPRMergedNotAManifest(t *testing.T) {
	f := newMergeFixture(t, books.Building)
	ctx := context.Background()
	f.merge(changedManifest, "not a manifest line")
	for range mergeSayAfter + 1 {
		f.due()
		f.rq.sweepMerges(ctx)
	}
	if got := f.state("ACME-7").State; got != books.Building || f.count("couldn't check whether pull request #5") != 1 || !f.posted("It doesn't check it again") {
		t.Errorf("ACME-7 is %s, work log %+v; want it building, said once that Jam doesn't check it again", got, f.log())
	}
	if f.repo.pullReads != 1 {
		t.Errorf("PullFiles read %d times; want once", f.repo.pullReads)
	}
	f.rq.mu.Lock()
	c := *f.rq.merges[mergeKey(f.pr())]
	f.rq.mu.Unlock()
	if !c.settled || f.rq.rechecking() {
		t.Errorf("merge check = %+v; want it settled, and nothing waiting", c)
	}
}

// A manifest Jam can't read, in a copy the pull request didn't change,
// counts as having no lines: the copy it changed still names its requests.
func TestPRMergedPastAnotherCopysBadManifest(t *testing.T) {
	f := newMergeFixture(t, books.Building)
	f.p.Books.Copies["api"] = BookCopy{Repo: "acme/app", Path: "docs/api"}
	f.repo.files[mergeCommit+":docs/api/.manifest"] = "not a manifest line\n"
	f.merge(changedManifest, "start.md "+f.start+" 2 ACME-7")
	if got := f.state("ACME-7").State; got != books.Applied || f.posted("couldn't check") {
		t.Errorf("ACME-7 is %s, work log %+v; want applied", got, f.log())
	}
}

// A check that succeeds but leaves the merge unsettled backs off to
// mergeSettleBackoff's cap, not mergeBackoff's, so a request whose store
// text is fixed applies soon.
func TestPRMergedUnsettledWaitStaysShort(t *testing.T) {
	f := newMergeFixture(t, books.Building)
	ctx := context.Background()
	f.merge(changedManifest, "start.md sha256:"+strings.Repeat("b", 64)+" 2 ACME-7")
	for range mergeBackoff + 1 {
		f.due()
		f.rq.sweepMerges(ctx)
	}
	f.rq.mu.Lock()
	c := *f.rq.merges[mergeKey(f.pr())]
	f.rq.mu.Unlock()
	if c.settled || c.failures != 0 || c.tries <= mergeSettleBackoff+1 {
		t.Fatalf("check = %+v; want it unsettled, not failed, tried more than %d times", c, mergeSettleBackoff+1)
	}
	if wait := time.Until(c.next); wait > mergeRetry<<mergeSettleBackoff {
		t.Errorf("next check in %s after %d tries; want at most %s", wait, c.tries, mergeRetry<<mergeSettleBackoff)
	}
}

// pr is ACME-7's unit's pull request 5.
func (f *mergeFixture) pr() UnitPR {
	u, _ := f.units.Unit(f.unit.ID)
	return u.PRs[0]
}

// After a restart, a merge is checked again, and what it said before isn't
// said a second time.
func TestPRMergedSaysNothingTwice(t *testing.T) {
	f := newMergeFixture(t, books.Building)
	f.merge(changedManifest, "start.md sha256:"+strings.Repeat("b", 64)+" 2 ACME-7")
	f.rq.merges = nil // a restart
	f.rq.sweepMerges(context.Background())
	if n := f.count("Jam didn't apply request ACME-7"); n != 1 {
		t.Errorf("said %d times; want once: %+v", n, f.log())
	}
}

// PullFiles reads every page of a pull request's files, up to
// pullFilesPages of them, and logs a pull request with more.
func TestGitHubCommitsPullFilesPages(t *testing.T) {
	for _, c := range []struct {
		total, want int
		logged      bool
	}{
		{150, 150, false},
		{100, 100, false},
		{pullFilesPages*100 + 50, pullFilesPages * 100, true},
	} {
		pages := 0
		gh := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			pages++
			page, _ := strconv.Atoi(r.URL.Query().Get("page"))
			per, _ := strconv.Atoi(r.URL.Query().Get("per_page"))
			var files []map[string]string
			for i := (page - 1) * per; i < min(page*per, c.total); i++ {
				files = append(files, map[string]string{"filename": fmt.Sprintf("f%d", i)})
			}
			if files == nil {
				files = []map[string]string{}
			}
			_ = json.NewEncoder(w).Encode(files)
		}))
		var logs bytes.Buffer
		f := newImportFixture(t)
		g := &GitHubCommits{Store: f.st, Creds: staticCreds{"gh-pat": "tok"}, API: gh.URL, Log: slog.New(slog.NewTextHandler(&logs, nil))}
		files, err := g.PullFiles(context.Background(), f.app.Repos[0], 5)
		gh.Close()
		if err != nil || len(files) != c.want || files[len(files)-1] != fmt.Sprintf("f%d", c.want-1) {
			t.Errorf("%d files: PullFiles = %d files, %v; want %d", c.total, len(files), err, c.want)
		}
		if got := strings.Contains(logs.String(), "3000 or more files"); got != c.logged {
			t.Errorf("%d files: logged %v, log %q", c.total, got, logs.String())
		}
		if c.total == 150 && pages != 2 {
			t.Errorf("150 files: read %d pages; want 2", pages)
		}
	}
}

func TestGitHubCommitsRepoFiles(t *testing.T) {
	gh := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer tok" {
			http.Error(w, "no", http.StatusUnauthorized)
			return
		}
		switch r.URL.Path {
		case "/repos/acme/app/pulls/5/files":
			if r.URL.Query().Get("page") == "1" {
				_, _ = io.WriteString(w, `[{"filename":"docs/help/.manifest"},{"filename":"src/main.go"}]`)
			} else {
				_, _ = io.WriteString(w, `[]`)
			}
		case "/repos/acme/app/contents/docs/help/.manifest":
			if r.URL.Query().Get("ref") != c1 {
				http.NotFound(w, r)
				return
			}
			_, _ = io.WriteString(w, `{"type":"file","encoding":"base64","content":"aGVs\nbG8K\n"}`)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(gh.Close)
	f := newImportFixture(t)
	g := &GitHubCommits{Store: f.st, Creds: staticCreds{"gh-pat": "tok"}, API: gh.URL}
	repo, ctx := f.app.Repos[0], context.Background()
	if files, err := g.PullFiles(ctx, repo, 5); err != nil || !slices.Equal(files, []string{"docs/help/.manifest", "src/main.go"}) {
		t.Errorf("PullFiles = %v, %v", files, err)
	}
	if b, err := g.FileAt(ctx, repo, c1, "docs/help/.manifest"); err != nil || string(b) != "hello\n" {
		t.Errorf("FileAt = %q, %v", b, err)
	}
	if _, err := g.FileAt(ctx, repo, c2, "docs/help/.manifest"); err != ErrNoRepoFile {
		t.Errorf("FileAt a commit without it = %v; want ErrNoRepoFile", err)
	}
}

// The merge check's reads go through the repos: entry's connection gate: a
// rate limit GitHub answers closes it, and while it is closed they answer a
// rate limit at once without calling GitHub.
func TestGitHubCommitsGate(t *testing.T) {
	var calls atomic.Int32
	gh := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		w.Header().Set("X-RateLimit-Remaining", "0")
		w.Header().Set("X-RateLimit-Reset", strconv.FormatInt(time.Now().Add(time.Hour).Unix(), 10))
		w.WriteHeader(http.StatusForbidden)
	}))
	t.Cleanup(gh.Close)
	f := newImportFixture(t)
	gates := &tracker.Gates{}
	g := &GitHubCommits{Store: f.st, Creds: staticCreds{"gh-pat": "tok"}, API: gh.URL, Gates: gates}
	repo := f.app.Repos[0]
	conn, ok := f.st.GetConnection(repo.Connection)
	if !ok {
		t.Fatal("no repos: connection")
	}
	gate := gates.For(string(conn.ID))

	_, err := g.PullFiles(t.Context(), repo, 5)
	if rl, ok := errors.AsType[*tracker.RateLimitError](err); !ok || rl.RetryAfter < 50*time.Minute {
		t.Fatalf("PullFiles on a rate limit = %v; want a RateLimitError of about an hour", err)
	}
	if until := time.Until(gate.Until()); until < 50*time.Minute {
		t.Fatalf("the connection's gate lifts in %v; want about an hour", until)
	}

	// A closed gate answers at once, without calling GitHub.
	for name, read := range map[string]func() error{
		"FileAt":          func() error { _, err := g.FileAt(t.Context(), repo, c1, "docs/help/.manifest"); return err },
		"OnDefaultBranch": func() error { _, err := g.OnDefaultBranch(t.Context(), repo, c1); return err },
	} {
		err := read()
		if rl, ok := errors.AsType[*tracker.RateLimitError](err); !ok || rl.RetryAfter < 50*time.Minute {
			t.Fatalf("%s through a closed gate = %v; want a RateLimitError until the gate lifts", name, err)
		}
	}
	if n := calls.Load(); n != 1 {
		t.Fatalf("GitHub got %d calls; want only the one the gate closed on", n)
	}
}

// Commits on the default branch that change docs/help/.manifest.
const (
	manifestC1 = "1111111111111111111111111111111111111111"
	manifestC2 = "2222222222222222222222222222222222222222"
	manifestC3 = "3333333333333333333333333333333333333333"
)

// commitManifest adds commit to the default branch, changing
// docs/help/.manifest to hold lines.
func (f *mergeFixture) commitManifest(commit string, lines ...string) {
	f.repo.commits = append(f.repo.commits, commit)
	f.repo.files[commit+":docs/help/.manifest"] = "# " + books.ManifestHeader("acme", "help") + "\n" + strings.Join(lines, "\n") + "\n"
}

// cursor is the help copy's cursor in the books store.
func (f *mergeFixture) cursor() string {
	f.t.Helper()
	c, err := f.books.CopyCursor(context.Background(), string(f.project.ID), copyKey("help", f.p.Books.Copies["help"]))
	if err != nil {
		f.t.Fatal(err)
	}
	return c
}

// dueFollows makes every copy's check due, as time passes.
func (f *mergeFixture) dueFollows() {
	f.rq.mu.Lock()
	defer f.rq.mu.Unlock()
	for _, c := range f.rq.follows {
		c.next = time.Time{}
	}
}

// A commit on the default branch that changes the manifest applies the
// approved request it names, with no unit reporting a pull request.
func TestManifestCommitAppliesWithNoUnit(t *testing.T) {
	f := newMergeFixture(t, books.Approved)
	ctx := context.Background()
	f.commitManifest(manifestC1, "start.md "+f.start+" 2 ACME-7")
	f.rq.sweepMerges(ctx)
	if got := f.state("ACME-7").State; got != books.Applied {
		t.Fatalf("ACME-7 is %s; want applied (work log %+v)", got, f.log())
	}
	revs, _ := f.books.Revisions(ctx, string(f.project.ID), "help", "start.md")
	if last := revs[len(revs)-1]; last.Request != "ACME-7" || last.Commit != manifestC1 {
		t.Errorf("last revision = %+v; want ACME-7's, at the manifest's commit", last)
	}
	if !f.posted("Jam applied request ACME-7, as commit 111111111111 changed docs/help/.manifest in acme/app") {
		t.Errorf("work log = %+v; want the apply", f.log())
	}
	if got := f.cursor(); got != manifestC1 {
		t.Errorf("cursor = %q; want %s", got, manifestC1)
	}
	n := len(f.log())
	f.dueFollows()
	f.rq.sweepMerges(ctx)
	if len(f.log()) != n {
		t.Errorf("work log = %+v; want nothing more said", f.log())
	}
}

// A copy first followed starts from the latest commit that changes its
// manifest, and then reads only the commits after it, oldest first.
func TestManifestCommitsFromTheLatest(t *testing.T) {
	f := newMergeFixture(t, books.Building)
	ctx := context.Background()
	f.commitManifest(manifestC1, "start.md "+f.start+" 2 ACME-7")
	f.commitManifest(manifestC2, "start.md sha256:"+strings.Repeat("c", 64)+" 1 -")
	f.rq.sweepMerges(ctx)
	if got := f.state("ACME-7").State; got != books.Building || f.cursor() != manifestC2 {
		t.Fatalf("ACME-7 is %s, cursor %q; want building, at %s", got, f.cursor(), manifestC2)
	}
	if slices.Contains(f.repo.reads, manifestC1) {
		t.Errorf("read %v; want nothing before the latest", f.repo.reads)
	}
	f.commitManifest(manifestC3, "start.md "+f.start+" 2 ACME-7")
	f.rq.sweepMerges(ctx)
	if got := f.state("ACME-7").State; got != books.Applied || f.cursor() != manifestC3 {
		t.Errorf("ACME-7 is %s, cursor %q; want applied, at %s", got, f.cursor(), manifestC3)
	}
	if got := f.repo.afters; !slices.Equal(got, []string{"", manifestC2}) {
		t.Errorf("listed after %q; want from none, then %s", got, manifestC2)
	}
}

// A hash that differs leaves the request as it is, and is said once for
// each commit: a check again of the same commit says nothing more.
func TestManifestCommitMismatchSaysOncePerCommit(t *testing.T) {
	f := newMergeFixture(t, books.Building)
	ctx := context.Background()
	wrong := "start.md sha256:" + strings.Repeat("b", 64) + " 2 ACME-7"
	f.commitManifest(manifestC1, wrong)
	f.rq.sweepMerges(ctx)
	for range 3 {
		f.dueFollows()
		f.rq.sweepMerges(ctx)
	}
	const why = "Jam didn't apply request ACME-7 when commit"
	if got := f.state("ACME-7").State; got != books.Building || f.count(why) != 1 || !f.posted("docs/help/.manifest's hash for start.md is sha256:bbbb") {
		t.Fatalf("ACME-7 is %s, work log %+v; want it building, why said once", got, f.log())
	}
	if page := f.page(); !strings.Contains(page, "req=ACME-7") {
		t.Errorf("start.md = %q; want ACME-7's anchor kept", page)
	}
	f.commitManifest(manifestC2, wrong)
	f.rq.sweepMerges(ctx)
	if n := f.count(why); n != 2 || !f.posted("commit 222222222222 changed") {
		t.Errorf("said %d times, work log %+v; want once more, for the new commit", n, f.log())
	}
}

// The cursor is kept in the books store: after a restart, Jam lists from
// it, and checks its commit again, saying nothing twice.
func TestManifestCursorSurvivesRestart(t *testing.T) {
	f := newMergeFixture(t, books.Building)
	ctx := context.Background()
	f.commitManifest(manifestC1, "start.md sha256:"+strings.Repeat("b", 64)+" 2 ACME-7")
	f.rq.sweepMerges(ctx)
	// A restart: a new BookRequests on the same stores.
	f.rq = &BookRequests{Store: f.rq.Store, Books: f.rq.Books, Units: f.rq.Units, Talk: f.rq.Talk, Bus: f.rq.Bus, Repos: f.repo}
	f.repo.afters = nil
	f.rq.sweepMerges(ctx)
	if got := f.repo.afters; !slices.Equal(got, []string{manifestC1}) {
		t.Errorf("listed after %q; want from %s", got, manifestC1)
	}
	if n := f.count("Jam didn't apply request ACME-7"); n != 1 {
		t.Errorf("said %d times; want once: %+v", n, f.log())
	}
	f.commitManifest(manifestC2, "start.md "+f.start+" 2 ACME-7")
	f.rq.sweepMerges(ctx)
	if got := f.state("ACME-7").State; got != books.Applied || f.cursor() != manifestC2 {
		t.Errorf("ACME-7 is %s, cursor %q; want applied, at %s", got, f.cursor(), manifestC2)
	}
}

// A unit's merged pull request has Jam follow the manifest at once; with
// both ways seeing one commit, the request applies once, said once.
func TestManifestFollowedOnAMerge(t *testing.T) {
	f := newMergeFixture(t, books.Building)
	f.commitManifest(mergeCommit, "start.md "+f.start+" 2 ACME-7")
	f.merge(changedManifest, "start.md "+f.start+" 2 ACME-7")
	if got := f.state("ACME-7").State; got != books.Applied || f.count("Jam applied request ACME-7") != 1 {
		t.Fatalf("ACME-7 is %s, work log %+v; want applied, said once", got, f.log())
	}
	if f.cursor() != mergeCommit {
		t.Errorf("cursor = %q; want the merge commit", f.cursor())
	}
}

// A listing that fails is tried again once its wait is over, or at once on
// a merge.
func TestManifestListingRetries(t *testing.T) {
	f := newMergeFixture(t, books.Building)
	ctx := context.Background()
	f.repo.listFail = errors.New("github: HTTP 502")
	f.commitManifest(manifestC1, "start.md "+f.start+" 2 ACME-7")
	f.rq.sweepMerges(ctx)
	f.rq.sweepMerges(ctx)
	if len(f.repo.afters) != 1 {
		t.Fatalf("listed %d times before the wait was over; want once", len(f.repo.afters))
	}
	f.repo.listFail = nil
	f.dueFollows()
	f.rq.sweepMerges(ctx)
	if got := f.state("ACME-7").State; got != books.Applied {
		t.Errorf("ACME-7 is %s; want applied", got)
	}
}

// A manifest Jam can't read as one, the copy's own or another copy's in
// the repo, doesn't stop Jam following the copy: it goes on past it.
func TestManifestCommitNotAManifest(t *testing.T) {
	for _, other := range []bool{false, true} {
		f := newMergeFixture(t, books.Building)
		ctx := context.Background()
		if other {
			f.p.Books.Copies["guide"] = BookCopy{Repo: "acme/app", Path: "docs/guide"}
			f.rq.Store = projectAs{Store: f.store, p: f.p}
		}
		f.commitManifest(manifestC1, "start.md sha256:"+strings.Repeat("c", 64)+" 1 -")
		f.rq.sweepMerges(ctx)
		f.commitManifest(manifestC2, "not a manifest line")
		f.commitManifest(manifestC3, "start.md "+f.start+" 2 ACME-7")
		if other {
			f.repo.files[manifestC2+":docs/help/.manifest"] = f.repo.files[manifestC3+":docs/help/.manifest"]
			f.repo.files[manifestC2+":docs/guide/.manifest"] = "not a manifest line\n"
		}
		f.rq.sweepMerges(ctx)
		if got := f.state("ACME-7").State; got != books.Applied || f.cursor() != manifestC3 {
			t.Errorf("other copy %v: ACME-7 is %s, cursor %q; want applied, at %s (work log %+v)", other, got, f.cursor(), manifestC3, f.log())
		}
	}
}

// A request that only removes a page has no manifest line to name it: a
// manifest commit that drops the page's line applies it, and one that still
// lists the page doesn't.
func TestManifestCommitAppliesARemoval(t *testing.T) {
	f := newMergeFixtureOp(t, books.Building, removesStart)
	ctx := context.Background()
	other := "nav.md sha256:" + strings.Repeat("a", 64) + " 1 -"
	listed := "start.md sha256:" + strings.Repeat("c", 64) + " 1 -"
	f.commitManifest(manifestC1, other, listed)
	f.rq.sweepMerges(ctx)
	f.commitManifest(manifestC2, other, listed, "guide.md sha256:"+strings.Repeat("d", 64)+" 1 -")
	f.rq.sweepMerges(ctx)
	if got := f.state("ACME-7").State; got != books.Building || f.count("Jam didn't apply request ACME-7") != 0 {
		t.Fatalf("ACME-7 is %s, work log %+v; want building, nothing said, while start.md is listed", got, f.log())
	}
	f.commitManifest(manifestC3, other)
	f.rq.sweepMerges(ctx)
	if got := f.state("ACME-7").State; got != books.Applied {
		t.Fatalf("ACME-7 is %s; want applied (work log %+v)", got, f.log())
	}
	if _, err := f.books.File(ctx, string(f.project.ID), "help", "start.md"); !errors.Is(err, books.ErrNotFound) {
		t.Errorf("start.md: %v; want it removed", err)
	}
	if !f.posted("Jam applied request ACME-7, as commit 333333333333 changed docs/help/.manifest in acme/app") {
		t.Errorf("work log = %+v; want the apply", f.log())
	}
}

// A removal is checked as a named request is: one not ready stays as it
// is, said once for the commit that drops its page, and nothing for a later
// commit that drops nothing.
func TestManifestCommitRemovalNotReady(t *testing.T) {
	f := newMergeFixtureOp(t, books.Building, removesStart)
	ctx := context.Background()
	f.notReady()
	other := "nav.md sha256:" + strings.Repeat("a", 64) + " 1 -"
	f.commitManifest(manifestC1, other, "start.md sha256:"+strings.Repeat("c", 64)+" 1 -")
	f.rq.sweepMerges(ctx)
	f.commitManifest(manifestC2, other)
	f.rq.sweepMerges(ctx)
	f.commitManifest(manifestC3, other, "guide.md sha256:"+strings.Repeat("d", 64)+" 1 -")
	f.rq.sweepMerges(ctx)
	if got := f.state("ACME-7").State; got != books.Building || f.count("Check doesn't give it ready") != 1 || !f.posted("commit 222222222222 changed") {
		t.Errorf("ACME-7 is %s, work log %+v; want building, not ready said once, for the drop", got, f.log())
	}
}

func TestGitHubCommitsManifestCommits(t *testing.T) {
	var shas []string // newest first
	for i := 250; i >= 1; i-- {
		shas = append(shas, fmt.Sprintf("%040d", i))
	}
	gh := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/repos/acme/app/commits" || r.URL.Query().Get("path") != "docs/help/.manifest" || r.URL.Query().Get("sha") != "" {
			http.NotFound(w, r)
			return
		}
		page, _ := strconv.Atoi(r.URL.Query().Get("page"))
		per, _ := strconv.Atoi(r.URL.Query().Get("per_page"))
		out := []map[string]string{}
		for i := (page - 1) * per; i < min(page*per, len(shas)); i++ {
			out = append(out, map[string]string{"sha": shas[i]})
		}
		_ = json.NewEncoder(w).Encode(out)
	}))
	t.Cleanup(gh.Close)
	f := newImportFixture(t)
	var logs bytes.Buffer
	g := &GitHubCommits{Store: f.st, Creds: staticCreds{"gh-pat": "tok"}, API: gh.URL, Log: slog.New(slog.NewTextHandler(&logs, nil))}
	repo, ctx := f.app.Repos[0], context.Background()
	sha := func(i int) string { return fmt.Sprintf("%040d", i) }
	if got, err := g.ManifestCommits(ctx, repo, "docs/help/.manifest", ""); err != nil || !slices.Equal(got, []string{sha(250)}) {
		t.Errorf("from none = %v, %v; want the latest", got, err)
	}
	if got, err := g.ManifestCommits(ctx, repo, "docs/help/.manifest", sha(247)); err != nil || !slices.Equal(got, []string{sha(248), sha(249), sha(250)}) {
		t.Errorf("after 247 = %v, %v; want 248 to 250, oldest first", got, err)
	}
	if got, err := g.ManifestCommits(ctx, repo, "docs/help/.manifest", sha(20)); err != nil || len(got) != 230 || got[0] != sha(21) {
		t.Errorf("after 20 = %d commits from %v, %v; want 230, across pages", len(got), got[:1], err)
	}
	if got, err := g.ManifestCommits(ctx, repo, "docs/help/.manifest", sha(250)); err != nil || len(got) != 0 {
		t.Errorf("after the latest = %v, %v; want none", got, err)
	}
	if got, err := g.ManifestCommits(ctx, repo, "docs/help/.manifest", strings.Repeat("f", 40)); err != nil || !slices.Equal(got, []string{sha(250)}) || !strings.Contains(logs.String(), "isn't in its history") {
		t.Errorf("after a commit gone = %v, %v, log %q; want the latest, logged", got, err, logs.String())
	}
}

// pushSignal is a github push of sha to ref in acme/app.
func pushSignal(ref, sha string) signal.Signal {
	return signal.Signal{Source: signal.SourceGitHub, Connection: "gh", GitHub: &signal.GitHub{Repo: "acme/app", Event: "push", Ref: ref, SHA: sha}}
}

// A push to the default branch of a commit Jam hasn't read lists the
// manifest's commits at once, and applies the request one names; a push to
// another branch lists nothing.
func TestManifestFollowedOnAPush(t *testing.T) {
	f := newMergeFixture(t, books.Building)
	ctx := context.Background()
	f.commitManifest(manifestC1, "start.md "+f.start+" 2 ACME-7")
	f.rq.pushed(ctx, pushSignal("feature", manifestC1))
	if len(f.repo.afters) != 0 {
		t.Fatalf("listed after %q on another branch's push; want nothing", f.repo.afters)
	}
	f.rq.pushed(ctx, pushSignal("main", manifestC1))
	if got := f.state("ACME-7").State; got != books.Applied || f.cursor() != manifestC1 {
		t.Fatalf("ACME-7 is %s, cursor %q; want applied, at %s (work log %+v)", got, f.cursor(), manifestC1, f.log())
	}
	if f.repo.branchReads != 1 {
		t.Errorf("read the default branch %d times; want once", f.repo.branchReads)
	}
}

// A push of the last commit Jam read for the copy, its cursor or a push it
// listed for, makes no GitHub call.
func TestManifestPushOfTheLastReadIsFree(t *testing.T) {
	f := newMergeFixture(t, books.Building)
	ctx := context.Background()
	f.commitManifest(manifestC1, "start.md "+f.start+" 2 ACME-7")
	f.rq.sweepMerges(ctx)
	if f.cursor() != manifestC1 {
		t.Fatalf("cursor = %q; want %s", f.cursor(), manifestC1)
	}
	n := f.repo.calls()
	f.rq.pushed(ctx, pushSignal("main", manifestC1))
	if got := f.repo.calls(); got != n {
		t.Errorf("a push of the cursor made %d GitHub calls; want none", got-n)
	}
	const other = "3333333333333333333333333333333333333333" // changes no manifest
	f.rq.pushed(ctx, pushSignal("main", other))
	if got := f.repo.afters; len(got) != 2 || got[1] != manifestC1 {
		t.Fatalf("listed after %q; want once more, from the cursor", got)
	}
	n = f.repo.calls()
	f.rq.pushed(ctx, pushSignal("main", other))
	if got := f.repo.calls(); got != n {
		t.Errorf("a push listed for already made %d GitHub calls; want none", got-n)
	}
}

// While the copies' connections' signals are healthy, the sweep runs every
// backstop, until they stop being healthy; else every mergeRetry.
func TestMergeSweepStretchesWhileSignalsAreHealthy(t *testing.T) {
	f := newMergeFixture(t, books.Building)
	now := time.Now()
	f.rq.Health = signal.NewHealth(func() time.Time { return now })
	f.rq.Backstop = time.Hour
	if every, _ := f.rq.sweepEvery(); every != mergeRetry {
		t.Fatalf("before any signal, every %s; want %s", every, mergeRetry)
	}
	f.rq.Health.Observe(pushSignal("main", manifestC1))
	every, lapse := f.rq.sweepEvery()
	if every != time.Hour || !lapse.Equal(now.Add(time.Hour)) {
		t.Errorf("healthy: every %s, lapse %s; want an hour, an hour from now", every, lapse)
	}
	now = now.Add(2 * time.Hour)
	if every, _ := f.rq.sweepEvery(); every != mergeRetry {
		t.Errorf("signals stopped: every %s; want %s", every, mergeRetry)
	}
	f.rq.Health.Observe(pushSignal("main", manifestC1))
	f.rq.Backstop = time.Minute
	if every, _ := f.rq.sweepEvery(); every != mergeRetry {
		t.Errorf("a backstop under %s: every %s; want %s", mergeRetry, every, mergeRetry)
	}
	f.rq.Backstop = time.Hour
	f.commitManifest(manifestC1, "start.md sha256:"+strings.Repeat("b", 64)+" 2 ACME-7")
	f.rq.sweepMerges(context.Background())
	if every, _ := f.rq.sweepEvery(); every != mergeRetry {
		t.Errorf("a check waiting: every %s; want %s, so it is tried again on time", every, mergeRetry)
	}
	f.rq.Health = nil
	if every, _ := f.rq.sweepEvery(); every != mergeRetry {
		t.Errorf("no health: every %s; want %s", every, mergeRetry)
	}
}

// A push doesn't skip the wait of a listing that failed.
func TestManifestPushKeepsTheBackoff(t *testing.T) {
	f := newMergeFixture(t, books.Building)
	ctx := context.Background()
	f.repo.listFail = errors.New("github: HTTP 502")
	f.commitManifest(manifestC1, "start.md "+f.start+" 2 ACME-7")
	f.rq.sweepMerges(ctx)
	f.rq.pushed(ctx, pushSignal("main", manifestC1))
	if len(f.repo.afters) != 1 {
		t.Errorf("listed %d times; want once, the push waiting as the sweep does", len(f.repo.afters))
	}
}

// The sweep forgets the follow of a copy no project still has, moved or
// its project removed, so an unsettled check of it no longer keeps the
// sweep at mergeRetry.
func TestMergeSweepForgetsGoneCopies(t *testing.T) {
	for _, gone := range []string{"moved", "removed"} {
		t.Run(gone, func(t *testing.T) {
			f := newMergeFixture(t, books.Building)
			ctx := context.Background()
			f.repo.listFail = errors.New("github: HTTP 502")
			f.rq.sweepMerges(ctx)
			if !f.rq.rechecking() {
				t.Fatal("a listing that failed isn't waiting to be tried again")
			}
			f.repo.listFail = nil
			if gone == "moved" {
				f.p.Books.Copies = map[string]BookCopy{"help": {Repo: "acme/app", Path: "docs/moved"}}
			} else {
				f.p.Status = StatusRemoved
			}
			f.rq.Store = projectAs{Store: f.store, p: f.p}
			f.rq.sweepMerges(ctx)
			f.rq.mu.Lock()
			_, kept := f.rq.follows[copyKey("help", BookCopy{Repo: "acme/app", Path: "docs/help"})]
			f.rq.mu.Unlock()
			if kept || f.rq.rechecking() {
				t.Errorf("the old copy's follow kept %v, rechecking %v; want it forgotten", kept, f.rq.rechecking())
			}
		})
	}
}

// lockedRepo is a RepoFiles whose calls take turns with the test's changes
// to its files, under mu.
type lockedRepo struct {
	mu sync.Mutex
	r  *fakeRepoFiles
}

func (l *lockedRepo) DefaultBranch(ctx context.Context, repo ProjectRepo) (string, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.r.DefaultBranch(ctx, repo)
}

func (l *lockedRepo) ManifestCommits(ctx context.Context, repo ProjectRepo, file, after string) ([]string, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.r.ManifestCommits(ctx, repo, file, after)
}

func (l *lockedRepo) PullFiles(ctx context.Context, repo ProjectRepo, n int) ([]string, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.r.PullFiles(ctx, repo, n)
}

func (l *lockedRepo) OnDefaultBranch(ctx context.Context, repo ProjectRepo, commit string) (bool, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.r.OnDefaultBranch(ctx, repo, commit)
}

func (l *lockedRepo) FileAt(ctx context.Context, repo ProjectRepo, commit, file string) ([]byte, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.r.FileAt(ctx, repo, commit, file)
}

// sourceBus is a signal.Bus with an unbuffered channel for each source
// subscribed: a send returns only once the subscriber has taken it.
type sourceBus struct {
	mu   sync.Mutex
	subs map[signal.Source]chan signal.Signal
}

func (b *sourceBus) Publish(signal.Signal) {}

func (b *sourceBus) Subscribe(f signal.Filter) (<-chan signal.Signal, func()) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.subs == nil {
		b.subs = map[signal.Source]chan signal.Signal{}
	}
	ch := make(chan signal.Signal)
	for _, src := range f.Sources {
		b.subs[src] = ch
	}
	return ch, func() {}
}

// send hands sig to its source's subscriber, failing t when it isn't taken
// within a second.
func (b *sourceBus) send(t *testing.T, sig signal.Signal) {
	t.Helper()
	deadline := time.After(5 * time.Second)
	for {
		b.mu.Lock()
		ch := b.subs[sig.Source]
		b.mu.Unlock()
		if ch != nil {
			select {
			case ch <- sig:
				return
			case <-time.After(time.Second):
				t.Fatalf("a %s signal wasn't taken within a second: WatchUnits stopped draining it", sig.Source)
			}
		}
		select {
		case <-deadline:
			t.Fatalf("nothing subscribed to %s signals", sig.Source)
		case <-time.After(time.Millisecond):
		}
	}
}

// WatchUnits drains both its subscriptions while the change a push or a
// unit set off waits on the project's books lock, and does that change once
// the lock is let go: the push's follow applies the request it names, and
// the unit's change sees it done.
func TestWatchUnitsDrainsWhileAChangeWaitsOnTheLock(t *testing.T) {
	f := newMergeFixture(t, books.Building)
	repo := &lockedRepo{r: f.repo}
	f.rq.Repos = repo
	bus := &sourceBus{}
	ctx, cancel := context.WithCancel(context.Background())
	unlock, err := f.rq.lock(ctx, f.project.ID)
	if err != nil {
		t.Fatal(err)
	}
	watched := make(chan struct{})
	go func() {
		defer close(watched)
		f.rq.WatchUnits(ctx, bus)
	}()
	defer func() {
		cancel()
		<-watched
	}()

	repo.mu.Lock()
	f.commitManifest(manifestC1, "start.md "+f.start+" 2 ACME-7")
	repo.mu.Unlock()
	for i := range 3 * 64 { // three times a subscriber's buffer
		bus.send(t, pushSignal("main", fmt.Sprintf("%040x", i+1)))
	}
	bus.send(t, pushSignal("main", manifestC1))

	done, now := UnitDone, time.Now()
	obs := NewUnitEvent("linear", now, IssueObservedData{Updated: now, Status: &done})
	obs.ID = ObservedEventID(string(f.tracker.ID), "iss-7", now)
	if _, err := f.units.Append(ctx, f.unit.ID, obs); err != nil {
		t.Fatal(err)
	}
	unitSig := signal.Signal{Source: signal.SourceUnit, Unit: &signal.Unit{Unit: string(f.unit.ID), Kind: "issue.observed"}}
	for range 3 * 64 {
		bus.send(t, unitSig)
	}
	if got := f.state("ACME-7").State; got != books.Building {
		t.Fatalf("ACME-7 is %s while the lock is held; want building", got)
	}

	unlock()
	deadline := time.Now().Add(5 * time.Second)
	for {
		f.rq.mu.Lock()
		seen := f.rq.done[f.unit.ID]
		f.rq.mu.Unlock()
		if f.state("ACME-7").State == books.Applied && seen {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("ACME-7 is %s, unit seen done %v; want applied by the push, and the unit seen done", f.state("ACME-7").State, seen)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

// While the repos: entry's connection's gate is closed, a merge's check
// fails at once, without calling GitHub, and waits longer after each.
func TestPRMergedBacksOffARateLimit(t *testing.T) {
	var calls atomic.Int32
	gh := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		http.Error(w, "unexpected call", http.StatusInternalServerError)
	}))
	t.Cleanup(gh.Close)
	f := newMergeFixture(t, books.Building)
	ctx := context.Background()
	gates := &tracker.Gates{}
	_ = gates.For("con_gh").Do(ctx, tracker.PriorityPush, func(context.Context) error {
		return &tracker.RateLimitError{Service: tracker.KindGitHub, RetryAfter: time.Hour}
	})
	f.rq.Repos = &GitHubCommits{Store: f.rq.Store, Creds: staticCreds{"": "tok"}, API: gh.URL, Gates: gates}
	f.merge(changedManifest, "start.md "+f.start+" 2 ACME-7")
	check := func() mergeCheck {
		f.rq.mu.Lock()
		defer f.rq.mu.Unlock()
		return *f.rq.merges[mergeKey(f.pr())]
	}
	c := check()
	if c.failures != 1 || time.Until(c.next) < mergeRetry-time.Minute {
		t.Fatalf("check = %+v; want one failure and a wait of %s", c, mergeRetry)
	}
	f.due()
	f.rq.sweepMerges(ctx)
	if c := check(); c.failures != 2 || time.Until(c.next) < 2*mergeRetry-time.Minute {
		t.Fatalf("check = %+v; want two failures and a wait of %s", c, 2*mergeRetry)
	}
	if got := f.state("ACME-7").State; got != books.Building {
		t.Errorf("ACME-7 is %s; want building", got)
	}
	if n := calls.Load(); n != 0 {
		t.Errorf("GitHub got %d calls; want none", n)
	}
}

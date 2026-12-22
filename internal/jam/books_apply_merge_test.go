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
	"testing"
	"time"

	"github.com/aethons-tools/cove/internal/books"
)

// fakeRepoFiles is a repository's pull request files and files at commits.
// Every commit is on the default branch unless offDefault.
type fakeRepoFiles struct {
	pulls      map[int][]string
	files      map[string]string // commit + ":" + path
	reads      []string          // the paths FileAt read
	fail       error             // PullFiles's error, while set
	pullReads  int               // PullFiles calls
	offDefault bool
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
	f := &mergeFixture{reqFixture: newReqFixture(t), repo: &fakeRepoFiles{pulls: map[int][]string{}, files: map[string]string{}}}
	ctx := context.Background()
	f.p = f.project
	f.p.Repos = []ProjectRepo{{Repo: "acme/app", Connection: "con_gh"}}
	f.p.Books.Copies = map[string]BookCopy{"help": {Repo: "acme/app", Path: "docs/help"}}
	f.rq.Store = projectAs{Store: f.store, p: f.p}
	f.rq.Repos = f.repo
	f.create()
	f.ok(f.ticket, "/requests/ACME-7/edit", `{"version":1,"ops":[{"op":"change","page":"help/start.md","find":"Hello.","text":"Hi."}]}`)
	f.ok(f.ticket, "/requests/ACME-7/propose", "")
	if state != books.Proposed {
		if _, err := f.rq.Approve(ctx, f.project, f.alicePerson(), "ACME-7", f.state("ACME-7").Version); err != nil {
			t.Fatal(err)
		}
		// What book_export answers for ACME-7 while it is approved or building.
		exp, err := (&BooksExport{books: f.books}).request(ctx, string(f.project.ID), f.p.Name, "ACME-7", f.p.Books.Copies)
		if err != nil || len(exp) != 1 || len(exp[0].Files) != 1 {
			t.Fatalf("export = %+v, %v", exp, err)
		}
		f.start = exp[0].Files[0].Hash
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

func TestPRMergedLeavesARequestNotBuilding(t *testing.T) {
	f := newMergeFixture(t, books.Approved)
	f.merge(changedManifest, "start.md "+f.start+" 2 ACME-7")
	if got := f.state("ACME-7").State; got != books.Approved {
		t.Fatalf("ACME-7 is %s; want approved", got)
	}
	if !f.posted("it's approved, not building") {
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

// A merge that found a request not building checks it again while it is
// building, and applies it then, saying so: whether it applies doesn't
// hang on a restart.
func TestPRMergedAppliesOnceBuilding(t *testing.T) {
	f := newMergeFixture(t, books.Approved)
	ctx := context.Background()
	f.merge(changedManifest, "start.md "+f.start+" 2 ACME-7")
	if !f.posted("it's approved, not building") {
		t.Fatalf("work log = %+v; want why", f.log())
	}
	if _, err := f.books.SetRequestState(ctx, string(f.project.ID), "ACME-7", books.Building); err != nil {
		t.Fatal(err)
	}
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
		if got := strings.Contains(logs.String(), "more files than GitHub lists"); got != c.logged {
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

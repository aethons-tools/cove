package jam

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/aethons-tools/cove/internal/books"
)

// fakeRepoFiles is a repository's pull request files and files at commits.
type fakeRepoFiles struct {
	pulls map[int][]string
	files map[string]string // commit + ":" + path
	reads []string          // the paths FileAt read
}

func (f *fakeRepoFiles) PullFiles(_ context.Context, _ ProjectRepo, n int) ([]string, error) {
	return f.pulls[n], nil
}

func (f *fakeRepoFiles) FileAt(_ context.Context, _ ProjectRepo, commit, file string) ([]byte, error) {
	f.reads = append(f.reads, file)
	b, ok := f.files[commit+":"+file]
	if !ok {
		return nil, ErrNoRepoFile
	}
	return []byte(b), nil
}

const mergeCommit = "c0ffee00c0ffee00c0ffee00c0ffee00c0ffee00"

// mergeFixture is a reqFixture whose ACME-7 changes help/start.md, the help
// book's copy in acme/app at docs/help, and whose project reads acme/app
// with connection gh.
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
	f.rq.Repos = f.repo
	f.p = f.project
	f.p.Repos = []ProjectRepo{{Repo: "acme/app", Connection: "con_gh"}}
	f.p.Books.Copies = map[string]BookCopy{"help": {Repo: "acme/app", Path: "docs/help"}}
	f.create()
	f.ok(f.ticket, "/requests/ACME-7/edit", `{"version":1,"ops":[{"op":"change","page":"help/start.md","find":"Hello.","text":"Hi."}]}`)
	f.ok(f.ticket, "/requests/ACME-7/propose", "")
	if state != books.Proposed {
		if _, err := f.rq.Approve(ctx, f.project, f.alicePerson(), "ACME-7", 0); err != nil {
			t.Fatal(err)
		}
	}
	if state == books.Building {
		if _, err := f.books.SetRequestState(ctx, string(f.project.ID), "ACME-7", books.Building); err != nil {
			t.Fatal(err)
		}
	}
	// What book_export answers for ACME-7 while it is approved or building.
	rq := f.state("ACME-7")
	if rq.Check == nil || !rq.Check.Ready {
		t.Fatalf("ACME-7's Check = %+v; want ready", rq.Check)
	}
	if state != books.Proposed {
		exp, err := (&BooksExport{books: f.books}).request(ctx, string(f.project.ID), f.p.Name, "ACME-7", f.p.Books.Copies)
		if err != nil || len(exp) != 1 || len(exp[0].Files) != 1 {
			t.Fatalf("export = %+v, %v", exp, err)
		}
		f.start = exp[0].Files[0].Hash
	}
	for len(f.sigs) > 0 { // the moves' books signals
		<-f.sigs
	}
	return f
}

// merge merges pull request 5, changing files, with docs/help/.manifest at
// the merge commit holding lines.
func (f *mergeFixture) merge(changed []string, lines ...string) {
	f.repo.pulls[5] = changed
	f.repo.files[mergeCommit+":docs/help/.manifest"] = "# " + books.ManifestHeader("acme", "help") + "\n" + strings.Join(lines, "\n") + "\n"
	f.rq.prMergedIn(context.Background(), f.p, "acme/app", 5, mergeCommit)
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
	// A second merge naming it passes over the applied request.
	n := len(f.log())
	f.merge(changedManifest, "start.md "+f.start+" 2 ACME-7")
	if len(f.log()) != n {
		t.Errorf("work log = %+v; want nothing more said of an applied request", f.log())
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
	// A pull request that doesn't change a copy's manifest isn't read further.
	f.repo.reads = nil
	f.merge([]string{"src/main.go"}, "start.md "+f.start+" 2 ACME-7")
	if got := f.state("ACME-7").State; got != books.Building || len(f.repo.reads) != 0 {
		t.Errorf("ACME-7 is %s after reading %v; want no manifest read", got, f.repo.reads)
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

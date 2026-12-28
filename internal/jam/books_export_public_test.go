package jam

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"log/slog"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/aethons-tools/cove/internal/books"
	"github.com/aethons-tools/cove/internal/books/tree"
)

type putCall struct {
	Repo         ProjectRepo
	Branch, Name string
	Data         []byte
}

// fakeReleases records the files put on a branch.
type fakeReleases struct {
	mu    sync.Mutex
	calls []putCall
	err   error
}

func (f *fakeReleases) PutBranchFile(_ context.Context, repo ProjectRepo, branch, name string, data []byte) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.err != nil {
		return f.err
	}
	f.calls = append(f.calls, putCall{repo, branch, name, data})
	return nil
}

func (f *fakeReleases) puts() []putCall {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]putCall(nil), f.calls...)
}

const (
	stripA = "# Alpha\n\nPublic text.\n\n::::internal\nSecret block.\n::::\n\n:internal[only the team]\n\n- :internal[team item]\n\n" +
		"See [see b](b.md) and [](b.md) and [the pdf](files/guide.pdf).\n\n![pic](img/a.png)\n\n| H1 | H2 |\n| --- | --- |\n| x |  |\n"
	stripB = "---\ninternal: true\n---\n# Secret plans\n\nPlans ![](img/b.png) here.\n"
	stripC = "---\ninternal: true\n---\n# Ops\n\nTeam only.\n"
)

// stripFixture is the book help with the pages of TestStripTeamOnly.
func stripFixture(t *testing.T) (books.TreeBook, []tree.Page, []books.File) {
	t.Helper()
	ids := &tree.Counter{}
	mk := func(path, src string) tree.Page {
		pg, probs := tree.FromMarkdown("help", path, src, ids, nil)
		if pg == nil {
			t.Fatalf("%s: %v", path, probs)
		}
		return *pg
	}
	a, b, c := mk("a.md", stripA), mk("b.md", stripB), mk("team/c.md", stripC)
	pages := []tree.Page{a, b, c}
	set := tree.Pages{a.ID: &pages[0], b.ID: &pages[1], c.ID: &pages[2]}
	for i := range pages {
		tree.ResolveLinks(&pages[i], tree.PagesResolver(set))
	}
	bk := books.TreeBook{Folder: "help", Name: "help", Title: "Help", Public: true,
		Nav: []books.NavEntry{{Page: a.ID}, {Page: b.ID, Title: "Secret plans"}, {Title: "Team", Children: []books.NavEntry{{Page: c.ID}}}}}
	files := []books.File{{Path: "img/a.png", Data: []byte("A")}, {Path: "img/b.png", Data: []byte("B")}, {Path: "files/guide.pdf", Data: []byte("G")}, {Path: "unused.png", Data: []byte("U")}}
	return bk, pages, files
}

func TestStripTeamOnly(t *testing.T) {
	bk, pages, files := stripFixture(t)
	bID := pages[1].ID
	before, _ := json.Marshal(pages)
	got := stripTeamOnly(bk, pages, files)
	if after, _ := json.Marshal(pages); string(before) != string(after) {
		t.Fatal("stripTeamOnly changed its input")
	}
	if len(got.Pages) != 1 || got.Pages[0].ID != pages[0].ID || got.Pages[0].Title != "Alpha" {
		t.Fatalf("pages = %+v, want only a", got.Pages)
	}
	raw, _ := json.Marshal(got)
	for _, key := range []string{`"path"`, `"label"`, `"book":"help"`} {
		if strings.Contains(string(raw), key) {
			t.Errorf("the export carries %s: a page is named by id, placed by the nav", key)
		}
	}
	for _, leak := range []string{"Secret plans", bID, "b.md", "internal_phrase", `"internal"`, "only the team", "team item", "Secret block", "Team only", "team", "Ops", "img/b.png"} {
		if strings.Contains(string(raw), leak) {
			t.Errorf("the export holds %q: %s", leak, raw)
		}
	}
	doc := got.Pages[0].Doc
	var types []string
	for _, n := range doc.Content {
		types = append(types, n.Type)
	}
	if want := "heading paragraph paragraph image table"; strings.Join(types, " ") != want {
		t.Fatalf("blocks = %v, want %s", types, want)
	}
	if p := doc.Content[2]; tree.PlainText(p) != "See see b and  and the pdf." {
		t.Errorf("the link paragraph = %q", tree.PlainText(p))
	}
	for _, n := range doc.Content[2].Content {
		if n.Type == tree.TypeTitleLink {
			t.Error("the title link is still there")
		}
		for _, m := range n.Marks {
			if m.Type == tree.MarkLink && strings.HasPrefix(m.Attrs["href"].(string), "page:") {
				t.Errorf("a link to a dropped page is still there: %+v", m)
			}
		}
	}
	// The empty table cell stays, and the row with it.
	rows := doc.Content[4].Content
	if len(rows) != 2 || len(rows[1].Content) != 2 || len(rows[1].Content[1].Content) != 0 {
		t.Errorf("the table = %+v", doc.Content[4])
	}
	if len(got.Files) != 2 || got.Files["img/a.png"] != base64.StdEncoding.EncodeToString([]byte("A")) || got.Files["files/guide.pdf"] == "" {
		t.Errorf("files = %v, want img/a.png and files/guide.pdf", got.Files)
	}
	if len(got.Book.Nav) != 1 || got.Book.Nav[0].Page != pages[0].ID {
		t.Errorf("nav = %+v, want [a]", got.Book.Nav)
	}
}

// A page in a folder: its image's src names a file from the book's root, its
// link's href relative to the page; the export keeps the files both name, and
// rewrites the link relative to the book's root, as its pages have no path.
func TestStripTeamOnlyFilesFromSubfolder(t *testing.T) {
	src := "# Books\n\n![Up](img/a.png)\n\n![Here](concepts/pics/y.png)\n\nGet [the guide](../files/guide.pdf).\n"
	pg, probs := tree.FromMarkdown("help", "concepts/books.md", src, &tree.Counter{}, nil)
	if pg == nil {
		t.Fatal(probs)
	}
	files := []books.File{
		{Path: "img/a.png", Data: []byte("A")}, {Path: "concepts/pics/y.png", Data: []byte("Y")},
		{Path: "files/guide.pdf", Data: []byte("G")}, {Path: "concepts/img/a.png", Data: []byte("wrong")},
	}
	got := stripTeamOnly(books.TreeBook{Folder: "help"}, []tree.Page{*pg}, files)
	want := []string{"concepts/pics/y.png", "files/guide.pdf", "img/a.png"}
	var names []string
	for name := range got.Files {
		names = append(names, name)
	}
	slices.Sort(names)
	if !slices.Equal(names, want) {
		t.Errorf("files = %v, want %v", names, want)
	}
	var hrefs []string
	for _, n := range got.Pages[0].Doc.Content[3].Content {
		for _, m := range n.Marks {
			if m.Type == tree.MarkLink {
				hrefs = append(hrefs, m.Attrs["href"].(string))
			}
		}
	}
	if want := []string{"files/guide.pdf"}; !slices.Equal(hrefs, want) {
		t.Errorf("link hrefs = %v, want %v", hrefs, want)
	}
	if h := tree.PlainText(pg.Doc.Content[3]); h != "Get the guide." {
		t.Errorf("the input changed: %q", h)
	}
	if href := pg.Doc.Content[3].Content[1].Marks[0].Attrs["href"]; href != "../files/guide.pdf" {
		t.Errorf("the input's link changed: %v", href)
	}
}

func TestRootHref(t *testing.T) {
	for _, c := range []struct{ from, href, want string }{
		{"concepts/a.md", "../files/g.pdf#x", "files/g.pdf#x"},
		{"concepts/a.md", "pics/a%20b%23c.png?v=1", "concepts/pics/a%20b%23c.png?v=1"},
		{"a.md", "files/g.pdf", ""},      // already from the root
		{"a.md", "a%20b.pdf", ""},        // already from the root, escaped
		{"concepts/a.md", "page:p1", ""}, // a page, no file
		{"concepts/a.md", "https://x.test/y", ""},
		{"concepts/a.md", "../../out.pdf", ""}, // leaves the book
	} {
		got, ok := rootHref(c.from, c.href)
		if got != c.want || ok != (c.want != "") {
			t.Errorf("rootHref(%q, %q) = %q, %v; want %q", c.from, c.href, got, ok, c.want)
		}
	}
}

func TestStripTeamOnlyEmptiedContainers(t *testing.T) {
	ids := &tree.Counter{}
	src := "# T\n\nKept.\n\n> :internal[gone]\n\n:::note\n:internal[gone]\n:::\n\n" +
		"| A |\n| --- |\n| :internal[x] |\n\n| H |\n| --- |\n| kept |\n| :internal[y] |\n\n" +
		"Term\n: :internal[desc]\n\nTerm2\n: desc2\n\n1. one\n2. :internal[two]\n"
	pg, probs := tree.FromMarkdown("help", "t.md", src, ids, nil)
	if pg == nil {
		t.Fatal(probs)
	}
	got := stripTeamOnly(books.TreeBook{Folder: "help"}, []tree.Page{*pg}, nil)
	var types []string
	for _, n := range got.Pages[0].Doc.Content {
		types = append(types, n.Type)
	}
	t.Logf("source blocks: %d, kept: %v", len(pg.Doc.Content), types)
	for _, bad := range []string{"blockquote", "note"} {
		if strings.Contains(strings.Join(types, " "), bad) {
			t.Errorf("an emptied %s is still there: %v", bad, types)
		}
	}
	// The first table (a header row and a row that's all emptied) goes; the second keeps its body row.
	if n := strings.Count(strings.Join(types, " "), "table"); n != 1 {
		t.Errorf("tables kept = %d, want 1: %v", n, types)
	}
	raw, _ := json.Marshal(got)
	for _, leak := range []string{"gone", "desc\"", "internal"} {
		if strings.Contains(string(raw), leak) {
			t.Errorf("the export holds %q: %s", leak, raw)
		}
	}
	if !strings.Contains(string(raw), "desc2") || !strings.Contains(string(raw), "kept") || !strings.Contains(string(raw), "one") {
		t.Errorf("kept content is missing: %s", raw)
	}
}

func publishFixture(t *testing.T, withPublish bool) (*reqFixture, *ManualPublisher, *fakeReleases) {
	t.Helper()
	f := newTreeFixture(t)
	bk := f.treeBook()
	bk.Public = true
	if err := f.books.PutBook(context.Background(), string(f.project.ID), bk); err != nil {
		t.Fatal(err)
	}
	f.project.Repos = []ProjectRepo{{Repo: "acme/docs", Connection: "c-read"}}
	if withPublish {
		f.project.Repos[0].Publish = "c-pub"
	}
	rel := &fakeReleases{}
	return f, &ManualPublisher{Store: f.store, Trees: f.books, Branch: rel}, rel
}

func TestManualPublisherPublishes(t *testing.T) {
	f, pub, rel := publishFixture(t, true)
	asset, err := pub.Publish(context.Background(), f.project, "help")
	if err != nil || asset != "help.json" {
		t.Fatalf("Publish = %q, %v", asset, err)
	}
	calls := rel.puts()
	if len(calls) != 1 || calls[0].Branch != "books-export" || calls[0].Name != "help.json" || calls[0].Repo != f.project.Repos[0] {
		t.Fatalf("puts = %+v", calls)
	}
	want, err := pub.Export(context.Background(), f.project, "help")
	if err != nil {
		t.Fatal(err)
	}
	var got PublicBookExport
	if err := json.Unmarshal(calls[0].Data, &got); err != nil {
		t.Fatal(err)
	}
	a, _ := json.Marshal(got)
	b, _ := json.Marshal(want)
	if string(a) != string(b) || len(got.Pages) != 1 {
		t.Errorf("sent %s, want %s", a, b)
	}
}

// gateReleases holds its first put until release is closed.
type gateReleases struct {
	fakeReleases
	once    sync.Once
	entered chan struct{}
	release chan struct{}
}

func (g *gateReleases) PutBranchFile(ctx context.Context, repo ProjectRepo, branch, name string, data []byte) error {
	first := false
	g.once.Do(func() { first = true })
	if first {
		close(g.entered)
		<-g.release
	}
	return g.fakeReleases.PutBranchFile(ctx, repo, branch, name, data)
}

// Two publishes of one book finish in order: the last put carries the latest
// snapshot, not the older one that was slow to upload.
func TestManualPublisherSerializes(t *testing.T) {
	ctx := context.Background()
	f, pub, _ := publishFixture(t, true)
	rel := &gateReleases{entered: make(chan struct{}), release: make(chan struct{})}
	pub.Branch = rel

	var wg sync.WaitGroup
	wg.Add(2)
	go func() {
		defer wg.Done()
		if _, err := pub.Publish(ctx, f.project, "help"); err != nil {
			t.Error(err)
		}
	}()
	<-rel.entered
	bk := f.treeBook()
	bk.Title = "Newer title"
	if err := f.books.PutBook(ctx, string(f.project.ID), bk); err != nil {
		t.Fatal(err)
	}
	go func() {
		defer wg.Done()
		if _, err := pub.Publish(ctx, f.project, "help"); err != nil {
			t.Error(err)
		}
	}()
	time.Sleep(50 * time.Millisecond) // without the lock, the second publish finishes here
	close(rel.release)
	wg.Wait()

	calls := rel.puts()
	if len(calls) != 2 {
		t.Fatalf("puts = %d, want 2", len(calls))
	}
	if !strings.Contains(string(calls[1].Data), "Newer title") || strings.Contains(string(calls[0].Data), "Newer title") {
		t.Errorf("puts out of order: first %s, last %s", calls[0].Data, calls[1].Data)
	}
}

func TestManualPublisherRefuses(t *testing.T) {
	ctx := context.Background()
	f, pub, rel := publishFixture(t, true)

	if _, err := pub.Publish(ctx, f.project, "nope"); !errors.Is(err, books.ErrNotFound) {
		t.Errorf("unknown book: %v", err)
	}
	bk := f.treeBook()
	bk.Public = false
	if err := f.books.PutBook(ctx, string(f.project.ID), bk); err != nil {
		t.Fatal(err)
	}
	if _, err := pub.Publish(ctx, f.project, "help"); !errors.Is(err, errNotPublic) {
		t.Errorf("not public: %v", err)
	}
	if _, err := pub.Export(ctx, f.project, "help"); err != nil {
		t.Errorf("export of a book that isn't public: %v", err)
	}
	bk.Public = true
	if err := f.books.PutBook(ctx, string(f.project.ID), bk); err != nil {
		t.Fatal(err)
	}
	p := f.project
	p.Repos = nil
	if _, err := pub.Publish(ctx, p, "help"); !errors.Is(err, errNoRepo) {
		t.Errorf("no repos: %v", err)
	}
	p.Repos = []ProjectRepo{{Repo: "acme/docs", Connection: "c-read"}}
	if _, err := pub.Publish(ctx, p, "help"); !errors.Is(err, errNoPublish) {
		t.Errorf("no publish: %v", err)
	}
	if n := len(rel.puts()); n != 0 {
		t.Errorf("%d puts for refused publishes", n)
	}

	m := newReqFixture(t) // a marks project
	pub2 := &ManualPublisher{Store: m.store, Trees: m.books, Branch: rel}
	if _, err := pub2.Publish(ctx, m.project, "help"); !errors.Is(err, errNotTree) {
		t.Errorf("marks project: %v", err)
	}
}

// logRecords records the log records it's given.
type logRecords struct {
	mu   sync.Mutex
	recs []slog.Record
}

func (l *logRecords) Enabled(context.Context, slog.Level) bool { return true }
func (l *logRecords) Handle(_ context.Context, r slog.Record) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.recs = append(l.recs, r)
	return nil
}
func (l *logRecords) WithAttrs([]slog.Attr) slog.Handler { return l }
func (l *logRecords) WithGroup(string) slog.Handler      { return l }

func (l *logRecords) warns(containing string) int {
	l.mu.Lock()
	defer l.mu.Unlock()
	n := 0
	for _, r := range l.recs {
		if r.Level == slog.LevelWarn && strings.Contains(r.Message, containing) {
			n++
		}
	}
	return n
}

func TestTreeLandPublishesPublicBook(t *testing.T) {
	// help public, publish connection set: a landing puts help.json.
	f, pub, rel := publishFixture(t, true)
	f.rq.Publish = pub
	f.sevenReq(nil, f.reword(2, "Log in first.")...)
	f.setTreeState("ACME-7", books.Approved)
	f.rq.recheck(context.Background(), f.project)
	if say := f.rq.applyDoneTree(context.Background(), f.project, "ACME-7", true); !strings.Contains(say, "Jam applied request ACME-7") || strings.Contains(say, "jam books publish") {
		t.Fatalf("say = %q", say)
	}
	if calls := rel.puts(); len(calls) != 1 || calls[0].Name != "help.json" || !strings.Contains(string(calls[0].Data), "Log in first.") {
		t.Fatalf("puts = %+v", calls)
	}

	// A book that isn't public isn't published.
	f, pub, rel = publishFixture(t, true)
	bk := f.treeBook()
	bk.Public = false
	if err := f.books.PutBook(context.Background(), string(f.project.ID), bk); err != nil {
		t.Fatal(err)
	}
	f.rq.Publish = pub
	f.sevenReq(nil, f.reword(2, "Log in first.")...)
	f.setTreeState("ACME-7", books.Approved)
	f.rq.recheck(context.Background(), f.project)
	f.rq.applyDoneTree(context.Background(), f.project, "ACME-7", true)
	if n := len(rel.puts()); n != 0 {
		t.Errorf("%d puts for a book that isn't public", n)
	}

	// No publish: connection: no put, one Warn, said in the work log.
	f, pub, rel = publishFixture(t, false)
	logs := &logRecords{}
	f.rq.Log = slog.New(logs)
	f.rq.Publish = pub
	f.sevenReq(nil, f.reword(2, "Log in first.")...)
	f.setTreeState("ACME-7", books.Approved)
	f.rq.recheck(context.Background(), f.project)
	say := f.rq.applyDoneTree(context.Background(), f.project, "ACME-7", true)
	if n := len(rel.puts()); n != 0 {
		t.Errorf("%d puts without a publish connection", n)
	}
	if n := logs.warns("no publish connection"); n != 1 {
		t.Errorf("%d Warn records naming no publish connection, want 1", n)
	}
	if !strings.Contains(say, "no publish connection") || !strings.Contains(say, "Jam applied request ACME-7") {
		t.Errorf("say = %q", say)
	}

	// A failing put: the landing stands, and the log says to run jam books publish.
	f, pub, rel = publishFixture(t, true)
	rel.err = errors.New("github: HTTP 403: Resource not accessible")
	f.rq.Publish = pub
	f.sevenReq(nil, f.reword(2, "Log in first.")...)
	f.setTreeState("ACME-7", books.Approved)
	f.rq.recheck(context.Background(), f.project)
	say = f.rq.applyDoneTree(context.Background(), f.project, "ACME-7", true)
	if !strings.Contains(say, "jam books publish") || !strings.Contains(say, "403") || f.treeRequest("ACME-7").State != books.Applied {
		t.Errorf("say = %q, state %s", say, f.treeRequest("ACME-7").State)
	}
}

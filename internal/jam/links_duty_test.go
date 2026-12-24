package jam

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/aethons-tools/cove/internal/books"
	"github.com/aethons-tools/cove/internal/books/anchors"
	"github.com/aethons-tools/cove/internal/books/tree"
	"github.com/aethons-tools/cove/internal/ident"
	"github.com/aethons-tools/cove/internal/intercom"
	"github.com/aethons-tools/cove/internal/jam/assistant"
	"github.com/aethons-tools/cove/internal/jam/assistantspec"
	"github.com/aethons-tools/cove/internal/jam/links"
	"github.com/aethons-tools/cove/internal/kit"
)

// linksFixture is the /squawks fixture with the links duty on: a fake
// provider answers the assistant with refs, and a fake Linear knows
// ACME-7.
type linksFixture struct {
	*sqFixture
	mu       sync.Mutex
	calls    int
	inputs   []string
	refs     func(text string) []links.Ref
	delay    time.Duration
	events   [][]byte
	spec     *assistantspec.Spec
	provider *httptest.Server
}

type linkCreds map[string]string

func (c linkCreds) Resolve(name string) (string, error) {
	if v, ok := c[name]; ok {
		return v, nil
	}
	return "", errors.New("no such credential")
}

func newLinksFixture(t *testing.T, addressing ...string) *linksFixture {
	t.Helper()
	f := &linksFixture{sqFixture: newSqFixture(t, addressing...)}
	f.refs = func(text string) []links.Ref {
		i := strings.Index(text, "ACME-7")
		if i < 0 {
			return nil
		}
		return []links.Ref{{Start: i, End: i + 6, Kind: links.KindTicket, Key: "ACME-7"}}
	}
	f.spec = &assistantspec.Spec{Name: "a", Model: assistantspec.Model{ID: "claude-haiku-4-5"}, Provider: "anthropic",
		Principal: assistantspec.Principal{Credential: "anthropic"}, Duties: assistantspec.Duties{Links: true}, Timeouts: assistantspec.Timeouts{Links: "500ms"}}
	f.provider = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Messages []struct {
				Content string `json:"content"`
			} `json:"messages"`
		}
		json.NewDecoder(r.Body).Decode(&req)
		var in struct {
			Text string `json:"text"`
		}
		json.Unmarshal([]byte(req.Messages[0].Content), &in)
		f.mu.Lock()
		f.calls++
		f.inputs = append(f.inputs, in.Text)
		delay := f.delay
		f.mu.Unlock()
		if delay > 0 {
			select {
			case <-time.After(delay):
			case <-r.Context().Done():
				return
			}
		}
		answer, _ := json.Marshal(map[string]any{"references": f.refs(in.Text)})
		json.NewEncoder(w).Encode(map[string]any{"stop_reason": "end_turn", "content": []map[string]any{{"type": "text", "text": string(answer)}}})
	}))
	t.Cleanup(f.provider.Close)
	linear := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		if strings.Contains(string(body), `"ACME-7"`) && r.Header.Get("Authorization") == "lin-token" {
			io.WriteString(w, `{"data":{"issue":{"url":"https://linear.app/acme/issue/ACME-7"}}}`)
			return
		}
		io.WriteString(w, `{"data":{"issue":null}}`)
	}))
	t.Cleanup(linear.Close)
	must(t, f.store.SetConnectionCred(f.tracker.ID, "lin"))
	must(t, f.store.SetProjectRequisitioner("acme", &ProjectRequisitioner{Role: "impl", MaxConcurrent: 1, Connection: f.tracker.ID, Linear: &kit.LinearTracker{Team: "ACME"}}))
	creds := linkCreds{"anthropic": "sk-ant-api03-x", "lin": "lin-token"}
	f.ic.SetLinks(&OutboundLinks{
		Client: &assistant.Client{
			Specs: func(string) (*assistantspec.Spec, error) { return f.spec, nil },
			Creds: creds,
			Record: func(_ string, _ time.Time, raw []byte) error {
				f.mu.Lock()
				defer f.mu.Unlock()
				f.events = append(f.events, raw)
				return nil
			},
			BaseURL: f.provider.URL,
			Log:     testLogger(),
		},
		Resolver: &links.Resolver{Creds: creds, LinearAPI: linear.URL},
		Log:      testLogger(),
	})
	return f
}

func (f *linksFixture) last(ch ident.ID) intercom.Squawk {
	f.t.Helper()
	got := f.log.ChannelBefore(ch, 0, 1)
	if len(got) != 1 {
		f.t.Fatalf("channel holds %d squawks", len(got))
	}
	return got[0]
}

func TestLinksDutyMarksUpASend(t *testing.T) {
	f := newLinksFixture(t)
	code, r := f.send(f.personal, `{"body":"ACME-7 is merged."}`)
	if code != http.StatusOK {
		t.Fatalf("send = %d", code)
	}
	m := f.last(r.Channel.ID)
	if want := "[ACME-7](https://linear.app/acme/issue/ACME-7) is merged."; m.Body != want {
		t.Fatalf("body %q, want %q", m.Body, want)
	}
	if got := intercom.Links(m); len(got) != 1 || got[0] != (intercom.Link{Start: 0, End: 6, Kind: "ticket", Key: "ACME-7", URL: "https://linear.app/acme/issue/ACME-7"}) {
		t.Fatalf("links part %+v", got)
	}
	if intercom.Unlinked(m) != "ACME-7 is merged." {
		t.Fatalf("unlinked %q", intercom.Unlinked(m))
	}
	if len(f.events) != 1 || !strings.Contains(string(f.events[0]), `"duty":"links"`) {
		t.Fatalf("events %s", f.events)
	}
}

func TestLinksDutySkipsPlainTextAndSessionsWithoutIt(t *testing.T) {
	f := newLinksFixture(t)
	_, r := f.send(f.personal, `{"body":"ACME-7 is merged.","content_type":"text/plain"}`)
	if m := f.last(r.Channel.ID); m.Body != "ACME-7 is merged." || intercom.Links(m) != nil {
		t.Fatalf("plain text: %+v", m)
	}
	f.spec.Duties.Links = false
	_, r = f.send(f.personal, `{"body":"ACME-7 again."}`)
	if m := f.last(r.Channel.ID); m.Body != "ACME-7 again." {
		t.Fatalf("duty off: %+v", m)
	}
	f.spec = nil
	_, r = f.send(f.personal, `{"body":"ACME-7 once more."}`)
	if m := f.last(r.Channel.ID); m.Body != "ACME-7 once more." {
		t.Fatalf("no assistant: %+v", m)
	}
	if f.calls != 0 {
		t.Fatalf("the assistant was called %d times", f.calls)
	}
}

func TestLinksDutyTimeoutSendsUnchanged(t *testing.T) {
	f := newLinksFixture(t)
	f.delay = 5 * time.Second
	start := time.Now()
	code, r := f.send(f.personal, `{"body":"ACME-7 is merged."}`)
	if code != http.StatusOK {
		t.Fatalf("send = %d", code)
	}
	if took := time.Since(start); took > 3*time.Second {
		t.Fatalf("the send waited %s, past the duty's timeout", took)
	}
	if m := f.last(r.Channel.ID); m.Body != "ACME-7 is merged." || intercom.Links(m) != nil {
		t.Fatalf("body %+v, want it unchanged", m)
	}
}

func TestLinksDutyFailureSendsUnchanged(t *testing.T) {
	f := newLinksFixture(t)
	f.refs = func(text string) []links.Ref {
		return []links.Ref{{Start: 1, End: 7, Kind: links.KindTicket, Key: "ACME-7"}}
	} // off by one
	_, r := f.send(f.personal, `{"body":"ACME-7 is merged."}`)
	if m := f.last(r.Channel.ID); m.Body != "ACME-7 is merged." || intercom.Links(m) != nil {
		t.Fatalf("offset mismatch: %+v", m)
	}
	f.refs = func(text string) []links.Ref {
		return []links.Ref{{Start: 0, End: 6, Kind: links.KindTicket, Key: "ACME-8"}}
	}
	_, r = f.send(f.personal, `{"body":"ACME-8 is merged."}`)
	if m := f.last(r.Channel.ID); m.Body != "ACME-8 is merged." {
		t.Fatalf("no such ticket: %+v", m)
	}
}

// A turn-end post repeating a linked send is still a duplicate.
func TestLinksDutyAutoPostDuplicate(t *testing.T) {
	f := newLinksFixture(t)
	f.send(f.personal, `{"body":"ACME-7 is merged."}`)
	rec := f.do(http.MethodPost, "/squawks", f.personal, `{"body":"ACME-7 is merged.","auto":true}`)
	if !strings.Contains(rec.Body.String(), `"skipped":true`) {
		t.Fatalf("auto post = %d %s", rec.Code, rec.Body)
	}
}

func TestLinksDutyMarksUpAnAskQuestion(t *testing.T) {
	f := newLinksFixture(t)
	rec := f.do(http.MethodPost, "/squawks/ask", f.personal, `{"question":"Close ACME-7?","options":[{"id":"yes","label":"Yes"},{"id":"no","label":"No"}]}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("ask = %d %s", rec.Code, rec.Body)
	}
	asks := f.ic.AsksOf(ident.ID(f.personal.ActorID), intercom.AskOpen)
	if len(asks) != 1 || asks[0].Question != "Close [ACME-7](https://linear.app/acme/issue/ACME-7)?" {
		t.Fatalf("asks %+v", asks)
	}
}

func TestLinksDutyMarksUpAReportSummary(t *testing.T) {
	f := newLinksFixture(t)
	h := NewReportHandler(f.store, &fakeReporter{}, &fakeReportSetter{}, func() time.Time { return f.now }, testLogger())
	h.SetIntercom(f.ic)
	req := httptest.NewRequest(http.MethodPost, "/report", strings.NewReader(`{"state":"done","summary":"ACME-7 landed"}`))
	req.Header.Set("Authorization", "Bearer tok-"+f.ticket.ActorID)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusNoContent {
		t.Fatalf("report = %d %s", rec.Code, rec.Body)
	}
	ch, _ := f.ic.TicketChannelOf(f.ticket)
	m := f.last(ch.ID)
	if m.Body != "**done** — [ACME-7](https://linear.app/acme/issue/ACME-7) landed" {
		t.Fatalf("body %q", m.Body)
	}
	if got := intercom.Links(m); len(got) != 1 || got[0].Start != 0 {
		t.Fatalf("links %+v, want offsets into the summary", got)
	}
}

// The link map comes from the session's project: its tracker, repos:,
// docs-site:, its live sessions only, and the session's own open pull
// request.
func TestLinkMap(t *testing.T) {
	files := map[string]string{
		"connections/gh.yml":       "kind: connection\nversion: 1\nservice: github\ncred: gh-pat\n",
		"projects/app/project.yml": projectWithRepos,
	}
	st := NewMemStore()
	applyPlan(t, st, planOn(t, st, treeOf(t, files)))
	must(t, st.PutInstance(Instance{ActorID: "s1", Name: "j.editor", Project: "app", Phase: PhaseLive}))
	must(t, st.PutInstance(Instance{ActorID: "s2", Name: "j.gone", Project: "app", Phase: PhaseGone}))
	must(t, st.CreateProject("other"))
	must(t, st.PutInstance(Instance{ActorID: "s3", Name: "j.other", Project: "other", Phase: PhaseLive}))
	ic := NewIntercom(st, nil, intercom.NewMemLog(nil), func() int64 { return 0 }, nil)
	m := ic.LinkMap(Instance{ActorID: "s1", Project: "app"})
	if len(m.Repos) != 2 || m.Repos[0] != (links.Repo{Name: "aethons-tools/cove", Cred: "gh-pat"}) || m.DocsSite != "https://docs.example.com/" || m.Tracker != nil {
		t.Fatalf("map %+v", m)
	}
	// The app links a session by its short id: s1 is the first, ses_aa0001.
	for label, want := range map[string]string{"j.editor": "/app/user/s/ses_aa0001", "j.gone": "", "j.other": ""} {
		if got, _ := m.Session(label); got != want {
			t.Errorf("session %s = %q, want %q", label, got, want)
		}
	}
}

// shortIDFailStore is a Store whose short id lookups fail.
type shortIDFailStore struct{ Store }

func (shortIDFailStore) ShortID(context.Context, ident.ID) (string, error) {
	return "", errors.New("connection reset")
}

func (shortIDFailStore) ResolveID(context.Context, string) (ident.ID, error) {
	return "", errors.New("connection reset")
}

// A short id lookup that fails, not for want of one, is logged, and the link
// falls back to the session's full id.
func TestLinkMapShortIDFailure(t *testing.T) {
	st := NewMemStore()
	must(t, st.CreateProject("app"))
	must(t, st.PutInstance(Instance{ActorID: "s1", Name: "j.editor", Project: "app", Phase: PhaseLive}))
	var logs bytes.Buffer
	ic := NewIntercom(shortIDFailStore{st}, nil, intercom.NewMemLog(nil), func() int64 { return 0 }, slog.New(slog.NewTextHandler(&logs, nil)))
	if got, _ := ic.LinkMap(Instance{ActorID: "s1", Project: "app"}).Session("j.editor"); got != "/app/user/s/s1" {
		t.Errorf("session = %q, want the full id's link", got)
	}
	if !strings.Contains(logs.String(), "connection reset") {
		t.Errorf("log = %q, want the lookup's error", logs.String())
	}
}

// The session's own pull request is its unit's newest open one: not a
// merged one, nor an older open one.
func TestLinkMapOwnPR(t *testing.T) {
	f := newLinksFixture(t)
	units, u := f.withUnits()
	f.ticket.UnitID = u.ID
	_, err := units.Append(context.Background(), u.ID,
		NewUnitEvent(UnitSourceJam, f.now, UnitReportedData{State: ReportInReview, PR: "https://github.com/acme/app/pull/3"}),
		NewUnitEvent(UnitSourceJam, f.now, UnitReportedData{State: ReportInReview, PR: "https://github.com/acme/app/pull/4"}),
		NewUnitEvent(UnitSourceJam, f.now, UnitReportedData{State: ReportInReview, PR: "https://github.com/acme/app/pull/5"}),
		NewUnitEvent(UnitSourceJam, f.now, PRObservedData{URL: "https://github.com/acme/app/pull/5", State: PRMerged}))
	must(t, err)
	m := f.ic.LinkMap(f.ticket)
	if m.OwnPR != "https://github.com/acme/app/pull/4" || m.Tracker == nil || m.Tracker.Kind != "linear" || m.Tracker.Cred != "lin" {
		t.Fatalf("map %+v", m)
	}
}

// A switched project's pages link to the Books view: "<folder>/<path>" or a
// path within a book, when it names one page.
func TestLinkMapTreePages(t *testing.T) {
	st := NewMemStore()
	must(t, st.CreateProject("acme"))
	p, _ := st.GetProject("acme")
	must(t, st.PutInstance(Instance{ActorID: "s1", Name: "j.editor", Project: "acme", Phase: PhaseLive}))
	bm := books.NewMem(anchors.StripMarks)
	var pages []tree.Page
	var bks []books.TreeBook
	c := &tree.Counter{}
	for _, f := range []struct{ folder, path string }{{"help", "start.md"}, {"help", "guides/only.md"}, {"dev", "start.md"}} {
		pg, probs := tree.FromMarkdown(f.folder, f.path, "# T\n\nBody.\n", c, nil)
		if pg == nil || len(probs) > 0 {
			t.Fatal(probs)
		}
		pg.Label = f.folder + "/" + strings.TrimSuffix(f.path, ".md")
		pages = append(pages, *pg)
	}
	for _, f := range []string{"help", "dev"} {
		b := books.TreeBook{Folder: f, Name: f, Title: f, Label: f + "/"}
		for _, pg := range pages {
			if pg.Book == f {
				b.Nav = append(b.Nav, books.NavEntry{Page: pg.ID})
			}
		}
		bks = append(bks, b)
	}
	ic := NewIntercom(st, nil, intercom.NewMemLog(nil), func() int64 { return 0 }, nil)
	ic.SetBooks(bm)
	inst := Instance{ActorID: "s1", Project: "acme"}
	if m := ic.LinkMap(inst); m.Pages != nil {
		t.Fatal("a marks project has Pages")
	}
	_, err := bm.Replace(context.Background(), string(p.ID), books.Set{Commit: "c1"})
	must(t, err)
	must(t, bm.SwitchToTree(context.Background(), string(p.ID), bks, pages, nil, nil))
	m := ic.LinkMap(inst)
	if m.Pages == nil {
		t.Fatal("a tree project has no Pages")
	}
	for path, want := range map[string]string{
		"help/start.md":       "/app/user/p/acme/books/help/start",
		"help/guides/only.md": "/app/user/p/acme/books/help/guides/only",
		"guides/only.md":      "/app/user/p/acme/books/help/guides/only",
		"dev/start.md":        "/app/user/p/acme/books/dev/start",
		"start.md":            "", // in two books
		"nothing.md":          "",
	} {
		got, ok := m.Pages(path)
		if got != want || ok != (want != "") {
			t.Errorf("Pages(%q) = %q, %v; want %q", path, got, ok, want)
		}
	}
}

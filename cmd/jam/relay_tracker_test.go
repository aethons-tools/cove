package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/aethons-tools/cove/internal/dispatch/githubissues"
	"github.com/aethons-tools/cove/internal/dispatch/linear"
	"github.com/aethons-tools/cove/internal/ident"
	"github.com/aethons-tools/cove/internal/intercom"
	"github.com/aethons-tools/cove/internal/jam"
	"github.com/aethons-tools/cove/internal/kit"
	"github.com/aethons-tools/cove/internal/relay"
	"github.com/aethons-tools/cove/internal/ticketkey"
	"github.com/aethons-tools/cove/internal/tracker/trackertest"
)

// fakeFeeder is a fake commentFeeder recording the `since` it was called
// with and returning a canned comment slice.
type fakeFeeder struct {
	cs    []linear.FeedComment
	since time.Time
}

func (f *fakeFeeder) CommentFeed(ctx context.Context, since time.Time, limit int) ([]linear.FeedComment, error) {
	f.since = since
	return f.cs, nil
}

func TestLinearSurfacePollMapsFeed(t *testing.T) {
	started := time.Date(2026, 9, 14, 9, 0, 0, 0, time.UTC)
	ff := &fakeFeeder{cs: []linear.FeedComment{
		{ID: "c1", Body: "hold", CreatedAt: started.Add(time.Hour), Author: "Brent", IssueIdentifier: "ACME-42", ParentID: ""},
		{ID: "c2", Body: "?", CreatedAt: started.Add(2 * time.Hour), Author: "Brent", IssueIdentifier: "ACME-42", ParentID: "c1"},
	}}
	s := &trackerSurface{feed: ff, started: started}
	evs, next, err := s.Poll(context.Background(), "acme", "")
	if err != nil || len(evs) != 2 {
		t.Fatalf("poll: %v %+v", err, evs)
	}
	if evs[0].ForeignID != "c1" || evs[0].Surface != "ACME-42" || evs[0].Author != "Brent" || evs[1].ReplyToForeign != "c1" {
		t.Fatalf("event map: %+v", evs)
	}
	if ff.since != started { // empty cursor → started baseline
		t.Fatalf("empty cursor must poll from started, got %v", ff.since)
	}
	if next == "" {
		t.Fatal("next cursor must advance")
	}
	wantNext := started.Add(2 * time.Hour).Format(time.RFC3339Nano)
	if next != wantNext {
		t.Fatalf("next = %q, want %q", next, wantNext)
	}
	if err := s.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	if s.Service() != "linear" {
		t.Fatalf("Service() = %q", s.Service())
	}
}

func TestLinearSurfacePollSetSinceParses(t *testing.T) {
	started := time.Date(2026, 9, 14, 9, 0, 0, 0, time.UTC)
	since := time.Date(2026, 9, 14, 12, 0, 0, 0, time.UTC)
	ff := &fakeFeeder{}
	s := &trackerSurface{feed: ff, started: started}
	if _, _, err := s.Poll(context.Background(), "acme", since.Format(time.RFC3339Nano)); err != nil {
		t.Fatalf("poll: %v", err)
	}
	if !ff.since.Equal(since) {
		t.Fatalf("since = %v, want %v", ff.since, since)
	}
}

// GetProject returns the fake project record, if any was seeded. Tests that
// never populate projects get ok=false, which (for Resolve's purposes)
// behaves like a zero Project — ChatService=="" — preserving the Linear-only
// path.

// GetConnection treats a seeded Project.ChatService as a connection id whose
// kind is the id itself, so a fake project with ChatService "discord" is a
// discord chat service (the real store holds a con_ id there).

// ListProjects returns the seeded project names (Directory.Projects("discord")).

func (f *fakePoster) IssueByIdentifier(_ context.Context, identifier string) (string, error) {
	if f.resolveErr != nil {
		return "", f.resolveErr
	}
	id, ok := f.idByID[identifier]
	if !ok {
		return "", fmt.Errorf("no such identifier %q", identifier)
	}
	return id, nil
}

func (f *fakePoster) PostComment(_ context.Context, issueID, body string) error {
	if f.postErr != nil {
		return f.postErr
	}
	f.posts = append(f.posts, struct{ issueID, body string }{issueID, body})
	return nil
}

func TestDeliverPropagatesErrors(t *testing.T) {
	m := intercom.Squawk{Body: "x"}
	d := relay.Delivery{Service: "linear", Address: "ACME-7"}
	// resolve error
	s1 := &trackerSurface{poster: &fakePoster{resolveErr: fmt.Errorf("boom")}}
	if _, err := s1.Deliver(context.Background(), d, m); err == nil {
		t.Fatal("expected resolve error")
	}
	// post error
	s2 := &trackerSurface{poster: &fakePoster{idByID: map[string]string{"ACME-7": "iss_7"}, postErr: fmt.Errorf("nope")}}
	if _, err := s2.Deliver(context.Background(), d, m); err == nil {
		t.Fatal("expected post error")
	}
}

func TestFileCursorsRoundTrip(t *testing.T) {
	p := filepath.Join(t.TempDir(), "cursors.json")
	c, err := newFileCursors(p)
	if err != nil {
		t.Fatalf("newFileCursors: %v", err)
	}
	if got := c.Ingress("linear", "acme"); got != "" {
		t.Fatalf("Ingress before set = %q, want empty", got)
	}
	if err := c.SetIngress("linear", "acme", "2026-09-14T10:00:00Z"); err != nil {
		t.Fatalf("SetIngress: %v", err)
	}
	c2, err := newFileCursors(p) // reload
	if err != nil {
		t.Fatalf("newFileCursors reload: %v", err)
	}
	if c2.Ingress("linear", "acme") != "2026-09-14T10:00:00Z" {
		t.Fatal("cursor must persist across reload")
	}
}

func TestFileCursorsToleratesMissingOrTornFile(t *testing.T) {
	dir := t.TempDir()
	// missing file
	p := filepath.Join(dir, "nope.json")
	c, err := newFileCursors(p)
	if err != nil {
		t.Fatalf("newFileCursors missing: %v", err)
	}
	if got := c.Ingress("linear", "acme"); got != "" {
		t.Fatalf("Ingress on missing file = %q", got)
	}
}

func TestFileMarkersRoundTripAndReload(t *testing.T) {
	p := filepath.Join(t.TempDir(), "markers.json")
	m, err := newFileMarkers(p)
	if err != nil {
		t.Fatalf("newFileMarkers: %v", err)
	}
	if m.has("linear") {
		t.Fatal("fresh markers must not have linear")
	}
	want := relay.EgressMark{LastSeq: 9, Pending: map[string]map[string]bool{"id-10": {"human:a": true}}}
	if err := m.SetEgress("linear", want); err != nil {
		t.Fatalf("SetEgress: %v", err)
	}
	if !m.has("linear") {
		t.Fatal("has(linear) false after SetEgress")
	}
	m2, err := newFileMarkers(p) // reload from disk
	if err != nil {
		t.Fatalf("reload: %v", err)
	}
	got := m2.Egress("linear")
	if got.LastSeq != 9 || !got.Pending["id-10"]["human:a"] {
		t.Fatalf("reloaded mark = %+v, want %+v", got, want)
	}
	if got := m2.Egress("discord"); got.LastSeq != 0 || got.Pending != nil {
		t.Fatalf("unset service must be zero EgressMark, got %+v", got)
	}
}

// TestFileMarkersNeedsSeedOnZeroLastSeq guards the COV-184 upgrade path: a
// pre-COV-184 marker persisted the low-water as LastMsg (a string id). That
// field no longer exists on EgressMark, so loading an old marker file leaves
// a present-but-zero LastSeq entry. needsSeed must treat that the same as
// "no marker at all" so the cmd seed step re-seeds to the current tail
// instead of resuming egress from Seq 0 (which would re-deliver the backlog).
func TestFileMarkersNeedsSeedOnZeroLastSeq(t *testing.T) {
	p := filepath.Join(t.TempDir(), "markers.json")
	m, err := newFileMarkers(p)
	if err != nil {
		t.Fatalf("newFileMarkers: %v", err)
	}
	if !m.needsSeed("linear") {
		t.Fatal("fresh markers: needsSeed(linear) must be true")
	}

	// Simulate an old-format marker file: {"linear": {}} — present key, no
	// LastSeq (as if LastMsg had been dropped by the field rename).
	if err := os.WriteFile(p, []byte(`{"linear": {}}`), 0o600); err != nil {
		t.Fatalf("write old-format marker: %v", err)
	}
	m2, err := newFileMarkers(p)
	if err != nil {
		t.Fatalf("newFileMarkers reload: %v", err)
	}
	if !m2.has("linear") {
		t.Fatal("old-format marker: has(linear) must be true (key present)")
	}
	if !m2.needsSeed("linear") {
		t.Fatal("old-format marker (LastSeq==0): needsSeed(linear) must be true")
	}

	// A properly-seeded marker (nonzero LastSeq) must NOT re-seed.
	if err := m2.SetEgress("linear", relay.EgressMark{LastSeq: 5}); err != nil {
		t.Fatalf("SetEgress: %v", err)
	}
	if m2.needsSeed("linear") {
		t.Fatal("nonzero LastSeq: needsSeed(linear) must be false")
	}
}

func TestFileMarkersMissingFileStartsEmpty(t *testing.T) {
	m, err := newFileMarkers(filepath.Join(t.TempDir(), "nope.json"))
	if err != nil {
		t.Fatalf("newFileMarkers missing: %v", err)
	}
	if m.has("linear") {
		t.Fatal("missing file must start empty")
	}
}

// TestFileMarkersEgressIsDeepCopied guards against the COV-182 data race:
// Jam runs two relay engines (linear + discord) sharing one
// *fileMarkers. If Egress/SetEgress ever hand out or store an EgressMark
// whose Pending map aliases fileMarkers' stored map, one engine's goroutine
// can mutate that map without fm.mu held while the other engine's SetEgress
// concurrently iterates it in json.MarshalIndent — a fatal concurrent map
// iteration/write. Both directions (read-then-mutate, and mutate-after-set)
// must be insulated by a deep copy.
func TestFileMarkersEgressIsDeepCopied(t *testing.T) {
	p := filepath.Join(t.TempDir(), "markers.json")
	m, err := newFileMarkers(p)
	if err != nil {
		t.Fatalf("newFileMarkers: %v", err)
	}

	if err := m.SetEgress("linear", relay.EgressMark{
		LastSeq: 1,
		Pending: map[string]map[string]bool{"m1": {"t1": true}},
	}); err != nil {
		t.Fatalf("SetEgress: %v", err)
	}

	// Read path: mutating the returned mark must not reach the store.
	got := m.Egress("linear")
	got.Pending["m1"]["t1"] = false
	got.Pending["m2"] = map[string]bool{"t2": true}

	got2 := m.Egress("linear")
	if !got2.Pending["m1"]["t1"] {
		t.Fatalf("store mutated via Egress-returned map: got2 = %+v", got2)
	}
	if _, ok := got2.Pending["m2"]; ok {
		t.Fatalf("store gained key added via Egress-returned map: got2 = %+v", got2)
	}

	// Write path: mutating the mark AFTER SetEgress must not reach the store.
	orig := relay.EgressMark{
		LastSeq: 2,
		Pending: map[string]map[string]bool{"m1": {"t1": true}},
	}
	if err := m.SetEgress("x", orig); err != nil {
		t.Fatalf("SetEgress: %v", err)
	}
	orig.Pending["m1"]["t1"] = false

	got3 := m.Egress("x")
	if !got3.Pending["m1"]["t1"] {
		t.Fatalf("store mutated via caller's map after SetEgress: got3 = %+v", got3)
	}
}

// Discord ingress covers every project whose chat service is discord (not just
// a Requisitioner's project), plus each project with a tracker relay; a
// tracker relay polls its own project only.
func TestDirectoryProjectsDiscordListsAllDiscordProjects(t *testing.T) {
	st := newTestStore(t)
	mustCreateProject(t, st, "acme", "beta", "gamma", "delta")
	for p, svc := range map[string]string{"acme": "discord", "beta": "discord", "gamma": ""} {
		if err := st.SetChatService(p, svc); err != nil {
			t.Fatal(err)
		}
	}
	sorted := func(ss []string) []string { // by name, for reading
		var out []string
		for _, s := range ss {
			out = append(out, jam.ProjectName(st, s))
		}
		sort.Strings(out)
		return out
	}
	trackers := func(names ...string) func() []string {
		return func() []string {
			var out []string
			for _, n := range names {
				id, _ := jam.ProjectIDOf(st, n)
				out = append(out, string(id))
			}
			return out
		}
	}

	noRequisitioner := &directory{store: st}
	if got := sorted(noRequisitioner.Projects("discord")); !reflect.DeepEqual(got, []string{"acme", "beta"}) {
		t.Fatalf("discord projects (no Requisitioner) = %v, want [acme beta]", got)
	}
	withRequisitioner := &directory{store: st, trackers: trackers("gamma")}
	if got := sorted(withRequisitioner.Projects("discord")); !reflect.DeepEqual(got, []string{"acme", "beta", "gamma"}) {
		t.Fatalf("discord projects (Requisitioner on gamma) = %v, want [acme beta gamma]", got)
	}
	if got := (&directory{store: st, trackers: trackers("acme")}).Projects("discord"); len(got) != 2 {
		t.Fatalf("Requisitioner project already discord must not repeat: %v", got)
	}
	if got := sorted((&directory{store: st, trackers: trackers("gamma", "delta")}).Projects("discord")); !reflect.DeepEqual(got, []string{"acme", "beta", "delta", "gamma"}) {
		t.Fatalf("discord projects (Requisitioners on gamma and delta) = %v", got)
	}
	if got := withRequisitioner.Projects("linear"); got != nil {
		t.Fatalf("the directory polls no tracker (its relays do): %v", got)
	}
	gamma := trackers("gamma")()[0]
	if got := (&trackerRelay{directory: withRequisitioner, project: gamma, kind: "linear"}).Projects("linear"); !reflect.DeepEqual(got, []string{gamma}) {
		t.Fatalf("gamma's tracker relay polls %v, want [gamma]", got)
	}
}

// TestLinearDeliverEscapesPlainText: a text/plain squawk is escaped so Linear
// shows it literally; markdown (the default) is posted byte-for-byte. The
// prefix (@handle) is ours and never escaped.
func TestLinearDeliverEscapesPlainText(t *testing.T) {
	fp := &fakePoster{idByID: map[string]string{"ACME-1": "issue-1"}}
	s := &trackerSurface{poster: fp}
	d := relay.Delivery{Address: "ACME-1", BodyPrefix: "@alice "}
	from := ident.ID("cove-1")
	if _, err := s.Deliver(context.Background(), d, intercom.Squawk{From: from, Body: "**bold**", ContentType: intercom.ContentMarkdown}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Deliver(context.Background(), d, intercom.Squawk{From: from, Body: "2 * 3\n- x", ContentType: intercom.ContentPlain}); err != nil {
		t.Fatal(err)
	}
	if len(fp.posts) != 2 || fp.posts[0].body != "@alice **bold**" || fp.posts[1].body != "@alice 2 \\* 3  \n\\- x" {
		t.Fatalf("posts = %+v", fp.posts)
	}
}

// fakePoster is a fake commentPoster: canned identifier→id resolution and
// recorded posts, so Deliver is testable without a live Linear client.
type fakePoster struct {
	posts               []struct{ issueID, body string }
	idByID              map[string]string // identifier -> internal id
	postErr, resolveErr error
}

// At the cutover a relay's mark moves onto the channel log: undelivered
// legacy squawks are skipped, legacy in-flight entries dropped, and a settled
// mark is left alone.
func TestFileMarkersSettleCutover(t *testing.T) {
	fm, err := newFileMarkers(filepath.Join(t.TempDir(), "m.json"))
	if err != nil {
		t.Fatal(err)
	}
	if err := fm.SetEgress("linear", relay.EgressMark{LastSeq: 7, Pending: map[string]map[string]bool{"old": {"ACME-1": true}}}); err != nil {
		t.Fatal(err)
	}
	seqOf := func(id string) (int64, bool) {
		return map[string]int64{"old": 9, "new": 12}[id], id == "old" || id == "new"
	}
	skipped, err := fm.settleCutover("linear", 11, seqOf)
	if err != nil || skipped != 3 {
		t.Fatalf("settle = %d, %v; want 3 legacy seqs skipped", skipped, err)
	}
	if mk := fm.Egress("linear"); mk.LastSeq != 10 || len(mk.Pending) != 0 {
		t.Fatalf("mark = %+v", mk)
	}
	if err := fm.SetEgress("linear", relay.EgressMark{LastSeq: 12, Pending: map[string]map[string]bool{"new": {"x": true}}}); err != nil {
		t.Fatal(err)
	}
	if skipped, _ := fm.settleCutover("linear", 11, seqOf); skipped != 0 || len(fm.Egress("linear").Pending) != 1 {
		t.Fatalf("a settled mark must be left alone: %+v", fm.Egress("linear"))
	}
	if skipped, _ := fm.settleCutover("discord", 11, seqOf); skipped != 0 || fm.has("discord") {
		t.Fatal("an unseeded mark stays unseeded")
	}
}

// Cursors are kept by project id: one an older Jam stored by name is
// re-keyed once (the old file kept as .bak), and either reference reads it.
func TestFileCursorsKeyedByProjectID(t *testing.T) {
	p := filepath.Join(t.TempDir(), "cursors.json")
	if err := os.WriteFile(p, []byte(`{"linear/acme":"c1","discord/ghost":"c2"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	c, err := newFileCursors(p)
	if err != nil {
		t.Fatal(err)
	}
	key := func(ref string) string {
		if ref == "acme" || ref == "prj_a" {
			return "prj_a"
		}
		return ref
	}
	if err := c.keyedBy(key); err != nil {
		t.Fatal(err)
	}
	if c.Ingress("linear", "acme") != "c1" || c.Ingress("linear", "prj_a") != "c1" || c.Ingress("discord", "ghost") != "c2" {
		t.Fatalf("cursors = %v", c.m)
	}
	if _, err := os.Stat(p + ".bak"); err != nil {
		t.Fatalf("no .bak: %v", err)
	}
	data, _ := os.ReadFile(p)
	if !strings.Contains(string(data), `"linear/prj_a"`) || strings.Contains(string(data), `"linear/acme"`) {
		t.Fatalf("file = %s", data)
	}
}

// A torn cursors file falls back to the .bak a re-key left; an id key that
// already exists wins over a name key re-keyed onto it; a later re-key keeps
// the first .bak.
func TestFileCursorsRecoveryAndPrecedence(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "cursors.json")
	if err := os.WriteFile(p, []byte(`{"linear/acme":"old","linear/prj_a":"new"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	c, _ := newFileCursors(p)
	key := func(ref string) string {
		if ref == "acme" {
			return "prj_a"
		}
		return ref
	}
	if err := c.keyedBy(key); err != nil {
		t.Fatal(err)
	}
	if got := c.Ingress("linear", "prj_a"); got != "new" {
		t.Fatalf("the existing id key must win: %q", got)
	}
	first, _ := os.ReadFile(p + ".bak")
	// A torn main file: the .bak is read instead of starting empty.
	if err := os.WriteFile(p, []byte(`{"linear/prj_a":`), 0o600); err != nil {
		t.Fatal(err)
	}
	c2, _ := newFileCursors(p)
	if got := c2.Ingress("linear", "acme"); got != "old" {
		t.Fatalf("torn file: cursor = %q, want the .bak's", got)
	}
	if err := c2.keyedBy(key); err != nil {
		t.Fatal(err)
	}
	if again, _ := os.ReadFile(p + ".bak"); string(again) != string(first) {
		t.Fatalf("the first .bak was overwritten: %s", again)
	}
}

// Final fix 3: a delivery to a ticket the tracker can never take (on another
// repo, or no ticket key at all) is permanent, so egress skips it; any other
// resolve failure stays retryable.
func TestDeliverUndeliverableTicketIsPermanent(t *testing.T) {
	m := intercom.Squawk{Body: "x"}
	d := relay.Delivery{Service: "github", Address: "other/repo#7"}
	for _, err := range []error{
		fmt.Errorf("githubissues: ticket other/repo#7: %w", ticketkey.ErrOtherRepo),
		ticketkey.ErrGitHub,
	} {
		s := &trackerSurface{service: "github", poster: &fakePoster{resolveErr: err}}
		if _, got := s.Deliver(context.Background(), d, m); !errors.Is(got, relay.ErrPermanent) {
			t.Errorf("resolve error %v → %v; want ErrPermanent", err, got)
		}
	}
	s := &trackerSurface{service: "github", poster: &fakePoster{resolveErr: errors.New("down")}}
	if _, got := s.Deliver(context.Background(), d, m); got == nil || errors.Is(got, relay.ErrPermanent) {
		t.Errorf("a transient resolve error → %v; want retryable", got)
	}
}

// An older Jam's tracker mark, kept by kind, moves once to the relay's
// connection-and-project key: nothing re-posts or drops after the upgrade,
// and a second relay of the kind starts afresh.
func TestFileMarkersAdoptLegacyTrackerMark(t *testing.T) {
	path := filepath.Join(t.TempDir(), "markers.json")
	fm, err := newFileMarkers(path)
	if err != nil {
		t.Fatal(err)
	}
	legacy := relay.EgressMark{LastSeq: 41, Pending: map[string]map[string]bool{"m42": {"ACME-7": true}}}
	if err := fm.SetEgress("linear", legacy); err != nil {
		t.Fatal(err)
	}
	if err := fm.SetEgress("discord", relay.EgressMark{LastSeq: 7}); err != nil {
		t.Fatal(err)
	}
	key := trackerMarkKey("linear", "con_a", "prj_a")
	if moved, err := fm.adopt("linear", key); err != nil || !moved {
		t.Fatalf("adopt = %v %v, want moved", moved, err)
	}
	reopened, err := newFileMarkers(path)
	if err != nil {
		t.Fatal(err)
	}
	marks := trackerMarks{fm: reopened, key: key}
	if got := marks.Egress("linear"); !reflect.DeepEqual(got, legacy) || reopened.needsSeed(key) {
		t.Fatalf("relay's mark = %+v, want the legacy %+v (not re-seeded)", got, legacy)
	}
	if reopened.has("linear") || reopened.Egress("discord").LastSeq != 7 {
		t.Fatal("the legacy key stays, or another service's mark moved")
	}
	other := trackerMarkKey("linear", "con_b", "prj_b")
	if moved, err := reopened.adopt("linear", other); err != nil || moved || !reopened.needsSeed(other) {
		t.Fatalf("a second relay adopted %v %v; want it seeded afresh", moved, err)
	}
	if err := marks.SetEgress("linear", relay.EgressMark{LastSeq: 50}); err != nil {
		t.Fatal(err)
	}
	if reopened.Egress(key).LastSeq != 50 || reopened.has("linear") {
		t.Fatal("the relay's mark is not kept under its key")
	}
}

// ticketDirectory routes every message to one GitHub ticket, for driving the
// egress engine over a trackerSurface.
type ticketDirectory struct{ address string }

func (ticketDirectory) Projects(string) []string { return nil }
func (d ticketDirectory) Surfaces(service string, _ intercom.Squawk) []relay.Delivery {
	return []relay.Delivery{{Service: service, Address: d.address}}
}
func (ticketDirectory) Route(string, string, relay.Event) (relay.Routed, bool) {
	return relay.Routed{}, false
}
func (ticketDirectory) Post(relay.Routed, intercom.Squawk) error { return nil }

// COV-722: a message to a ticket GitHub answers 404 (missing) or 410
// (deleted) for, on the resolve or on the post, is dropped as permanent, and
// the service's egress moves past it; any other failure stays retryable.
func TestDeliverMissingTicketIsPermanentAndEgressAdvances(t *testing.T) {
	for _, step := range []string{"resolve", "post"} {
		for _, code := range []int{http.StatusNotFound, http.StatusGone} {
			t.Run(fmt.Sprintf("%s %d", step, code), func(t *testing.T) {
				var mu sync.Mutex
				calls := 0
				mux := http.NewServeMux()
				mux.HandleFunc("GET /repos/acme/board/issues/7", func(w http.ResponseWriter, r *http.Request) {
					mu.Lock()
					calls++
					mu.Unlock()
					if step == "resolve" {
						w.WriteHeader(code)
						io.WriteString(w, `{"message":"gone"}`)
						return
					}
					io.WriteString(w, `{"number":7,"state":"open"}`)
				})
				mux.HandleFunc("POST /repos/acme/board/issues/7/comments", func(w http.ResponseWriter, r *http.Request) {
					w.WriteHeader(code)
					io.WriteString(w, `{"message":"gone"}`)
				})
				srv := httptest.NewServer(mux)
				t.Cleanup(srv.Close)
				gh, err := githubissues.NewJam(kit.GitHubTracker{Repo: "acme/board", States: trackertest.GitHubStates()}, trackertest.Token, trackertest.Rewrite(srv))
				if err != nil {
					t.Fatal(err)
				}
				surf := &trackerSurface{service: "github", poster: gh}
				d := relay.Delivery{Service: "github", Address: "acme/board#7"}
				if _, err := surf.Deliver(context.Background(), d, intercom.Squawk{Body: "x"}); !errors.Is(err, relay.ErrPermanent) {
					t.Fatalf("Deliver = %v; want ErrPermanent", err)
				}

				lg := intercom.NewMemLog(nil)
				var last intercom.Squawk
				for range 2 {
					if last, err = lg.Append(intercom.Squawk{Channel: "chn_01j9q3aaaaaaaaaaaaaaaaaaaa", From: "ses_01j9q3aaaaaaaaaaaaaaaaaaaa", Body: "hi"}, nil); err != nil {
						t.Fatal(err)
					}
				}
				markers := newMemMarkers("github", relay.EgressMark{})
				eng := relay.New(surf, lg, markers, noCursors{}, ticketDirectory{address: d.Address}, relay.Config{EgressEnabled: true, EgressPoll: 5 * time.Millisecond, IngressPoll: time.Hour}, nil)
				ctx, cancel := context.WithCancel(context.Background())
				done := make(chan struct{})
				go func() { eng.Run(ctx); close(done) }()
				waitEgress := func(seq int64) {
					t.Helper()
					deadline := time.Now().Add(5 * time.Second)
					for markers.Egress("github").LastSeq < seq {
						if time.Now().After(deadline) {
							cancel()
							<-done
							t.Fatalf("github egress stuck at %d, want %d", markers.Egress("github").LastSeq, seq)
						}
						time.Sleep(5 * time.Millisecond)
					}
				}
				waitEgress(last.Seq)
				// A later message: once egress is past it, a tick ran after the
				// first two were skipped, and would have retried them.
				if last, err = lg.Append(intercom.Squawk{Channel: "chn_01j9q3aaaaaaaaaaaaaaaaaaaa", From: "ses_01j9q3aaaaaaaaaaaaaaaaaaaa", Body: "hi"}, nil); err != nil {
					t.Fatal(err)
				}
				waitEgress(last.Seq)
				cancel()
				<-done
				mu.Lock()
				defer mu.Unlock()
				if calls != 4 { // the direct Deliver, then once per message
					t.Fatalf("GitHub asked for the ticket %d times; want 4 (no retries)", calls)
				}
			})
		}
	}
	// Any other status stays retryable.
	mux := http.NewServeMux()
	mux.HandleFunc("GET /repos/acme/board/issues/7", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusBadGateway)
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	gh, err := githubissues.NewJam(kit.GitHubTracker{Repo: "acme/board", States: trackertest.GitHubStates()}, trackertest.Token, trackertest.Rewrite(srv))
	if err != nil {
		t.Fatal(err)
	}
	surf := &trackerSurface{service: "github", poster: gh}
	if _, err := surf.Deliver(context.Background(), relay.Delivery{Service: "github", Address: "acme/board#7"}, intercom.Squawk{Body: "x"}); err == nil || errors.Is(err, relay.ErrPermanent) {
		t.Fatalf("Deliver on a 502 = %v; want retryable", err)
	}
}

//go:build browser

package userui

import (
	"context"
	"encoding/json"
	"fmt"
	"html"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/chromedp/cdproto/cdp"
	"github.com/chromedp/cdproto/emulation"
	cdplog "github.com/chromedp/cdproto/log"
	"github.com/chromedp/cdproto/runtime"
	"github.com/chromedp/chromedp"

	"github.com/aethons-tools/cove/internal/intercom"
	"github.com/aethons-tools/cove/internal/jam"
	"github.com/aethons-tools/cove/internal/jam/appui"
	"github.com/aethons-tools/cove/internal/jam/collab"
	"github.com/aethons-tools/cove/internal/jam/push"
	"github.com/aethons-tools/cove/internal/jam/sessionevents"
	"github.com/aethons-tools/cove/internal/jam/uiassets"
	"github.com/aethons-tools/cove/internal/signal"
	"github.com/aethons-tools/cove/internal/signal/signaltest"
)

// pageProblems collects, from when its step runs, the tab's CSP violations
// (Log "security" entries — they never reach the console API), error log
// entries, and uncaught exceptions.
type pageProblems struct {
	mu   sync.Mutex
	list []string
}

func (p *pageProblems) add(s string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.list = append(p.list, s)
}

func (p *pageProblems) all() []string {
	p.mu.Lock()
	defer p.mu.Unlock()
	return append([]string(nil), p.list...)
}

// noBoard is the status API's URL, which answers 404 with no status board.
var noBoard = regexp.MustCompile(`/app/user/api/projects/[^/]+/status$`)

func (p *pageProblems) watch(ctx context.Context) step {
	return chromedp.Func(func(_ context.Context, tg *chromedp.Target) error {
		// Subscribe before enabling, so the entries Enable replays arrive too.
		go func() {
			for e, err := range cdp.Events(ctx, tg, cdplog.EntryAdded) {
				if err != nil {
					return
				}
				// The test servers have no status board, which a wide
				// screen's map tab asks for.
				if e.Entry.Source == cdplog.EntrySourceNetwork && noBoard.MatchString(e.Entry.URL) {
					continue
				}
				if e.Entry.Source == cdplog.EntrySourceSecurity || e.Entry.Level == cdplog.EntryLevelError {
					p.add(string(e.Entry.Source) + ": " + e.Entry.Text)
				}
			}
		}()
		go func() {
			for e, err := range cdp.Events(ctx, tg, runtime.ExceptionThrown) {
				if err != nil {
					return
				}
				p.add("exception: " + e.ExceptionDetails.Text)
			}
		}()
		return nil
	})
}

// The Jam app loads under its CSP, shows the member's rail from the API, and
// deep-links on reload (spec slice 1).
func TestBrowserAppShowsRail(t *testing.T) {
	if !uiassets.AppBuilt() {
		t.Skip("the Jam app bundle isn't built (just app)")
	}
	ctx := browserCtx(t)
	e, p := fixture()
	api := Handler(e.Deps, nil)
	srv := httptest.NewServer(withPWA(func(w http.ResponseWriter, r *http.Request) {
		r = appui.WithPrincipal(jam.WithParticipant(r, p), appui.Principal{User: &p})
		api.ServeHTTP(w, r)
	}))
	t.Cleanup(srv.Close)

	var problems pageProblems
	// The rail links a conversation by its short id.
	rail := chromedp.CSS(`[role="dialog"][aria-label="Lists"] a[href^="/app/user/c/"]`)
	var label string
	err := chromedp.Do(ctx,
		problems.watch(ctx),
		call(cdplog.Enable, cdp.Empty{}),
		call(runtime.Enable, cdp.Empty{}),
		chromedp.EmulateViewport(800, 900),
		chromedp.Navigate(srv.URL+"/app/user/c/"+engID),
		chromedp.WaitVisible(chromedp.CSS(`h2`)), // the conversation opened from the deep link
		// A narrow screen's ☰ opens the rail, in the drawer's Conversations.
		chromedp.Click(chromedp.CSS(`button[aria-label="Lists"]`)),
		chromedp.WaitVisible(rail),
		into(&label, chromedp.Text(rail)),
	)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(label, "eng") {
		t.Errorf("rail link = %q, want eng", label)
	}
	for _, pr := range problems.all() {
		t.Errorf("page problem: %s", pr)
	}
}

// testChanges is an in-memory bus the test fires by hand (the events
// stream's `changed`).
type testChanges struct {
	bus signal.Bus
	n   atomic.Int64
}

func newTestChanges(t *testing.T) *testChanges { return &testChanges{bus: signaltest.Bus(t)} }

func (c *testChanges) fire() {
	c.bus.Publish(signal.Signal{V: signal.Version, ID: fmt.Sprintf("intercom:test-%d", c.n.Add(1)), At: time.Now(),
		Source: signal.SourceIntercom, Intercom: &signal.Intercom{Channel: engID}})
}

// The conversation renders squawkrender's markdown (code blocks get a copy
// button), raw HTML stays inert under the CSP, a long conversation opens at
// its newest message, and a new message arrives live (events → refetch).
func TestBrowserAppConversation(t *testing.T) {
	if !uiassets.AppBuilt() {
		t.Skip("the Jam app bundle isn't built (just app)")
	}
	ctx := browserCtx(t)
	e, p := fixture()
	for i := 0; i < 60; i++ {
		e.post(p.UserID, fmt.Sprintf("filler %d", i), "")
	}
	e.post(p.UserID, "```\ngo test ./...\n```\n<img src=x onerror=\"window.__pwned=1\"> <script>window.__pwned=2</script>", "")
	changes := newTestChanges(t)
	api := Handler(e.Deps, nil, WithSignals(changes.bus))
	srv := httptest.NewServer(withPWA(func(w http.ResponseWriter, r *http.Request) {
		r = appui.WithPrincipal(jam.WithParticipant(r, p), appui.Principal{User: &p})
		api.ServeHTTP(w, r)
	}))
	// The open events stream would hold srv.Close until it times out.
	t.Cleanup(func() { srv.CloseClientConnections(); srv.Close() })

	var problems pageProblems
	var pwned, atBottom bool
	var codeButtons int
	err := chromedp.Do(ctx,
		problems.watch(ctx),
		call(cdplog.Enable, cdp.Empty{}),
		call(runtime.Enable, cdp.Empty{}),
		chromedp.Navigate(srv.URL+"/app/user/c/"+engID),
		chromedp.WaitVisible(chromedp.CSS(`button[aria-label="Copy code"]`)),
		into(&codeButtons, chromedp.Evaluate[int](`document.querySelectorAll('button[aria-label="Copy code"]').length`)),
		into(&pwned, chromedp.Evaluate[bool](`!!window.__pwned || !!document.querySelector('[data-seq] img[onerror], [data-seq] script')`)),
		chromedp.Sleep(300*time.Millisecond), // layout settles, then the scroll pin
		// The messages' viewport (the rail's comes first in the DOM).
		into(&atBottom, chromedp.Evaluate[bool](`(() => { const v = document.querySelector('[data-seq]')?.closest('.mantine-ScrollArea-viewport'); return !!v && v.scrollHeight - v.scrollTop - v.clientHeight < 40; })()`)),
	)
	if err != nil {
		t.Fatal(err)
	}
	if codeButtons != 1 {
		t.Errorf("code copy buttons = %d, want 1", codeButtons)
	}
	if pwned {
		t.Error("raw HTML in a body ran or reached the DOM")
	}
	if !atBottom {
		t.Error("a long conversation didn't open at its newest message")
	}

	// A new message shows up without a reload: the stream's `changed`
	// invalidates the conversation (an invalidation refetches even within
	// the queries' staleTime).
	e.post(p.UserID, "arrived live", "")
	changes.fire()
	var last string
	for i := 0; i < 50 && !strings.Contains(last, "arrived live"); i++ {
		changes.fire() // idempotent: covers a fire before the EventSource connected
		if err := chromedp.Do(ctx, into(&last, chromedp.Evaluate[string](`[...document.querySelectorAll('[data-seq]')].pop()?.innerText ?? ''`))); err != nil {
			t.Fatal(err)
		}
		time.Sleep(100 * time.Millisecond)
	}
	if !strings.Contains(last, "arrived live") {
		t.Errorf("new message didn't arrive; last row = %q", last)
	}
	for _, pr := range problems.all() {
		t.Errorf("page problem: %s", pr)
	}
}

// Typing a reply and pressing Ctrl+Enter (headless Chrome reports a Linux
// platform) sends it through POST api/messages; it shows in the list, and
// the box is empty again. Shift+Ctrl+V pastes as code.
func TestBrowserAppComposerSends(t *testing.T) {
	if !uiassets.AppBuilt() {
		t.Skip("the Jam app bundle isn't built (just app)")
	}
	ctx := browserCtx(t)
	e, p := fixture()
	e.Send = jam.NewParticipantSendHandler(e.st, e.Intercom, nil)
	changes := newTestChanges(t)
	api := Handler(e.Deps, nil, WithSignals(changes.bus))
	srv := httptest.NewServer(withPWA(func(w http.ResponseWriter, r *http.Request) {
		r = appui.WithPrincipal(jam.WithParticipant(r, p), appui.Principal{User: &p})
		api.ServeHTTP(w, r)
	}))
	t.Cleanup(func() { srv.CloseClientConnections(); srv.Close() })

	box := chromedp.CSS(`textarea[aria-label="Message eng"]`)
	var problems pageProblems
	var value string
	err := chromedp.Do(ctx,
		problems.watch(ctx),
		call(cdplog.Enable, cdp.Empty{}),
		call(runtime.Enable, cdp.Empty{}),
		chromedp.Navigate(srv.URL+"/app/user/c/"+engID),
		chromedp.WaitVisible(box),
		chromedp.SendKeys(box, "sent from the app"),
		chromedp.KeyEvent("\r", chromedp.KeyModifiers(chromedp.ModifierCtrl)),
	)
	if err != nil {
		t.Fatal(err)
	}
	var last string
	for i := 0; i < 50 && !strings.Contains(last, "sent from the app"); i++ {
		if err := chromedp.Do(ctx, into(&last, chromedp.Evaluate[string](`[...document.querySelectorAll('[data-seq]')].pop()?.innerText ?? ''`))); err != nil {
			t.Fatal(err)
		}
		time.Sleep(100 * time.Millisecond)
	}
	if !strings.Contains(last, "sent from the app") {
		t.Errorf("sent message didn't show; last row = %q", last)
	}
	if err := chromedp.Do(ctx, into(&value, chromedp.Value(box))); err != nil || value != "" {
		t.Errorf("box after send = %q, %v", value, err)
	}
	ms := e.lg.ChannelSince(e.room.ID, 0, 0)
	if got := ms[len(ms)-1]; got.Body != "sent from the app" || got.From != p.UserID {
		t.Errorf("log's last = %+v", got)
	}

	// Paste as code (the composer marks the box on the shortcut's keydown and
	// wraps the real paste that follows).
	err = chromedp.Do(ctx,
		copy(srv.URL, "a ```b``` c"),
		chromedp.SendKeys(box, "see:"),
		chromedp.KeyEvent("V", chromedp.KeyModifiers(chromedp.ModifierCtrl, chromedp.ModifierShift)),
		into(&value, chromedp.Value(box)),
	)
	if err != nil {
		t.Fatal(err)
	}
	if want := "see:\n````\na ```b``` c\n````\n"; value != want {
		t.Errorf("paste as code: box = %q, want %q", value, want)
	}
	for _, pr := range problems.all() {
		t.Errorf("page problem: %s", pr)
	}
}

// An ask renders as a card; choosing an option records the answer (the
// log's ask state) and the card shows who chose what.
func TestBrowserAppAnswersAnAsk(t *testing.T) {
	if !uiassets.AppBuilt() {
		t.Skip("the Jam app bundle isn't built (just app)")
	}
	ctx := browserCtx(t)
	e, p := fixture()
	m := e.ask(intercom.AskEvent{Question: "Merge PR #12?", Options: yesNoOpts})
	changes := newTestChanges(t)
	api := Handler(e.Deps, nil, WithSignals(changes.bus))
	srv := httptest.NewServer(withPWA(func(w http.ResponseWriter, r *http.Request) {
		r = appui.WithPrincipal(jam.WithParticipant(r, p), appui.Principal{User: &p})
		api.ServeHTTP(w, r)
	}))
	t.Cleanup(func() { srv.CloseClientConnections(); srv.Close() })

	var problems pageProblems
	var text string
	hold := chromedp.CSS(`#ask-` + m.ID + ` button:nth-of-type(2)`) // Ship it, Hold, Other…
	err := chromedp.Do(ctx,
		problems.watch(ctx),
		call(cdplog.Enable, cdp.Empty{}),
		call(runtime.Enable, cdp.Empty{}),
		chromedp.Navigate(srv.URL+"/app/user/c/"+engID),
		chromedp.WaitVisible(hold),
		chromedp.Click(hold),
		chromedp.WaitVisible(chromedp.CSS(`#ask-`+m.ID+` b`)),
		into(&text, chromedp.Text(chromedp.CSS(`#ask-`+m.ID))),
	)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(text, "alice chose") || !strings.Contains(text, "Hold") {
		t.Errorf("card after answering = %q", text)
	}
	if a, ok := e.Intercom.GetAsk(m.ID); !ok || a.Answer == nil || a.Answer.Choice != "no" {
		t.Errorf("ask state = %+v", a)
	}
	for _, pr := range problems.all() {
		t.Errorf("page problem: %s", pr)
	}
}

// A conversation tab's session parts (the stage page, Tab kinds and
// Session status), under the CSP: ?tab=status brings Session status
// forward, with the picked session's facts under its card; Thinking,
// Previews, and Artifacts share one group, beside the conversation's;
// ?tab=previews brings Previews forward; and a conversation tab's title is
// the conversation's name, not its id.
func TestBrowserAppSessionPane(t *testing.T) {
	if !uiassets.AppBuilt() {
		t.Skip("the Jam app bundle isn't built (just app)")
	}
	ctx := browserCtx(t)
	e, p, personal, standing, _ := sessionEnv(t)
	api := Handler(e.Deps, nil)
	srv := httptest.NewServer(withPWA(func(w http.ResponseWriter, r *http.Request) {
		r = asPrincipal(r, p, false)
		api.ServeHTTP(w, r)
	}))
	t.Cleanup(func() { srv.CloseClientConnections(); srv.Close() })

	home, other := e.homeOf(t, personal), e.homeOf(t, standing)
	front := func(part string) string {
		return `!!part(` + strconv.Quote(part) + `) && part(` + strconv.Quote(part) + `).classList.contains('dv-active-tab')`
	}
	group := func(part string) string { return `part(` + strconv.Quote(part) + `).closest('.dv-groupview')` }
	facts := func(text string) string { return `inner().textContent.includes(` + strconv.Quote(text) + `)` }
	var problems pageProblems
	var together bool
	var title string
	err := chromedp.Do(ctx,
		problems.watch(ctx),
		call(cdplog.Enable, cdp.Empty{}),
		call(runtime.Enable, cdp.Empty{}),
		chromedp.EmulateViewport(1400, 900),
		chromedp.Navigate(srv.URL+"/app/user/c/"+home+"?tab=status"),
		waitJS(`!!document.querySelector('.jam-stage-box .dv-tab')`),
		js(new(bool), stageJS),
		waitJS(`!!tab(`+strconv.Quote(home)+`) && !!inner()`),
		waitJS(front("Session status")),
		waitJS(facts("Turns")+` && `+facts("$0.42")),
		waitJS(`!!part('Thinking') && !!part('Previews') && !!part('Artifacts') && !!part('Conversation')`),
		js(&together, group("Thinking")+` === `+group("Previews")+` && `+group("Previews")+` === `+group("Artifacts")+` && `+group("Thinking")+` !== `+group("Conversation")),
		waitJS(`title(`+strconv.Quote(home)+`) !== `+strconv.Quote(home)),
		js(&title, `title(`+strconv.Quote(home)+`)`),

		// ?tab=previews brings Previews forward.
		chromedp.Navigate(srv.URL+"/app/user/c/"+home+"?tab=previews"),
		waitJS(`!!document.querySelector('.jam-stage-box .dv-tab')`),
		js(new(bool), stageJS),
		waitJS(front("Previews")),

		// Another conversation's tab is titled with its name, its
		// session's label in a dm.
		chromedp.Navigate(srv.URL+"/app/user/c/"+other),
		waitJS(`!!document.querySelector('.jam-stage-box .dv-tab')`),
		js(new(bool), stageJS),
		waitJS(`title(`+strconv.Quote(other)+`) === 'spider'`),
	)
	if err != nil {
		t.Fatal(err)
	}
	if !together {
		t.Error("Thinking, Previews, and Artifacts aren't one group beside the conversation's")
	}
	if title == "" || title == home {
		t.Errorf("the conversation tab's title = %q, want the conversation's name", title)
	}
	for _, pr := range problems.all() {
		t.Errorf("page problem: %s", pr)
	}
}

// The app's Thinking tab: the backfill (agent markup inert), a tool call with
// its result folded in, a live event, and Load earlier — under the CSP.
func TestBrowserAppThinking(t *testing.T) {
	if !uiassets.AppBuilt() {
		t.Skip("the Jam app bundle isn't built (just app)")
	}
	ctx := browserCtx(t)
	e, p, personal, store, hub := thinkEnv(t)
	old := thinkingTail
	thinkingTail = 5
	t.Cleanup(func() { thinkingTail = old })
	actor, cur := personal.ActorID, strings.Repeat("c", 32)
	t0 := time.Now().Add(-time.Minute)
	add := func(seq uint64, raw []byte, ix sessionevents.Index, at time.Duration) {
		t.Helper()
		ev := sessionevents.Event{ActorID: actor, StreamID: cur, Seq: seq, Turn: 1, Kind: sessionevents.KindEvent, ObservedAt: t0.Add(at), ReceivedAt: t0.Add(at), Raw: raw, Index: ix}
		if err := store.Append(ev); err != nil {
			t.Fatal(err)
		}
	}
	for s := uint64(1); s <= 4; s++ {
		add(s, assistantBlock(map[string]any{"type": "text", "text": fmt.Sprintf("early %d", s)}), sessionevents.Index{Type: "assistant"}, time.Duration(s)*time.Millisecond)
	}
	add(5, assistantBlock(map[string]any{"type": "text", "text": `<img src=x onerror="document.title='pwned'">`}), sessionevents.Index{Type: "assistant"}, time.Second)
	add(6, assistantBlock(map[string]any{"type": "tool_use", "id": "tu1", "name": "Bash", "input": map[string]any{"command": "go test ./..."}}), sessionevents.Index{Type: "assistant", ToolName: "Bash"}, 2*time.Second)
	add(7, toolResultBlock("tu1", "ok  \tpkg\t0.1s", false), sessionevents.Index{Type: "user", ToolName: "Bash"}, 5100*time.Millisecond)

	api := Handler(e.Deps, nil)
	srv := httptest.NewServer(withPWA(func(w http.ResponseWriter, r *http.Request) {
		r = asPrincipal(r, p, false)
		api.ServeHTTP(w, r)
	}))
	t.Cleanup(func() { srv.CloseClientConnections(); srv.Close() })

	has := func(js string) step {
		return chromedp.Poll[chromedp.Void](js, chromedp.WithPollingTimeout(5*time.Second))
	}
	text := `document.querySelector('[role="log"][aria-label="Session events"]').textContent`
	var problems pageProblems
	var title, status string
	err := chromedp.Do(ctx,
		problems.watch(ctx),
		call(cdplog.Enable, cdp.Empty{}),
		call(runtime.Enable, cdp.Empty{}),
		chromedp.EmulateViewport(1400, 900),
		chromedp.Navigate(srv.URL+"/app/user/c/"+e.homeOf(t, personal)+"?tab=thinking"),
		has(`!!document.querySelector('[role="log"][aria-label="Session events"]') && `+text+`.includes('go test')`),
		into(&status, chromedp.Text(chromedp.CSS(`[data-kind="tool_call"] .te-status`))),
		into(&title, chromedp.Evaluate[string](`document.title`)),
	)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(status, "✓ 3.1s") || title == "pwned" {
		t.Fatalf("status %q, title %q", status, title)
	}
	// A live event, then the page below the tail.
	live := sessionevents.Event{ActorID: actor, StreamID: cur, Seq: 8, Turn: 2, Kind: sessionevents.KindEvent, ObservedAt: time.Now(), ReceivedAt: time.Now(),
		Raw: assistantBlock(map[string]any{"type": "text", "text": "live 8"}), Index: sessionevents.Index{Type: "assistant"}}
	if err := store.Append(live); err != nil {
		t.Fatal(err)
	}
	hub.Publish(live)
	if err := chromedp.Do(ctx,
		has(text+`.includes('live 8')`),
		chromedp.Click(chromedp.CSS(`.te-more`)),
		has(text+`.includes('early 2')`),
	); err != nil {
		t.Fatal(err)
	}
	for _, pr := range problems.all() {
		t.Errorf("page problem: %s", pr)
	}
}

// thinkingApp serves the app and its API for a Thinking scroll test: the
// session's stream holds n text events of lines lines each.
func thinkingApp(t *testing.T, n, lines int) (*env, string, *httptest.Server, func(seq uint64)) {
	t.Helper()
	e, p, personal, store, hub := thinkEnv(t)
	actor, cur := personal.ActorID, strings.Repeat("c", 32)
	t0 := time.Now().Add(-time.Hour)
	text := func(seq uint64) []byte {
		ls := make([]string, lines)
		for i := range ls {
			ls[i] = fmt.Sprintf("event %d line %d", seq, i)
		}
		return assistantBlock(map[string]any{"type": "text", "text": strings.Join(ls, "\n")})
	}
	for s := uint64(1); s <= uint64(n); s++ {
		ev := sessionevents.Event{ActorID: actor, StreamID: cur, Seq: s, Turn: 1, Kind: sessionevents.KindEvent, ObservedAt: t0.Add(time.Duration(s) * time.Second),
			ReceivedAt: t0.Add(time.Duration(s) * time.Second), Raw: text(s), Index: sessionevents.Index{Type: "assistant"}}
		if err := store.Append(ev); err != nil {
			t.Fatal(err)
		}
	}
	publish := func(seq uint64) {
		ev := sessionevents.Event{ActorID: actor, StreamID: cur, Seq: seq, Turn: 2, Kind: sessionevents.KindEvent, ObservedAt: time.Now(), ReceivedAt: time.Now(),
			Raw: text(seq), Index: sessionevents.Index{Type: "assistant"}}
		if err := store.Append(ev); err != nil {
			t.Fatal(err)
		}
		hub.Publish(ev)
	}
	api := Handler(e.Deps, nil)
	srv := httptest.NewServer(withPWA(func(w http.ResponseWriter, r *http.Request) {
		r = asPrincipal(r, p, false)
		api.ServeHTTP(w, r)
	}))
	t.Cleanup(func() { srv.CloseClientConnections(); srv.Close() })
	return e, e.homeOf(t, personal), srv, publish
}

const thinkingListJS = `document.querySelector('[role="log"][aria-label="Session events"]')`

// A burst of live events, with the reader at the bottom, stays followed:
// rows measured taller than estimated mustn't strand the reader above them.
func TestBrowserAppThinkingFollowsBursts(t *testing.T) {
	if !uiassets.AppBuilt() {
		t.Skip("the Jam app bundle isn't built (just app)")
	}
	ctx := browserCtx(t)
	_, home, srv, publish := thinkingApp(t, 60, 1)
	has := func(js string) step {
		return chromedp.Poll[chromedp.Void](js, chromedp.WithPollingTimeout(5*time.Second))
	}
	if err := chromedp.Do(ctx, chromedp.EmulateViewport(1400, 700),
		chromedp.Navigate(srv.URL+"/app/user/c/"+home+"?tab=thinking"),
		has(`!!`+thinkingListJS+` && `+thinkingListJS+`.textContent.includes('event 60 line 0')`),
		chromedp.Sleep(300*time.Millisecond)); err != nil {
		t.Fatal(err)
	}
	for s := uint64(61); s <= 100; s++ {
		publish(s)
	}
	var gap int
	var pill bool
	if err := chromedp.Do(ctx,
		has(thinkingListJS+`.textContent.includes('event 100 line 0')`),
		chromedp.Sleep(500*time.Millisecond),
		into(&gap, chromedp.Evaluate[int](`(function(){var L=`+thinkingListJS+`; return Math.round(L.scrollHeight-L.scrollTop-L.clientHeight);})()`)),
		into(&pill, chromedp.Evaluate[bool](`!!document.querySelector('[aria-label="Show new events"]')`)),
	); err != nil {
		t.Fatal(err)
	}
	if gap > 16 || pill {
		t.Fatalf("after a burst: %dpx from the bottom, pill %v (want followed)", gap, pill)
	}
	// A reader who scrolled up stays where they are, told of what's new.
	var top int
	if err := chromedp.Do(ctx,
		chromedp.Evaluate[chromedp.Void](thinkingListJS+`.scrollTop=0`),
		chromedp.Sleep(200*time.Millisecond),
	); err != nil {
		t.Fatal(err)
	}
	publish(101)
	if err := chromedp.Do(ctx,
		has(`(function(){var b=document.querySelector('[aria-label="Show new events"]'); return !!b && b.textContent.includes('1');})()`),
		into(&top, chromedp.Evaluate[int](`Math.round(`+thinkingListJS+`.scrollTop)`)),
	); err != nil {
		t.Fatal(err)
	}
	if top > 50 {
		t.Fatalf("a reader scrolled to the top was moved to %dpx", top)
	}
}

// Load earlier keeps the reader's place in Detailed format, where rows are
// much taller than the virtualizer's estimate.
func TestBrowserAppThinkingEarlierKeepsPlace(t *testing.T) {
	if !uiassets.AppBuilt() {
		t.Skip("the Jam app bundle isn't built (just app)")
	}
	ctx := browserCtx(t)
	_, home, srv, _ := thinkingApp(t, 600, 6) // the real tail and page: 300 each
	has := func(js string) step {
		return chromedp.Poll[chromedp.Void](js, chromedp.WithPollingTimeout(5*time.Second))
	}
	url := srv.URL + "/app/user/c/" + home + "?tab=thinking"
	// The row's offset from the top of the list.
	at := func(seq int) string {
		return fmt.Sprintf(`(function(){var L=%s, r=L.querySelector('[data-testid="te"][data-seq="%d"]'); return r ? Math.round(r.getBoundingClientRect().top-L.getBoundingClientRect().top) : -9999;})()`, thinkingListJS, seq)
	}
	var before, after int
	if err := chromedp.Do(ctx, chromedp.EmulateViewport(1400, 700),
		chromedp.Navigate(url),
		chromedp.Evaluate[chromedp.Void](`localStorage.setItem('jam-thinking', JSON.stringify({format:'detailed'}))`),
		chromedp.Navigate(url),
		has(`!!`+thinkingListJS+` && `+thinkingListJS+`.textContent.includes('event 600 line 0')`),
		chromedp.Evaluate[chromedp.Void](thinkingListJS+`.scrollTop=0`),
		has(`!!document.querySelector('.te-more')`), // a virtual row: rendered near the top only
		chromedp.Sleep(300*time.Millisecond),
		into(&before, chromedp.Evaluate[int](at(301))),
		chromedp.Click(chromedp.CSS(`.te-more`)),
		has(`!!`+thinkingListJS+`.querySelector('[data-testid="te"][data-seq="300"]') || `+at(301)+`!==`+fmt.Sprint(-9999)),
		chromedp.Sleep(500*time.Millisecond),
		into(&after, chromedp.Evaluate[int](at(301))),
	); err != nil {
		t.Fatal(err)
	}
	if before < 0 || after-before > 30 || before-after > 30 {
		t.Fatalf("row 301 was %dpx from the top before Load earlier, %dpx after (want its place kept)", before, after)
	}
}

// More tabs on Thinking than a viewer's feeds allow (maxThinkingStreams),
// over HTTP/1.1, as httptest serves: the extra tabs say so at once, and
// every tab still answers. The browser allows 6 HTTP/1.1 connections per
// origin, shared by its tabs, so the tabs share one live stream: a stream
// per tab, beside the feeds, held them all and every request waited.
func TestBrowserAppThinkingTabsOverCap(t *testing.T) {
	if !uiassets.AppBuilt() {
		t.Skip("the Jam app bundle isn't built (just app)")
	}
	ctx := browserCtx(t)
	e, p, personal, store, _ := thinkEnv(t)
	for s := uint64(1); s <= 20; s++ {
		ev := sessionevents.Event{ActorID: personal.ActorID, StreamID: strings.Repeat("c", 32), Seq: s, Turn: 1, Kind: sessionevents.KindEvent, ObservedAt: time.Now(), ReceivedAt: time.Now(),
			Raw: assistantBlock(map[string]any{"type": "text", "text": fmt.Sprintf("event %d", s)}), Index: sessionevents.Index{Type: "assistant"}}
		if err := store.Append(ev); err != nil {
			t.Fatal(err)
		}
	}
	changes := newTestChanges(t)
	api := Handler(e.Deps, nil, WithSignals(changes.bus))
	srv := httptest.NewServer(withPWA(func(w http.ResponseWriter, r *http.Request) {
		api.ServeHTTP(w, asPrincipal(r, p, false))
	}))
	// The open streams would hold srv.Close until they time out.
	t.Cleanup(func() { srv.CloseClientConnections(); srv.Close() })

	poll := func(js string) step {
		return chromedp.Poll[chromedp.Void](js, chromedp.WithPollingTimeout(5*time.Second))
	}
	const refused = `(document.querySelector('.te-gone')||{}).textContent === 'Too many Thinking views open — close one, or reload'`
	const rails = `performance.getEntriesByType('resource').filter(function(e){ return e.name.indexOf('/api/rail') >= 0; }).length`
	tabs := []context.Context{ctx}
	for range maxThinkingStreams + 1 {
		tab, cancel := chromedp.NewContext(ctx)
		t.Cleanup(cancel)
		tabs = append(tabs, tab)
	}
	for i, tab := range tabs {
		if err := chromedp.Do(tab, chromedp.Navigate(srv.URL+"/app/user/c/"+e.homeOf(t, personal)+"?tab=thinking"),
			poll(`!!document.querySelector('[role="log"][aria-label="Session events"]')`)); err != nil {
			t.Fatalf("tab %d: %v", i, err)
		}
	}
	// The feeds held are the first tabs'; the rest are refused after one
	// quick retry (0.5 s), well inside the backoff (2 s, then 5 s, then 15 s).
	for i, tab := range tabs {
		want := thinkingListJS + `.textContent.includes('event 20')`
		if i >= maxThinkingStreams {
			want = refused
		}
		if err := chromedp.Do(tab, poll(want)); err != nil {
			t.Fatalf("tab %d: %v", i, err)
		}
	}
	// Every tab answers: a request goes through, and a change reaches it.
	seen := make([]int, len(tabs))
	for i, tab := range tabs {
		var ok bool
		if err := chromedp.Do(tab,
			into(&ok, chromedp.Evaluate[bool](`fetch('/app/user/api/rail').then(function(r){ return r.ok; })`, chromedp.EvalAwaitPromise)),
			into(&seen[i], chromedp.Evaluate[int](rails))); err != nil || !ok {
			t.Fatalf("tab %d: a request: ok %v, %v", i, ok, err)
		}
	}
	changes.fire()
	for i, tab := range tabs {
		if err := chromedp.Do(tab, poll(fmt.Sprintf(`%s > %d`, rails, seen[i]))); err != nil {
			t.Fatalf("tab %d: no refetch after a change: %v", i, err)
		}
	}
}

// The app frames a preview's View here from the frame route, under a CSP
// whose frame-src is the preview origin: the frame loads (status clears), a
// forged message from the page itself changes nothing, and a real
// frame-error from the frame is shown.
func TestBrowserAppFrame(t *testing.T) {
	if !uiassets.AppBuilt() {
		t.Skip("the Jam app bundle isn't built (just app)")
	}
	ctx := browserCtx(t)
	e, p, personal, _, _ := frameEnv(t)
	pv := httptest.NewServer(http.HandlerFunc(framePage))
	t.Cleanup(pv.Close)
	ff := &previewFrames{base: pv.URL, n: map[string]int{}, next: map[string][]string{}}
	e.Deps.Frames = ff
	api := Handler(e.Deps, nil, WithFrameSrc([]string{pv.URL}))
	srv := httptest.NewServer(withPWA(func(w http.ResponseWriter, r *http.Request) {
		r = asPrincipal(r, p, false)
		api.ServeHTTP(w, r)
	}))
	t.Cleanup(func() { srv.CloseClientConnections(); srv.Close() })

	has := func(js string) step {
		return chromedp.Poll[chromedp.Void](js, chromedp.WithPollingTimeout(5*time.Second))
	}
	st := `(document.querySelector('.pv-framed .st-status')||{textContent:'?'}).textContent`
	var problems pageProblems
	err := chromedp.Do(ctx,
		problems.watch(ctx),
		call(cdplog.Enable, cdp.Empty{}),
		call(runtime.Enable, cdp.Empty{}),
		chromedp.EmulateViewport(1400, 900),
		// On a wide screen, ?tab= brings the stage tab's Previews part forward.
		chromedp.Navigate(srv.URL+"/app/user/c/"+e.homeOf(t, personal)+"?tab=previews"),
		chromedp.Click(chromedp.CSS(`.pv-here`)),
		has(`!!document.querySelector('.pv-framed iframe.st-iframe') && `+st+`===''`), // loaded
		chromedp.Evaluate[chromedp.Void](`window.postMessage({jam:'frame-error',status:403},'*')`),
		chromedp.Sleep(300*time.Millisecond),
		has(st+`===''`),
	)
	if err != nil {
		t.Fatal(err)
	}
	if n := ff.mints("app"); n != 1 {
		t.Fatalf("app mints = %d, want 1", n)
	}
	// A real refusal from the frame itself, on the next View here.
	ff.queue("app", "post=403")
	if err := chromedp.Do(ctx,
		chromedp.Click(chromedp.CSS(`.pv-back`)),
		chromedp.Click(chromedp.CSS(`.pv-here`)),
		has(st+`==='No longer shared with you.'`),
	); err != nil {
		t.Fatal(err)
	}
	for _, pr := range problems.all() {
		t.Errorf("page problem: %s", pr)
	}
}

// The app's board route mounts Excalidraw under the app's CSP, loading every
// font from the app's own bundle (no CDN), saves a drawn rectangle, and shows
// an agent's edit pushed live.
func TestBrowserAppBoard(t *testing.T) {
	if !uiassets.AppBuilt() {
		t.Skip("the Jam app bundle isn't built (just app)")
	}
	ctx := browserCtx(t)
	e, p := fixture()
	// The agent's edit is pushed over the signal bus (the stream's `board`).
	bus := signaltest.Bus(t)
	e.Deps.Boards = jam.NewBoards(e.lg, e.Intercom)
	e.Deps.Boards.SetSignals(bus)
	b, err := e.Deps.Boards.Create(jam.Poster{ID: e.alice.ID}, engID, "Arch", time.Now())
	if err != nil {
		t.Fatal(err)
	}
	// A labelled shape first, so the board draws text (fonts load per use).
	if _, _, err := e.Deps.Boards.Apply(e.alice.ID, b.ID, []jam.BoardOp{{Op: "add", Type: "ellipse", ID: "first", Text: "hello"}}); err != nil {
		t.Fatal(err)
	}
	api := Handler(e.Deps, nil, WithSignals(bus))
	srv := httptest.NewServer(withPWA(func(w http.ResponseWriter, r *http.Request) {
		r = appui.WithPrincipal(jam.WithParticipant(r, p), appui.Principal{User: &p})
		api.ServeHTTP(w, r)
	}))
	t.Cleanup(func() { srv.CloseClientConnections(); srv.Close() })

	type fonts struct {
		Local   bool     `json:"local"`
		Foreign []string `json:"foreign"`
	}
	var f fonts
	var problems pageProblems
	err = chromedp.Do(ctx,
		problems.watch(ctx),
		call(cdplog.Enable, cdp.Empty{}),
		call(runtime.Enable, cdp.Empty{}),
		chromedp.EmulateViewport(1400, 1000),
		chromedp.Navigate(srv.URL+"/app/user/boards/"+string(b.ID)),
		chromedp.WaitVisible(chromedp.CSS(`.excalidraw canvas`)),
		chromedp.Poll[chromedp.Void](`!!document.querySelector('[data-board-editor]') && document.querySelector('[data-board-editor]').jamElementCount() >= 2`, chromedp.WithPollingTimeout(5*time.Second)),
		chromedp.Click(chromedp.CSS(`[data-testid="toolbar-rectangle"]`)),
		chromedp.MouseEvent(chromedp.MouseMoved, 700, 450),
		chromedp.MouseEvent(chromedp.MousePressed, 700, 450, chromedp.ButtonLeft),
		chromedp.MouseEvent(chromedp.MouseMoved, 760, 500, chromedp.ButtonLeft),
		chromedp.MouseEvent(chromedp.MouseMoved, 820, 540, chromedp.ButtonLeft),
		chromedp.MouseEvent(chromedp.MouseReleased, 820, 540, chromedp.ButtonLeft),
		chromedp.Sleep(800*time.Millisecond),
		into(&f, chromedp.Evaluate[fonts](`(async function(){ await document.fonts.ready;
			var r = performance.getEntriesByType('resource').map(function(e){ return e.name; });
			return {local: r.some(function(n){ return n.indexOf(location.origin + '/app/assets/excalidraw/fonts/') === 0; }),
				foreign: r.filter(function(n){ return n.indexOf(location.origin) !== 0; })}; })()`, chromedp.EvalAwaitPromise)),
	)
	if err != nil {
		t.Fatal(err)
	}
	if !f.Local || len(f.Foreign) > 0 {
		t.Errorf("fonts from the bundle: %v; requests elsewhere: %v", f.Local, f.Foreign)
	}
	var rect bool
	for range 50 {
		els, _, _ := e.Deps.Boards.Elements(e.alice.ID, b.ID, 0)
		for _, el := range els {
			rect = rect || strings.Contains(string(el), `"type":"rectangle"`)
		}
		if rect {
			break
		}
		time.Sleep(100 * time.Millisecond)
	}
	if !rect {
		t.Fatal("the drawn rectangle wasn't saved")
	}
	if _, _, err := e.Deps.Boards.Apply(e.alice.ID, b.ID, []jam.BoardOp{{Op: "add", Type: "ellipse", ID: "agent-shape", Text: "from an agent"}}); err != nil {
		t.Fatal(err)
	}
	if err := chromedp.Do(ctx, chromedp.Poll[chromedp.Void](`document.querySelector('[data-board-editor]').jamElementCount() >= 5`, chromedp.WithPollingTimeout(5*time.Second))); err != nil {
		t.Fatalf("the agent's edit didn't arrive: %v", err)
	}
	for _, pr := range problems.all() {
		t.Errorf("page problem: %s", pr)
	}
}

// An edit made just before "← Back to chat" is saved, not dropped: leaving
// the board in the app flushes the pending (debounced) save.
func TestBrowserAppBoardFlushesOnLeave(t *testing.T) {
	if !uiassets.AppBuilt() {
		t.Skip("the Jam app bundle isn't built (just app)")
	}
	ctx := browserCtx(t)
	e, p := fixture()
	e.Deps.Boards = jam.NewBoards(e.lg, e.Intercom)
	b, err := e.Deps.Boards.Create(jam.Poster{ID: e.alice.ID}, engID, "Arch", time.Now())
	if err != nil {
		t.Fatal(err)
	}
	api := Handler(e.Deps, nil)
	srv := httptest.NewServer(withPWA(func(w http.ResponseWriter, r *http.Request) {
		r = appui.WithPrincipal(jam.WithParticipant(r, p), appui.Principal{User: &p})
		api.ServeHTTP(w, r)
	}))
	t.Cleanup(func() { srv.CloseClientConnections(); srv.Close() })
	err = chromedp.Do(ctx,
		chromedp.EmulateViewport(1400, 1000),
		chromedp.Navigate(srv.URL+"/app/user/boards/"+string(b.ID)),
		chromedp.WaitVisible(chromedp.CSS(`.excalidraw canvas`)),
		chromedp.Click(chromedp.CSS(`[data-testid="toolbar-rectangle"]`)),
		chromedp.MouseEvent(chromedp.MouseMoved, 700, 450),
		chromedp.MouseEvent(chromedp.MousePressed, 700, 450, chromedp.ButtonLeft),
		chromedp.MouseEvent(chromedp.MouseMoved, 760, 500, chromedp.ButtonLeft),
		chromedp.MouseEvent(chromedp.MouseMoved, 820, 540, chromedp.ButtonLeft),
		chromedp.MouseEvent(chromedp.MouseReleased, 820, 540, chromedp.ButtonLeft),
		// At once: within the 300 ms debounce, so the save is still pending.
		chromedp.Evaluate[chromedp.Void](`Array.from(document.querySelectorAll('a')).find(function(a){ return a.textContent.indexOf('Back to chat') >= 0; }).click()`),
		chromedp.WaitVisible(chromedp.CSS(`h2`)), // the conversation
	)
	if err != nil {
		t.Fatal(err)
	}
	var rect bool
	for range 30 {
		els, _, _ := e.Deps.Boards.Elements(e.alice.ID, b.ID, 0)
		for _, el := range els {
			rect = rect || strings.Contains(string(el), `"type":"rectangle"`)
		}
		if rect {
			break
		}
		time.Sleep(100 * time.Millisecond)
	}
	if !rect {
		t.Fatal("the rectangle drawn just before Back to chat was lost")
	}
}

// The Jam app is a PWA under its CSP: its head links the manifest, it
// registers the /app/ service worker from its bundle, the Notifications item
// subscribes this device (stored with Jam), and the open conversation is
// reported for push focus.
func TestBrowserAppPush(t *testing.T) {
	if !uiassets.AppBuilt() {
		t.Skip("the Jam app bundle isn't built (just app)")
	}
	ctx := browserCtx(t)
	e, p := fixture()
	focus := push.NewFocus(time.Now)
	opts := []Option{WithPush("BAAAAAAAAAAAAAA"), WithPushFocus(focus)}
	api := Handler(e.Deps, nil, opts...)
	srv := httptest.NewServer(withPWA(func(w http.ResponseWriter, r *http.Request) {
		r = appui.WithPrincipal(jam.WithParticipant(r, p), appui.Principal{User: &p})
		api.ServeHTTP(w, r)
	}))
	t.Cleanup(func() { srv.CloseClientConnections(); srv.Close() })

	var problems pageProblems
	var swScope, manifest string
	clickItem := func(label string) step {
		return chromedp.Poll[chromedp.Void](`(function(){ var b = Array.from(document.querySelectorAll('[role="menuitem"]')).find(function(x){ return x.textContent === `+"`"+label+"`"+` && !x.disabled && !x.hasAttribute('data-disabled'); }); if (b) { b.click(); return true; } return false; })()`, chromedp.WithPollingTimeout(5*time.Second))
	}
	err := chromedp.Do(ctx,
		problems.watch(ctx),
		call(cdplog.Enable, cdp.Empty{}),
		call(runtime.Enable, cdp.Empty{}),
		onNewDocument(pushStub),
		chromedp.Navigate(srv.URL+"/app/user/c/"+engID),
		chromedp.WaitVisible(chromedp.CSS(`h2`)),
		into(&manifest, chromedp.Evaluate[string](`(document.querySelector('link[rel="manifest"]')||{}).href||''`)),
		into(&swScope, chromedp.Evaluate[string](`navigator.serviceWorker.ready.then(function(r){ return r.scope; })`, chromedp.EvalAwaitPromise)),
		chromedp.Click(chromedp.CSS(`[aria-label="Account"]`)),
		clickItem("Notifications: Off"),
		chromedp.Poll[chromedp.Void](`Array.from(document.querySelectorAll('[role="menuitem"]')).some(function(b){ return b.textContent === 'Notifications: On'; })`, chromedp.WithPollingTimeout(5*time.Second)),
	)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasSuffix(manifest, "/app/manifest.webmanifest") || !strings.HasSuffix(swScope, "/app/") {
		t.Errorf("manifest %q, worker scope %q", manifest, swScope)
	}
	if subs := e.st.PushSubscriptions(p.UserID); len(subs) != 1 || subs[0].Endpoint != "https://fcm.googleapis.com/fcm/send/device-1" {
		t.Errorf("stored = %+v", subs)
	}
	if !focus.Focused(p.UserID, engID) {
		t.Errorf("the open conversation %s isn't reported as focused", engID)
	}
	for _, pr := range problems.all() {
		t.Errorf("page problem: %s", pr)
	}
}

// withPWA serves the app-level routes the Jam app's page loads (appui's
// /app/sw.js, the manifest, its icons, the bundle's /app/assets/), as jam
// does, then f.
func withPWA(f http.HandlerFunc) http.Handler {
	pwa := appui.Handler(appui.Deps{Gate: appui.NewGate(appui.GateConfig{Log: slog.New(slog.NewTextHandler(io.Discard, nil))})})
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/app/sw.js" || r.URL.Path == "/app/manifest.webmanifest" || strings.HasPrefix(r.URL.Path, "/app/static/") || strings.HasPrefix(r.URL.Path, "/app/assets/") {
			pwa.ServeHTTP(w, r)
			return
		}
		f(w, r)
	})
}

// previewFrames is a fake Frames minting URLs on a second server (the
// "preview"): /<name>?<query>, the query taken from a per-name queue
// (empty once drained). It counts the mints per name.
type previewFrames struct {
	mu   sync.Mutex
	base string
	n    map[string]int
	next map[string][]string
}

func (f *previewFrames) FrameURL(_ collab.Principal, _, _, name string, _ collab.Right) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.n[name]++
	q := ""
	if l := f.next[name]; len(l) > 0 {
		q, f.next[name] = l[0], l[1:]
	}
	return f.base + "/" + name + "?" + q, nil
}

func (f *previewFrames) queue(name string, qs ...string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.next[name] = append(f.next[name], qs...)
}

func (f *previewFrames) mints(name string) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.n[name]
}

// framePage is the fake preview: <p id="ok">name</p>, posting a frame-error
// to its parent when ?post= asks (a number posts as a number), ?late= ms later.
func framePage(w http.ResponseWriter, r *http.Request) {
	name := strings.TrimPrefix(r.URL.Path, "/")
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	fmt.Fprintf(w, `<!doctype html><p id="ok">%s</p>`, html.EscapeString(name))
	if post := r.URL.Query().Get("post"); post != "" {
		var status any = post
		if n, err := strconv.Atoi(post); err == nil {
			status = n
		}
		b, _ := json.Marshal(map[string]any{"jam": "frame-error", "status": status})
		delay := r.URL.Query().Get("late") // ms: post that much later
		if delay == "" {
			delay = "0"
		}
		fmt.Fprintf(w, `<script>setTimeout(function(){ parent.postMessage(%s, '*'); }, %s)</script>`, b, strconv.Quote(delay))
	}
}

// thinkRaw is one stream-json line as the store keeps it.
func thinkRaw(v map[string]any) []byte {
	b, _ := json.Marshal(v)
	return b
}

func assistantBlock(block map[string]any) []byte {
	return thinkRaw(map[string]any{"type": "assistant", "message": map[string]any{"content": []any{block}}})
}

func toolResultBlock(tid, text string, isErr bool) []byte {
	return thinkRaw(map[string]any{"type": "user", "message": map[string]any{"content": []any{
		map[string]any{"type": "tool_result", "tool_use_id": tid, "content": text, "is_error": isErr}}}})
}

// opsID is the second room stageApp adds, for a tab to reuse.
const opsID = "chn_01j9q3dddddddddddddddddddd"

// stageApp serves the Jam app to the fixture's member, with a second room,
// ops, and returns a browser at a wide screen, which draws the stage (the
// architecture book's stage page, The stage).
func stageApp(t *testing.T) (context.Context, string) {
	t.Helper()
	if !uiassets.AppBuilt() {
		t.Skip("the Jam app bundle isn't built (just app)")
	}
	ctx := browserCtx(t)
	e, p := fixture()
	ops, err := e.st.CreateChannel(jam.Channel{ID: opsID, ProjectID: e.room.ProjectID, Kind: jam.SourceRoom, Key: "ops", Label: "ops"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.Intercom.PostTrusted(ops, intercom.Squawk{From: e.alice.ID, Body: "hi from ops", At: fixtureAt}); err != nil {
		t.Fatal(err)
	}
	api := Handler(e.Deps, nil)
	srv := httptest.NewServer(withPWA(func(w http.ResponseWriter, r *http.Request) {
		r = appui.WithPrincipal(jam.WithParticipant(r, p), appui.Principal{User: &p})
		api.ServeHTTP(w, r)
	}))
	t.Cleanup(func() { srv.CloseClientConnections(); srv.Close() })
	if err := chromedp.Do(ctx, call(emulation.SetDeviceMetricsOverride, emulation.SetDeviceMetricsOverrideParams{Width: 1400, Height: 900, DeviceScaleFactor: 1})); err != nil {
		t.Fatal(err)
	}
	return ctx, srv.URL
}

// stageJS defines, in the page, the stage's helpers the tests' scripts use:
// tabs(), the params of the stage's tabs (a tab's id is <kind>:<param>);
// tab(param), the stage's tab of param; title(param), its title (the
// thing's name, once known); part(title), the part's tab titled title in
// the inner dock on screen;
// row(label), the flyout's row whose text starts with label; history0, the
// history's length when it ran; and drag(src, dst), an element dragged
// onto another (dockview's tabs are HTML5 drag sources).
const stageJS = `
window.stageTabs = () => [...document.querySelectorAll('.jam-stage-box .dv-tab')].filter((t) => !t.closest('.jam-inner'));
window.paramOf = (t) => { const id = t.dataset.tabPanelId ?? ''; return id.slice(id.indexOf(':') + 1); };
window.tabs = () => stageTabs().map(paramOf);
window.tab = (param) => stageTabs().find((t) => paramOf(t) === param) ?? null;
window.title = (param) => tab(param)?.querySelector('.jam-stage-tab-title')?.textContent ?? '';
window.inner = () => [...document.querySelectorAll('.jam-inner')].find((d) => d.offsetParent !== null && !d.closest('.dv-resize-container')) ?? null;
window.part = (title) => [...(inner()?.querySelectorAll('.dv-tab') ?? [])].find((t) => t.textContent.trim().startsWith(title)) ?? null;
window.row = (label) => [...document.querySelectorAll('.jam-flyout section a, .jam-flyout section button')].find((e) => e.textContent.trim().startsWith(label)) ?? null;
window.peekOpen = () => [...document.querySelectorAll('.jam-stage-box button')].some((b) => b.textContent.trim() === 'Open in tab');
window.saved = (key) => Object.keys(JSON.parse(localStorage.getItem(key) ?? 'null')?.layout?.panels ?? {});
window.drag = async (s, d) => {
  const dt = new DataTransfer();
  const fire = (el, type) => {
    const r = el.getBoundingClientRect();
    el.dispatchEvent(new DragEvent(type, { bubbles: true, cancelable: true, dataTransfer: dt, clientX: r.left + r.width / 2, clientY: r.top + r.height / 2 }));
  };
  fire(s, 'dragstart');
  await new Promise((r) => setTimeout(r, 50));
  fire(d, 'dragenter');
  fire(d, 'dragover');
  fire(d, 'drop');
  fire(s, 'dragend');
  return true;
};
true`

// js evaluates a script that returns T.
func js[T any](dst *T, src string) step {
	return into(dst, chromedp.Evaluate[T](src, chromedp.EvalAwaitPromise))
}

// waitJS waits until the script is true.
func waitJS(src string) step {
	return into(new(chromedp.Void), chromedp.Poll[chromedp.Void](src))
}

// mark marks the element the script finds, for a mouse action on [data-click].
func mark(src string) step {
	return chromedp.Steps(
		waitJS(`!!(`+src+`)`),
		js(new(bool), `(document.querySelectorAll('[data-click]').forEach((e) => e.removeAttribute('data-click')), (`+src+`).setAttribute('data-click', ''), true)`),
	)
}

// clickTab clicks the stage's tab of param, with the mouse: dockview
// activates a tab on its pointer events. It clicks the title, as a person
// does: a short tab's middle is its Pin button.
func clickTab(param string) step {
	return chromedp.Steps(mark(`tab(`+strconv.Quote(param)+`)?.querySelector('.jam-stage-tab-title')`), chromedp.Click(chromedp.CSS(`[data-click]`)))
}

// clickRow and twiceRow click and double-click the flyout's row label.
func clickRow(label string) step {
	return chromedp.Steps(mark(`row(`+strconv.Quote(label)+`)`), chromedp.Click(chromedp.CSS(`[data-click]`)))
}

func twiceRow(label string) step {
	return chromedp.Steps(mark(`row(`+strconv.Quote(label)+`)`), chromedp.DoubleClick(chromedp.CSS(`[data-click]`)))
}

// clickMenu waits for, then clicks, the open menu's item label.
func clickMenu(label string) step {
	item := `[...document.querySelectorAll('[role="menuitem"]')].find((e) => e.textContent.trim() === ` + strconv.Quote(label) + `)`
	return chromedp.Steps(waitJS(`!!`+item), js(new(bool), `(`+item+`.click(), true)`))
}

// The flyout opens things on the stage: a click on a conversation peeks at
// it, and Open in tab opens it in an unpinned tab; a double-click opens one
// in a tab and closes the flyout, the next showing in the unpinned tab in
// place of the last, but beside a pinned one; and the address follows the
// active tab, replacing the location (the stage page, Opening, peeking, and
// pinning, and The address).
func TestBrowserAppStageOpens(t *testing.T) {
	ctx, base := stageApp(t)
	eng, ops := "/app/user/c/"+engID, "/app/user/c/"+opsID
	var problems pageProblems
	var before, after int
	var reused, beside []string
	err := chromedp.Do(ctx,
		problems.watch(ctx),
		call(cdplog.Enable, cdp.Empty{}),
		call(runtime.Enable, cdp.Empty{}),
		chromedp.Navigate(base+"/app/user/"),
		waitJS(`!!document.querySelector('.jam-stage-box .dv-tab')`),
		js(new(bool), stageJS),
		waitJS(`tabs().join() === 'proj'`),
		js(&before, `history.length`),

		// A click peeks, and the flyout stays open.
		chromedp.Click(chromedp.CSS(`button[aria-label="Conversations"]`)),
		clickRow("eng"),
		waitJS(`peekOpen() && !!document.querySelector('.jam-flyout section')`),
		waitJS(`location.pathname === '/app/user/'`),
		// Open in tab, with the mouse: a click outside the flyout closes it.
		mark(`[...document.querySelectorAll('.jam-stage-box button')].find((b) => b.textContent.trim() === 'Open in tab')`),
		chromedp.Click(chromedp.CSS(`[data-click]`)),
		waitJS(`!document.querySelector('.jam-flyout section')`),
		waitJS(`!peekOpen() && !!tab(`+strconv.Quote(engID)+`) && tab(`+strconv.Quote(engID)+`).classList.contains('dv-active-tab')`),
		waitJS(`location.pathname === `+strconv.Quote(eng)),

		// A double-click opens a tab, in the unpinned tab's place.
		chromedp.Click(chromedp.CSS(`button[aria-label="Conversations"]`)),
		twiceRow("ops"),
		waitJS(`!!tab(`+strconv.Quote(opsID)+`) && !document.querySelector('.jam-flyout section')`),
		waitJS(`location.pathname === `+strconv.Quote(ops)),
		js(&reused, `tabs()`),

		// Pinned, it stays, and the next opens beside it.
		js(new(bool), `(tab(`+strconv.Quote(opsID)+`).querySelector('[aria-label="Pin"]').click(), true)`),
		waitJS(`!!tab(`+strconv.Quote(opsID)+`).querySelector('[aria-label="Unpin"]')`),
		chromedp.Click(chromedp.CSS(`button[aria-label="Conversations"]`)),
		twiceRow("eng"),
		waitJS(`!!tab(`+strconv.Quote(engID)+`) && location.pathname === `+strconv.Quote(eng)),
		js(&beside, `tabs()`),

		// The address follows the active tab.
		clickTab(opsID),
		waitJS(`location.pathname === `+strconv.Quote(ops)),
		clickTab("proj"),
		waitJS(`location.pathname === '/app/user/p/proj/status'`),
		js(&after, `history.length`),
	)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Join(reused, ",") != "proj,"+opsID {
		t.Errorf("tabs after a double-click = %v, want the map and ops in eng's place", reused)
	}
	if strings.Join(beside, ",") != "proj,"+opsID+","+engID {
		t.Errorf("tabs after a pin = %v, want eng beside the pinned ops", beside)
	}
	if after != before {
		t.Errorf("history grew from %d to %d: the active tab's route should replace the address", before, after)
	}
	for _, pr := range problems.all() {
		t.Errorf("page problem: %s", pr)
	}
}

// Each tab's parts stay in it: a part dragged onto the stage's tabs stays
// in its tab. A kind's arrangement is saved, and the next tab of the kind
// takes it; the layout survives a reload; and Reset layout removes every
// saved layout, lays out the default, and opens the address's thing (the
// stage page, The stage and The saved layouts).
func TestBrowserAppStageArranges(t *testing.T) {
	ctx, base := stageApp(t)
	ops := "/app/user/c/" + opsID
	var problems pageProblems
	var stayed, taken, restored, reset bool
	var kept []string
	err := chromedp.Do(ctx,
		problems.watch(ctx),
		call(cdplog.Enable, cdp.Empty{}),
		call(runtime.Enable, cdp.Empty{}),
		chromedp.Navigate(base+"/app/user/c/"+engID),
		waitJS(`!!document.querySelector('.jam-stage-box .dv-tab')`),
		js(new(bool), stageJS),
		waitJS(`!!tab(`+strconv.Quote(engID)+`) && !!part('Conversation') && !!part('Session status')`),

		// A part dragged onto the map's tab stays in its own.
		waitJS(`!!part('Conversation') && !!tab('proj')`),
		js(new(bool), `drag(part('Conversation'), tab('proj'))`),
		chromedp.Sleep(200*time.Millisecond),
		js(&stayed, `!!part('Conversation') && tabs().length === 2`),

		// Session status closed is saved in the kind's arrangement.
		js(new(bool), `(part('Session status').querySelector('.dv-default-tab-action').click(), true)`),
		waitJS(`!part('Session status')`),
		waitJS(`saved('jam-dock:conversation').length > 0 && !saved('jam-dock:conversation').includes('session-status')`),
		// The next conversation tab takes it.
		chromedp.Navigate(base+ops),
		waitJS(`!!document.querySelector('.jam-stage-box .dv-tab')`),
		js(new(bool), stageJS),
		waitJS(`!!tab(`+strconv.Quote(opsID)+`) && !!part('Conversation')`),
		js(&taken, `!part('Session status')`),

		// A reload restores the stage and the arrangement.
		waitJS(`saved('jam-dock').includes('conversation:`+opsID+`')`),
		chromedp.Sleep(700*time.Millisecond),
		chromedp.Reload(),
		waitJS(`!!document.querySelector('.jam-stage-box .dv-tab')`),
		js(new(bool), stageJS),
		waitJS(`!!tab(`+strconv.Quote(opsID)+`) && !!part('Conversation')`),
		js(&restored, `!part('Session status') && tabs().includes('proj')`),

		// Reset layout lays out the default, with the address's thing.
		chromedp.Click(chromedp.CSS(`button[aria-label="Account"]`)),
		clickMenu("Reset layout"),
		waitJS(`!!tab(`+strconv.Quote(opsID)+`) && !!part('Session status')`),
		js(&reset, `location.pathname === `+strconv.Quote(ops)+` && tab(`+strconv.Quote(opsID)+`).classList.contains('dv-active-tab')`),
		chromedp.Sleep(700*time.Millisecond),
		js(&kept, `saved('jam-dock:conversation')`),
	)
	if err != nil {
		t.Fatal(err)
	}
	if !stayed {
		t.Error("a part dragged onto the stage's tabs left its tab")
	}
	if !taken {
		t.Error("the next conversation tab didn't take the arrangement without Session status")
	}
	if !restored {
		t.Error("a reload didn't restore the stage's tabs and the arrangement")
	}
	if !reset {
		t.Error("Reset layout didn't open the address's conversation, in front")
	}
	if len(kept) > 0 && !containsStr(kept, "session-status") {
		t.Errorf("after Reset layout, the saved arrangement = %v, without Session status", kept)
	}
	for _, pr := range problems.all() {
		t.Errorf("page problem: %s", pr)
	}
}

func containsStr(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}

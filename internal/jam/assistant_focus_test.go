package jam

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/aethons-tools/cove/internal/intercom"
	"github.com/aethons-tools/cove/internal/jam/assistant"
	"github.com/aethons-tools/cove/internal/jam/assistantspec"
	"github.com/aethons-tools/cove/internal/jam/sessionevents"
)

const focusStream = "0123456789abcdef0123456789abcdef"

// focusKit is a FocusDuty over a real Supervisor and store, with a manual
// clock and timers, and an Ask that answers the next of answers.
type focusKit struct {
	duty   *FocusDuty
	sup    *Supervisor
	store  *MemStore
	clk    time.Time
	timers []func()

	mu     sync.Mutex
	inputs []string
	answer string
	seq    uint64
}

func newFocusKit(t *testing.T) *focusKit {
	t.Helper()
	k := &focusKit{store: NewMemStore(), clk: time.Date(2026, 12, 10, 9, 0, 0, 0, time.UTC), answer: "writing the focus duty"}
	must(t, k.store.PutInstance(Instance{ActorID: "w1", Project: DefaultProject, Role: "coder"}))
	k.sup = NewSupervisor(k.store, nil, "h", time.Minute, 30*time.Second, nil, testLogger())
	k.duty = &FocusDuty{Set: k.sup.SetAssistantFocus, Log: testLogger(),
		Focus: func(id string) string { inst, _ := k.store.GetInstance(id); return inst.Focus },
		Ask: func(_ context.Context, _, input string) (string, error) {
			k.mu.Lock()
			defer k.mu.Unlock()
			k.inputs = append(k.inputs, input)
			return k.answer, nil
		},
		Now:   func() time.Time { return k.clk },
		After: func(_ time.Duration, f func()) { k.timers = append(k.timers, f) },
	}
	k.sup.OnAgentFocus(k.duty.AgentFocus)
	return k
}

// event feeds one stream-json line of turn to the duty, then waits for any
// call it started.
func (k *focusKit) event(t *testing.T, turn uint32, raw string) {
	t.Helper()
	k.observe("w1", focusStream, turn, raw)
	k.settle(t)
}

// observe feeds one stream-json line of actorID's stream and turn to the
// duty, without waiting.
func (k *focusKit) observe(actorID, stream string, turn uint32, raw string) {
	k.seq++
	k.duty.Observe(sessionevents.Event{ActorID: actorID, StreamID: stream, Seq: k.seq, Kind: sessionevents.KindEvent,
		Turn: turn, Raw: []byte(raw), Index: sessionevents.DeriveIndex([]byte(raw))})
}

// held reports whether the duty holds state for actorID.
func (k *focusKit) held(actorID string) bool {
	k.duty.mu.Lock()
	defer k.duty.mu.Unlock()
	_, ok := k.duty.sessions[actorID]
	return ok
}

// settle waits until no call is in flight.
func (k *focusKit) settle(t *testing.T) {
	t.Helper()
	for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); time.Sleep(time.Millisecond) {
		k.duty.mu.Lock()
		s := k.duty.sessions["w1"]
		busy := s != nil && s.busy
		k.duty.mu.Unlock()
		if !busy {
			return
		}
	}
	t.Fatal("a focus call never finished")
}

func (k *focusKit) calls() []string {
	k.mu.Lock()
	defer k.mu.Unlock()
	return append([]string(nil), k.inputs...)
}

func (k *focusKit) focus(t *testing.T) (string, string) {
	t.Helper()
	inst, _ := k.store.GetInstance("w1")
	return inst.Focus, inst.FocusBy
}

func says(text string) string {
	b, _ := json.Marshal(map[string]any{"type": "assistant", "parent_tool_use_id": nil,
		"message": map[string]any{"content": []map[string]any{{"type": "text", "text": text}}}})
	return string(b)
}

func calls(tool string, input map[string]any) string {
	b, _ := json.Marshal(map[string]any{"type": "assistant",
		"message": map[string]any{"content": []map[string]any{{"type": "tool_use", "id": "toolu_1", "name": tool, "input": input}}}})
	return string(b)
}

const turnResult = `{"type":"result","subtype":"success","total_cost_usd":0.01}`

// The duty sends the agent's own text and its tools' names, never a tool's
// input or output, its thinking, its prompt, or a subagent's lines, through
// the real client to the provider.
func TestFocusDutySendsNoToolInputOrOutput(t *testing.T) {
	var mu sync.Mutex
	var bodies []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		mu.Lock()
		bodies = append(bodies, string(b))
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(map[string]any{"type": "message", "stop_reason": "end_turn",
			"content": []map[string]any{{"type": "text", "text": "running the wake-on tests\n"}}, "usage": map[string]any{}})
	}))
	t.Cleanup(srv.Close)

	k := newFocusKit(t)
	a := validAssistant()
	must(t, k.store.PutAssistantSpec(a))
	m := validSpec()
	m.Name, m.Assistant = "coder-spec", a.Name
	must(t, k.store.PutModelSpec(m))
	must(t, k.store.PutRole(DefaultProject, Role{Name: "coder", ModelSpec: m.Name}))
	events := sessionevents.NewMemStore()
	c := &assistant.Client{Creds: fakeCreds{"anthropic": "sk-ant-api03-x"}, BaseURL: srv.URL, Log: testLogger(),
		Specs:  func(id string) (*assistantspec.Spec, error) { return AssistantSpecFor(k.store, id) },
		Record: AssistantRecorder(k.store, sessionevents.NewIngest(events, sessionevents.NewHub(), nil))}
	k.duty.Ask = FocusAsker(c)

	k.event(t, 1, `{"type":"user","message":{"content":"PROMPT-SECRET fix the tests"}}`)
	k.event(t, 1, `{"type":"assistant","message":{"content":[{"type":"thinking","thinking":"THINKING-SECRET"}]}}`)
	k.event(t, 1, calls("Bash", map[string]any{"command": "cat INPUT-SECRET"}))
	k.event(t, 1, `{"type":"user","message":{"content":[{"type":"tool_result","tool_use_id":"toolu_1","content":"OUTPUT-SECRET"}]}}`)
	k.event(t, 1, `{"type":"assistant","parent_tool_use_id":"toolu_9","message":{"content":[{"type":"text","text":"SUBAGENT-SECRET"}]}}`)
	k.event(t, 1, says("The wake-on tests fail on a nil inbox."))
	k.event(t, 1, turnResult)

	mu.Lock()
	defer mu.Unlock()
	if len(bodies) != 2 { // the first event with content, then the turn's end
		t.Fatalf("%d calls, want 2", len(bodies))
	}
	last := bodies[1]
	for _, want := range []string{"[tool: Bash]", "The wake-on tests fail on a nil inbox."} {
		if !strings.Contains(last, want) {
			t.Errorf("the input lacks %q: %s", want, last)
		}
	}
	for _, b := range bodies {
		for _, secret := range []string{"PROMPT-SECRET", "THINKING-SECRET", "INPUT-SECRET", "OUTPUT-SECRET", "SUBAGENT-SECRET", "cat "} {
			if strings.Contains(b, secret) {
				t.Errorf("the input carries %q: %s", secret, b)
			}
		}
	}
	if f, by := k.focus(t); f != "running the wake-on tests" || by != intercom.ByAssistant {
		t.Fatalf("focus = %q by %q", f, by)
	}
}

// The input holds the turn's latest 16 KiB at most.
func TestFocusDutyInputCap(t *testing.T) {
	k := newFocusKit(t)
	k.event(t, 1, says("OLDEST "+strings.Repeat("é", 6<<10)))
	k.clk = k.clk.Add(time.Second)
	for range 3 {
		k.event(t, 1, says(strings.Repeat("ü", 4<<10)))
	}
	k.event(t, 1, says("LATEST"))
	k.event(t, 1, turnResult)
	got := k.calls()
	end := got[len(got)-1]
	if len(end) > focusInputMax {
		t.Fatalf("input %d bytes > %d", len(end), focusInputMax)
	}
	if !strings.Contains(end, "LATEST") || strings.Contains(end, "OLDEST") || !strings.HasPrefix(end, "Current focus: ") {
		t.Fatalf("the input is not the turn's latest: %.80q…", end)
	}
}

// During a turn the duty calls at most once a minute, with the latest events,
// and once more at the turn's end.
func TestFocusDutyRateLimit(t *testing.T) {
	k := newFocusKit(t)
	k.event(t, 1, says("first"))
	if n := len(k.calls()); n != 1 {
		t.Fatalf("after the first text: %d calls, want 1", n)
	}
	k.clk = k.clk.Add(10 * time.Second)
	k.event(t, 1, says("second"))
	k.clk = k.clk.Add(10 * time.Second)
	k.event(t, 1, calls("Edit", nil))
	if n := len(k.calls()); n != 1 || len(k.timers) != 1 {
		t.Fatalf("within the minute: %d calls and %d timers, want 1 and 1", n, len(k.timers))
	}
	k.clk = k.clk.Add(40 * time.Second)
	k.timers[0]()
	k.settle(t)
	got := k.calls()
	if len(got) != 2 || !strings.Contains(got[1], "second\n[tool: Edit]") {
		t.Fatalf("after the minute: %q", got)
	}
	k.clk = k.clk.Add(5 * time.Second)
	k.event(t, 1, says("done"))
	k.event(t, 1, turnResult)
	if got := k.calls(); len(got) != 3 || !strings.HasSuffix(got[2], "done") {
		t.Fatalf("at the turn's end: %q", got)
	}
	k.clk = k.clk.Add(time.Hour)
	k.event(t, 1, turnResult)
	if n := len(k.calls()); n != 3 {
		t.Fatalf("a second end of the same turn: %d calls, want 3", n)
	}
}

// A focus the agent set itself during a turn wins until the next turn: the
// assistant isn't asked, and a line in flight is dropped.
func TestFocusDutyAgentFocusWins(t *testing.T) {
	k := newFocusKit(t)
	k.event(t, 1, says("starting"))
	if f, by := k.focus(t); f != "writing the focus duty" || by != intercom.ByAssistant {
		t.Fatalf("focus = %q by %q", f, by)
	}
	must(t, k.sup.SetFocus("w1", "my own focus"))
	k.clk = k.clk.Add(2 * time.Minute)
	k.event(t, 1, says("more"))
	k.event(t, 1, turnResult)
	if n := len(k.calls()); n != 1 {
		t.Fatalf("after the agent's focus: %d calls, want 1", n)
	}
	if f, by := k.focus(t); f != "my own focus" || by != "" {
		t.Fatalf("focus = %q by %q", f, by)
	}

	// The next turn asks again.
	k.event(t, 2, says("next turn"))
	if f, by := k.focus(t); len(k.calls()) != 2 || f != "writing the focus duty" || by != intercom.ByAssistant {
		t.Fatalf("next turn: %d calls, focus %q by %q", len(k.calls()), f, by)
	}

	// The agent's focus call in the stream counts even before its PUT.
	k.clk = k.clk.Add(2 * time.Minute)
	k.event(t, 3, calls(agentFocusTool, map[string]any{"text": "x"}))
	if n := len(k.calls()); n != 2 {
		t.Fatalf("a turn calling the focus tool: %d calls, want 2", n)
	}

	// A line in flight when the agent sets its focus is dropped.
	k.clk = k.clk.Add(2 * time.Minute)
	release := make(chan struct{})
	k.duty.Ask = func(context.Context, string, string) (string, error) {
		<-release
		return "a stale line", nil
	}
	k.seq++
	k.duty.Observe(sessionevents.Event{ActorID: "w1", StreamID: focusStream, Seq: k.seq, Kind: sessionevents.KindEvent, Turn: 4, Raw: []byte(says("racing"))})
	must(t, k.sup.SetFocus("w1", "set while asking"))
	close(release)
	k.settle(t)
	if f, by := k.focus(t); f != "set while asking" || by != "" {
		t.Fatalf("focus = %q by %q", f, by)
	}
}

// A parked process runs many turns under one Event.Turn: a result ends a
// turn, the agent's own focus holds only until the next one starts, and a
// focus it sets between turns is the next turn's.
func TestFocusDutyTurnsInOneProcess(t *testing.T) {
	k := newFocusKit(t)
	k.event(t, 1, says("turn A"))
	must(t, k.sup.SetFocus("w1", "agent focus"))
	k.event(t, 1, says("more of A"))
	k.event(t, 1, turnResult)
	if n := len(k.calls()); n != 1 {
		t.Fatalf("turn A: %d calls, want 1", n)
	}
	k.clk = k.clk.Add(2 * time.Minute)
	k.event(t, 1, `{"type":"user","message":{"content":"a new message"}}`)
	k.event(t, 1, says("turn B"))
	if f, by := k.focus(t); len(k.calls()) != 2 || f != "writing the focus duty" || by != intercom.ByAssistant {
		t.Fatalf("turn B: %d calls, focus %q by %q", len(k.calls()), f, by)
	}
	k.event(t, 1, turnResult)
	if got := k.calls(); len(got) != 3 || strings.Contains(got[2], "turn A") {
		t.Fatalf("turn B's end: %q", got)
	}
	if _, ok := k.duty.sessions["w1"]; ok {
		t.Fatal("the duty keeps a finished turn's state")
	}

	// A focus the agent sets before the next turn's events is that turn's.
	k.clk = k.clk.Add(2 * time.Minute)
	must(t, k.sup.SetFocus("w1", "set first"))
	k.event(t, 1, says("turn C"))
	k.event(t, 1, turnResult)
	if f, by := k.focus(t); len(k.calls()) != 3 || f != "set first" || by != "" {
		t.Fatalf("turn C: %d calls, focus %q by %q", len(k.calls()), f, by)
	}
	k.clk = k.clk.Add(2 * time.Minute)
	k.event(t, 1, says("turn D"))
	if n := len(k.calls()); n != 4 {
		t.Fatalf("turn D: %d calls, want 4", n)
	}
}

// A line after a result that isn't the next turn's start (a system line, a
// wake, a command) keeps the turn's end call waiting on a call in flight:
// it still runs, with the ended turn's lines.
func TestFocusDutyEndCallOutlivesLinesAfterResult(t *testing.T) {
	k := newFocusKit(t)
	release := make(chan struct{})
	first := true
	ask := k.duty.Ask
	k.duty.Ask = func(ctx context.Context, id, input string) (string, error) {
		if first {
			first = false
			<-release
		}
		return ask(ctx, id, input)
	}
	k.observe("w1", focusStream, 1, says("starting"))
	k.observe("w1", focusStream, 1, says("the end"))
	k.observe("w1", focusStream, 1, turnResult)
	k.observe("w1", focusStream, 1, `{"type":"system","subtype":"background_tasks_changed","tasks":[]}`)
	k.observe("w1", focusStream, 1, `{"type":"cove","subtype":"command","command":"interrupt"}`)
	k.observe("w1", focusStream, 1, `{"type":"cove","subtype":"wake","reasons":[]}`)
	close(release)
	k.settle(t)
	got := k.calls()
	if len(got) != 2 || !strings.HasSuffix(got[1], "starting\nthe end") {
		t.Fatalf("calls %q, want the turn's end call with its lines", got)
	}
	if k.held("w1") {
		t.Fatal("the duty keeps a finished turn's state")
	}
}

// A person's Clear isn't the agent's own focus: the assistant is asked in
// the next turn.
func TestFocusDutyClearBetweenTurns(t *testing.T) {
	k := newFocusKit(t)
	k.event(t, 1, says("turn A"))
	k.event(t, 1, turnResult)
	must(t, k.sup.ClearFocus("w1"))
	if f, by := k.focus(t); f != "" || by != "" {
		t.Fatalf("after the Clear: focus %q by %q", f, by)
	}
	k.clk = k.clk.Add(2 * time.Minute)
	k.event(t, 1, `{"type":"user","message":{"content":"a new task"}}`)
	k.event(t, 1, says("turn B"))
	if f, by := k.focus(t); len(k.calls()) != 3 || f != "writing the focus duty" || by != intercom.ByAssistant {
		t.Fatalf("turn B: %d calls, focus %q by %q", len(k.calls()), f, by)
	}
}

// A stream that ends without a result leaves no state behind: lines after a
// result open no turn, and a session with no event for focusIdle is dropped.
func TestFocusDutyDropsStaleState(t *testing.T) {
	k := newFocusKit(t)
	k.event(t, 1, says("turn A"))
	k.event(t, 1, turnResult)
	k.event(t, 1, `{"type":"system","subtype":"background_tasks_changed","tasks":[]}`)
	k.event(t, 1, `{"type":"assistant","parent_tool_use_id":"toolu_9","message":{"content":[{"type":"text","text":"a background subagent"}]}}`)
	if k.held("w1") {
		t.Fatal("lines after a result opened a turn")
	}

	k.event(t, 2, says("a process that dies mid-turn"))
	if !k.held("w1") {
		t.Fatal("no state for a running turn")
	}
	k.clk = k.clk.Add(focusIdle - time.Second)
	k.observe("w2", focusStream, 1, says("another session"))
	if !k.held("w1") {
		t.Fatal("a running turn's state dropped before focusIdle")
	}
	k.clk = k.clk.Add(time.Minute)
	k.observe("w2", focusStream, 1, says("another session"))
	if k.held("w1") {
		t.Fatal("a dead process's state kept past focusIdle")
	}
	// An agent focus for a session the duty hasn't seen goes too.
	must(t, k.store.PutInstance(Instance{ActorID: "w3", Project: DefaultProject, Role: "coder"}))
	must(t, k.sup.SetFocus("w3", "never runs"))
	k.clk = k.clk.Add(focusIdle + time.Minute)
	k.observe("w2", focusStream, 1, says("another session"))
	if k.held("w3") {
		t.Fatal("an unseen session's agent focus kept past focusIdle")
	}
}

// After a crash, the new process starts from nothing the old one left: not
// its lines, and a focus its agent sets before its first event is its own.
func TestFocusDutyNewStreamAfterCrash(t *testing.T) {
	const next = "fedcba9876543210fedcba9876543210"
	k := newFocusKit(t)
	k.event(t, 1, says("OLD PROCESS"))
	k.clk = k.clk.Add(2 * time.Minute)
	k.observe("w1", next, 2, says("new process"))
	k.settle(t)
	if got := k.calls(); len(got) != 2 || strings.Contains(got[1], "OLD PROCESS") {
		t.Fatalf("the new process's call: %q", got)
	}

	// It crashes mid-turn too; the next one sets its focus before its events.
	k.clk = k.clk.Add(2 * time.Minute)
	must(t, k.sup.SetFocus("w1", "the agent's own"))
	k.observe("w1", focusStream, 3, says("third process"))
	k.settle(t)
	k.clk = k.clk.Add(2 * time.Minute)
	k.event(t, 3, says("more"))
	k.event(t, 3, turnResult)
	if f, by := k.focus(t); len(k.calls()) != 2 || f != "the agent's own" || by != "" {
		t.Fatalf("after the agent's focus: %d calls, focus %q by %q", len(k.calls()), f, by)
	}
}

// A call in flight when the process dies sets no line once a new process
// has started: the new agent's focus stays.
func TestFocusDutyCallInFlightAcrossRestart(t *testing.T) {
	const next = "fedcba9876543210fedcba9876543210"
	k := newFocusKit(t)
	release := make(chan struct{})
	k.duty.Ask = func(context.Context, string, string) (string, error) {
		<-release
		return "the dead process's line", nil
	}
	k.observe("w1", focusStream, 1, says("a process that dies"))
	k.observe("w1", next, 2, `{"type":"system","subtype":"init"}`)
	must(t, k.sup.SetFocus("w1", "the new agent's own"))
	set := make(chan bool)
	k.duty.Set = func(id, line string, allow func() bool) (bool, error) {
		ok, err := k.sup.SetAssistantFocus(id, line, allow)
		set <- ok
		return ok, err
	}
	close(release)
	if <-set {
		t.Fatal("the dead process's call set its line")
	}
	if f, by := k.focus(t); f != "the new agent's own" || by != "" {
		t.Fatalf("focus = %q by %q", f, by)
	}
}

// A failed call leaves the focus as it was; a session without the duty is
// asked once a turn at most.
func TestFocusDutyFailsOpen(t *testing.T) {
	k := newFocusKit(t)
	must(t, k.store.PutInstance(Instance{ActorID: "w1", Project: DefaultProject, Role: "coder", Focus: "before"}))
	n := 0
	k.duty.Ask = func(context.Context, string, string) (string, error) { n++; return "", assistant.ErrNoAssistant }
	k.event(t, 1, says("a"))
	k.clk = k.clk.Add(2 * time.Minute)
	k.event(t, 1, says("b"))
	k.event(t, 1, turnResult)
	if n != 1 {
		t.Fatalf("no assistant: asked %d times in a turn, want 1", n)
	}
	k.duty.Ask = func(context.Context, string, string) (string, error) { n++; return "", context.DeadlineExceeded }
	k.event(t, 2, says("c"))
	if f, by := k.focus(t); n != 2 || f != "before" || by != "" {
		t.Fatalf("after a failed call: asked %d, focus %q by %q", n, f, by)
	}
}

func TestParseFocusLine(t *testing.T) {
	if l, err := parseFocusLine("\n  fixing\tthe tests \nand more"); err != nil || l != "fixing the tests" {
		t.Fatalf("parseFocusLine = %q, %v", l, err)
	}
	if _, err := parseFocusLine(" \n "); err == nil {
		t.Fatal("a blank answer parsed")
	}
}

// A session whose assistant keeps its focus is asked to set only its mission.
func TestContextStatusLineWithAssistantFocus(t *testing.T) {
	sup, store, _ := supTestKit(t, &fakeLauncher{liveness: LivenessAlive})
	a := validAssistant()
	must(t, store.PutAssistantSpec(a))
	m := validSpec()
	m.Name, m.Assistant = "coder-spec", a.Name
	must(t, store.PutModelSpec(m))
	must(t, store.PutRole(DefaultProject, Role{Name: "coder", ModelSpec: m.Name}))
	must(t, store.PutRole(DefaultProject, Role{Name: "plain"}))
	for _, c := range []struct{ actor, role, want, not string }{
		{"w1", "coder", "set `mission` to its end goal. It shows", "`focus`"},
		{"w2", "plain", "set `focus` to what you are on now", "It shows on your status card"},
	} {
		if _, _, _, err := sup.Raise(context.Background(), RaiseSpec{ActorID: c.actor, Project: DefaultProject, Role: c.role, Prompt: "P"}); err != nil {
			t.Fatal(err)
		}
		b, err := sup.ContextFor(c.actor)
		if err != nil || !strings.Contains(b.Core, c.want) || strings.Contains(b.Core, c.not) {
			t.Errorf("%s: %v\n%s", c.role, err, b.Core)
		}
	}
}

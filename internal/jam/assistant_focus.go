package jam

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/aethons-tools/cove/internal/jam/assistant"
	"github.com/aethons-tools/cove/internal/jam/assistantspec"
	"github.com/aethons-tools/cove/internal/jam/sessionevents"
)

// The focus duty's bounds (session-assistant.md): at most one call a
// minute while a turn runs, plus one at its end, each with at most
// focusInputMax bytes of the turn's latest events. A session's state goes
// after focusIdle with no event or agent focus: a process that died
// mid-turn, or a session that ended, sends no result to retire it.
const (
	focusInterval = time.Minute
	focusInputMax = 16 << 10
	focusIdle     = time.Hour
)

// focusInstruction is the focus duty's fixed instruction.
const focusInstruction = `You keep a coding agent's status line current.
The input is the agent's current focus line, then what the agent wrote and the names of the tools it called in its current turn, oldest first.
Answer with one short line, under 100 characters, saying what the agent is doing now, for example: fixing the failing wake-on tests.
Answer with the line only: no preamble, no quotes, no markdown.`

// FocusDuty is the session assistant's focus duty: it watches each session's
// events (Observe, a Hub observer) and, for a session whose assistant spec
// turns focus on, asks the assistant for a focus line at most once a minute
// during a turn and once at its end, sending only the agent's own text and
// the names of the tools it called. It sets the answer as the session's focus
// (by the assistant) unless the agent set its own focus in that turn.
type FocusDuty struct {
	// Ask asks actorID's assistant for a focus line from input (FocusAsker).
	Ask func(ctx context.Context, actorID, input string) (string, error)
	// Focus is the session's focus line now (the assistant sees what it, or
	// the agent, said before).
	Focus func(actorID string) string
	// Set sets actorID's focus to line when allow, asked under the instance
	// lock, still lets it (Supervisor.SetAssistantFocus).
	Set func(actorID, line string, allow func() bool) (bool, error)
	Log *slog.Logger
	// Now and After are the clock (nil = time.Now, time.AfterFunc).
	Now   func() time.Time
	After func(d time.Duration, f func())

	mu       sync.Mutex
	sessions map[string]*focusSession
	swept    time.Time // the last sweep for idle sessions
}

// focusSession is the duty's state for one session.
type focusSession struct {
	stream string
	turn   uint32
	epoch  uint64 // counts the session's turns as the duty saw them start
	text   []string
	size   int
	fresh  bool      // events since the last call
	ended  bool      // the turn ended; its end call is due
	done   bool      // a result ended the turn: the next prompt or main-thread assistant line starts one
	off    bool      // the session has no focus duty this turn
	last   time.Time // the last call's start
	busy   bool      // a call is in flight
	timer  bool      // a timer is set for the next call
	own    bool      // the agent set its focus …
	ownAt  uint64    // … in this epoch (or the next, set between turns)
	late   bool      // … after the process's last event
	seen   time.Time // the last event or agent focus
}

// FocusAsker is FocusDuty.Ask over the assistant client: one focus call.
func FocusAsker(c *assistant.Client) func(ctx context.Context, actorID, input string) (string, error) {
	return func(ctx context.Context, actorID, input string) (string, error) {
		return assistant.Call(ctx, c, actorID, assistant.Request{Duty: assistantspec.DutyFocus, Instruction: focusInstruction, Input: input}, parseFocusLine)
	}
}

// parseFocusLine reads an answer's first non-blank line, normalised as a
// focus line is; a blank answer is unparseable.
func parseFocusLine(answer string) (string, error) {
	for l := range strings.SplitSeq(answer, "\n") {
		if l = NormalizeStatusLine(l); l != "" {
			return l, nil
		}
	}
	return "", errors.New("a blank answer")
}

// Observe takes one published session event (Hub.Observe). It is quick: it
// never calls the store or the model.
func (d *FocusDuty) Observe(ev sessionevents.Event) {
	if ev.Kind != sessionevents.KindEvent || sessionevents.IsJamStream(ev.ActorID, ev.StreamID) {
		return
	}
	typ, start, lines, own := focusLines(ev.Raw)
	d.mu.Lock()
	defer d.mu.Unlock()
	now := d.now()
	d.sweepLocked(now)
	s := d.sessions[ev.ActorID]
	if s != nil && s.epoch != 0 && (s.stream != ev.StreamID || s.turn != ev.Turn) {
		// A new process: the last one may have died mid-turn, so its state
		// is stale.
		s = d.restartLocked(ev.ActorID, s)
	}
	if s == nil {
		if !start {
			return
		}
		s = &focusSession{done: true}
		d.sessions[ev.ActorID] = s
	}
	s.seen, s.late = now, false
	// Event.Turn counts the agent's processes, and a parked process runs
	// many turns: a result ends one, and the next prompt or main-thread
	// assistant line starts the next. A line between turns (a system line,
	// a command, a wake, a second result) starts none, so an end call still
	// waiting on a call in flight keeps its turn's lines.
	if s.done {
		if !start {
			return
		}
		s.stream, s.turn, s.epoch = ev.StreamID, ev.Turn, s.epoch+1
		s.text, s.size, s.fresh, s.ended, s.done, s.off = nil, 0, false, false, false, false
	}
	switch {
	case typ == "result":
		s.done = true
		s.ended = !s.off && !s.ownLocked(s.epoch)
	case s.off || s.ownLocked(s.epoch): // nothing will be asked this turn
	case own: // the PUT /focus may reach Jam before this turn's events
		s.own, s.ownAt, s.text, s.size = true, s.epoch, nil, 0
	case len(lines) > 0:
		s.add(lines)
		s.fresh = true
	}
	d.kickLocked(ev.ActorID, s)
	d.retireLocked(ev.ActorID, s)
}

// restartLocked drops a session's state when a new process's events start,
// and reports what the new process starts from: nothing, or a focus the
// agent set since the old process's last event or for its next turn (the
// new process's PUT /focus may reach Jam before its events).
func (d *FocusDuty) restartLocked(actorID string, s *focusSession) *focusSession {
	if !s.late && !(s.own && s.ownAt > s.epoch) {
		delete(d.sessions, actorID)
		return nil
	}
	n := &focusSession{done: true, own: true, ownAt: 1, seen: s.seen}
	d.sessions[actorID] = n
	return n
}

// retireLocked drops a session's state once its turn is over and nothing is
// left to do for it, so the duty holds state only for running turns.
func (d *FocusDuty) retireLocked(actorID string, s *focusSession) {
	if s.done && !s.busy && !s.ended && !(s.own && s.ownAt > s.epoch) && d.sessions[actorID] == s {
		delete(d.sessions, actorID)
	}
}

// sweepLocked drops, at most once a minute, the state of each session with
// no call in flight and no event or agent focus for focusIdle.
func (d *FocusDuty) sweepLocked(now time.Time) {
	if d.sessions == nil {
		d.sessions = map[string]*focusSession{}
	}
	if now.Sub(d.swept) < focusInterval {
		return
	}
	d.swept = now
	for id, s := range d.sessions {
		if !s.busy && now.Sub(s.seen) > focusIdle {
			delete(d.sessions, id)
		}
	}
}

// AgentFocus records that the agent set its own focus (Supervisor.OnAgentFocus):
// the assistant's lines for this turn are dropped. Between turns (or before
// the duty has seen the session) it is the next turn's.
func (d *FocusDuty) AgentFocus(actorID string) {
	d.mu.Lock()
	defer d.mu.Unlock()
	now := d.now()
	d.sweepLocked(now)
	s := d.sessions[actorID]
	if s == nil {
		s = &focusSession{done: true}
		d.sessions[actorID] = s
	}
	s.own, s.ownAt, s.text, s.size, s.late, s.seen = true, s.epoch, nil, 0, true, now
	if s.done {
		s.ownAt++
	}
}

// ownLocked reports whether the agent set its focus in epoch or later.
func (s *focusSession) ownLocked(epoch uint64) bool { return s.own && s.ownAt >= epoch }

// add appends lines, keeping the latest focusInputMax bytes.
func (s *focusSession) add(lines []string) {
	for _, l := range lines {
		s.text = append(s.text, l)
		s.size += len(l) + 1
	}
	for s.size > focusInputMax && len(s.text) > 1 {
		s.size -= len(s.text[0]) + 1
		s.text = s.text[1:]
	}
	if s.size > focusInputMax { // one line over the cap: keep its end
		s.text[0] = tail(s.text[0], focusInputMax-1)
		s.size = len(s.text[0]) + 1
	}
}

// kickLocked starts a call when one is due: the turn's end call, or one with
// new events a minute after the last; else it sets a timer for the next.
func (d *FocusDuty) kickLocked(actorID string, s *focusSession) {
	if d.sessions[actorID] != s || s.busy || s.off || s.ownLocked(s.epoch) || (!s.fresh && !s.ended) {
		return
	}
	now := d.now()
	if wait := s.last.Add(focusInterval).Sub(now); !s.ended && wait > 0 {
		if !s.timer {
			s.timer = true
			d.after(wait, func() {
				d.mu.Lock()
				defer d.mu.Unlock()
				s.timer = false
				d.kickLocked(actorID, s)
			})
		}
		return
	}
	if len(s.text) == 0 { // nothing the agent wrote or ran yet
		s.ended = false
		return
	}
	events := strings.Join(s.text, "\n")
	if s.ended { // the turn is over: its text is no longer needed
		s.text, s.size = nil, 0
	}
	s.busy, s.last, s.fresh, s.ended = true, now, false, false
	go d.call(actorID, s, s.epoch, events)
}

// tail is s's last n bytes at most, cut at a rune start.
func tail(s string, n int) string {
	if n <= 0 {
		return ""
	}
	if len(s) <= n {
		return s
	}
	cut := len(s) - n
	for cut < len(s) && !utf8.RuneStart(s[cut]) {
		cut++
	}
	return s[cut:]
}

// call asks for a line and sets it, unless the agent set its own focus in
// that turn since or a new process dropped the turn's state; then it starts
// the next call if one is due.
func (d *FocusDuty) call(actorID string, s *focusSession, epoch uint64, events string) {
	head := "Current focus: " + d.Focus(actorID) + "\n\n"
	input := head + tail(events, focusInputMax-len(head))
	line, err := d.Ask(context.Background(), actorID, input)
	switch {
	case errors.Is(err, assistant.ErrNoAssistant):
		d.mu.Lock()
		if s.epoch == epoch {
			s.off, s.text, s.size, s.ended = true, nil, 0, false
		}
		s.busy = false
		d.retireLocked(actorID, s)
		d.mu.Unlock()
		return
	case err == nil:
		// The client logged and recorded any failure: the focus stays.
		if _, serr := d.Set(actorID, line, func() bool {
			d.mu.Lock()
			defer d.mu.Unlock()
			return d.sessions[actorID] == s && !s.ownLocked(epoch) // a restart dropped s
		}); serr != nil {
			d.log().Warn("assistant focus not set", "session", actorID, "error", serr.Error())
		}
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	s.busy = false
	d.kickLocked(actorID, s)
	d.retireLocked(actorID, s)
}

func (d *FocusDuty) now() time.Time {
	if d.Now != nil {
		return d.Now()
	}
	return time.Now()
}

func (d *FocusDuty) after(wait time.Duration, f func()) {
	if d.After != nil {
		d.After(wait, f)
		return
	}
	time.AfterFunc(wait, f)
}

func (d *FocusDuty) log() *slog.Logger {
	if d.Log != nil {
		return d.Log
	}
	return slog.Default()
}

// agentFocusTool is the intercom's focus tool, as the agent's events name it.
const agentFocusTool = "mcp__messaging__focus"

// focusLines is what the focus duty takes from one stream-json line: its
// type; whether it is the main thread's (a prompt, a tool's output or an
// assistant line: one starts a turn after a result); the main thread's
// assistant text, and "[tool: name]" for each tool it calls; and whether it
// calls the focus tool. Never a tool's input or output, its thinking, a
// prompt, or a subagent's lines.
func focusLines(raw []byte) (typ string, main bool, out []string, own bool) {
	var env struct {
		Type    string  `json:"type"`
		Parent  *string `json:"parent_tool_use_id"`
		Message struct {
			Content json.RawMessage `json:"content"`
		} `json:"message"`
	}
	if json.Unmarshal(raw, &env) != nil {
		return "", false, nil, false
	}
	main = (env.Type == "user" || env.Type == "assistant") && (env.Parent == nil || *env.Parent == "")
	if !main || env.Type != "assistant" {
		return env.Type, main, nil, false
	}
	var blocks []struct {
		Type string `json:"type"`
		Text string `json:"text"`
		Name string `json:"name"`
	}
	if json.Unmarshal(env.Message.Content, &blocks) != nil {
		return env.Type, main, nil, false
	}
	for _, b := range blocks {
		switch b.Type {
		case "text":
			if t := strings.TrimSpace(b.Text); t != "" {
				out = append(out, t)
			}
		case "tool_use":
			if b.Name != "" {
				out = append(out, "[tool: "+b.Name+"]")
				own = own || b.Name == agentFocusTool
			}
		}
	}
	return env.Type, main, out, own
}

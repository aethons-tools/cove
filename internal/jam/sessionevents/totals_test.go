package sessionevents

import (
	"fmt"
	"slices"
	"testing"
	"time"
)

func res(actor, stream string, seq uint64, turn uint32, cost float64, in, out int64, isErr bool, at time.Time) Event {
	return Event{ActorID: actor, StreamID: stream, Seq: seq, Kind: KindEvent, Turn: turn, ObservedAt: at,
		Index: Index{Type: "result", CostUSD: cost, InputTokens: in, OutputTokens: out, IsError: isErr}}
}

func tool(actor, stream string, seq uint64, turn uint32, at time.Time) Event {
	return Event{ActorID: actor, StreamID: stream, Seq: seq, Kind: KindEvent, Turn: turn, ObservedAt: at, Index: Index{Type: "assistant", ToolName: "Bash"}}
}

func TestTotalsFold(t *testing.T) {
	t0 := time.Unix(1000, 0)
	var tot Totals
	for _, ev := range []Event{
		tool("a", "s", 1, 1, t0),
		res("a", "s", 2, 1, 0.10, 100, 10, false, t0), // episode 1: cumulative 0.10
		res("a", "s", 3, 1, 0.25, 50, 5, false, t0),   // episode 1: now 0.25 (+0.15)
		tool("a", "s", 4, 2, t0),
		res("a", "s", 5, 2, 0.05, 10, 1, true, t0.Add(time.Minute)), // episode 2
	} {
		tot.Add(ev)
	}
	if tot.Turns != 3 || tot.Episodes != 2 || tot.ToolCalls != 2 || tot.Errors != 1 || tot.InputTokens != 160 || tot.OutputTokens != 16 {
		t.Fatalf("totals = %+v", tot)
	}
	if d := tot.CostUSD - 0.30; d > 1e-9 || d < -1e-9 {
		t.Fatalf("cost = %v, want 0.30", tot.CostUSD)
	}
	if d := tot.TurnCostUSD - 0.05; d > 1e-9 || d < -1e-9 {
		t.Fatalf("this turn's cost = %v, want 0.05 (the latest episode)", tot.TurnCostUSD)
	}
	if !tot.LastAt.Equal(t0.Add(time.Minute)) {
		t.Fatalf("last = %v", tot.LastAt)
	}
}

func TestTotalsOfAcrossStreamsCached(t *testing.T) {
	s := NewMemStore()
	t0 := time.Unix(1000, 0)
	for _, ev := range []Event{res("a", "s1", 1, 1, 0.1, 1, 1, false, t0), res("a", "s2", 1, 1, 0.2, 1, 1, false, t0), res("b", "s1", 1, 1, 9, 1, 1, false, t0)} {
		if err := s.Append(ev); err != nil {
			t.Fatal(err)
		}
	}
	c := NewTotalsCache(s)
	tot, err := c.Of("a")
	if err != nil || tot.Turns != 2 {
		t.Fatalf("Of = %+v, %v", tot, err)
	}
	if d := tot.CostUSD - 0.3; d > 1e-9 || d < -1e-9 {
		t.Fatalf("cost across streams = %v", tot.CostUSD)
	}
	if err := s.Append(res("a", "s2", 2, 1, 0.5, 1, 1, false, t0)); err != nil {
		t.Fatal(err)
	}
	tot, _ = c.Of("a")
	if tot.Turns != 3 {
		t.Fatalf("incremental refresh missed an event: %+v", tot)
	}
	if d := tot.CostUSD - 0.6; d > 1e-9 || d < -1e-9 {
		t.Fatalf("cost after the new result = %v, want 0.6", tot.CostUSD)
	}
	// Each stream's turn 1 is its own episode; the latest turn cost only its delta.
	if tot.Episodes != 2 {
		t.Fatalf("episodes across streams = %d, want 2", tot.Episodes)
	}
	if d := tot.TurnCostUSD - 0.3; d > 1e-9 || d < -1e-9 {
		t.Fatalf("this turn = %v, want 0.3 (0.5 cumulative - 0.2)", tot.TurnCostUSD)
	}
}

// A restart that resumes the same claude session in a new stream carries its
// cumulative cost on: the older stream must not read as a restart of the count,
// whether it is folded cold or its late events arrive after the newer stream's.
func TestTotalsOfResumedSessionAcrossStreams(t *testing.T) {
	t0 := time.Unix(1000, 0)
	at := func(m int) time.Time { return t0.Add(time.Duration(m) * time.Minute) }
	resumed := func(stream string, seq uint64, cost float64, m int) Event {
		ev := res("a", stream, seq, 1, cost, 1, 1, false, at(m))
		ev.ReceivedAt, ev.Index.ClaudeSessionID = at(m), "cs"
		return ev
	}
	early := []Event{resumed("old", 1, 1.0, 0), resumed("old", 2, 2.0, 1)}
	late := resumed("old", 3, 2.5, 2) // observed before the restart, stored after
	newer := []Event{resumed("new", 1, 3.0, 3), resumed("new", 2, 3.5, 4)}
	check := func(name string, tot Totals, cost, turn float64) {
		t.Helper()
		if d := tot.CostUSD - cost; d > 1e-9 || d < -1e-9 {
			t.Fatalf("%s: cost = %v, want %v", name, tot.CostUSD, cost)
		}
		if d := tot.TurnCostUSD - turn; d > 1e-9 || d < -1e-9 {
			t.Fatalf("%s: this turn = %v, want %v", name, tot.TurnCostUSD, turn)
		}
	}

	cold := NewMemStore()
	for _, ev := range append(append(early, late), newer...) {
		if err := cold.Append(ev); err != nil {
			t.Fatal(err)
		}
	}
	tot, err := NewTotalsCache(cold).Of("a")
	if err != nil {
		t.Fatal(err)
	}
	check("cold", tot, 3.5, 0.5)

	s := NewMemStore()
	for _, ev := range append(early, newer...) {
		if err := s.Append(ev); err != nil {
			t.Fatal(err)
		}
	}
	c := NewTotalsCache(s)
	tot, _ = c.Of("a")
	check("cached", tot, 3.5, 0.5)
	if err := s.Append(late); err != nil {
		t.Fatal(err)
	}
	tot, _ = c.Of("a")
	check("late event in the older stream", tot, 3.5, 0.5)
	if tot.Turns != 5 {
		t.Fatalf("turns = %d, want 5", tot.Turns)
	}

	// A late result just before the latest one changes that turn's cost.
	var fold Totals
	fold.Add(resumed("new", 2, 3.5, 5))
	fold.Add(resumed("new", 1, 3.25, 4))
	check("result before the latest", fold, 3.5, 0.25)
}

func rawEv(seq uint64, at time.Time, raw string) Event {
	return Event{ActorID: "a", StreamID: "s", Seq: seq, Kind: KindEvent, Turn: 1, ObservedAt: at, Raw: []byte(raw), Index: DeriveIndex([]byte(raw))}
}

func TestTotalsContext(t *testing.T) {
	t0 := time.Unix(1000, 0)
	main := func(seq uint64, in, cc, cr, out int64) Event {
		return rawEv(seq, t0.Add(time.Duration(seq)*time.Second), fmt.Sprintf(
			`{"type":"assistant","parent_tool_use_id":null,"message":{"model":"claude-x","usage":{"input_tokens":%d,"cache_creation_input_tokens":%d,"cache_read_input_tokens":%d,"output_tokens":%d}}}`,
			in, cc, cr, out))
	}
	var tot Totals
	steps := []struct {
		ev          Event
		ctx, window int64
		input       int64 // the last main-thread call's input
		resets      int
	}{
		{main(1, 10, 34000, 0, 4), 34014, 0, 34010, 0},
		// a subagent's message is not the main thread's context
		{rawEv(2, t0.Add(2*time.Second), `{"type":"assistant","parent_tool_use_id":"toolu_1","message":{"model":"claude-y","usage":{"input_tokens":5,"cache_read_input_tokens":90000}}}`), 34014, 0, 34010, 0},
		{rawEv(3, t0.Add(3*time.Second), `{"type":"result","total_cost_usd":0.1,"usage":{"input_tokens":1},"modelUsage":{"claude-x[1m]":{"contextWindow":1000000},"claude-y":{"contextWindow":200000}}}`), 34014, 1000000, 34010, 0},
		{main(4, 2, 100, 34014, 50), 34166, 1000000, 34116, 0},
		{rawEv(5, t0.Add(5*time.Second), `{"type":"cove","subtype":"command","command":"clear","by":"Bob","ignored":"live episode"}`), 34166, 1000000, 34116, 0},
		{rawEv(6, t0.Add(6*time.Second), `{"type":"cove","subtype":"command","command":"clear","by":"Bob"}`), 0, 1000000, 0, 1},
		{main(7, 3, 20000, 0, 1), 20004, 1000000, 20003, 1},
		// a wake starts a turn on the same context
		{rawEv(8, t0.Add(8*time.Second), `{"type":"cove","subtype":"wake","reasons":["squawk"]}`), 20004, 1000000, 20003, 1},
		{rawEv(9, t0.Add(9*time.Second), `{"type":"system","subtype":"compact_boundary","compact_metadata":{"pre_tokens":20004}}`), 0, 1000000, 0, 2},
	}
	for i, s := range steps {
		tot.Add(s.ev)
		if tot.Context != s.ctx || tot.ContextWindow != s.window {
			t.Fatalf("step %d: context = %d / %d, want %d / %d", i, tot.Context, tot.ContextWindow, s.ctx, s.window)
		}
		if tot.LastInput != s.input || tot.Resets != s.resets {
			t.Fatalf("step %d: last input %d, resets %d; want %d, %d", i, tot.LastInput, tot.Resets, s.input, s.resets)
		}
	}
	// an older stream folded later doesn't override the latest context
	tot.Add(Event{ActorID: "a", StreamID: "old", Seq: 1, Kind: KindEvent, ObservedAt: t0, Raw: main(1, 1, 1, 1, 1).Raw, Index: Index{Type: "assistant"}})
	if tot.Context != 0 || tot.LastInput != 0 {
		t.Fatalf("an older stream's message overrode the reset: %d, %d", tot.Context, tot.LastInput)
	}
}

// claude carries a session's total_cost_usd across --continue episodes, so a
// continued episode's results count only their growth.
func TestTotalsCostAcrossContinue(t *testing.T) {
	t0 := time.Unix(1000, 0)
	r := func(seq uint64, turn uint32, sess string, cost float64) Event {
		ev := res("a", "s", seq, turn, cost, 0, 0, false, t0.Add(time.Duration(seq)*time.Second))
		ev.Index.ClaudeSessionID = sess
		return ev
	}
	var tot Totals
	for _, ev := range []Event{
		r(1, 1, "c1", 1.00),
		r(2, 2, "c1", 1.10), // --continue: 1.00 carried over
		r(3, 2, "c1", 1.30),
		r(4, 3, "c2", 0.05), // after a Clear: a new claude session
		r(5, 4, "c2", 0.07),
	} {
		tot.Add(ev)
	}
	if d := tot.CostUSD - 1.37; d > 1e-9 || d < -1e-9 {
		t.Fatalf("cost = %v, want 1.37", tot.CostUSD)
	}
	if d := tot.TurnCostUSD - 0.02; d > 1e-9 || d < -1e-9 {
		t.Fatalf("this turn = %v, want 0.02", tot.TurnCostUSD)
	}
}

// A turn's cost is the growth since the previous result in time of its
// claude session: across a resumed stream, whichever order the streams are
// read in, and from a result before the page asked for.
func TestTurnCostsAcrossStreams(t *testing.T) {
	t0 := time.Unix(1000, 0)
	at := func(m int) time.Time { return t0.Add(time.Duration(m) * time.Minute) }
	resumed := func(stream string, seq uint64, cost float64, m int) Event {
		ev := res("a", stream, seq, 1, cost, 1, 1, false, at(m))
		ev.ReceivedAt, ev.Index.ClaudeSessionID = at(m), "cs"
		return ev
	}
	old := []Event{resumed("old", 1, 1.0, 0), resumed("old", 2, 2.5, 1)}
	newer := []Event{resumed("new", 1, 3.0, 3), resumed("new", 2, 3.5, 4), resumed("new", 3, 0.25, 5)} // the last: claude restarted its count
	s := NewMemStore()
	for _, ev := range append(slices.Clone(old), newer...) {
		if err := s.Append(ev); err != nil {
			t.Fatal(err)
		}
	}
	c := NewTotalsCache(s)
	for _, tc := range []struct {
		name string
		evs  []Event
		want []float64
	}{
		{"the resumed stream", newer, []float64{0.5, 0.5, 0.25}},
		{"a later page", newer[1:], []float64{0.5, 0.25}},
		{"the older stream", old, []float64{1.0, 1.5}},
	} {
		got, err := c.TurnCosts("a", tc.evs)
		if err != nil {
			t.Fatal(err)
		}
		for i := range tc.want {
			if d := got[i] - tc.want[i]; d > 1e-9 || d < -1e-9 {
				t.Errorf("%s: turn costs = %v, want %v", tc.name, got, tc.want)
				break
			}
		}
	}
	// The turns' costs add up to the lifetime cost.
	tot, _ := c.Of("a")
	if d := tot.CostUSD - 3.75; d > 1e-9 || d < -1e-9 {
		t.Errorf("lifetime cost = %v, want 3.75", tot.CostUSD)
	}
}

// A resumed claude session spans the window's edge: each turn in the window
// costs only its own growth, its previous result in or before the window.
func TestTotalsWindowAcrossResume(t *testing.T) {
	t0 := time.Unix(1000, 0)
	at := func(m int) time.Time { return t0.Add(time.Duration(m) * time.Minute) }
	resumed := func(stream string, seq uint64, cost float64, m int) Event {
		ev := res("a", stream, seq, 1, cost, 1, 2, false, at(m))
		ev.ReceivedAt, ev.Index.ClaudeSessionID = at(m), "cs"
		return ev
	}
	call := tool("a", "new", 1, 1, at(3))
	call.ReceivedAt = at(3)
	s := NewMemStore()
	for _, ev := range []Event{resumed("old", 1, 1.0, 0), resumed("old", 2, 2.5, 1), call, resumed("new", 2, 3.0, 3), resumed("new", 3, 3.5, 4)} {
		if err := s.Append(ev); err != nil {
			t.Fatal(err)
		}
	}
	c := NewTotalsCache(s)
	for _, tc := range []struct {
		name                       string
		since, until               time.Time
		turns, episodes, toolCalls int
		cost                       float64
	}{
		{"after the restart", at(2), at(10), 2, 1, 1, 1.0},
		{"across the restart", at(1), at(3), 2, 2, 1, 2.0},
		{"the old stream's tail", at(1), at(2), 1, 1, 0, 1.5},
		{"the whole life", at(0), at(10), 4, 2, 1, 3.5},
		{"before any", at(-10), at(-1), 0, 0, 0, 0},
	} {
		w, err := c.Window("a", tc.since, tc.until)
		if err != nil {
			t.Fatal(err)
		}
		if int(w.Turns) != tc.turns || int(w.Episodes) != tc.episodes || w.ToolCalls != tc.toolCalls || w.InputTokens != int64(tc.turns) || w.OutputTokens != 2*int64(tc.turns) {
			t.Errorf("%s: window = %+v", tc.name, w)
		}
		if d := w.CostUSD - tc.cost; d > 1e-9 || d < -1e-9 {
			t.Errorf("%s: cost = %v, want %v", tc.name, w.CostUSD, tc.cost)
		}
	}
	// The lifetime totals are the window over the whole life.
	if tot, _ := c.Of("a"); tot.Turns != 4 || tot.CostUSD != 3.5 {
		t.Errorf("lifetime = %+v", tot)
	}
}

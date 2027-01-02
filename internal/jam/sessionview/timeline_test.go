package sessionview

import (
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/aethons-tools/cove/internal/jam/sessionevents"
)

var tl0 = time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)

// tlEv is a recorded event fixture: line raw at second sec of episode turn.
type tlEv struct {
	sec  int
	turn uint32
	raw  string
}

// gapRaw marks a fixture as a gap of 3 lost events; gapRawUntimed as one
// stored without an observed time, as ingest once stored them.
const (
	gapRaw        = "gap"
	gapRawUntimed = "gap-untimed"
)

func tlStream(id string, fx []tlEv) []sessionevents.Event {
	evs := make([]sessionevents.Event, 0, len(fx))
	for i, f := range fx {
		ev := sessionevents.Event{ActorID: "a", StreamID: id, Seq: uint64(i + 1), Kind: sessionevents.KindEvent, Turn: f.turn,
			ObservedAt: tl0.Add(time.Duration(f.sec) * time.Second), Raw: []byte(f.raw), Index: sessionevents.DeriveIndex([]byte(f.raw))}
		ev.ReceivedAt = ev.ObservedAt
		if f.raw == gapRaw || f.raw == gapRawUntimed {
			ev.Kind, ev.GapFrom, ev.GapTo, ev.Raw, ev.Index = sessionevents.KindGap, 10, 12, nil, sessionevents.Index{}
		}
		if f.raw == gapRawUntimed {
			ev.ObservedAt = time.Time{}
		}
		evs = append(evs, ev)
	}
	return evs
}

// Fixture lines.
const (
	lnWake     = `{"type":"cove","subtype":"wake","reasons":["squawk","alarm"]}`
	lnInit     = `{"type":"system","subtype":"init","session_id":"c1"}`
	lnPrompt   = `{"type":"user","message":{"role":"user","content":"do the thing"}}`
	lnThinking = `{"type":"assistant","message":{"content":[{"type":"thinking","thinking":"hm"}]}}`
	lnText     = `{"type":"assistant","message":{"content":[{"type":"text","text":"done"}]}}`
	lnBash     = `{"type":"assistant","message":{"content":[{"type":"tool_use","id":"t1","name":"Bash","input":{"command":"go test ./..."}}]}}`
	lnBashOK   = `{"type":"user","message":{"content":[{"type":"tool_result","tool_use_id":"t1","content":"ok"}]}}`
	lnBashErr  = `{"type":"user","message":{"content":[{"type":"tool_result","tool_use_id":"t1","is_error":true,"content":"FAIL"}]}}`
	lnRead     = `{"type":"assistant","message":{"content":[{"type":"tool_use","id":"t2","name":"Read","input":{"file_path":"/w/a.go"}}]}}`
	lnReadOK   = `{"type":"user","message":{"content":[{"type":"tool_result","tool_use_id":"t2","content":"x"}]}}`
	lnParallel = `{"type":"assistant","message":{"content":[{"type":"tool_use","id":"t1","name":"Bash","input":{"command":"sleep 30"}},{"type":"tool_use","id":"t2","name":"Read","input":{"file_path":"/w/a.go"}}]}}`
	lnResult   = `{"type":"result","subtype":"success","result":"ok"}`
	lnCompact  = `{"type":"cove","subtype":"command","command":"compact","by":"Ann"}`
	lnClearIgn = `{"type":"cove","subtype":"command","command":"clear","by":"Bob","ignored":"live episode"}`
	lnStatusC  = `{"type":"system","subtype":"status","status":"compacting"}`
	lnBoundary = `{"type":"system","subtype":"compact_boundary"}`
	lnBg1      = `{"type":"system","subtype":"background_tasks_changed","tasks":[{"task_id":"b1","task_type":"local_bash","description":"Sleep 25 seconds"}]}`
	lnBgAgent  = `{"type":"system","subtype":"background_tasks_changed","tasks":[{"task_id":"a1","task_type":"local_agent","description":"Review"}]}`
	lnBgNone   = `{"type":"system","subtype":"background_tasks_changed","tasks":[]}`
	// A subagent (Agent call s1) that runs Grep and its own subagent (s2),
	// which runs Read.
	lnAgent      = `{"type":"assistant","message":{"content":[{"type":"tool_use","id":"s1","name":"Agent","input":{"description":"Find callers","prompt":"…"}}]}}`
	lnSubPrompt  = `{"type":"user","parent_tool_use_id":"s1","message":{"content":[{"type":"text","text":"Find callers"}]}}`
	lnSubGrep    = `{"type":"assistant","parent_tool_use_id":"s1","message":{"content":[{"type":"tool_use","id":"g1","name":"Grep","input":{"pattern":"func X"}}]}}`
	lnSubGrepOK  = `{"type":"user","parent_tool_use_id":"s1","message":{"content":[{"type":"tool_result","tool_use_id":"g1","content":"a.go"}]}}`
	lnSubAgent   = `{"type":"assistant","parent_tool_use_id":"s1","message":{"content":[{"type":"tool_use","id":"s2","name":"Task","input":{"description":"Read it"}}]}}`
	lnSub2Read   = `{"type":"assistant","parent_tool_use_id":"s2","message":{"content":[{"type":"tool_use","id":"r1","name":"Read","input":{"file_path":"/w/a.go"}}]}}`
	lnSub2ReadOK = `{"type":"user","parent_tool_use_id":"s2","message":{"content":[{"type":"tool_result","tool_use_id":"r1","content":"x"}]}}`
	lnSubAgentOK = `{"type":"user","parent_tool_use_id":"s1","message":{"content":[{"type":"tool_result","tool_use_id":"s2","content":"read"}]}}`
	lnAgentOK    = `{"type":"user","message":{"content":[{"type":"tool_result","tool_use_id":"s1","content":"found"}]}}`
	// A background subagent (Agent call s3, "Review"), answered at once,
	// that runs Grep.
	lnBgCall    = `{"type":"assistant","message":{"content":[{"type":"tool_use","id":"s3","name":"Agent","input":{"description":"Review","prompt":"…","run_in_background":true}}]}}`
	lnBgCallOK  = `{"type":"user","message":{"content":[{"type":"tool_result","tool_use_id":"s3","content":"started agent a1"}]}}`
	lnBgCall2   = `{"type":"assistant","message":{"content":[{"type":"tool_use","id":"s4","name":"Agent","input":{"description":"Review","prompt":"…","run_in_background":true}}]}}`
	lnBgAgents2 = `{"type":"system","subtype":"background_tasks_changed","tasks":[{"task_id":"a1","task_type":"local_agent","description":"Review"},{"task_id":"a2","task_type":"local_agent","description":"Review"}]}`
	lnBgGrep    = `{"type":"assistant","parent_tool_use_id":"s3","message":{"content":[{"type":"tool_use","id":"g3","name":"Grep","input":{"pattern":"TODO"}}]}}`
	lnBgGrepOK  = `{"type":"user","parent_tool_use_id":"s3","message":{"content":[{"type":"tool_result","tool_use_id":"g3","content":"b.go"}]}}`
	// s3's parallel Grep (g3) and Read (g4).
	lnBgParallel = `{"type":"assistant","parent_tool_use_id":"s3","message":{"content":[{"type":"tool_use","id":"g3","name":"Grep","input":{"pattern":"TODO"}},{"type":"tool_use","id":"g4","name":"Read","input":{"file_path":"/w/b.go"}}]}}`
	lnBgReadOK   = `{"type":"user","parent_tool_use_id":"s3","message":{"content":[{"type":"tool_result","tool_use_id":"g4","content":"x"}]}}`
	// claude's bookends linking tasks a1 and a2 to calls s3 and s4, s3's
	// failed launch, and a list holding only a2.
	lnBgStart1  = `{"type":"system","subtype":"task_started","task_id":"a1","tool_use_id":"s3","task_type":"local_agent"}`
	lnBgStart2  = `{"type":"system","subtype":"task_started","task_id":"a2","tool_use_id":"s4","task_type":"local_agent"}`
	lnBgNotify1 = `{"type":"system","subtype":"task_notification","task_id":"a1","tool_use_id":"s3","status":"completed"}`
	lnBgCallErr = `{"type":"user","message":{"content":[{"type":"tool_result","tool_use_id":"s3","is_error":true,"content":"no such agent"}]}}`
	lnBgAgentA2 = `{"type":"system","subtype":"background_tasks_changed","tasks":[{"task_id":"a2","task_type":"local_agent","description":"Review"}]}`
	// s3's background subagent s6, which runs Grep.
	lnBgNested     = `{"type":"assistant","parent_tool_use_id":"s3","message":{"content":[{"type":"tool_use","id":"s6","name":"Agent","input":{"description":"Dig","run_in_background":true}}]}}`
	lnBgNestedGrep = `{"type":"assistant","parent_tool_use_id":"s6","message":{"content":[{"type":"tool_use","id":"g6","name":"Grep","input":{"pattern":"x"}}]}}`
	// Malformed: Agent call x1 made under x1 itself, and s2 calling s1 back.
	lnSelfAgent = `{"type":"assistant","parent_tool_use_id":"x1","message":{"content":[{"type":"tool_use","id":"x1","name":"Agent","input":{"description":"Loop"}}]}}`
	lnSubLoop   = `{"type":"assistant","parent_tool_use_id":"s2","message":{"content":[{"type":"tool_use","id":"s1","name":"Agent","input":{"description":"Loop"}}]}}`
)

// spanStr is a span as "lane state label start-end", seconds from tl0,
// "open" for no end, with "!" for an error.
func spanStr(s TimelineSpan) string {
	end := "open"
	if s.End != nil {
		end = fmt.Sprint(int(s.End.Sub(tl0).Seconds()))
	}
	out := fmt.Sprintf("%s %s %q %d-%s", s.Lane, s.State, s.Label, int(s.Start.Sub(tl0).Seconds()), end)
	if s.Error {
		out += " !"
	}
	return out
}

func laneStr(l TimelineLane) string {
	return fmt.Sprintf("%s %s %q %s", l.ID, l.Kind, l.Label, l.Parent)
}

func markStr(m TimelineMark) string {
	return fmt.Sprintf("%d %s %q", int(m.At.Sub(tl0).Seconds()), m.Kind, m.Label)
}

// onLanes keeps the spans on lanes with one of prefixes.
func onLanes(spans []string, prefixes ...string) []string {
	var out []string
	for _, s := range spans {
		for _, p := range prefixes {
			if strings.HasPrefix(s, p) {
				out = append(out, s)
				break
			}
		}
	}
	return out
}

func TestTimeline(t *testing.T) {
	cases := []struct {
		name    string
		streams [][]tlEv
		open    bool     // the newest stream is a running session's
		lanes   []string // nil: not checked
		spans   []string // only those on the lanes in only (all when only is empty)
		only    []string
		marks   []string // nil: not checked
	}{{
		name: "status",
		streams: [][]tlEv{{{0, 1, lnWake}, {2, 1, lnInit}, {3, 1, lnPrompt}, {5, 1, lnText}, {9, 1, lnResult},
			{20, 2, lnWake}, {21, 2, lnInit}, {22, 2, lnText}, {30, 2, lnResult}}},
		open:  true,
		only:  []string{"status"},
		spans: []string{`status starting "" 0-2`, `status working "" 2-9`, `status idle "" 9-20`, `status starting "" 20-21`, `status working "" 21-30`, `status idle "" 30-open`},
		marks: []string{`0 wake "squawk, alarm"`, `20 wake "squawk, alarm"`},
	}, {
		name:    "a stream's first event starts it; an ended session closes at its last event",
		streams: [][]tlEv{{{0, 1, `{"type":"system","subtype":"hook_started"}`}, {4, 1, lnInit}, {6, 1, lnText}, {8, 1, lnResult}, {12, 1, `{"type":"system","subtype":"hook_started"}`}}},
		only:    []string{"status"},
		spans:   []string{`status starting "" 0-4`, `status working "" 4-8`, `status idle "" 8-12`},
	}, {
		name:    "model and tools",
		streams: [][]tlEv{{{0, 1, lnInit}, {1, 1, lnPrompt}, {3, 1, lnThinking}, {4, 1, lnBash}, {6, 1, lnBashErr}, {7, 1, lnRead}, {9, 1, lnText}, {10, 1, lnResult}}},
		lanes:   []string{`status status "Status" `, `model model "Model" `, `tool:Bash tool "Bash" `, `tool:Read tool "Read" `},
		only:    []string{"model", "tool"},
		spans:   []string{`model  "" 0-3`, `tool:Bash  "go test ./..." 4-6 !`, `model  "" 6-7`, `tool:Read  "/w/a.go" 7-10`},
	}, {
		name:    "parallel calls: model time starts at the last result",
		streams: [][]tlEv{{{0, 1, lnInit}, {1, 1, lnParallel}, {2, 1, lnReadOK}, {32, 1, lnBashOK}, {35, 1, lnText}, {36, 1, lnResult}}},
		only:    []string{"model", "tool"},
		spans:   []string{`model  "" 0-1`, `tool:Bash  "sleep 30" 1-32`, `tool:Read  "/w/a.go" 1-2`, `model  "" 32-35`},
	}, {
		name:    "a call with no result stays open while its episode runs",
		streams: [][]tlEv{{{0, 1, lnInit}, {1, 1, lnBash}}},
		open:    true,
		only:    []string{"tool"},
		spans:   []string{`tool:Bash  "go test ./..." 1-open`},
	}, {
		name:    "a call with no result ends with its episode",
		streams: [][]tlEv{{{0, 1, lnInit}, {1, 1, lnBash}, {3, 1, lnResult}, {5, 1, `{"type":"system","subtype":"hook_started"}`}, {8, 2, lnInit}}},
		open:    true,
		only:    []string{"tool"},
		spans:   []string{`tool:Bash  "go test ./..." 1-5`},
	}, {
		name:    "background tasks",
		streams: [][]tlEv{{{0, 1, lnInit}, {2, 1, lnBg1}, {4, 1, lnResult}, {6, 1, lnBgNone}, {7, 1, lnBg1}, {9, 1, lnResult}, {12, 2, lnInit}}},
		open:    true,
		lanes:   []string{`status status "Status" `, `model model "Model" `, `bg:b1 background "Sleep 25 seconds" `},
		only:    []string{"bg:"},
		spans:   []string{`bg:b1  "" 2-6`, `bg:b1  "" 7-9`},
	}, {
		name:    "idle with a background subagent",
		streams: [][]tlEv{{{0, 1, lnInit}, {2, 1, lnBgAgent}, {4, 1, lnResult}, {9, 1, lnBgNone}, {12, 1, lnWake}}},
		open:    true,
		only:    []string{"status"},
		spans:   []string{`status working "" 0-4`, `status idle-subagent "" 4-9`, `status idle "" 9-12`, `status starting "" 12-open`},
	}, {
		name: "subagents nest by parent_tool_use_id",
		streams: [][]tlEv{{{0, 1, lnInit}, {1, 1, lnAgent}, {2, 1, lnSubPrompt}, {3, 1, lnSubGrep}, {4, 1, lnSubGrepOK}, {5, 1, lnSubAgent},
			{6, 1, lnSub2Read}, {7, 1, lnSub2ReadOK}, {8, 1, lnSubAgentOK}, {9, 1, lnAgentOK}, {10, 1, lnText}, {11, 1, lnResult}}},
		lanes: []string{`status status "Status" `, `model model "Model" `,
			`agent:s1 subagent "Find callers" `, `model:s1 model "Model" agent:s1`, `tool:s1:Grep tool "Grep" agent:s1`,
			`agent:s2 subagent "Read it" agent:s1`, `model:s2 model "Model" agent:s2`, `tool:s2:Read tool "Read" agent:s2`},
		only: []string{"agent:", "model:", "tool:"},
		spans: []string{`agent:s1  "Find callers" 1-9`, `model:s1  "" 1-3`, `tool:s1:Grep  "func X" 3-4`, `model:s1  "" 4-5`,
			`agent:s2  "Read it" 5-8`, `model:s2  "" 5-6`, `tool:s2:Read  "/w/a.go" 6-7`, `model:s2  "" 7-11`, `model:s1  "" 8-11`},
	}, {
		name: "a background subagent runs until its task leaves the list",
		streams: [][]tlEv{{{0, 1, lnInit}, {2, 1, lnBgCall}, {3, 1, lnBgCallOK}, {3, 1, lnBgAgent}, {5, 1, lnBgGrep}, {40, 1, lnBgGrepOK},
			{45, 1, lnText}, {50, 1, lnBgNone}, {51, 1, lnResult}}},
		only:  []string{"agent:", "tool:", "model", "bg:"},
		spans: []string{`model  "" 0-2`, `agent:s3  "Review" 2-50`, `model:s3  "" 2-5`, `model  "" 3-45`, `bg:a1  "" 3-50`, `tool:s3:Grep  "TODO" 5-40`, `model:s3  "" 40-51`},
	}, {
		name:    "a background subagent never listed ends at its result once a list leaves it out",
		streams: [][]tlEv{{{0, 1, lnInit}, {2, 1, lnBgCall}, {3, 1, lnBgCallOK}, {4, 1, lnText}, {5, 1, lnResult}, {9, 1, lnBgNone}, {20, 2, lnWake}}},
		open:    true,
		only:    []string{"agent:"},
		spans:   []string{`agent:s3  "Review" 2-3`},
	}, {
		name: "a background subagent never listed ends at its last event with its episode",
		streams: [][]tlEv{{{0, 1, lnInit}, {2, 1, lnBgCall}, {3, 1, lnBgCallOK}, {5, 1, lnBgGrep}, {8, 1, lnBgGrepOK}, {9, 1, lnText},
			{10, 1, lnResult}, {20, 2, lnWake}}},
		open:  true,
		only:  []string{"agent:", "status"},
		spans: []string{`status working "" 0-10`, `agent:s3  "Review" 2-8`, `status idle "" 10-20`, `status starting "" 20-open`},
	}, {
		name:    "a background subagent whose launch fails ends at its result",
		streams: [][]tlEv{{{0, 1, lnInit}, {2, 1, lnBgCall}, {3, 1, lnBgCallErr}, {4, 1, lnText}, {5, 1, lnResult}, {20, 2, lnWake}}},
		open:    true,
		only:    []string{"agent:"},
		spans:   []string{`agent:s3  "Review" 2-3 !`},
	}, {
		name: "a linked background subagent never listed ends at its task's notification",
		streams: [][]tlEv{{{0, 1, lnInit}, {2, 1, lnBgCall}, {2, 1, lnBgStart1}, {3, 1, lnBgCallOK}, {4, 1, lnText}, {5, 1, lnResult},
			{30, 1, lnBgNotify1}, {40, 2, lnWake}}},
		open:  true,
		only:  []string{"agent:"},
		spans: []string{`agent:s3  "Review" 2-30`},
	}, {
		name: "linked background subagents with one description end by task, not description",
		streams: [][]tlEv{{{0, 1, lnInit}, {1, 1, lnBgCall}, {1, 1, lnBgStart1}, {2, 1, lnBgCall2}, {2, 1, lnBgStart2}, {3, 1, lnBgAgent},
			{10, 1, lnBgAgentA2}, {20, 1, lnBgNone}, {21, 1, lnResult}, {30, 2, lnWake}}},
		open:  true,
		only:  []string{"agent:"},
		spans: []string{`agent:s3  "Review" 1-10`, `agent:s4  "Review" 2-20`},
	}, {
		name: "a linked and an unlinked background subagent with one description end by their own tasks",
		streams: [][]tlEv{{{0, 1, lnInit}, {1, 1, lnBgCall}, {1, 1, lnBgStart1}, {2, 1, lnBgCall2}, {3, 1, lnBgAgents2},
			{10, 1, lnBgAgentA2}, {20, 1, lnBgNone}, {21, 1, lnResult}}},
		only:  []string{"agent:"},
		spans: []string{`agent:s3  "Review" 1-10`, `agent:s4  "Review" 2-20`},
	}, {
		name: "an unlinked and a linked background subagent with one description end by their own tasks",
		streams: [][]tlEv{{{0, 1, lnInit}, {1, 1, lnBgCall}, {1, 1, lnBgStart1}, {2, 1, lnBgCall2}, {3, 1, lnBgAgents2},
			{10, 1, lnBgAgent}, {20, 1, lnBgNone}, {21, 1, lnResult}}},
		only:  []string{"agent:"},
		spans: []string{`agent:s3  "Review" 1-20`, `agent:s4  "Review" 2-10`},
	}, {
		name: "a linked background subagent ends where the list drops it, before its notification",
		streams: [][]tlEv{{{0, 1, lnInit}, {1, 1, lnBgCall}, {1, 1, lnBgStart1}, {2, 1, lnBgAgent}, {3, 1, lnBgCallOK}, {10, 1, lnBgNone},
			{12, 1, lnBgNotify1}, {13, 1, lnResult}}},
		only:  []string{"agent:"},
		spans: []string{`agent:s3  "Review" 1-10`},
	}, {
		name: "a background subagent never listed lives while its background child does",
		streams: [][]tlEv{{{0, 1, lnInit}, {2, 1, lnBgCall}, {3, 1, lnBgCallOK}, {4, 1, lnBgNested}, {15, 1, lnBgNestedGrep},
			{16, 1, lnResult}, {30, 2, lnWake}}},
		open:  true,
		only:  []string{"agent:"},
		spans: []string{`agent:s3  "Review" 2-15`, `agent:s6  "Dig" 4-15`},
	}, {
		name: "a background subagent linked after its task is listed is seen",
		streams: [][]tlEv{{{0, 1, lnInit}, {1, 1, lnBgCall}, {2, 1, lnBgAgent}, {3, 1, lnBgStart1}, {4, 1, lnBgCallOK}, {5, 1, lnResult},
			{9, 1, lnBgNone}, {20, 2, lnWake}}},
		open:  true,
		only:  []string{"agent:"},
		spans: []string{`agent:s3  "Review" 1-9`},
	}, {
		name: "background subagents with one description end as their tasks leave",
		streams: [][]tlEv{{{0, 1, lnInit}, {1, 1, lnBgCall}, {2, 1, lnBgCall2}, {3, 1, lnBgAgents2}, {10, 1, lnBgAgent}, {20, 1, lnBgNone},
			{21, 1, lnResult}}},
		only:  []string{"agent:"},
		spans: []string{`agent:s3  "Review" 1-10`, `agent:s4  "Review" 2-20`},
	}, {
		name: "a background subagent not yet listed doesn't end a listed one with its description",
		streams: [][]tlEv{{{0, 1, lnInit}, {1, 1, lnBgCall}, {2, 1, lnBgAgent}, {3, 1, lnBgCall2}, {4, 1, lnBgAgent}, {5, 1, lnBgAgents2},
			{10, 1, lnBgAgent}, {20, 1, lnBgNone}, {21, 1, lnResult}}},
		only:  []string{"agent:"},
		spans: []string{`agent:s3  "Review" 1-10`, `agent:s4  "Review" 3-20`},
	}, {
		name: "a background subagent's parallel calls hold its model time past the main thread's result",
		streams: [][]tlEv{{{0, 1, lnInit}, {1, 1, lnBgCall}, {2, 1, lnBgCallOK}, {2, 1, lnBgAgent}, {3, 1, lnBgParallel}, {4, 1, lnText},
			{5, 1, lnResult}, {6, 1, lnBgReadOK}, {20, 1, lnBgGrepOK}, {25, 1, lnBgNone}}},
		only:  []string{"model:"},
		spans: []string{`model:s3  "" 1-3`, `model:s3  "" 20-25`},
	}, {
		name:    "a self-parented subagent call doesn't hang the turn boundary",
		streams: [][]tlEv{{{0, 1, lnInit}, {1, 1, lnSelfAgent}, {2, 1, lnResult}}},
		only:    []string{"status"},
		spans:   []string{`status working "" 0-2`, `status idle "" 2-2`},
	}, {
		name:    "subagents calling each other don't hang the turn boundary",
		streams: [][]tlEv{{{0, 1, lnInit}, {1, 1, lnAgent}, {2, 1, lnSubAgent}, {3, 1, lnSubLoop}, {4, 1, lnResult}}},
		only:    []string{"status"},
		spans:   []string{`status working "" 0-4`, `status idle "" 4-4`},
	}, {
		name: "a result lost in a gap doesn't hold back later model time",
		streams: [][]tlEv{{{0, 1, lnInit}, {1, 1, lnBash}, {2, 1, gapRawUntimed}, {4, 1, lnResult}, {10, 1, lnWake}, {11, 1, lnInit},
			{12, 1, lnRead}, {13, 1, lnReadOK}, {20, 1, lnText}, {21, 1, lnResult}}},
		open:  true,
		only:  []string{"model"},
		spans: []string{`model  "" 0-1`, `model  "" 11-12`, `model  "" 13-20`},
		marks: []string{`1 gap "3 events lost"`, `10 wake "squawk, alarm"`},
	}, {
		name:    "an untimed gap row read first takes the next event's time",
		streams: [][]tlEv{{{500, 1, gapRawUntimed}, {3, 1, lnInit}, {5, 1, lnText}, {6, 1, lnResult}}},
		only:    []string{"status"},
		spans:   []string{`status starting "" 3-3`, `status working "" 3-6`, `status idle "" 6-6`},
		marks:   []string{`3 gap "3 events lost"`},
	}, {
		name:    "compacting, commands and gaps",
		streams: [][]tlEv{{{0, 1, lnInit}, {2, 1, lnStatusC}, {5, 1, lnBoundary}, {6, 1, lnResult}, {8, 1, lnClearIgn}, {9, 1, gapRaw}, {10, 1, lnCompact}, {14, 1, lnBoundary}}},
		open:    true,
		only:    []string{"status"},
		spans:   []string{`status working "" 0-2`, `status compacting "" 2-5`, `status working "" 5-6`, `status idle "" 6-10`, `status compacting "" 10-14`, `status idle "" 14-open`},
		marks:   []string{`8 command "Clear — pressed by Bob (ignored: live episode)"`, `9 gap "3 events lost"`, `10 command "Compact — pressed by Ann"`},
	}, {
		name:    "a restart",
		streams: [][]tlEv{{{0, 1, lnInit}, {2, 1, lnBash}}, {{10, 1, lnWake}, {11, 1, lnInit}}},
		open:    true,
		only:    []string{"status", "tool"},
		spans:   []string{`status working "" 0-2`, `tool:Bash  "go test ./..." 2-2`, `status starting "" 10-11`, `status working "" 11-open`},
		marks:   []string{`10 restart "session restarted"`, `10 wake "squawk, alarm"`},
	}}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			var streams []TimelineStream
			for i, fx := range c.streams {
				streams = append(streams, TimelineStream{Events: tlStream(fmt.Sprint(i), fx), First: true, Restart: i > 0,
					Open: c.open && i == len(c.streams)-1})
			}
			v := Timeline(streams, tl0, tl0.Add(time.Hour))
			var spans []string
			for _, s := range v.Spans {
				spans = append(spans, spanStr(s))
			}
			if len(c.only) > 0 {
				spans = onLanes(spans, c.only...)
			}
			if !slices.Equal(spans, c.spans) {
				t.Errorf("spans:\n got %q\nwant %q", spans, c.spans)
			}
			if c.lanes != nil {
				var lanes []string
				for _, l := range v.Lanes {
					lanes = append(lanes, laneStr(l))
				}
				if !slices.Equal(lanes, c.lanes) {
					t.Errorf("lanes:\n got %q\nwant %q", lanes, c.lanes)
				}
			}
			if c.marks != nil {
				var marks []string
				for _, m := range v.Marks {
					marks = append(marks, markStr(m))
				}
				if !slices.Equal(marks, c.marks) {
					t.Errorf("marks:\n got %q\nwant %q", marks, c.marks)
				}
			}
			if v.Truncated {
				t.Error("truncated")
			}
		})
	}
}

func TestTimelineWindow(t *testing.T) {
	fx := []tlEv{{0, 1, lnInit}, {10, 1, lnBash}, {20, 1, lnBashOK}, {30, 1, lnResult}, {40, 1, lnWake}}
	v := Timeline([]TimelineStream{{Events: tlStream("s", fx), First: true, Open: true}}, tl0.Add(15*time.Second), tl0.Add(35*time.Second))
	var spans []string
	for _, s := range v.Spans {
		spans = append(spans, spanStr(s))
	}
	// Spans ending before since and starting after until are left out;
	// those crossing an edge keep their times.
	want := []string{`status working "" 0-30`, `tool:Bash  "go test ./..." 10-20`, `model  "" 20-30`, `status idle "" 30-40`}
	if !slices.Equal(spans, want) {
		t.Errorf("spans:\n got %q\nwant %q", spans, want)
	}
	if len(v.Marks) != 0 {
		t.Errorf("marks outside the window: %v", v.Marks)
	}
}

func TestTimelineLabelCut(t *testing.T) {
	long := strings.Repeat("x", 300)
	fx := []tlEv{{0, 1, lnInit}, {1, 1, `{"type":"assistant","message":{"content":[{"type":"tool_use","id":"t9","name":"mcp__x","input":{"a":"` + long + `"}}]}}`}}
	v := Timeline([]TimelineStream{{Events: tlStream("s", fx), First: true, Open: true}}, tl0, tl0.Add(time.Hour))
	for _, s := range v.Spans {
		if s.Lane == "tool:mcp__x" {
			if n := len([]rune(s.Label)); n > timelineLabelMax+1 { // the cut's "…"
				t.Errorf("label is %d runes", n)
			}
			return
		}
	}
	t.Error("no mcp__x span")
}

func TestTimelineTruncatedSpans(t *testing.T) {
	defer func(n int) { timelineMaxSpans = n }(timelineMaxSpans)
	timelineMaxSpans = 3
	fx := []tlEv{{0, 1, lnInit}, {1, 1, lnBash}, {2, 1, lnBashOK}, {3, 1, lnRead}, {4, 1, lnText}, {5, 1, lnResult}}
	v := Timeline([]TimelineStream{{Events: tlStream("s", fx), First: true, Open: true}}, tl0, tl0.Add(time.Hour))
	if !v.Truncated || len(v.Spans) != 3 {
		t.Fatalf("truncated %v, %d spans", v.Truncated, len(v.Spans))
	}
	if got := spanStr(v.Spans[2]); got != `status idle "" 5-open` {
		t.Errorf("newest span = %s; want the idle one kept", got)
	}
	// Lanes with no kept span go (status stays).
	for _, l := range v.Lanes {
		if l.ID == "tool:Bash" {
			t.Error("lane tool:Bash kept without a span")
		}
	}
}

func appendAll(t *testing.T, st sessionevents.Store, evs []sessionevents.Event) {
	t.Helper()
	for _, ev := range evs {
		if err := st.Append(ev); err != nil {
			t.Fatal(err)
		}
	}
}

// streamID is a valid cove stream id for n.
func streamID(n int) string { return fmt.Sprintf("%032x", n) }

func TestLoadTimeline(t *testing.T) {
	st := sessionevents.NewMemStore()
	old := tlStream(streamID(1), []tlEv{{0, 1, lnInit}, {5, 1, lnResult}})
	cur := tlStream(streamID(2), []tlEv{{100, 1, lnWake}, {101, 1, lnInit}, {102, 1, lnBash}, {200, 1, lnBashOK}, {300, 1, lnResult},
		{4000, 2, lnWake}, {4001, 2, lnInit}})
	appendAll(t, st, old)
	appendAll(t, st, cur)
	// The Jam stream's events draw nothing.
	if _, err := sessionevents.NewIngest(st, sessionevents.NewHub(), nil).Record("a", sessionevents.Stamp{}, tl0.Add(150*time.Second),
		[]byte(`{"type":"cove","subtype":"assistant","duty":"triage"}`)); err != nil {
		t.Fatal(err)
	}

	t.Run("a window inside an episode reads it from its start", func(t *testing.T) {
		v, empty, err := LoadTimeline(st, "a", tl0.Add(150*time.Second), tl0.Add(250*time.Second), true)
		if err != nil || empty {
			t.Fatalf("empty %v, err %v", empty, err)
		}
		var spans []string
		for _, s := range v.Spans {
			spans = append(spans, spanStr(s))
		}
		want := []string{`status working "" 101-300`, `tool:Bash  "go test ./..." 102-200`, `model  "" 200-300`}
		if !slices.Equal(spans, want) {
			t.Errorf("spans:\n got %q\nwant %q", spans, want)
		}
	})
	t.Run("the read before since is bounded; the episode was under way", func(t *testing.T) {
		defer func(e int) { timelineEdge = e }(timelineEdge)
		timelineEdge = 1
		v, _, err := LoadTimeline(st, "a", tl0.Add(150*time.Second), tl0.Add(250*time.Second), true)
		if err != nil {
			t.Fatal(err)
		}
		var spans []string
		for _, s := range v.Spans {
			spans = append(spans, spanStr(s))
		}
		want := []string{`status working "" 102-300`, `tool:Bash  "go test ./..." 102-200`, `model  "" 200-300`}
		if !slices.Equal(spans, want) {
			t.Errorf("spans:\n got %q\nwant %q", spans, want)
		}
	})
	t.Run("events read before since don't count toward the cap", func(t *testing.T) {
		defer func(n int) { timelineMaxEvents = n }(timelineMaxEvents)
		timelineMaxEvents = 2 // the window holds 200 and 300; 100-102 are read before it
		v, _, err := LoadTimeline(st, "a", tl0.Add(150*time.Second), tl0.Add(350*time.Second), true)
		if err != nil || v.Truncated {
			t.Fatalf("truncated %v, err %v", v.Truncated, err)
		}
	})
	t.Run("a gap row with no time of its own", func(t *testing.T) {
		defer func(e int) { timelineEdge = e }(timelineEdge)
		timelineEdge = 1
		gs := sessionevents.NewMemStore()
		appendAll(t, gs, tlStream(streamID(3), []tlEv{{0, 1, lnInit}, {1, 1, lnBash}, {2, 1, gapRawUntimed}, {3, 1, lnBashOK}, {5, 1, lnResult}}))
		v, _, err := LoadTimeline(gs, "a", tl0.Add(-time.Second), tl0.Add(time.Hour), false)
		if err != nil {
			t.Fatal(err)
		}
		var spans []string
		for _, s := range v.Spans {
			spans = append(spans, spanStr(s))
		}
		want := []string{`status working "" 0-5`, `model  "" 0-1`, `tool:Bash  "go test ./..." 1-3`, `model  "" 3-5`, `status idle "" 5-5`}
		if !slices.Equal(spans, want) {
			t.Errorf("spans:\n got %q\nwant %q", spans, want)
		}
		if len(v.Marks) != 1 || markStr(v.Marks[0]) != `1 gap "3 events lost"` {
			t.Errorf("marks = %v", v.Marks)
		}
		// A window starting inside the turn finds its seq past the gap.
		v, _, err = LoadTimeline(gs, "a", tl0.Add(3*time.Second), tl0.Add(time.Hour), false)
		if err != nil || len(v.Spans) == 0 || v.Spans[0].Start.Year() < 2000 {
			t.Fatalf("err %v, spans %v", err, v.Spans)
		}
	})
	t.Run("a running session's idle reaches into a quiet window", func(t *testing.T) {
		v, empty, err := LoadTimeline(st, "a", tl0.Add(1000*time.Second), tl0.Add(2000*time.Second), true)
		if err != nil || empty || len(v.Spans) != 1 || spanStr(v.Spans[0]) != `status idle "" 300-4000` {
			t.Fatalf("empty %v, err %v, spans %v", empty, err, v.Spans)
		}
	})
	t.Run("an ended session before its events is empty", func(t *testing.T) {
		_, empty, err := LoadTimeline(st, "a", tl0.Add(-2*time.Hour), tl0.Add(-time.Hour), false)
		if err != nil || !empty {
			t.Fatalf("empty %v, err %v", empty, err)
		}
	})
	t.Run("the old stream's spans close and the new one is a restart", func(t *testing.T) {
		v, _, err := LoadTimeline(st, "a", tl0, tl0.Add(150*time.Second), false)
		if err != nil {
			t.Fatal(err)
		}
		var spans []string
		for _, s := range v.Spans {
			spans = append(spans, spanStr(s))
		}
		if !slices.Contains(spans, `status idle "" 5-5`) {
			t.Errorf("old stream's idle isn't closed at its last event: %q", spans)
		}
		if len(v.Marks) == 0 || markStr(v.Marks[0]) != `100 restart "session restarted"` {
			t.Errorf("marks = %v", v.Marks)
		}
	})
	t.Run("past the event cap the newest are kept", func(t *testing.T) {
		defer func(n, e int) { timelineMaxEvents, timelineEdge = n, e }(timelineMaxEvents, timelineEdge)
		timelineMaxEvents, timelineEdge = 3, 0
		v, _, err := LoadTimeline(st, "a", tl0, tl0.Add(time.Hour), false)
		if err != nil || !v.Truncated {
			t.Fatalf("truncated %v, err %v", v.Truncated, err)
		}
		for _, m := range v.Marks {
			if m.Kind == MarkRestart {
				t.Error("a restart mark for a stream read from its middle")
			}
		}
	})
}

func TestTimelineMidwaySeed(t *testing.T) {
	cases := []struct {
		name  string
		seed  []tlEv // the episode's events before the read
		read  []tlEv
		spans []string // on the status lane
	}{{
		name:  "idle with a background subagent",
		seed:  []tlEv{{0, 1, lnWake}, {1, 1, lnInit}, {2, 1, lnBgCall}, {3, 1, lnBgCallOK}, {4, 1, lnBgAgent}, {5, 1, lnResult}, {6, 1, lnBgGrep}},
		read:  []tlEv{{10, 1, lnBgGrepOK}, {20, 1, lnBgNone}, {30, 1, lnWake}},
		spans: []string{`status idle-subagent "" 10-20`, `status idle "" 20-30`, `status starting "" 30-open`},
	}, {
		name:  "idle",
		seed:  []tlEv{{0, 1, lnInit}, {5, 1, lnResult}},
		read:  []tlEv{{10, 1, lnBg1}, {20, 1, lnBgNone}},
		spans: []string{`status idle "" 10-open`},
	}, {
		name:  "working",
		seed:  []tlEv{{0, 1, lnWake}, {1, 1, lnInit}, {2, 1, lnBgAgent}, {3, 1, lnResult}, {4, 1, lnPrompt}},
		read:  []tlEv{{10, 1, lnBash}, {20, 1, lnBashOK}, {30, 1, lnResult}},
		spans: []string{`status working "" 10-30`, `status idle-subagent "" 30-open`},
	}, {
		name:  "starting",
		seed:  []tlEv{{0, 1, lnWake}},
		read:  []tlEv{{10, 1, lnBg1}, {20, 1, lnInit}},
		spans: []string{`status starting "" 10-20`, `status working "" 20-open`},
	}, {
		name:  "compacting while idle",
		seed:  []tlEv{{0, 1, lnInit}, {1, 1, lnResult}, {2, 1, lnCompact}},
		read:  []tlEv{{10, 1, lnStatusC}, {20, 1, lnBoundary}},
		spans: []string{`status compacting "" 10-20`, `status idle "" 20-open`},
	}, {
		name:  "no status event in the seed: working",
		seed:  []tlEv{{0, 1, lnBash}},
		read:  []tlEv{{10, 1, lnBashOK}, {20, 1, lnResult}},
		spans: []string{`status working "" 10-20`, `status idle "" 20-open`},
	}, {
		name:  "no seed: working",
		read:  []tlEv{{10, 1, lnBashOK}, {20, 1, lnResult}},
		spans: []string{`status working "" 10-20`, `status idle "" 20-open`},
	}}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			all := tlStream("s", append(slices.Clone(c.seed), c.read...))
			s := TimelineStream{Seed: all[:len(c.seed)], Events: all[len(c.seed):], Midway: true, Open: true}
			v := Timeline([]TimelineStream{s}, tl0, tl0.Add(time.Hour))
			var spans []string
			for _, sp := range v.Spans {
				spans = append(spans, spanStr(sp))
			}
			if spans = onLanes(spans, "status"); !slices.Equal(spans, c.spans) {
				t.Errorf("spans:\n got %q\nwant %q", spans, c.spans)
			}
		})
	}
}

func TestLoadTimelineMidwaySeed(t *testing.T) {
	defer func(e, s int) { timelineEdge, timelineSeed = e, s }(timelineEdge, timelineSeed)
	timelineEdge = 1
	st := sessionevents.NewMemStore()
	appendAll(t, st, tlStream(streamID(1), []tlEv{{0, 1, lnWake}, {1, 1, lnInit}, {2, 1, lnBgCall}, {3, 1, lnBgCallOK}, {4, 1, lnBgAgent},
		{5, 1, lnResult}, {6, 1, lnBgGrep}, {7, 1, lnBgGrepOK}, {100, 1, lnBgGrep}, {200, 1, lnBgGrepOK}, {300, 1, lnBgNone}}))
	for _, c := range []struct {
		seed int
		want []string
	}{
		// The read starts at 7 (one event before since); its seed reaches
		// the result at 5, with the background subagent running.
		{10, []string{`status idle-subagent "" 7-300`, `status idle "" 300-open`}},
		// A seed short of the result finds no status: working, as before,
		// until the next result.
		{1, []string{`status working "" 7-open`}},
	} {
		timelineSeed = c.seed
		v, _, err := LoadTimeline(st, "a", tl0.Add(50*time.Second), tl0.Add(time.Hour), true)
		if err != nil {
			t.Fatal(err)
		}
		var spans []string
		for _, sp := range v.Spans {
			spans = append(spans, spanStr(sp))
		}
		if spans = onLanes(spans, "status"); !slices.Equal(spans, c.want) {
			t.Errorf("seed %d: spans:\n got %q\nwant %q", c.seed, spans, c.want)
		}
	}
}

package sessionview

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/aethons-tools/cove/internal/jam/sessionevents"
)

// The session view's Timeline (the architecture book's session-view.md#timeline):
// how a session spent its time, as lanes of spans derived from its events.

// Lane kinds.
const (
	LaneStatus     = "status"
	LaneModel      = "model"
	LaneTool       = "tool"
	LaneBackground = "background"
	LaneSubagent   = "subagent"
)

// Status span states.
const (
	StateStarting     = "starting"
	StateWorking      = "working"
	StateCompacting   = "compacting"
	StateIdle         = "idle"
	StateIdleSubagent = "idle-subagent"
)

// Mark kinds.
const (
	MarkWake    = "wake"
	MarkCommand = "command"
	MarkRestart = "restart"
	MarkGap     = "gap"
)

// TimelineMaxWindow is the longest window a timeline covers.
const TimelineMaxWindow = 24 * time.Hour

// timelineMaxSpans and timelineMaxEvents bound a timeline: past either, it
// keeps the newest and says it is truncated (vars: tests shrink them).
var (
	timelineMaxSpans  = 20_000
	timelineMaxEvents = 200_000
)

// timelineLabelMax caps a span's label (runes).
const timelineLabelMax = 200

// TimelineView is a session's timeline for the window [Since, Until].
type TimelineView struct {
	Since     time.Time      `json:"since"`
	Until     time.Time      `json:"until"`
	Lanes     []TimelineLane `json:"lanes"`
	Spans     []TimelineSpan `json:"spans"`
	Marks     []TimelineMark `json:"marks"`
	Truncated bool           `json:"truncated"`
}

// TimelineLane is one row of the timeline.
type TimelineLane struct {
	ID     string `json:"id"`
	Kind   string `json:"kind"`
	Label  string `json:"label"`
	Parent string `json:"parent"` // the subagent lane it belongs to; "" on the main thread
}

// TimelineSpan is one stretch of time on a lane; End is nil while it is open.
type TimelineSpan struct {
	Lane   string     `json:"lane"`
	Start  time.Time  `json:"start"`
	End    *time.Time `json:"end"`
	State  string     `json:"state,omitempty"` // status lane only
	Label  string     `json:"label,omitempty"`
	Error  bool       `json:"error,omitempty"`
	Stream string     `json:"stream"` // the event that opened it
	Seq    uint64     `json:"seq"`
}

// TimelineMark is one instant on the timeline.
type TimelineMark struct {
	At    time.Time `json:"at"`
	Kind  string    `json:"kind"`
	Label string    `json:"label"`
}

// TimelineStream is one of a session's streams for Timeline: its events in
// seq order.
type TimelineStream struct {
	Events []sessionevents.Event
	// First: Events starts at the stream's first event.
	First bool
	// Restart: the stream isn't the session's first (its first event is a
	// restart mark).
	Restart bool
	// Open: the session's newest stream while the session runs; what is
	// open at its last event stays open. Any other stream's open spans end
	// at its last event.
	Open bool
}

// Timeline derives a session's timeline for [since, until] from its streams,
// oldest first. Spans that end before since or start after until are left
// out; past timelineMaxSpans only the newest are kept.
func Timeline(streams []TimelineStream, since, until time.Time) TimelineView {
	b := &timelineBuilder{lanes: map[string]*laneInfo{}}
	b.lane(LaneStatus, LaneStatus, "Status", "")
	b.lane(LaneModel, LaneModel, "Model", "")
	for _, s := range streams {
		b.stream(s)
	}
	v := TimelineView{Since: since, Until: until, Lanes: []TimelineLane{}, Spans: []TimelineSpan{}, Marks: []TimelineMark{}}
	for _, sp := range b.spans {
		if (sp.End != nil && sp.End.Before(since)) || sp.Start.After(until) {
			continue
		}
		v.Spans = append(v.Spans, sp)
	}
	slices.SortStableFunc(v.Spans, func(a, b TimelineSpan) int { return a.Start.Compare(b.Start) })
	if len(v.Spans) > timelineMaxSpans {
		v.Spans, v.Truncated = v.Spans[len(v.Spans)-timelineMaxSpans:], true
	}
	for _, m := range b.marks {
		if !m.At.Before(since) && !m.At.After(until) {
			v.Marks = append(v.Marks, m)
		}
	}
	slices.SortStableFunc(v.Marks, func(a, b TimelineMark) int { return a.At.Compare(b.At) })
	used := map[string]bool{LaneStatus: true}
	for _, sp := range v.Spans {
		used[sp.Lane] = true
	}
	v.Lanes = b.ordered(used)
	return v
}

type laneInfo struct {
	TimelineLane
	first int // creation order
}

type timelineBuilder struct {
	lanes map[string]*laneInfo
	spans []TimelineSpan
	marks []TimelineMark
}

// lane is lane id, made with kind, label and parent when new.
func (b *timelineBuilder) lane(id, kind, label, parent string) string {
	if _, ok := b.lanes[id]; !ok {
		b.lanes[id] = &laneInfo{TimelineLane{ID: id, Kind: kind, Label: label, Parent: parent}, len(b.lanes)}
	}
	return id
}

// ordered is the used lanes in drawing order: status, model, the main
// thread's tools, background tasks, then each subagent followed by its model
// and tools; each group by first appearance.
func (b *timelineBuilder) ordered(used map[string]bool) []TimelineLane {
	var all []*laneInfo
	for _, l := range b.lanes {
		all = append(all, l)
	}
	slices.SortFunc(all, func(x, y *laneInfo) int { return x.first - y.first })
	out := []TimelineLane{}
	add := func(keep func(*laneInfo) bool) {
		for _, l := range all {
			if used[l.ID] && keep(l) {
				out = append(out, l.TimelineLane)
			}
		}
	}
	add(func(l *laneInfo) bool { return l.ID == LaneStatus })
	add(func(l *laneInfo) bool { return l.ID == LaneModel })
	add(func(l *laneInfo) bool { return l.Kind == LaneTool && l.Parent == "" })
	add(func(l *laneInfo) bool { return l.Kind == LaneBackground })
	for _, sub := range all {
		if sub.Kind != LaneSubagent {
			continue
		}
		add(func(l *laneInfo) bool { return l.ID == sub.ID })
		add(func(l *laneInfo) bool { return l.Kind == LaneModel && l.Parent == sub.ID })
		add(func(l *laneInfo) bool { return l.Kind == LaneTool && l.Parent == sub.ID })
	}
	return out
}

// open starts a span on lane at ev, returning its index.
func (b *timelineBuilder) open(lane string, ev sessionevents.Event, state, label string) int {
	b.spans = append(b.spans, TimelineSpan{Lane: lane, Start: ev.ObservedAt, State: state, Label: label, Stream: ev.StreamID, Seq: ev.Seq})
	return len(b.spans) - 1
}

// close ends span i at at (never before its start).
func (b *timelineBuilder) close(i int, at time.Time) {
	if at.Before(b.spans[i].Start) {
		at = b.spans[i].Start
	}
	b.spans[i].End = &at
}

// subagentLane is the lane of the subagent call id ("" = the main thread).
func (b *timelineBuilder) subagentLane(id string) string {
	if id == "" {
		return ""
	}
	return b.lane("agent:"+id, LaneSubagent, "subagent", "")
}

// modelLane and toolLane are thread's model and tool lanes.
func (b *timelineBuilder) modelLane(thread string) string {
	if thread == "" {
		return LaneModel
	}
	return b.lane("model:"+thread, LaneModel, "Model", b.subagentLane(thread))
}

func (b *timelineBuilder) toolLane(thread, tool string) string {
	if thread == "" {
		return b.lane("tool:"+tool, LaneTool, tool, "")
	}
	return b.lane("tool:"+thread+":"+tool, LaneTool, tool, b.subagentLane(thread))
}

// tlLine is what Timeline reads of a raw line.
type tlLine struct {
	Type            string  `json:"type"`
	Subtype         string  `json:"subtype"`
	Status          *string `json:"status"`
	ParentToolUseID *string `json:"parent_tool_use_id"`
	Message         *struct {
		Content json.RawMessage `json:"content"` // a plain string for a user prompt
	} `json:"message"`
	Tasks []struct {
		TaskID      string `json:"task_id"`
		Description string `json:"description"`
	} `json:"tasks"`
	Reasons []string `json:"reasons"`
	Command string   `json:"command"`
	Ignored string   `json:"ignored"`
}

// streamState is a stream's open spans while Timeline walks it.
type streamState struct {
	b          *timelineBuilder
	status     int // open status span; -1 = none
	state      string
	preCompact string // the state a compaction returns to
	agents     sessionevents.SubagentCount
	model      map[string]int // thread → open model span
	tools      map[string]int // tool_use id → open tool or subagent span
	bg         map[string]int // task id → open background span
	episode    uint32
	last       sessionevents.Event // the latest event
	started    bool                // an event has been seen
}

func (b *timelineBuilder) stream(s TimelineStream) {
	st := &streamState{b: b, status: -1, model: map[string]int{}, tools: map[string]int{}, bg: map[string]int{}}
	for i, ev := range s.Events {
		if i == 0 && s.First {
			if s.Restart {
				b.marks = append(b.marks, TimelineMark{At: ev.ObservedAt, Kind: MarkRestart, Label: "session restarted"})
			}
			if ev.Index.Type != "cove" && (ev.Index.Type != "system" || ev.Index.Subtype != "init") {
				st.setStatus(StateStarting, ev)
			}
		}
		st.event(ev)
	}
	if !s.Open && st.started {
		st.endEpisode(st.last.ObservedAt)
		if st.status >= 0 {
			b.close(st.status, st.last.ObservedAt)
		}
	}
}

// setStatus moves the status lane to state at ev.
func (st *streamState) setStatus(state string, ev sessionevents.Event) {
	if st.status >= 0 && st.state == state {
		return
	}
	if st.status >= 0 {
		st.b.close(st.status, ev.ObservedAt)
	}
	st.state, st.status = state, st.b.open(LaneStatus, ev, state, "")
}

// idleState is the idle state for the current subagent count.
func (st *streamState) idleState() string {
	if st.agents.N() > 0 {
		return StateIdleSubagent
	}
	return StateIdle
}

// refreshIdle splits an idle span where the subagent count crosses zero.
func (st *streamState) refreshIdle(ev sessionevents.Event) {
	if st.state == StateIdle || st.state == StateIdleSubagent {
		st.setStatus(st.idleState(), ev)
	}
}

func (st *streamState) compacting(ev sessionevents.Event) {
	if st.state != StateCompacting {
		st.preCompact = st.state
		st.setStatus(StateCompacting, ev)
	}
}

// openModel starts thread's model span at ev unless one is open.
func (st *streamState) openModel(thread string, ev sessionevents.Event) {
	if _, ok := st.model[thread]; !ok {
		st.model[thread] = st.b.open(st.b.modelLane(thread), ev, "", "")
	}
}

// endEpisode ends the episode's calls, model time and background tasks at at.
func (st *streamState) endEpisode(at time.Time) {
	for _, m := range []map[string]int{st.model, st.tools, st.bg} {
		for k, i := range m {
			st.b.close(i, at)
			delete(m, k)
		}
	}
	st.agents = sessionevents.SubagentCount{}
}

func (st *streamState) event(ev sessionevents.Event) {
	b := st.b
	if st.started && ev.Turn != st.episode {
		st.endEpisode(st.last.ObservedAt)
		st.refreshIdle(st.last)
	}
	st.started, st.episode, st.last = true, ev.Turn, ev
	if ev.Kind == sessionevents.KindGap {
		b.marks = append(b.marks, TimelineMark{At: ev.ObservedAt, Kind: MarkGap, Label: fmt.Sprintf("%d events lost", ev.GapTo-ev.GapFrom+1)})
		return
	}
	var l tlLine
	if json.Unmarshal(ev.Raw, &l) != nil {
		return
	}
	st.agents.Observe(ev)
	var thread string
	if l.ParentToolUseID != nil {
		thread = *l.ParentToolUseID
	}
	switch {
	case l.Type == "cove" && l.Subtype == "wake":
		b.marks = append(b.marks, TimelineMark{At: ev.ObservedAt, Kind: MarkWake, Label: strings.Join(l.Reasons, ", ")})
		st.setStatus(StateStarting, ev)
	case l.Type == "cove" && l.Subtype == "command" && l.Command != "":
		b.marks = append(b.marks, TimelineMark{At: ev.ObservedAt, Kind: MarkCommand, Label: View(ev).Narrative})
		if l.Command == "compact" && l.Ignored == "" {
			st.compacting(ev)
		}
	case l.Type == "system" && l.Subtype == "init":
		if st.state != StateWorking && st.state != StateCompacting {
			st.setStatus(StateWorking, ev)
		}
		st.openModel("", ev)
	case l.Type == "system" && l.Subtype == "status" && l.Status != nil && *l.Status == "compacting":
		st.compacting(ev)
	case l.Type == "system" && l.Subtype == "compact_boundary":
		if st.state == StateCompacting {
			back := st.preCompact
			if back == "" || back == StateIdleSubagent {
				back = StateIdle
			}
			st.setStatus(back, ev)
		}
	case l.Type == "system" && l.Subtype == "background_tasks_changed":
		now := map[string]bool{}
		for _, t := range l.Tasks {
			if t.TaskID == "" {
				continue
			}
			now[t.TaskID] = true
			if _, ok := st.bg[t.TaskID]; !ok {
				st.bg[t.TaskID] = b.open(b.lane("bg:"+t.TaskID, LaneBackground, t.Description, ""), ev, "", "")
			}
		}
		for id, i := range st.bg {
			if !now[id] {
				b.close(i, ev.ObservedAt)
				delete(st.bg, id)
			}
		}
	case l.Type == "user" && l.Message != nil:
		var blocks []viewBlock
		_ = json.Unmarshal(l.Message.Content, &blocks)
		results := false
		for _, bl := range blocks {
			if bl.Type != "tool_result" {
				continue
			}
			results = true
			if i, ok := st.tools[bl.ToolUseID]; ok {
				b.close(i, ev.ObservedAt)
				b.spans[i].Error = bl.IsError
				delete(st.tools, bl.ToolUseID)
			}
		}
		if !results && strings.TrimSpace(promptText(l.Message.Content, blocks)) == "" {
			break
		}
		if !results && thread == "" && st.state != StateWorking && st.state != StateCompacting {
			st.setStatus(StateWorking, ev)
		}
		st.openModel(thread, ev)
	case l.Type == "assistant" && l.Message != nil:
		if i, ok := st.model[thread]; ok {
			b.close(i, ev.ObservedAt)
			delete(st.model, thread)
		}
		var blocks []viewBlock
		_ = json.Unmarshal(l.Message.Content, &blocks)
		for _, bl := range blocks {
			if bl.Type != "tool_use" || bl.ID == "" {
				continue
			}
			label := Clip(keyInput(bl.Name, bl.Input), timelineLabelMax)
			if bl.Name == "Agent" || bl.Name == "Task" {
				lane := b.subagentLane(bl.ID)
				li := b.lanes[lane]
				li.Parent = b.subagentLane(thread)
				if d := keyInput(bl.Name, bl.Input); d != "" {
					li.Label = Clip(d, timelineLabelMax)
				}
				st.tools[bl.ID] = b.open(lane, ev, "", label)
				st.openModel(bl.ID, ev)
				continue
			}
			st.tools[bl.ID] = b.open(b.toolLane(thread, bl.Name), ev, "", label)
		}
	case l.Type == "result":
		for k, i := range st.model {
			b.close(i, ev.ObservedAt)
			delete(st.model, k)
		}
		st.setStatus(st.idleState(), ev)
	}
	st.refreshIdle(ev)
}

// LoadTimeline reads actorID's events for [since, until] from store and
// derives its timeline (Timeline). running says the session is live, so its
// newest stream's open spans stay open; empty reports the window holds
// nothing to draw.
//
// Each stream is read from the start of the episode under way at since, so
// calls and tasks begun before the window are known, to the start of the
// first episode after until, so those still under way at until end where they
// did; a running session's
// newest stream is read even when its last event precedes since, so its
// current state reaches into the window.
func LoadTimeline(store sessionevents.Store, actorID string, since, until time.Time, running bool) (v TimelineView, empty bool, err error) {
	infos, err := store.Streams(actorID)
	if err != nil {
		return v, false, err
	}
	infos = sessionevents.CoveStreams(actorID, infos) // newest first
	var streams []TimelineStream
	total, truncated := 0, false
	for i := len(infos) - 1; i >= 0; i-- {
		info, newest := infos[i], i == 0
		if info.FirstAt.After(until) || (info.LastAt.Before(since) && !(newest && running)) {
			continue
		}
		s, err := loadStream(store, actorID, info.StreamID, since, until)
		if err != nil {
			return v, false, err
		}
		s.Restart, s.Open = i < len(infos)-1, newest && running
		total += len(s.Events)
		streams = append(streams, s)
	}
	// Past timelineMaxEvents, keep the newest.
	for total > timelineMaxEvents && len(streams) > 0 {
		truncated = true
		drop := min(total-timelineMaxEvents, len(streams[0].Events))
		streams[0].Events, streams[0].First = streams[0].Events[drop:], false
		total -= drop
		if len(streams[0].Events) == 0 {
			streams = streams[1:]
		}
	}
	v = Timeline(streams, since, until)
	v.Truncated = v.Truncated || truncated
	return v, len(v.Spans) == 0 && len(v.Marks) == 0, nil
}

// timelinePage is how many events LoadTimeline reads at a time.
const timelinePage = 1000

// loadStream reads one stream's events from the start of the episode under
// way at since to the first event of the first episode after until, so what
// crosses either edge keeps its times.
func loadStream(store sessionevents.Store, actorID, stream string, since, until time.Time) (TimelineStream, error) {
	turns, err := store.Turns(actorID, stream)
	if err != nil {
		return TimelineStream{}, err
	}
	var after, before uint64
	for _, t := range turns {
		if !t.Start.After(since) && t.FirstSeq > 0 {
			after = t.FirstSeq - 1
		}
		if t.Start.After(until) && before == 0 {
			before = t.FirstSeq + 1 // its first event ends what was under way
		}
	}
	s := TimelineStream{First: after == 0}
	for {
		evs, err := store.List(sessionevents.Filter{ActorID: actorID, StreamID: stream, AfterSeq: after, BeforeSeq: before, Limit: timelinePage})
		if err != nil {
			return s, err
		}
		s.Events = append(s.Events, evs...)
		if len(evs) < timelinePage {
			return s, nil
		}
		after = evs[len(evs)-1].Seq
	}
}

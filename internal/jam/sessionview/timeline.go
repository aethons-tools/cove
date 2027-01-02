package sessionview

import (
	"encoding/json"
	"fmt"
	"maps"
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
	// Midway: Events starts midway through an episode, so the session was
	// under way before its first event: in the state Seed ends in, or
	// working when Seed settles none.
	Midway bool
	// Seed: with Midway, the episode's events just before Events, in seq
	// order, read only for the status and subagent count they end in.
	Seed []sessionevents.Event
	// Open: the session's newest stream while the session runs, read to its
	// end; what is open at its last event stays open. Any other stream's
	// open spans end at its last event.
	Open bool
}

// Timeline derives a session's timeline for [since, until] from its streams,
// oldest first. Spans that end before since or start after until are left
// out; past timelineMaxSpans only the newest are kept.
func Timeline(streams []TimelineStream, since, until time.Time) TimelineView {
	b := newTimelineBuilder()
	for _, s := range streams {
		b.stream(s)
	}
	return b.view(since, until)
}

func newTimelineBuilder() *timelineBuilder {
	b := &timelineBuilder{lanes: map[string]*laneInfo{}}
	b.lane(LaneStatus, LaneStatus, "Status", "")
	b.lane(LaneModel, LaneModel, "Model", "")
	return b
}

// view is what b derived, for [since, until] (see Timeline).
func (b *timelineBuilder) view(since, until time.Time) TimelineView {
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
	Tasks   []tlTask `json:"tasks"`
	TaskID  string   `json:"task_id"`     // task_started, task_notification
	ToolUse string   `json:"tool_use_id"` // the call that started task_id
	Reasons []string `json:"reasons"`
	Command string   `json:"command"`
	Ignored string   `json:"ignored"`
}

// bgAgent is a background Agent call (run_in_background): claude answers it
// at once, so its span ends when its task's task_notification arrives, or a
// background task list no longer holds its task (seen: one has), or at its
// episode's end. Its task is the one task_started links to the call; without
// that link, one listed with its description stands in for it.
//
// A call never seen listed ends at its last sign of life (last: its result
// or its thread's latest event) once a list after its result doesn't hold its
// task, or at its episode's end; an error result ends it there.
type bgAgent struct {
	span     int
	desc     string
	task     string // its task id; "" = unlinked
	seen     bool
	answered bool // its tool result has arrived
	last     time.Time
}

// tlTask is one task of a background task list.
type tlTask struct {
	TaskID      string `json:"task_id"`
	TaskType    string `json:"task_type"`
	Description string `json:"description"`
}

// streamState is a stream's open spans while Timeline walks it.
type streamState struct {
	b          *timelineBuilder
	s          TimelineStream
	status     int // open status span; -1 = none
	state      string
	preCompact string // the state a compaction returns to
	seed       string // with Midway, the state Seed ended in ("" = none)
	agents     sessionevents.SubagentCount
	model      map[string]int      // thread → open model span
	tools      map[string]int      // tool_use id → open tool or foreground subagent span
	thread     map[string]string   // tool_use id in tools → the thread that called it
	pending    map[string]int      // thread → its calls in tools
	bgAgents   map[string]*bgAgent // tool_use id → a background subagent's open span
	linked     map[string]bool     // task ids task_started linked to a background Agent call, while it is open or listed
	listed     map[string]bool     // task ids in the latest background task list
	bg         map[string]int      // task id → open background span
	episode    uint32
	last       sessionevents.Event   // the latest event
	started    bool                  // an event has been seen
	untimed    []sessionevents.Event // gap rows without a time read first, awaiting the next event's
}

func (b *timelineBuilder) stream(s TimelineStream) {
	st := b.begin(s)
	for _, ev := range s.Events {
		st.event(ev)
	}
	st.finish()
}

// begin starts walking stream s (its Events are fed to event, then finish).
func (b *timelineBuilder) begin(s TimelineStream) *streamState {
	st := &streamState{b: b, s: s, status: -1, model: map[string]int{}, tools: map[string]int{}, thread: map[string]string{},
		pending: map[string]int{}, bgAgents: map[string]*bgAgent{}, linked: map[string]bool{}, listed: map[string]bool{}, bg: map[string]int{}}
	if s.Midway && len(s.Seed) > 0 {
		// Walk Seed apart, keeping only where its status and subagent
		// count end: its spans lie before the read.
		seed := newTimelineBuilder().begin(TimelineStream{Midway: true})
		for _, ev := range s.Seed {
			seed.event(ev)
		}
		st.seed, st.preCompact, st.agents = seed.state, seed.preCompact, seed.agents
	}
	return st
}

// finish ends the walk: a stream that isn't open closes what is open at its
// last event.
func (st *streamState) finish() {
	gaps := st.untimed // no timed event followed them
	st.untimed = nil
	for _, g := range gaps {
		g.ObservedAt = g.ReceivedAt
		st.event(g)
	}
	if !st.s.Open && st.started {
		st.endEpisode(st.last.ObservedAt)
		if st.status >= 0 {
			st.b.close(st.status, st.last.ObservedAt)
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

// listAgents matches a background task list to the background Agent calls.
// A linked call is seen while the list holds its task and ends when a list
// no longer does. Unlinked calls match the list's unlinked agent tasks by
// description: with n listed for a description, seen calls past n end, the
// oldest first, then unseen calls become seen, the oldest first, while fewer
// than n are. An answered call not seen ends when the list holds no task of
// its own (linked) or none with its description (unlinked).
func (st *streamState) listAgents(tasks []tlTask, ev sessionevents.Event) {
	clear(st.listed)
	listed := map[string]int{} // unlinked agent tasks by description
	for _, t := range tasks {
		st.listed[t.TaskID] = true
	}
	// A link is kept while its call is open or its task listed.
	open := map[string]bool{}
	for _, a := range st.bgAgents {
		open[a.task] = true
	}
	maps.DeleteFunc(st.linked, func(id string, _ bool) bool { return !open[id] && !st.listed[id] })
	for _, t := range tasks {
		if strings.HasSuffix(t.TaskType, "_agent") && !st.linked[t.TaskID] {
			listed[strings.TrimSpace(t.Description)]++
		}
	}
	ids := slices.SortedFunc(maps.Keys(st.bgAgents), func(x, y string) int { return st.bgAgents[x].span - st.bgAgents[y].span })
	held := map[string]int{} // seen unlinked calls by description
	for _, id := range ids {
		if a := st.bgAgents[id]; a.seen && a.task == "" {
			held[a.desc]++
		}
	}
	for _, id := range ids {
		a := st.bgAgents[id]
		switch {
		case a.task != "" && st.listed[a.task]:
			a.seen = true
		case a.task != "" && a.seen:
			st.endAgent(id, ev.ObservedAt)
		case a.task != "":
			if a.answered {
				st.endAgent(id, a.last)
			}
		case a.seen && held[a.desc] > listed[a.desc]:
			st.endAgent(id, ev.ObservedAt)
			held[a.desc]--
		}
	}
	for _, id := range ids {
		a, ok := st.bgAgents[id]
		switch {
		case !ok || a.seen || a.task != "":
		case held[a.desc] < listed[a.desc]:
			a.seen = true
			held[a.desc]++
		case a.answered && listed[a.desc] == 0:
			st.endAgent(id, a.last)
		}
	}
}

// endAgent ends background Agent call id's span at at.
func (st *streamState) endAgent(id string, at time.Time) {
	st.b.close(st.bgAgents[id].span, at)
	delete(st.bgAgents, id)
}

// taskStarted links task to the background Agent call toolUse, seen if the
// latest list already holds it.
func (st *streamState) taskStarted(task, toolUse string) {
	a, ok := st.bgAgents[toolUse]
	if task == "" || !ok {
		return
	}
	st.linked[task] = true
	a.task = task
	a.seen = a.seen || st.listed[task]
}

// taskDone ends the background Agent call toolUse, or the one linked to task.
func (st *streamState) taskDone(task, toolUse string, ev sessionevents.Event) {
	if _, ok := st.bgAgents[toolUse]; ok {
		st.endAgent(toolUse, ev.ObservedAt)
		return
	}
	for id, a := range st.bgAgents {
		if task != "" && a.task == task {
			st.endAgent(id, ev.ObservedAt)
			return
		}
	}
}

// turnBoundary stops awaiting the calls made so far by the main thread and
// foreground subagents (a result lost in a gap would otherwise hold model
// time back); their spans stay open until a result or the episode's end. A
// background subagent runs on past the turn, so its calls are still awaited.
func (st *streamState) turnBoundary() {
	for th := range st.pending {
		if !st.inBackground(th) {
			delete(st.pending, th)
		}
	}
	for id, th := range st.thread {
		if !st.inBackground(th) {
			delete(st.thread, id)
		}
	}
}

// inBackground reports whether thread is a background subagent or runs
// under one.
func (st *streamState) inBackground(thread string) bool { return len(st.bgOwners(thread)) > 0 }

// bgOwners is the open background subagents thread is or runs under,
// innermost first. Lane parents come from the stream, so they may form a
// loop.
func (st *streamState) bgOwners(thread string) []*bgAgent {
	var out []*bgAgent
	seen := map[string]bool{}
	for thread != "" && !seen[thread] {
		seen[thread] = true
		if a, ok := st.bgAgents[thread]; ok {
			out = append(out, a)
		}
		li, ok := st.b.lanes["agent:"+thread]
		if !ok {
			break
		}
		thread = strings.TrimPrefix(li.Parent, "agent:")
	}
	return out
}

// call records tool_use id's open span i, called by thread.
func (st *streamState) call(id, thread string, i int) {
	st.tools[id], st.thread[id] = i, thread
	st.pending[thread]++
}

// agentInput is what Timeline reads of an Agent call's input.
func agentInput(raw json.RawMessage) (in struct {
	Description     string `json:"description"`
	RunInBackground bool   `json:"run_in_background"`
}) {
	_ = json.Unmarshal(raw, &in)
	return in
}

// endEpisode ends the episode's calls, model time and background tasks at
// at, and its background Agent calls never seen listed at their last sign of
// life.
func (st *streamState) endEpisode(at time.Time) {
	for _, m := range []map[string]int{st.model, st.tools, st.bg} {
		for k, i := range m {
			st.b.close(i, at)
			delete(m, k)
		}
	}
	for k, a := range st.bgAgents {
		end := at
		if !a.seen {
			end = a.last
		}
		st.endAgent(k, end)
	}
	clear(st.thread)
	clear(st.pending)
	st.agents = sessionevents.SubagentCount{}
}

// first sets the status from the stream's first event read: a stream's own
// first event marks a restart (past the session's first stream) and starts
// it; one read midway through an episode finds it as its seed left it, or
// working.
func (st *streamState) first(ev sessionevents.Event) {
	switch {
	case st.s.First:
		if st.s.Restart {
			st.b.marks = append(st.b.marks, TimelineMark{At: ev.ObservedAt, Kind: MarkRestart, Label: "session restarted"})
		}
		if ev.Index.Type != "cove" && (ev.Index.Type != "system" || ev.Index.Subtype != "init") {
			st.setStatus(StateStarting, ev)
		}
	case st.s.Midway && ev.Index.Type != "result":
		state := st.seed
		if state == StateIdle || state == StateIdleSubagent {
			state = st.idleState()
		} else if state == "" {
			state = StateWorking
		}
		st.setStatus(state, ev)
	}
}

func (st *streamState) event(ev sessionevents.Event) {
	b := st.b
	if ev.ObservedAt.IsZero() { // a gap row stored without a time
		if !st.started {
			// Read first, it takes the next event's time: its ReceivedAt
			// can be a reconnect replay's, well after the studio's times.
			st.untimed = append(st.untimed, ev)
			return
		}
		ev.ObservedAt = st.last.ObservedAt
	}
	if len(st.untimed) > 0 {
		gaps := st.untimed
		st.untimed = nil
		for _, g := range gaps {
			g.ObservedAt = ev.ObservedAt
			st.event(g)
		}
	}
	if !st.started {
		st.first(ev)
	}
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
	for _, a := range st.bgOwners(thread) {
		a.last = ev.ObservedAt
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
		st.turnBoundary()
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
		st.listAgents(l.Tasks, ev)
	case l.Type == "system" && l.Subtype == "task_started":
		st.taskStarted(l.TaskID, l.ToolUse)
	case l.Type == "system" && l.Subtype == "task_notification":
		st.taskDone(l.TaskID, l.ToolUse, ev)
	case l.Type == "user" && l.Message != nil:
		var blocks []viewBlock
		_ = json.Unmarshal(l.Message.Content, &blocks)
		results := false
		for _, bl := range blocks {
			if bl.Type != "tool_result" {
				continue
			}
			results = true
			if a, ok := st.bgAgents[bl.ToolUseID]; ok {
				a.answered, a.last = true, ev.ObservedAt
				if bl.IsError { // it never started
					b.spans[a.span].Error = true
					st.endAgent(bl.ToolUseID, ev.ObservedAt)
				}
			}
			if i, ok := st.tools[bl.ToolUseID]; ok {
				b.close(i, ev.ObservedAt)
				b.spans[i].Error = bl.IsError
				if th, ok := st.thread[bl.ToolUseID]; ok {
					st.pending[th]--
					delete(st.thread, bl.ToolUseID)
				}
				delete(st.tools, bl.ToolUseID)
			}
		}
		if !results && strings.TrimSpace(promptText(l.Message.Content, blocks)) == "" {
			break
		}
		if !results && thread == "" && st.state != StateWorking && st.state != StateCompacting {
			st.setStatus(StateWorking, ev)
		}
		// The model gets its input with a prompt, or once the last of the
		// thread's calls answers.
		if !results || st.pending[thread] <= 0 {
			st.openModel(thread, ev)
		}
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
				i := b.open(lane, ev, "", label)
				st.openModel(bl.ID, ev)
				if in := agentInput(bl.Input); in.RunInBackground {
					st.bgAgents[bl.ID] = &bgAgent{span: i, desc: strings.TrimSpace(in.Description), last: ev.ObservedAt}
				} else {
					st.call(bl.ID, thread, i)
				}
				continue
			}
			st.call(bl.ID, thread, b.open(b.toolLane(thread, bl.Name), ev, "", label))
		}
	case l.Type == "result":
		for k, i := range st.model {
			b.close(i, ev.ObservedAt)
			delete(st.model, k)
		}
		st.turnBoundary()
		st.setStatus(st.idleState(), ev)
	}
	st.refreshIdle(ev)
}

// LoadTimeline reads actorID's events for [since, until] from store and
// derives its timeline (Timeline). running says the session is live, so its
// newest stream's open spans stay open; empty reports the window holds
// nothing to draw.
//
// Each stream is read from up to timelineEdge events before since, within
// the episode under way there, so calls and tasks begun before the window
// are known, to up to timelineEdge events after until, through the first
// event of the next episode, so those under way at until end where they did.
// A running session's newest stream is read even when its last event
// precedes since, so its current state reaches into the window. Past
// timelineMaxEvents in the window, the newest are read; events are derived
// a page at a time, never all held.
func LoadTimeline(store sessionevents.Store, actorID string, since, until time.Time, running bool) (v TimelineView, empty bool, err error) {
	infos, err := store.Streams(actorID)
	if err != nil {
		return v, false, err
	}
	infos = sessionevents.CoveStreams(actorID, infos) // newest first
	var reads []streamRead
	left, truncated := timelineMaxEvents, false
	for i, info := range infos {
		newest := i == 0
		if info.FirstAt.After(until) || (info.LastAt.Before(since) && !(newest && running)) {
			continue
		}
		r, err := planRead(store, actorID, info, since, until, &left)
		if err != nil {
			return v, false, err
		}
		truncated = truncated || r.cut
		if r.from >= r.to {
			continue
		}
		r.s.Restart = i < len(infos)-1
		r.s.Open = newest && running && r.to > info.LastSeq
		reads = append(reads, r)
	}
	b := newTimelineBuilder()
	for i := len(reads) - 1; i >= 0; i-- { // oldest first
		if err := reads[i].derive(store, actorID, b); err != nil {
			return v, false, err
		}
	}
	v = b.view(since, until)
	v.Truncated = v.Truncated || truncated
	return v, len(v.Spans) == 0 && len(v.Marks) == 0, nil
}

// timelinePage is how many events LoadTimeline reads at a time; timelineEdge
// how many it reads past either end of the window; timelineSeed how many a
// midway read looks back past that for its status (vars: tests shrink them).
var (
	timelinePage = 1000
	timelineEdge = 1000
	timelineSeed = 10_000
)

// streamRead is the seqs [from, to) LoadTimeline reads of one stream.
type streamRead struct {
	stream   string
	from, to uint64
	episode  uint64 // the first seq of the episode under way at from
	cut      bool   // the window held more events than were left to read
	s        TimelineStream
}

// planRead is what to read of stream info for [since, until], taking its
// window's events from *left (the newest, when fewer are left).
func planRead(store sessionevents.Store, actorID string, info sessionevents.StreamInfo, since, until time.Time, left *int) (streamRead, error) {
	r := streamRead{stream: info.StreamID}
	turns, err := store.Turns(actorID, info.StreamID)
	if err != nil || len(turns) == 0 {
		return r, err
	}
	first, end := turns[0].FirstSeq, info.LastSeq+1
	lo, err := seqAfter(store, actorID, info.StreamID, turns, end, since.Add(-time.Nanosecond))
	if err != nil {
		return r, err
	}
	hi, err := seqAfter(store, actorID, info.StreamID, turns, end, until)
	if err != nil {
		return r, err
	}
	if n := int(hi - lo); n > *left {
		lo, r.cut = hi-uint64(*left), true
	}
	*left -= int(hi - lo)
	// Back into the episode under way at since, forward through the one
	// under way at until and the next episode's first event.
	r.from = lo
	if lo > first {
		t := turnOf(turns, lo-1)
		r.from = max(t.FirstSeq, lo-min(lo, uint64(timelineEdge)))
	}
	r.to = min(hi+uint64(timelineEdge), end)
	if hi > first {
		r.to = min(r.to, turnOf(turns, hi-1).LastSeq+2)
	}
	r.episode = turnOf(turns, r.from).FirstSeq
	r.s.First = r.from == first
	r.s.Midway = r.from > r.episode
	return r, nil
}

// derive feeds r's events to b, a page at a time. A midway read first reads
// its seed: the newest timelineSeed events of its episode before from.
func (r streamRead) derive(store sessionevents.Store, actorID string, b *timelineBuilder) error {
	if r.s.Midway {
		seed, err := store.List(sessionevents.Filter{ActorID: actorID, StreamID: r.stream, AfterSeq: r.episode - 1, BeforeSeq: r.from,
			Limit: timelineSeed, Newest: true})
		if err != nil {
			return err
		}
		r.s.Seed = seed
	}
	st := b.begin(r.s)
	for after := r.from - 1; after+1 < r.to; {
		evs, err := store.List(sessionevents.Filter{ActorID: actorID, StreamID: r.stream, AfterSeq: after, BeforeSeq: r.to, Limit: timelinePage})
		if err != nil {
			return err
		}
		for _, ev := range evs {
			st.event(ev)
		}
		if len(evs) < timelinePage {
			break
		}
		after = evs[len(evs)-1].Seq
	}
	st.finish()
	return nil
}

// turnOf is the turn holding seq (the last to start at or before it).
func turnOf(turns []sessionevents.TurnSpan, seq uint64) sessionevents.TurnSpan {
	t := turns[0]
	for _, u := range turns {
		if u.FirstSeq <= seq {
			t = u
		}
	}
	return t
}

// seqAfter is the first seq of the stream observed after t (end when none):
// the first turn ending after t, bisected by seq when it starts at or
// before t.
func seqAfter(store sessionevents.Store, actorID, stream string, turns []sessionevents.TurnSpan, end uint64, t time.Time) (uint64, error) {
	k := slices.IndexFunc(turns, func(u sessionevents.TurnSpan) bool { return u.End.After(t) })
	if k < 0 {
		return end, nil
	}
	if turns[k].Start.After(t) {
		return turns[k].FirstSeq, nil
	}
	// The answer is in (lo, hi]. A turn's start can be the zero time of a
	// gap row stored without one, so its first seq is a candidate too.
	lo, hi := turns[k].FirstSeq-1, turns[k].LastSeq
	for lo+1 < hi {
		mid := lo + (hi-lo)/2
		// A gap row has no time of its own: the event after it decides.
		evs, err := store.List(sessionevents.Filter{ActorID: actorID, StreamID: stream, AfterSeq: mid - 1, BeforeSeq: hi + 1, Limit: 2})
		if err != nil {
			return 0, err
		}
		if i := slices.IndexFunc(evs, func(ev sessionevents.Event) bool { return ev.Kind != sessionevents.KindGap }); i < 0 || evs[i].ObservedAt.After(t) {
			hi = mid
		} else {
			lo = mid
		}
	}
	return hi, nil
}

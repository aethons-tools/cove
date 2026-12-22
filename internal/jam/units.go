package jam

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"time"

	"github.com/aethons-tools/cove/internal/dispatch/scheduler"
	"github.com/aethons-tools/cove/internal/ident"
	"github.com/aethons-tools/cove/internal/tracker"
)

// A unit of work's event stream (metafore/books/architecture/usage/jam/work-unit-stream.md):
// every change to a unit is an event appended to its stream, and its state
// is projected from its events. Nothing writes the state directly.

// UnitStatus is a unit's normalized status.
type UnitStatus string

const (
	UnitBacklog    UnitStatus = "backlog"
	UnitReady      UnitStatus = "ready"
	UnitInProgress UnitStatus = "in-progress"
	UnitInReview   UnitStatus = "in-review"
	UnitNeedsInput UnitStatus = "needs-input"
	UnitBlocked    UnitStatus = "blocked"
	UnitDone       UnitStatus = "done"
	UnitCanceled   UnitStatus = "canceled"
	UnitUnmapped   UnitStatus = "unmapped"
)

// GoneReason is why a unit's issue can't be read in scope ("" = it can).
type GoneReason string

const (
	GoneDeleted    GoneReason = "deleted"
	GoneOutOfScope GoneReason = "out-of-scope"
	GoneUnreadable GoneReason = "unreadable"
)

// UnitRef is the tracker issue behind a unit: its connection, its key
// ("AET-42", "owner/repo#12", "group/project#12"), the tracker's own id, and
// its URL. A native unit has none.
type UnitRef struct {
	Connection string `json:"connection"`
	Key        string `json:"key"`
	Issue      string `json:"issue,omitempty"`
	URL        string `json:"url,omitempty"`
}

// UnitEventKind is a unit event's kind.
type UnitEventKind string

const (
	KindUnitCreated   UnitEventKind = "unit.created"
	KindIssueObserved UnitEventKind = "issue.observed"
	KindIssueGone     UnitEventKind = "issue.gone"
	KindIssueBack     UnitEventKind = "issue.back"
	KindUnitMoved     UnitEventKind = "unit.moved"
	KindUnitClaimed   UnitEventKind = "unit.claimed"
	KindClaimReleased UnitEventKind = "claim.released"
	KindRaiseFailed   UnitEventKind = "raise.failed"
	KindWorkerStarted UnitEventKind = "worker.started"
	KindWorkerStopped UnitEventKind = "worker.stopped"
	KindUnitReported  UnitEventKind = "unit.reported"
	KindUnitBlocked   UnitEventKind = "unit.blocked"
	KindPRObserved    UnitEventKind = "pr.observed"
	KindPRReviewed    UnitEventKind = "pr.reviewed"
	KindCIChanged     UnitEventKind = "ci.changed"
	KindPushStarted   UnitEventKind = "push.started"
	KindPushFailed    UnitEventKind = "push.failed"
)

// UnitSourceJam is the source of the events Jam itself appends; an
// adapter's events name its connection.
const UnitSourceJam = "jam"

// UnitEvent is one event in a unit's stream. Data is the kind's fields, one
// of the *Data types below, as a value; Append fills Unit, Seq and Recorded,
// and a fresh ID, At and Source ("jam") when they are empty.
type UnitEvent struct {
	Unit     ident.ID      `json:"unit"`
	Seq      int64         `json:"seq"`
	ID       string        `json:"id"`
	Kind     UnitEventKind `json:"kind"`
	Source   string        `json:"source"`
	Actor    string        `json:"actor,omitempty"`
	At       time.Time     `json:"at"`
	Recorded time.Time     `json:"recorded"`
	Data     any           `json:"data"`
}

// The kinds' data. A pointer field of IssueObservedData is one the tracker
// changed since the adapter's previous observation; nil leaves it as it is.
type (
	UnitCreatedData struct {
		Project   ident.ID `json:"project,omitempty"`
		Ref       *UnitRef `json:"ref,omitempty"`
		Reference bool     `json:"reference,omitempty"`
	}
	IssueObservedData struct {
		Updated  time.Time   `json:"updated"`
		Key      *string     `json:"key,omitempty"`
		Issue    *string     `json:"issue,omitempty"`
		Title    *string     `json:"title,omitempty"`
		Body     *string     `json:"body,omitempty"`
		Parent   *ident.ID   `json:"parent,omitempty"` // the parent issue's unit; "" for none
		URL      *string     `json:"url,omitempty"`
		State    *string     `json:"state,omitempty"`
		Status   *UnitStatus `json:"status,omitempty"`
		Priority *int        `json:"priority,omitempty"`
		Labels   *[]string   `json:"labels,omitempty"`
		Blockers *[]ident.ID `json:"blockers,omitempty"`
		Held     *bool       `json:"held,omitempty"`
		Created  *time.Time  `json:"created,omitempty"`
		DoneAt   *time.Time  `json:"done_at,omitempty"`
	}
	IssueGoneData struct {
		Reason GoneReason `json:"reason"`
	}
	IssueBackData struct{}
	UnitMovedData struct {
		Project ident.ID `json:"project"`
		From    ident.ID `json:"from,omitempty"`
	}
	UnitClaimedData struct {
		Session ident.ID `json:"session"`
		Role    string   `json:"role"`
	}
	ClaimReleasedData struct {
		Session ident.ID `json:"session"`
		Reason  string   `json:"reason"` // ReleaseEnded or ReleaseLost
	}
	RaiseFailedData struct {
		Session ident.ID `json:"session"`
		Role    string   `json:"role"`
		Error   string   `json:"error"`
	}
	WorkerStartedData struct {
		Session ident.ID `json:"session"`
		Label   string   `json:"label"`
	}
	WorkerStoppedData struct {
		Session ident.ID `json:"session"`
		Reason  string   `json:"reason"` // ReleaseEnded or ReleaseLost
	}
	UnitReportedData struct {
		State   string   `json:"state"` // a Report* state
		Summary string   `json:"summary,omitempty"`
		PR      string   `json:"pr,omitempty"`
		Session ident.ID `json:"session,omitempty"`
	}
	UnitBlockedData struct {
		Session ident.ID `json:"session"`
		Reason  string   `json:"reason"`
	}
	PRObservedData struct {
		URL    string  `json:"url"`
		Number int     `json:"number,omitempty"`
		Title  string  `json:"title,omitempty"`
		State  PRState `json:"state"`
		// MergeCommit is the merge commit's sha, once the PR has merged.
		MergeCommit string `json:"merge_commit,omitempty"`
	}
	PRReviewedData struct {
		URL     string `json:"url"`
		Review  string `json:"review,omitempty"`
		Outcome string `json:"outcome,omitempty"`
		Link    string `json:"link,omitempty"`
	}
	CIChangedData struct {
		URL    string   `json:"url"` // the PR's
		SHA    string   `json:"sha"` // its head commit
		Result CIResult `json:"result"`
		Failed []string `json:"failed,omitempty"` // the checks, statuses or jobs that failed
		Link   string   `json:"link,omitempty"`   // the checks page, or the pipeline
	}
	PushStartedData struct {
		Push   int64      `json:"push"`             // the outbox row's id
		Status UnitStatus `json:"status,omitempty"` // a move's status; "" for a comment
	}
	PushFailedData struct {
		Push  int64  `json:"push"`
		Error string `json:"error"`
	}
)

// Why a claim was released, or a worker stopped.
const (
	ReleaseEnded = "ended" // its session ended
	ReleaseLost  = "lost"  // a pass found its session had no live or recovering Instance
)

// unitEventKindOf is the kind whose data d is ("" = none).
func unitEventKindOf(d any) UnitEventKind {
	switch d.(type) {
	case UnitCreatedData:
		return KindUnitCreated
	case IssueObservedData:
		return KindIssueObserved
	case IssueGoneData:
		return KindIssueGone
	case IssueBackData:
		return KindIssueBack
	case UnitMovedData:
		return KindUnitMoved
	case UnitClaimedData:
		return KindUnitClaimed
	case ClaimReleasedData:
		return KindClaimReleased
	case RaiseFailedData:
		return KindRaiseFailed
	case WorkerStartedData:
		return KindWorkerStarted
	case WorkerStoppedData:
		return KindWorkerStopped
	case UnitReportedData:
		return KindUnitReported
	case UnitBlockedData:
		return KindUnitBlocked
	case PRObservedData:
		return KindPRObserved
	case PRReviewedData:
		return KindPRReviewed
	case CIChangedData:
		return KindCIChanged
	case PushStartedData:
		return KindPushStarted
	case PushFailedData:
		return KindPushFailed
	}
	return ""
}

// unitDataDecoders decode each kind's data from JSON.
var unitDataDecoders = map[UnitEventKind]func(json.RawMessage) (any, error){
	KindUnitCreated:   decodeUnitData[UnitCreatedData],
	KindIssueObserved: decodeUnitData[IssueObservedData],
	KindIssueGone:     decodeUnitData[IssueGoneData],
	KindIssueBack:     decodeUnitData[IssueBackData],
	KindUnitMoved:     decodeUnitData[UnitMovedData],
	KindUnitClaimed:   decodeUnitData[UnitClaimedData],
	KindClaimReleased: decodeUnitData[ClaimReleasedData],
	KindRaiseFailed:   decodeUnitData[RaiseFailedData],
	KindWorkerStarted: decodeUnitData[WorkerStartedData],
	KindWorkerStopped: decodeUnitData[WorkerStoppedData],
	KindUnitReported:  decodeUnitData[UnitReportedData],
	KindUnitBlocked:   decodeUnitData[UnitBlockedData],
	KindPRObserved:    decodeUnitData[PRObservedData],
	KindPRReviewed:    decodeUnitData[PRReviewedData],
	KindCIChanged:     decodeUnitData[CIChangedData],
	KindPushStarted:   decodeUnitData[PushStartedData],
	KindPushFailed:    decodeUnitData[PushFailedData],
}

func decodeUnitData[T any](raw json.RawMessage) (any, error) {
	var v T
	if len(raw) == 0 || string(raw) == "null" {
		return v, nil
	}
	err := json.Unmarshal(raw, &v)
	return v, err
}

// UnmarshalJSON decodes ev, its data as its kind's type.
func (ev *UnitEvent) UnmarshalJSON(b []byte) error {
	type plain UnitEvent
	var raw struct {
		plain
		Data json.RawMessage `json:"data"`
	}
	if err := json.Unmarshal(b, &raw); err != nil {
		return err
	}
	decode, ok := unitDataDecoders[raw.Kind]
	if !ok {
		return fmt.Errorf("unit event %q: unknown kind %q", raw.ID, raw.Kind)
	}
	d, err := decode(raw.Data)
	if err != nil {
		return fmt.Errorf("unit event %q: %s data: %w", raw.ID, raw.Kind, err)
	}
	*ev = UnitEvent(raw.plain)
	ev.Data = d
	return nil
}

// NewUnitEvent is an event with data d: its kind is d's, and its id the one
// work-unit-stream.md#events gives the kind ("" = a fresh one at append;
// an issue.observed's is ObservedEventID, and a PR watcher event's its pr: id,
// which their callers set; but a ci.changed's is fresh, so a CI result that
// comes back, say failed after passed after failed, is appended each time).
func NewUnitEvent(source string, at time.Time, d any) UnitEvent {
	ev := UnitEvent{Kind: unitEventKindOf(d), Source: source, At: at, Data: d}
	switch d := d.(type) {
	case UnitClaimedData:
		ev.ID = "claim:" + string(d.Session)
	case ClaimReleasedData:
		ev.ID = "release:" + string(d.Session)
	case WorkerStartedData:
		ev.ID = "start:" + string(d.Session)
	case WorkerStoppedData:
		ev.ID = "stop:" + string(d.Session)
	case UnitBlockedData:
		ev.ID = "block:" + string(d.Session)
	case PushStartedData:
		ev.ID = fmt.Sprintf("push:%d", d.Push)
	case PushFailedData:
		ev.ID = fmt.Sprintf("push-failed:%d", d.Push)
	}
	return ev
}

// ObservedEventID is an issue.observed event's id: what was observed.
func ObservedEventID(connection, issue string, updated time.Time) string {
	return connection + ":" + issue + ":" + updated.UTC().Format(time.RFC3339Nano)
}

// cloneUnitData returns a copy of d that shares no memory with it.
func cloneUnitData(d any) any {
	switch d := d.(type) {
	case UnitCreatedData:
		if d.Ref != nil {
			r := *d.Ref
			d.Ref = &r
		}
		return d
	case IssueObservedData:
		if d.Labels != nil {
			d.Labels = ptrTo(slices.Clone(*d.Labels))
		}
		if d.Blockers != nil {
			d.Blockers = ptrTo(slices.Clone(*d.Blockers))
		}
		// The other pointers are to values, which no one changes through them
		// once the copy has its own.
		d.Key, d.Issue, d.Title, d.Body, d.URL, d.State = clonePtr(d.Key), clonePtr(d.Issue), clonePtr(d.Title), clonePtr(d.Body), clonePtr(d.URL), clonePtr(d.State)
		d.Parent = clonePtr(d.Parent)
		d.Status, d.Priority, d.Held, d.Created, d.DoneAt = clonePtr(d.Status), clonePtr(d.Priority), clonePtr(d.Held), clonePtr(d.Created), clonePtr(d.DoneAt)
		return d
	case CIChangedData:
		d.Failed = slices.Clone(d.Failed)
		return d
	}
	return d
}

func ptrTo[T any](v T) *T { return &v }

func clonePtr[T any](p *T) *T {
	if p == nil {
		return nil
	}
	return ptrTo(*p)
}

// checkAppend reports whether ev may be appended: a known kind with its
// kind's data, and not a unit.created (only Create appends that).
func (ev UnitEvent) checkAppend() error {
	if ev.Kind == "" || unitEventKindOf(ev.Data) != ev.Kind {
		return fmt.Errorf("unit event %q: kind %q with data %T", ev.ID, ev.Kind, ev.Data)
	}
	if ev.Kind == KindUnitCreated {
		return fmt.Errorf("unit event %q: unit.created is appended only by Create", ev.ID)
	}
	return nil
}

// UnitObserved is a unit's issue as its adapter last observed it: the
// fields the next observation compares with.
type UnitObserved struct {
	Updated  time.Time  `json:"updated,omitzero"`
	Key      string     `json:"key,omitempty"`
	Issue    string     `json:"issue,omitempty"`
	Title    string     `json:"title,omitempty"`
	Body     string     `json:"body,omitempty"`
	Parent   ident.ID   `json:"parent,omitempty"`
	URL      string     `json:"url,omitempty"`
	State    string     `json:"state,omitempty"`
	Status   UnitStatus `json:"status,omitempty"`
	Priority int        `json:"priority,omitempty"`
	Labels   []string   `json:"labels,omitempty"`
	Blockers []ident.ID `json:"blockers,omitempty"`
	Held     bool       `json:"held,omitempty"`
	Created  time.Time  `json:"created,omitzero"`
	DoneAt   time.Time  `json:"done_at,omitzero"`
}

// UnitEcho is a status Jam started pushing (push.started) that the adapter
// hasn't observed since.
type UnitEcho struct {
	Push   int64      `json:"push"`
	Status UnitStatus `json:"status"`
}

// UnitClaim is the Requisitioner's claim on a unit: the session it raises,
// its role, and when.
type UnitClaim struct {
	Session ident.ID  `json:"session"`
	Role    string    `json:"role"`
	At      time.Time `json:"at"`
}

// UnitWorker is one session's turn as a unit's worker. Started is zero when
// it is not known (a worker from before the stream, backfilled); Stopped
// reports that the turn ended, at StoppedAt (zero when not known).
type UnitWorker struct {
	Session   ident.ID  `json:"session"`
	Label     string    `json:"label"`
	Started   time.Time `json:"started,omitzero"`
	Stopped   bool      `json:"stopped,omitempty"`
	StoppedAt time.Time `json:"stopped_at,omitzero"`
}

// PRState is a unit's pull request's state.
type PRState string

const (
	PROpen   PRState = "open"
	PRMerged PRState = "merged"
	PRClosed PRState = "closed"
)

// UnitPR is a pull request reported for a unit: Number is parsed from the
// URL (0 when it has none), Title is "" until something reads it, CI is nil
// until the PR watcher has read its CI.
type UnitPR struct {
	URL         string    `json:"url"`
	Number      int       `json:"number,omitempty"`
	Title       string    `json:"title,omitempty"`
	State       PRState   `json:"state"`
	MergeCommit string    `json:"merge_commit,omitempty"` // once merged, when the watcher read it
	ReportedAt  time.Time `json:"reported_at"`
	CI          *UnitCI   `json:"ci,omitempty"`
}

// CIResult is a PR's head commit's CI reduced to one result
// (pr-watcher.md#the-ci-result).
type CIResult string

const (
	CIFailing CIResult = "failing" // any failed
	CIWaiting CIResult = "waiting" // any waits for a person to act
	CIPending CIResult = "pending" // any is running
	CIPassing CIResult = "passing" // at least one passed
	CINone    CIResult = "none"    // nothing ran, or everything was neither
)

// UnitCI is a PR's CI as its last ci.changed gave it, and when.
type UnitCI struct {
	Result    CIResult  `json:"result"`
	SHA       string    `json:"sha"`
	Failed    []string  `json:"failed,omitempty"`
	Link      string    `json:"link,omitempty"`
	ChangedAt time.Time `json:"changed_at"`
}

// Changes reports whether d differs from ci (nil: none read yet) in its
// sha, its result or its failed checks: the PR watcher appends a
// ci.changed only then (pr-watcher.md#the-ci-result).
func (ci *UnitCI) Changes(d CIChangedData) bool {
	return ci == nil || ci.SHA != d.SHA || ci.Result != d.Result || !slices.Equal(ci.Failed, d.Failed)
}

// prNumber matches a pull (or merge) request's number in its URL.
var prNumber = regexp.MustCompile(`/(?:pull|pulls|merge_requests)/(\d+)(?:[/?#]|$)`)

// PRNumber is the pull request number in url (0 when it has none).
func PRNumber(url string) int {
	m := prNumber.FindStringSubmatch(url)
	if m == nil {
		return 0
	}
	n, _ := strconv.Atoi(m[1])
	return n
}

// UnitReport is a unit's state as last reported, and when.
type UnitReport struct {
	State string    `json:"state"`
	At    time.Time `json:"at"`
}

// UnitState is a unit's state, projected from its events
// (work-unit-stream.md#the-state). Seq is the last event applied.
type UnitState struct {
	ID        ident.ID `json:"id"`
	Project   ident.ID `json:"project,omitempty"`
	Ref       *UnitRef `json:"ref,omitempty"`
	Reference bool     `json:"reference,omitempty"`
	Log       ident.ID `json:"log,omitempty"` // its work log; no event sets it

	Title    string       `json:"title,omitempty"`
	Body     string       `json:"body,omitempty"`
	Parent   ident.ID     `json:"parent,omitempty"` // its parent issue's unit; "" for none
	URL      string       `json:"url,omitempty"`
	State    string       `json:"state,omitempty"` // the tracker's state name
	Status   UnitStatus   `json:"status"`
	Priority int          `json:"priority,omitempty"`
	Labels   []string     `json:"labels,omitempty"`
	Dispatch bool         `json:"dispatch,omitempty"`
	Class    string       `json:"class,omitempty"`
	Blockers []ident.ID   `json:"blockers,omitempty"`
	Held     bool         `json:"held,omitempty"`
	Gone     GoneReason   `json:"gone,omitempty"`
	Observed UnitObserved `json:"observed,omitzero"`
	Echoes   []UnitEcho   `json:"echoes,omitempty"` // oldest first
	Claim    *UnitClaim   `json:"claim,omitempty"`
	Workers  []UnitWorker `json:"workers,omitempty"` // in the order they started
	PRs      []UnitPR     `json:"prs,omitempty"`     // in the order first reported
	Reported *UnitReport  `json:"reported,omitempty"`
	Created  time.Time    `json:"created,omitzero"`
	Updated  time.Time    `json:"updated,omitzero"`
	DoneAt   time.Time    `json:"done_at,omitzero"`
	Seq      int64        `json:"seq"`
}

// CurrentWorker is the unit's current worker (ok=false: none).
func (s UnitState) CurrentWorker() (UnitWorker, bool) {
	for _, w := range s.Workers {
		if !w.Stopped {
			return w, true
		}
	}
	return UnitWorker{}, false
}

// Key is s's issue key (an unreadable blocker's is its tracker id), else
// its unit id (a native unit): the id of the request whose parent unit s is
// (books-lifecycle.md).
func (s UnitState) Key() string {
	if s.Ref != nil && s.Ref.Key != "" {
		return s.Ref.Key
	}
	return string(s.ID)
}

// Clone returns a deep copy of s.
func (s UnitState) Clone() UnitState {
	if s.Ref != nil {
		r := *s.Ref
		s.Ref = &r
	}
	if s.Claim != nil {
		c := *s.Claim
		s.Claim = &c
	}
	if s.Reported != nil {
		r := *s.Reported
		s.Reported = &r
	}
	s.Labels = slices.Clone(s.Labels)
	s.Blockers = slices.Clone(s.Blockers)
	s.Observed.Labels = slices.Clone(s.Observed.Labels)
	s.Observed.Blockers = slices.Clone(s.Observed.Blockers)
	s.Echoes = slices.Clone(s.Echoes)
	s.Workers = slices.Clone(s.Workers)
	s.PRs = slices.Clone(s.PRs)
	for i, pr := range s.PRs {
		if pr.CI != nil {
			ci := *pr.CI
			ci.Failed = slices.Clone(ci.Failed)
			s.PRs[i].CI = &ci
		}
	}
	return s
}

// LabelPrefixes are a project's requisitioner block's label prefixes:
// dispatch-label-prefix (default "dispatch:") and class-label-prefix
// (default "class:").
type LabelPrefixes struct {
	Dispatch string
	Class    string
}

// UnitLabels gives a project's label prefixes; nil gives the defaults.
type UnitLabels func(project ident.ID) LabelPrefixes

func (l UnitLabels) of(project ident.ID) LabelPrefixes {
	var p LabelPrefixes
	if l != nil {
		p = l(project)
	}
	p.Dispatch, p.Class = cmp.Or(p.Dispatch, "dispatch:"), cmp.Or(p.Class, "class:")
	return p
}

// ProjectUnit is the state evs give, applied in order (the events of one
// unit, from its unit.created).
func ProjectUnit(evs []UnitEvent, labels UnitLabels) UnitState {
	var s UnitState
	for _, ev := range evs {
		s = ApplyUnitEvent(s, ev, labels)
	}
	return s
}

// ApplyUnitEvent returns s with ev applied, setting only the fields ev's
// kind sets (work-unit-stream.md#events and #the-state). It doesn't change s.
func ApplyUnitEvent(s UnitState, ev UnitEvent, labels UnitLabels) UnitState {
	s = s.Clone()
	s.Seq = ev.Seq
	switch d := ev.Data.(type) {
	case UnitCreatedData:
		s.ID, s.Project, s.Reference, s.Status = ev.Unit, d.Project, d.Reference, UnitBacklog
		if d.Ref != nil {
			r := *d.Ref
			s.Ref = &r
			s.URL = r.URL
		}
		s.classify(labels)
	case IssueObservedData:
		s.observe(d, labels)
	case IssueGoneData:
		s.Gone = d.Reason
	case IssueBackData:
		s.Gone = ""
	case UnitMovedData:
		s.Project, s.Reference = d.Project, false
		s.classify(labels)
	case UnitClaimedData:
		s.Claim = &UnitClaim{Session: d.Session, Role: d.Role, At: ev.At}
		s.Status = UnitInProgress
	case ClaimReleasedData:
		if s.Claim != nil && s.Claim.Session == d.Session {
			s.Claim = nil
		}
	case RaiseFailedData:
		s.Claim = nil
		s.Status = UnitNeedsInput
	case WorkerStartedData:
		if w, ok := s.CurrentWorker(); ok && w.Session == d.Session {
			break
		}
		s.stopWorker("", ev.At)
		s.Workers = append(s.Workers, UnitWorker{Session: d.Session, Label: d.Label, Started: ev.At})
	case WorkerStoppedData:
		s.stopWorker(d.Session, ev.At)
	case UnitReportedData:
		s.Reported = &UnitReport{State: d.State, At: ev.At}
		s.Status = UnitStatus(d.State)
		if d.PR != "" && !slices.ContainsFunc(s.PRs, func(p UnitPR) bool { return p.URL == d.PR }) {
			s.PRs = append(s.PRs, UnitPR{URL: d.PR, Number: PRNumber(d.PR), State: PROpen, ReportedAt: ev.At})
		}
	case UnitBlockedData:
		s.Reported = &UnitReport{State: ReportBlocked, At: ev.At}
		s.Status = UnitBlocked
	case PRObservedData:
		i := slices.IndexFunc(s.PRs, func(p UnitPR) bool { return p.URL == d.URL })
		if i < 0 {
			s.PRs = append(s.PRs, UnitPR{URL: d.URL, ReportedAt: ev.At})
			i = len(s.PRs) - 1
		}
		pr := &s.PRs[i]
		pr.Number, pr.Title, pr.State = cmp.Or(d.Number, pr.Number, PRNumber(d.URL)), d.Title, d.State
		pr.MergeCommit = cmp.Or(d.MergeCommit, pr.MergeCommit)
	case PRReviewedData:
		// Nothing: the PR watcher's work-log entry.
	case CIChangedData:
		if i := slices.IndexFunc(s.PRs, func(p UnitPR) bool { return p.URL == d.URL }); i >= 0 {
			s.PRs[i].CI = &UnitCI{Result: d.Result, SHA: d.SHA, Failed: slices.Clone(d.Failed), Link: d.Link, ChangedAt: ev.At}
		}
	case PushStartedData:
		if d.Status != "" {
			s.Echoes = append(s.Echoes, UnitEcho{Push: d.Push, Status: d.Status})
		}
	case PushFailedData:
		s.Echoes = slices.DeleteFunc(s.Echoes, func(e UnitEcho) bool { return e.Push == d.Push })
	}
	return s
}

// observe applies an issue.observed (s is already a copy).
func (s *UnitState) observe(d IssueObservedData, labels UnitLabels) {
	if d.Updated.Before(s.Updated) {
		return // out of date: it sets nothing
	}
	s.Updated, s.Observed.Updated = d.Updated, d.Updated
	if d.Key != nil {
		s.Observed.Key = *d.Key
		if s.Ref != nil {
			s.Ref.Key = *d.Key
		}
	}
	if d.Issue != nil {
		s.Observed.Issue = *d.Issue
		if s.Ref != nil {
			s.Ref.Issue = *d.Issue
		}
	}
	if d.URL != nil {
		s.URL, s.Observed.URL = *d.URL, *d.URL
		if s.Ref != nil {
			s.Ref.URL = *d.URL
		}
	}
	set(&s.Title, &s.Observed.Title, d.Title)
	set(&s.Body, &s.Observed.Body, d.Body)
	set(&s.Parent, &s.Observed.Parent, d.Parent)
	set(&s.State, &s.Observed.State, d.State)
	set(&s.Priority, &s.Observed.Priority, d.Priority)
	set(&s.Held, &s.Observed.Held, d.Held)
	set(&s.Created, &s.Observed.Created, d.Created)
	set(&s.DoneAt, &s.Observed.DoneAt, d.DoneAt)
	if d.Labels != nil {
		s.Labels, s.Observed.Labels = slices.Clone(*d.Labels), slices.Clone(*d.Labels)
		s.classify(labels)
	}
	if d.Blockers != nil {
		s.Blockers, s.Observed.Blockers = slices.Clone(*d.Blockers), slices.Clone(*d.Blockers)
	}
	if d.Status != nil {
		st := *d.Status
		s.Observed.Status = st
		// Jam's own move coming back drops the newest echo with its status
		// and every echo before it; the moves after it are still on their
		// way. Any other status is a person's move.
		newest := -1
		for i := len(s.Echoes) - 1; i >= 0 && newest < 0; i-- {
			if s.Echoes[i].Status == st {
				newest = i
			}
		}
		if newest >= 0 {
			s.Echoes = s.Echoes[newest+1:]
		} else {
			s.Echoes, s.Status = nil, st
		}
	}
}

// set sets both *state and *observed to *v when v is non-nil.
func set[T any](state, observed *T, v *T) {
	if v != nil {
		*state, *observed = *v, *v
	}
}

// classify sets Dispatch and Class from Labels and the project's prefixes.
func (s *UnitState) classify(labels UnitLabels) {
	p := labels.of(s.Project)
	s.Class, s.Dispatch = scheduler.ClassifyLabels(s.Labels, p.Class, p.Dispatch)
}

// stopWorker stops session's turn as the current worker at at ("" = whoever
// is current).
func (s *UnitState) stopWorker(session ident.ID, at time.Time) {
	for i := range s.Workers {
		if w := &s.Workers[i]; !w.Stopped && (session == "" || w.Session == session) {
			w.Stopped, w.StoppedAt = true, at
		}
	}
}

// BlockerSatisfied reports whether blocker no longer holds up the units it
// blocks: it is done, or canceled when canceledSatisfies (GitHub, where a
// not-planned close is canceled and any closed issue satisfies; a canceled
// Linear issue still blocks). A blocker gone as deleted or unreadable never
// is; one gone as out-of-scope is judged by its status.
func BlockerSatisfied(blocker UnitState, canceledSatisfies bool) bool {
	if blocker.Gone == GoneDeleted || blocker.Gone == GoneUnreadable {
		return false
	}
	return blocker.Status == UnitDone || canceledSatisfies && blocker.Status == UnitCanceled
}

// UnitFilter selects units for UnitStore.List. A zero field selects any.
type UnitFilter struct {
	Project      ident.ID
	Connection   string
	Statuses     []UnitStatus
	Dispatch     *bool
	Reference    *bool
	Gone         *bool // whether the unit is gone, for any reason
	UpdatedSince time.Time
	Busy         bool // only units with a claim or a current worker
}

// Match reports whether f selects s.
func (f UnitFilter) Match(s UnitState) bool {
	switch {
	case f.Project != "" && s.Project != f.Project,
		f.Connection != "" && (s.Ref == nil || s.Ref.Connection != f.Connection),
		len(f.Statuses) > 0 && !slices.Contains(f.Statuses, s.Status),
		f.Dispatch != nil && s.Dispatch != *f.Dispatch,
		f.Reference != nil && s.Reference != *f.Reference,
		f.Gone != nil && (s.Gone != "") != *f.Gone,
		!f.UpdatedSince.IsZero() && s.Updated.Before(f.UpdatedSince):
		return false
	}
	if f.Busy {
		_, working := s.CurrentWorker()
		return s.Claim != nil || working
	}
	return true
}

// ErrUnitMoved is AppendAt's answer when the unit's stream is no longer at
// the seq the caller read.
var ErrUnitMoved = errors.New("the unit's stream has moved")

// ErrUnitRefTaken is an append's answer when it would give a unit the ref
// (connection and key, or connection and issue id) another unit holds.
var ErrUnitRefTaken = errors.New("another unit holds that ref")

// UnitStore is the units' event streams and their projected state
// (work-unit-stream.md#the-store). Each append publishes a `unit` signal.
type UnitStore interface {
	// Append appends evs to unit's stream in one transaction and returns the state after them.
	Append(ctx context.Context, unit ident.ID, evs ...UnitEvent) (UnitState, error)
	// AppendAt appends only while unit's stream is at seq (ErrUnitMoved otherwise).
	AppendAt(ctx context.Context, unit ident.ID, seq int64, evs ...UnitEvent) (UnitState, error)
	// Create mints a unit and appends its unit.created; with a ref, it returns the live unit that already holds it.
	Create(ctx context.Context, project ident.ID, ref *UnitRef, reference bool) (UnitState, error)
	Unit(id ident.ID) (UnitState, bool)
	UnitByRef(connection, key string) (UnitState, bool)
	UnitByIssue(connection, issueID string) (UnitState, bool) // by the tracker's own id
	UnitByLog(log ident.ID) (UnitState, bool)                 // by its work log's channel id (the newest unit's, should two hold it)
	List(f UnitFilter) []UnitState                            // by project, connection, statuses, dispatch, reference, gone, updated since, and busy
	Events(unit ident.ID, afterSeq int64, limit int) []UnitEvent
}

// OutboxRow is one change an adapter must push to a unit's issue
// (tracker-adapters.md#the-outbox), added in the same append as the event
// it comes from. ID orders a unit's rows.
type OutboxRow struct {
	ID         int64      `json:"id"`
	Unit       ident.ID   `json:"unit"`
	Seq        int64      `json:"seq"` // the event's
	Connection string     `json:"connection"`
	Op         tracker.Op `json:"op"`
	Attempts   int        `json:"attempts,omitempty"`
	ClockFrom  time.Time  `json:"clock_from"` // where its 24-hour failure clock starts
	Held       bool       `json:"held,omitempty"`
	NextAt     time.Time  `json:"next_at"`
	DoneAt     time.Time  `json:"done_at,omitzero"`
	FailedAt   time.Time  `json:"failed_at,omitzero"`
	Error      string     `json:"error,omitempty"`
}

// OutboxCounts are a connection's outbox rows by where they stand, for its
// adapter's status: Pending ones wait to be pushed, Held ones wait for their
// unit's issue.back, and Failed ones were marked failed.
type OutboxCounts struct {
	Pending int `json:"pending"`
	Held    int `json:"held"`
	Failed  int `json:"failed"`
}

// UnitOutbox is the store's side of the outbox (tracker-adapters.md#the-outbox):
// the rows that appends add, read and settled by the connection's adapter.
type UnitOutbox interface {
	// OutboxOpen lists connection's rows that are neither done nor failed, in id order.
	OutboxOpen(connection string) []OutboxRow
	// UpdateOutboxRow saves row's attempts, clock_from, held, next_at, done_at, failed_at and error.
	UpdateOutboxRow(ctx context.Context, row OutboxRow) error
	// OutboxCounts counts connection's rows.
	OutboxCounts(connection string) OutboxCounts
}

// outboxOps are the changes ev asks of the issue of a unit in state s (the
// state after ev), in the order they are pushed: one per change.
func outboxOps(s UnitState, ev UnitEvent) []tracker.Op {
	if s.Ref == nil {
		return nil // a native unit has no issue to push to
	}
	op := tracker.Op{Key: s.Ref.Key, Issue: s.Ref.Issue}
	move := func(st string) tracker.Op { o := op; o.Status = tracker.BoardRole(st); return o }
	comment := func(text string) tracker.Op { o := op; o.Comment = text; return o }
	switch d := ev.Data.(type) {
	case UnitClaimedData:
		return []tracker.Op{move(string(UnitInProgress))}
	case RaiseFailedData:
		return []tracker.Op{
			comment(fmt.Sprintf("Jam couldn't raise a session for this issue (project `%s`, role `%s`):\n\n```\n%s\n```\n\nFix the cause, then move the ticket back to ready.", s.Project, d.Role, d.Error)),
			move(string(UnitNeedsInput)),
		}
	case UnitReportedData:
		return []tracker.Op{move(d.State)}
	case UnitBlockedData:
		return []tracker.Op{comment("Jam marked this issue blocked: " + d.Reason), move(string(UnitBlocked))}
	}
	return nil
}

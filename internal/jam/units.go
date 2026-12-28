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
	"strings"
	"time"

	"github.com/aethons-tools/cove/internal/dispatch/scheduler"
	"github.com/aethons-tools/cove/internal/ident"
	"github.com/aethons-tools/cove/internal/metafore/status"
	"github.com/aethons-tools/cove/internal/tracker"
)

// A unit of work's event stream (the architecture book's work-unit-stream.md):
// every change to a unit is an event appended to its stream, and its state
// is projected from its events. Nothing writes the state directly.

// UnitStatus is a unit's normalized status. A unit of Jam's own has one of
// UnitStatuses; ready and unmapped are a tracker-backed unit's until its
// project's cutover, which converts them (work-cutover.md#each-unit).
type UnitStatus string

const (
	UnitBacklog    UnitStatus = "backlog"
	UnitTodo       UnitStatus = "todo"
	UnitReady      UnitStatus = "ready"
	UnitInProgress UnitStatus = "in-progress"
	UnitInReview   UnitStatus = "in-review"
	UnitNeedsInput UnitStatus = "needs-input"
	UnitBlocked    UnitStatus = "blocked"
	UnitDone       UnitStatus = "done"
	UnitCanceled   UnitStatus = "canceled"
	UnitUnmapped   UnitStatus = "unmapped"
)

// UnitStatuses are the statuses of a unit of Jam's own, in board order
// (work-unit-stream.md#the-state).
var UnitStatuses = []UnitStatus{UnitBacklog, UnitTodo, UnitInProgress, UnitInReview, UnitNeedsInput, UnitBlocked, UnitDone, UnitCanceled}

// UnitLane is how a unit's work is picked up ("" = none: nothing picks it up).
type UnitLane string

const (
	LaneAutonomous UnitLane = "autonomous" // the Requisitioner dispatches it once it is todo and ready
	LaneAttended   UnitLane = "attended"   // a person works it with an interactive session
)

// A unit's labels' limits (work-unit-stream.md#the-state).
const (
	MaxUnitLabelBytes = 200
	MaxUnitLabels     = 50
)

// MaxUnitPages is the most book pages a unit names (work-unit-stream.md#the-state).
const MaxUnitPages = 20

// MaxUnitPageIDBytes is the longest page id a unit names.
const MaxUnitPageIDBytes = 32

// unitPageID matches a page id a unit names: p, then lowercase letters and
// digits, at most MaxUnitPageIDBytes in all.
var unitPageID = regexp.MustCompile(fmt.Sprintf(`^p[0-9a-z]{1,%d}$`, MaxUnitPageIDBytes-1))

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
	KindUnitCutover   UnitEventKind = "unit.cutover"
	KindUnitEdited    UnitEventKind = "unit.edited"
	KindStatusMoved   UnitEventKind = "status.moved"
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

// UnitFields are the fields a unit created in Jam may start with, besides
// its project, key and title. A zero Status is backlog.
type UnitFields struct {
	Title    string     `json:"title,omitempty"`
	Body     string     `json:"body,omitempty"`
	Parent   ident.ID   `json:"parent,omitempty"`
	Blockers []ident.ID `json:"blockers,omitempty"`
	Priority int        `json:"priority,omitempty"`
	Labels   []string   `json:"labels,omitempty"`
	Pages    []string   `json:"pages,omitempty"` // book pages, by page id
	Owner    string     `json:"owner,omitempty"` // user:<name> or session:<name>
	Lane     UnitLane   `json:"lane,omitempty"`
	Status   UnitStatus `json:"status,omitempty"`
}

// The kinds' data. A pointer field of IssueObservedData is one the tracker
// changed since the adapter's previous observation; nil leaves it as it is.
// So is a pointer field of UnitEditedData one the edit changes.
type (
	// UnitCreatedData has one of two forms: a unit created in Jam has a Key
	// and its UnitFields; a tracker-backed unit's (from before its project's
	// cutover) has a Ref or is a Reference, and neither.
	UnitCreatedData struct {
		Project   ident.ID `json:"project,omitempty"`
		Ref       *UnitRef `json:"ref,omitempty"`
		Reference bool     `json:"reference,omitempty"`
		Key       string   `json:"key,omitempty"`
		UnitFields
	}
	// UnitCutoverData makes a tracker-backed unit Jam's own (CutoverOf).
	UnitCutoverData struct {
		Key     string     `json:"key"`
		Status  UnitStatus `json:"status"`
		Lane    UnitLane   `json:"lane,omitempty"`
		Project ident.ID   `json:"project,omitempty"` // for a unit with none
		Owner   string     `json:"owner,omitempty"`
		Labels  []string   `json:"labels,omitempty"` // the whole list
		Pages   []string   `json:"pages,omitempty"`  // the whole list, by page id
	}
	UnitEditedData struct {
		Title    *string     `json:"title,omitempty"`
		Body     *string     `json:"body,omitempty"`
		Parent   *ident.ID   `json:"parent,omitempty"` // "" for none
		Blockers *[]ident.ID `json:"blockers,omitempty"`
		Priority *int        `json:"priority,omitempty"`
		Labels   *[]string   `json:"labels,omitempty"`
		Pages    *[]string   `json:"pages,omitempty"` // the whole list
		Owner    *string     `json:"owner,omitempty"` // "" for none
		Lane     *UnitLane   `json:"lane,omitempty"`  // "" for none
	}
	StatusMovedData struct {
		Status UnitStatus `json:"status"`
		From   UnitStatus `json:"from,omitempty"`
		Note   string     `json:"note,omitempty"`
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
	case UnitCutoverData:
		return KindUnitCutover
	case UnitEditedData:
		return KindUnitEdited
	case StatusMovedData:
		return KindStatusMoved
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
	KindUnitCutover:   decodeUnitData[UnitCutoverData],
	KindUnitEdited:    decodeUnitData[UnitEditedData],
	KindStatusMoved:   decodeUnitData[StatusMovedData],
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
	case UnitCutoverData:
		ev.ID = "cutover"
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
		d.Blockers, d.Labels, d.Pages = slices.Clone(d.Blockers), slices.Clone(d.Labels), slices.Clone(d.Pages)
		return d
	case UnitCutoverData:
		d.Labels, d.Pages = slices.Clone(d.Labels), slices.Clone(d.Pages)
		return d
	case UnitEditedData:
		if d.Labels != nil {
			d.Labels = ptrTo(slices.Clone(*d.Labels))
		}
		if d.Pages != nil {
			d.Pages = ptrTo(slices.Clone(*d.Pages))
		}
		if d.Blockers != nil {
			d.Blockers = ptrTo(slices.Clone(*d.Blockers))
		}
		d.Title, d.Body, d.Parent, d.Priority, d.Owner, d.Lane = clonePtr(d.Title), clonePtr(d.Body), clonePtr(d.Parent), clonePtr(d.Priority), clonePtr(d.Owner), clonePtr(d.Lane)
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
//
// A unit is Jam's own (Own) once it has a key: it was created in Jam, or its
// unit.cutover moved its Ref to Imported. Before that, its key is its Ref's.
type UnitState struct {
	ID        ident.ID `json:"id"`
	Project   ident.ID `json:"project,omitempty"`
	UnitKey   string   `json:"key,omitempty"` // its key, once it is Jam's own (Key gives any unit's)
	Ref       *UnitRef `json:"ref,omitempty"`
	Imported  *UnitRef `json:"imported,omitempty"` // the issue it came from, at its cutover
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
	Pages    []string     `json:"pages,omitempty"` // book pages, by page id; one may name no page
	Owner    string       `json:"owner,omitempty"` // user:<name> or session:<name>
	Lane     UnitLane     `json:"lane,omitempty"`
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

// Key is s's key once it is Jam's own, else its issue key (an unreadable
// blocker's is its tracker id), else its unit id: the id of the request
// whose parent unit s is (books-lifecycle.md).
func (s UnitState) Key() string {
	if s.UnitKey != "" {
		return s.UnitKey
	}
	if s.Ref != nil && s.Ref.Key != "" {
		return s.Ref.Key
	}
	return string(s.ID)
}

// Own reports whether s is Jam's own: created in Jam, or cut over from its
// tracker. No tracker backs it.
func (s UnitState) Own() bool { return s.Ref == nil && s.UnitKey != "" }

// issueRef is the tracker issue s holds: its Ref, or the one it was
// imported from. A store keeps it unique and finds the unit by it.
func (s UnitState) issueRef() *UnitRef {
	if s.Ref != nil {
		return s.Ref
	}
	return s.Imported
}

// Clone returns a deep copy of s.
func (s UnitState) Clone() UnitState {
	if s.Ref != nil {
		r := *s.Ref
		s.Ref = &r
	}
	if s.Imported != nil {
		r := *s.Imported
		s.Imported = &r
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
	s.Pages = slices.Clone(s.Pages)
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
		if d.Key != "" {
			s.create(d, ev.At)
			break
		}
		if d.Ref != nil {
			r := *d.Ref
			s.Ref = &r
			s.URL = r.URL
		}
		s.classify(labels)
	case UnitCutoverData:
		s.cutover(d)
	case UnitEditedData:
		s.edit(d)
	case StatusMovedData:
		s.Status, s.DoneAt = d.Status, time.Time{}
		if d.Status == UnitDone || d.Status == UnitCanceled {
			s.DoneAt = ev.At
		}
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
	if s.Own() {
		s.Updated = ev.At // when its last event happened; a tracker-backed unit's is its issue's
	}
	return s
}

// create applies a unit.created of a unit created in Jam (s is already a
// copy, with its id and project).
func (s *UnitState) create(d UnitCreatedData, at time.Time) {
	s.UnitKey, s.Title, s.Body, s.Parent = d.Key, d.Title, d.Body, d.Parent
	s.Blockers, s.Labels, s.Pages = slices.Clone(d.Blockers), slices.Clone(d.Labels), slices.Clone(d.Pages)
	s.Priority, s.Owner, s.Lane = d.Priority, d.Owner, d.Lane
	s.Status = cmp.Or(d.Status, UnitBacklog)
	s.Created = at
	if s.Status == UnitDone || s.Status == UnitCanceled {
		s.DoneAt = at
	}
}

// cutover applies a unit.cutover (s is already a copy): its Ref becomes
// Imported, and d's fields are set. The lane replaces the labels' dispatch
// and class.
func (s *UnitState) cutover(d UnitCutoverData) {
	if s.Ref != nil {
		s.Imported, s.Ref = s.Ref, nil
	}
	s.UnitKey, s.Status, s.Lane, s.Owner = d.Key, d.Status, d.Lane, d.Owner
	s.Labels, s.Pages = slices.Clone(d.Labels), slices.Clone(d.Pages)
	s.Reference, s.Dispatch, s.Class = false, false, ""
	if s.Project == "" {
		s.Project = d.Project
	}
}

// edit applies a unit.edited (s is already a copy).
func (s *UnitState) edit(d UnitEditedData) {
	setTo(&s.Title, d.Title)
	setTo(&s.Body, d.Body)
	setTo(&s.Parent, d.Parent)
	setTo(&s.Priority, d.Priority)
	setTo(&s.Owner, d.Owner)
	setTo(&s.Lane, d.Lane)
	if d.Blockers != nil {
		s.Blockers = slices.Clone(*d.Blockers)
	}
	if d.Labels != nil {
		s.Labels = slices.Clone(*d.Labels)
	}
	if d.Pages != nil {
		s.Pages = slices.Clone(*d.Pages)
	}
}

// setTo sets *field to *v when v is non-nil.
func setTo[T any](field *T, v *T) {
	if v != nil {
		*field = *v
	}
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

// UnitBlockerSatisfied reports whether blocker no longer holds up unit: as
// BlockerSatisfied, but when either is Jam's own, only when blocker is done:
// a canceled blocker still blocks, until a person removes it from unit's
// blockers or reopens it (work-unit-stream.md#the-state).
func UnitBlockerSatisfied(unit, blocker UnitState, canceledSatisfies bool) bool {
	return BlockerSatisfied(blocker, canceledSatisfies && !unit.Own() && !blocker.Own())
}

// CutoverOf is the unit.cutover that makes s, a tracker-backed unit as the
// last resync left it, Jam's own (work-cutover.md#each-unit). p are its
// project's label prefixes; owner gives an owner: label's name as the owner
// it names, session:<name> or user:<name> ("" = neither: the label stays);
// page gives a page: label's page label as the id of the page it names, by
// book_page_aliases ("" = none: the label stays); project is the project of
// the first unit s blocks, for a unit with none.
func CutoverOf(s UnitState, p LabelPrefixes, owner, page func(name string) string, project ident.ID) UnitCutoverData {
	p.Dispatch, p.Class = cmp.Or(p.Dispatch, "dispatch:"), cmp.Or(p.Class, "class:")
	d := UnitCutoverData{Key: s.Key(), Status: s.Status}
	switch s.Status {
	case UnitReady:
		d.Status = UnitTodo
	case UnitUnmapped:
		d.Status = UnitBacklog
	}
	attended := p.Class + "attended"
	pageOf := func(l string) string {
		name, ok := strings.CutPrefix(l, PageLabelPrefix)
		if !ok || page == nil {
			return ""
		}
		return page(name)
	}
	for _, l := range s.Labels {
		switch {
		case l == attended:
			d.Lane = LaneAttended
		case strings.HasPrefix(l, p.Dispatch):
			if d.Lane == "" {
				d.Lane = LaneAutonomous
			}
		case strings.HasPrefix(l, "owner:") && d.Owner == "" && owner != nil && owner(strings.TrimPrefix(l, "owner:")) != "":
			d.Owner = owner(strings.TrimPrefix(l, "owner:"))
		case pageOf(l) != "":
			if id := pageOf(l); !slices.Contains(d.Pages, id) {
				d.Pages = append(d.Pages, id)
			}
		default:
			d.Labels = append(d.Labels, l)
		}
	}
	if s.Project == "" {
		d.Project = project
	}
	return d
}

// PageLabelPrefix starts a tracker label that names a book page by its old
// label (page:arch/usage/jam/books), which a unit's cutover turns into one of
// its pages.
const PageLabelPrefix = "page:"

// ErrUnitRefused is an append's or a creation's answer when Jam refuses the
// change (work-unit-stream.md#events), and appends nothing.
var ErrUnitRefused = errors.New("refused")

// UnitChecks are what CheckUnitEvent reads beyond the unit itself.
type UnitChecks struct {
	// Unit is another unit, by id.
	Unit func(id ident.ID) (UnitState, bool)
	// Owner reports whether owner (user:<name> or session:<name>) is a member
	// or a standing session of project; nil: none is.
	Owner func(project ident.ID, owner string) bool
}

// CheckUnitEvent reports whether ev may be applied to s, the unit's state
// before it (for a unit.created, a state with only the new unit's id): an
// error wrapping ErrUnitRefused when it is a creation, an edit or a move that
// names a parent or a blocker that isn't a live unit, makes the unit its own
// ancestor or its own blocker, or gives a priority, a lane, a status, an
// owner or labels the state doesn't allow (work-unit-stream.md#events and
// #the-state). It refuses an edit or a move of a tracker-backed unit, whose
// tracker would never hear of it; a tracker's event, or a second cutover, on
// a unit of Jam's own (#storage: none is appended after its unit.cutover);
// and a cutover of a unit with no issue, or to a key, status, lane or owner
// the state doesn't allow. A store calls it before appending ev.
func CheckUnitEvent(s UnitState, ev UnitEvent, c UnitChecks) error {
	refuse := func(format string, args ...any) error {
		return fmt.Errorf("unit %s: %s: %w", s.Key(), fmt.Sprintf(format, args...), ErrUnitRefused)
	}
	switch d := ev.Data.(type) {
	case UnitCreatedData:
		if d.Key == "" {
			return nil // a tracker-backed unit's: its adapter's
		}
		if d.Title == "" {
			return fmt.Errorf("unit %s: no title: %w", d.Key, ErrUnitRefused)
		}
		f := d.UnitFields
		return checkUnitFields(s.ID, d.Key, d.Project, c, &d.Parent, &f.Blockers, &f.Priority, &f.Labels, &f.Pages, &f.Owner, &f.Lane, &f.Status)
	case UnitEditedData:
		if !s.Own() {
			return refuse("only a unit of Jam's own is edited in Jam; its tracker backs this one")
		}
		return checkUnitFields(s.ID, s.Key(), s.Project, c, d.Parent, d.Blockers, d.Priority, d.Labels, d.Pages, d.Owner, d.Lane, nil)
	case StatusMovedData:
		if !s.Own() {
			return refuse("only a unit of Jam's own is moved in Jam; its tracker backs this one")
		}
		if !slices.Contains(UnitStatuses, d.Status) {
			return refuse("status %q isn't one of %v", d.Status, UnitStatuses)
		}
	case UnitCutoverData:
		switch {
		case s.Own():
			return refuse("it is Jam's own already")
		case s.Ref == nil:
			return refuse("no tracker issue backs it")
		case d.Key == "" || d.Status == "":
			return refuse("a cutover needs a key and a status")
		}
		project := cmp.Or(s.Project, d.Project)
		// Its labels are its issue's, as they were, and its pages theirs: a limit doesn't refuse them.
		return checkUnitFields(s.ID, s.Key(), project, c, nil, nil, nil, nil, nil, &d.Owner, &d.Lane, &d.Status)
	case IssueObservedData, IssueGoneData, IssueBackData, UnitMovedData, PushStartedData, PushFailedData:
		if s.Own() {
			return refuse("it is Jam's own: no tracker event applies to it (%s)", ev.Kind)
		}
	}
	return nil
}

// checkUnitFields checks the fields a creation or an edit gives (nil: not
// given) of unit id, keyed key, in project.
func checkUnitFields(id ident.ID, key string, project ident.ID, c UnitChecks, parent *ident.ID, blockers *[]ident.ID, priority *int, labels *[]string, pages *[]string, owner *string, lane *UnitLane, status *UnitStatus) error {
	refuse := func(format string, args ...any) error {
		return fmt.Errorf("unit %s: %s: %w", cmp.Or(key, string(id)), fmt.Sprintf(format, args...), ErrUnitRefused)
	}
	live := func(u ident.ID) (UnitState, bool) {
		if c.Unit == nil {
			return UnitState{}, false
		}
		st, ok := c.Unit(u)
		return st, ok && st.Gone != GoneDeleted
	}
	if parent != nil && *parent != "" {
		if *parent == id {
			return refuse("it can't be its own parent")
		}
		if _, ok := live(*parent); !ok {
			return refuse("parent %s isn't a live unit", *parent)
		}
		seen := map[ident.ID]bool{}
		for p := *parent; p != "" && !seen[p]; {
			if p == id {
				return refuse("parent %s would make it its own ancestor", *parent)
			}
			seen[p] = true
			st, _ := live(p)
			p = st.Parent
		}
	}
	if blockers != nil {
		for _, b := range *blockers {
			if b == id {
				return refuse("it can't block itself")
			}
			if _, ok := live(b); !ok {
				return refuse("blocker %s isn't a live unit", b)
			}
		}
	}
	if priority != nil && (*priority < 0 || *priority > 4) {
		return refuse("priority %d isn't 0 (none) to 4 (low)", *priority)
	}
	if lane != nil && *lane != "" && *lane != LaneAutonomous && *lane != LaneAttended {
		return refuse("lane %q isn't %s, %s, or none", *lane, LaneAutonomous, LaneAttended)
	}
	if status != nil && *status != "" && !slices.Contains(UnitStatuses, *status) {
		return refuse("status %q isn't one of %v", *status, UnitStatuses)
	}
	if owner != nil && *owner != "" && (c.Owner == nil || !c.Owner(project, *owner)) {
		return refuse("owner %q isn't a member or a standing session of its project", *owner)
	}
	if labels != nil {
		if len(*labels) > MaxUnitLabels {
			return refuse("%d labels: a unit has at most %d", len(*labels), MaxUnitLabels)
		}
		for _, l := range *labels {
			if len(l) > MaxUnitLabelBytes {
				return refuse("label %.20q… is %d bytes: a label is at most %d", l, len(l), MaxUnitLabelBytes)
			}
		}
	}
	// A page id that names no page stays: a page can go, and its id with it.
	if pages != nil {
		if len(*pages) > MaxUnitPages {
			return refuse("%d pages: a unit names at most %d", len(*pages), MaxUnitPages)
		}
		for _, id := range *pages {
			if !unitPageID.MatchString(id) {
				return refuse("page %.40q isn't a page id: p, then at most %d lowercase letters and digits", id, MaxUnitPageIDBytes-1)
			}
		}
	}
	return nil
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
	Busy         bool      // only units with a claim or a current worker
	Lane         *UnitLane // "" selects the units with none
	Parent       ident.ID  // only the children of this unit
	Owner        string    // user:<name> or session:<name>
	Labels       []string  // only units with every one of these labels
	Page         string    // only units whose pages name this page id
	Limit        int       // at most this many units, the oldest (<= 0: all); Match ignores it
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
		!f.UpdatedSince.IsZero() && s.Updated.Before(f.UpdatedSince),
		f.Lane != nil && s.Lane != *f.Lane,
		f.Parent != "" && s.Parent != f.Parent,
		f.Owner != "" && s.Owner != f.Owner:
		return false
	}
	for _, l := range f.Labels {
		if !slices.Contains(s.Labels, l) {
			return false
		}
	}
	if f.Page != "" && !slices.Contains(s.Pages, f.Page) {
		return false
	}
	if f.Busy {
		_, working := s.CurrentWorker()
		return s.Claim != nil || working
	}
	return true
}

// UnitKeyPrefixes gives a project's key-prefix (its work block's), the
// prefix of the keys UnitStore.Create mints for it (ok=false: none).
type UnitKeyPrefixes func(project ident.ID) (prefix string, ok bool)

// KeyPrefixUse is which units have keys of the form <prefix>-<n> (their
// keys, issue keys or aliases): the projects they are in, sorted, and the
// highest n. The next unit Create mints with the prefix is Last+1.
type KeyPrefixUse struct {
	Projects []ident.ID
	Last     int64
}

// unitKeyPrefix matches a project's key-prefix.
var unitKeyPrefix = regexp.MustCompile(`^[A-Z][A-Z0-9]{0,9}$`)

// keyOfNumber matches a key of the form <PREFIX>-<n>, as migration 0045's
// key_number reads it.
var keyOfNumber = regexp.MustCompile(`^[A-Z][A-Z0-9]*-([1-9][0-9]{0,17})$`)

// keyNumber is the number in key when it is <PREFIX>-<n> (0 otherwise): a
// units row's key_number.
func keyNumber(key string) int64 {
	m := keyOfNumber.FindStringSubmatch(key)
	if m == nil {
		return 0
	}
	n, err := strconv.ParseInt(m[1], 10, 64)
	if err != nil {
		return 0
	}
	return n
}

// unitKeyNumber is the number in key when it is prefix-<n> (0 otherwise).
func unitKeyNumber(key, prefix string) int64 {
	if !strings.HasPrefix(key, prefix+"-") {
		return 0
	}
	return keyNumber(key)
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
	// Create mints a unit with the project's next key (UnitKeyPrefixes) and appends its unit.created, by actor.
	Create(ctx context.Context, project ident.ID, f UnitFields, actor string) (UnitState, error)
	// CreateRef mints a tracker-backed unit and appends its unit.created; with a ref, it returns
	// the live unit that already holds it. The adapters' create, until the removal release.
	CreateRef(ctx context.Context, project ident.ID, ref *UnitRef, reference bool) (UnitState, error)
	Unit(id ident.ID) (UnitState, bool)
	UnitByKey(key string) (UnitState, bool)                   // by its key or an alias
	KeyPrefixUse(prefix string) KeyPrefixUse                  // the units whose keys have prefix
	UnitByRef(connection, key string) (UnitState, bool)       // the tracker path's
	UnitByIssue(connection, issueID string) (UnitState, bool) // by the tracker's own id
	UnitByLog(log ident.ID) (UnitState, bool)                 // by its work log's channel id (the newest unit's, should two hold it)
	// List selects by project, connection, statuses, dispatch, reference, gone, lane, parent,
	// owner, labels, page, updated since, and busy.
	List(f UnitFilter) []UnitState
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
	// UpdateOutboxRow saves row's attempts, clock_from, held, next_at, done_at, failed_at and error,
	// unless the row is done or failed already.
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
	move := func(st string) tracker.Op { o := op; o.Status = status.BoardRole(st); return o }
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

package jam

import (
	"time"

	"github.com/aethons-tools/cove/internal/ident"
)

// Phase is the supervisor-owned lifecycle of a managed cove. Only the supervisor
// writes it (via raise/teardown/reconcile); it is never set from a cove-reported
// value.
type Phase string

const (
	PhaseRaising     Phase = "raising"     // Launcher.Raise called, not yet confirmed Live
	PhaseLive        Phase = "live"        // running and leased; Activity is meaningful
	PhaseTerminating Phase = "terminating" // teardown decided (Done or Lost); Launcher.Teardown in flight
	PhaseGone        Phase = "gone"        // torn down + deregistered (terminal)
	PhaseLost        Phase = "lost"        // reconciler declared dead (lease expired + Probe dead) → Terminating
	PhaseIdled       Phase = "idled"       // paused; intentionally idle — lease-reaping suspended
	PhaseRecovering  Phase = "recovering"  // its studio died (Lost, or the agent exited without end); the supervisor re-raises it under the same id, state kept
)

// Activity is cove-reported and only meaningful while Phase == Live. The
// supervisor records what the cove says it is doing; the only phase effect of a
// report is ActivityDone ⇒ PhaseTerminating.
type Activity string

const (
	ActivityRunning Activity = "running"
	ActivityWaiting Activity = "waiting"
	ActivityBlocked Activity = "blocked"
	ActivityDone    Activity = "done"
	ActivityHolding Activity = "holding" // turn ended, background tasks outstanding: wakeable, never paused or reaped
)

// Lease records which Jam process owns an Instance and until when. Past
// Expiry, any process may steal it (the holder is presumed dead). This is also
// the reconnect handoff for the later gRPC-stream slice.
type Lease struct {
	Holder string    `json:"holder"`
	Expiry time.Time `json:"expiry"`
}

// Instance is the runtime record of one managed cove, keyed by the roster
// Actor's id. Identity (token, grants, expiry) lives on the Actor; this is the
// operational half (location, status, lease). It has no slice/map fields, so a
// value copy is a full copy.
type Instance struct {
	ActorID          string    `json:"actor_id"`
	Project          string    `json:"project"`
	Role             string    `json:"role"`
	Unit             string    `json:"unit,omitempty"`
	UnitID           ident.ID  `json:"unit_id,omitempty"`      // the unit's wrk_ id, set at the raise (work-unit-stream.md#identity); "" = none (a manual raise, or one from before units)
	UnitTitle        string    `json:"unit_title,omitempty"`   // the unit's issue title, as the Requisitioner raised it with; "" = none (a manual raise)
	UnitURL          string    `json:"unit_url,omitempty"`     // the unit's issue URL, as the Requisitioner raised it with; "" = none
	Owner            string    `json:"owner,omitempty"`        // personal session: the owning user's name; "" otherwise
	OwnerID          ident.ID  `json:"owner_id,omitempty"`     // personal session: the owning user; "" otherwise (or a pre-registry instance)
	Name             string    `json:"name,omitempty"`         // standing session: its declared name; "" otherwise
	SessionKind      string    `json:"session_kind,omitempty"` // "ephemeral" | "standing" | "personal"; "" = ephemeral (plain string: Jam does not import allocator)
	Backend          string    `json:"backend,omitempty"`      // populated by the real launcher (later slice)
	Manager          string    `json:"manager,omitempty"`      // the manager that raised it (fleet); "" = raised before managers, routed to local
	Location         string    `json:"location,omitempty"`     // opaque handle from Launcher.Raise
	Phase            Phase     `json:"phase"`
	Activity         Activity  `json:"activity,omitempty"`
	Lease            Lease     `json:"lease"`
	LaunchSecretHash string    `json:"launch_secret_hash,omitempty"` // hash of the per-instance launch secret (COV-153)
	RaisedAt         time.Time `json:"raised_at"`
	LastSeen         time.Time `json:"last_seen"`
	WaitingSince     time.Time `json:"waiting_since,omitempty"`    // set when Activity enters Waiting (B1)
	CollabResumedAt  time.Time `json:"collab_resumed_at,omitzero"` // the last collaboration wake (ResumeForCollab), which keeps WaitingSince: wake-on gives it its own warm window before pausing again
	WaitSeq          int64     `json:"wait_seq,omitempty"`         // wake-on baseline (squawk log append Seq): set to the log tail at raise and on entering Running, advanced by the wake-on engine past each reply it wakes the cove for, kept on entering Waiting; a reply wakes iff its Seq > this. Old persisted wait_cursor (pre-Seq) is ignored, defaulting to 0 — safe on ephemeral coves (wakes on anything after 0).
	CommitSeq        int64     `json:"commit_seq,omitempty"`       // durable inbox consume offset, as the append-order Seq of the last squawk the cove has committed as processed; the ordering key for AdvanceCommitCursor and read anchor=cursor. Set at raise to the log tail, advanced by /squawks/commit. Old persisted commit_seq-less stores default to 0 (read-from-start) — harmless on ephemeral coves.
	CommitCursor     string    `json:"commit_cursor,omitempty"`    // the committed message id — CommitSeq's id, kept for the commit/read response echo so callers get an id back with no seq→id reverse lookup. A deliberate denormalization: always kept in lockstep with CommitSeq by AdvanceCommitCursor. NOT itself compared for ordering (see CommitSeq). Old persisted commit_cursor id loads fine.
	EscalationTier   int       `json:"escalation_tier,omitempty"`  // last-pinged tier index; meaningful only when TierPingedAt is non-zero
	TierPingedAt     time.Time `json:"tier_pinged_at,omitempty"`   // when EscalationTier was pinged; zero = no escalation open
	// EscalationAsked: the session called escalate (asked for a person) since
	// it was last woken — it opens an escalation while it waits, like a
	// needs-input report (intercom slice 4). Cleared when a turn starts.
	EscalationAsked bool `json:"escalation_asked,omitempty"`
	// OpenAsks is how many open asks the session has in live channels
	// (intercom asks; Supervisor.SetOpenAsks). It asks for a person while > 0.
	OpenAsks           int           `json:"open_asks,omitempty"`
	Mission            string        `json:"mission,omitempty"`             // agent-declared end goal or standing order, one line (NormalizeStatusLine); "" = none
	Focus              string        `json:"focus,omitempty"`               // agent-declared one line saying what it is on now (NormalizeStatusLine); "" = none
	FocusBy            string        `json:"focus_by,omitempty"`            // who set Focus: intercom.ByAssistant (the session assistant) or "" (the agent)
	EscalationCategory string        `json:"escalation_category,omitempty"` // cove-declared block category; "" = default chain
	LastNagAt          time.Time     `json:"last_nag_at,omitempty"`         // personal session: when wake-on last nagged the owner about this Waiting period; zero = not yet
	Nags               int           `json:"nags,omitempty"`                // personal session: idle nags sent this Waiting period
	Egress             string        `json:"egress,omitempty"`              // EgressFingerprint of the egress policy the cove is running under; "" = unknown (raised before this was recorded) — the supervisor re-applies once
	Connector          string        `json:"connector,omitempty"`           // snippet.Fingerprint of the connector the cove last reported applying to an agent spawn; "" = never reported (an older image, or no turn yet)
	EgressFailures     int           `json:"egress_failures,omitempty"`     // consecutive failed egress re-applies; at egressMaxFailures the supervisor tears the cove down
	Kit                KitRef        `json:"kit,omitzero"`                  // the kit image the cove was raised with; GET /context keeps its build-args and egress ceiling
	KitChain           []KitRef      `json:"kit_chain,omitempty"`           // the chain the image was built from (id+version per link, root first, the kit itself last); nil when unchained or raised before this was recorded
	ImageTag           string        `json:"image_tag,omitempty"`           // the image tag the launcher ran the cove under (ImageTagger); "" = unknown (raised before this was recorded, or a launcher that cannot name it)
	KitDraft           *KitDraftRef  `json:"kit_draft,omitempty"`           // a draft studio: the kit and draft tree it runs (Kit is then that kit at v0); its tree stays GC-live while the instance exists
	KitDraftImage      string        `json:"kit_draft_image,omitempty"`     // a draft studio: the id of the image it runs; its image facts are read by it, never by the moving draft ImageTag
	TurnEndedAt        time.Time     `json:"turn_ended_at,omitempty"`       // when the cove last left Running for Holding/Waiting
	IdleDeadline       time.Time     `json:"idle_deadline,omitempty"`       // armed at turn end from IdleOverride or the role's idle timeout; zero = none armed
	IdleOverride       *IdleOverride `json:"idle_override,omitempty"`       // the cove's own idle-timeout override (PUT /idle)
	Warm               KeepWarm      `json:"warm,omitzero"`                 // the keep-warm schedule, armed at turn end when the role keeps the cache warm; zero = none
	Alarms             []Alarm       `json:"alarms,omitempty"`              // the cove's alarms (alarm_* tools)
	Exposures          []Exposure    `json:"exposures,omitempty"`           // ports the session exposed as studio previews; cleared by Raise
	EndRequested       *EndRequest   `json:"end_requested,omitempty"`       // the cove asked to end (POST /end); wake-on tears it down once Waiting
	KeptProcesses      int           `json:"kept_processes,omitempty"`      // processes the cove keeps running across turns (PUT /kept); while any run, a waiting session isn't paused
	MessagesMuted      bool          `json:"messages_muted,omitempty"`      // new messages don't wake the session (PUT /mute); cleared when its next turn starts
	Report             *TicketReport `json:"report,omitempty"`              // the session's last ticket report (POST /report, or blocked by wake-on)
	TurnProtocol       int           `json:"turn_protocol,omitempty"`       // the turn protocol the cove last fetched its context with (GET /context); 0 = legacy
	Recoverable        bool          `json:"recoverable,omitempty"`         // raised since recovery existed: a crash re-raises it (PhaseRecovering) instead of ending it
	RaisePrompt        string        `json:"raise_prompt,omitempty"`        // the prompt it was raised with, kept so a recovery can re-raise it
	Recovery           *Recovery     `json:"recovery,omitempty"`            // set while PhaseRecovering: when its studio died and the next re-raise attempt
	TeardownSince      time.Time     `json:"teardown_since,omitzero"`       // when its teardown began (the first Supervisor.Teardown of it); zero = none begun
	TeardownError      string        `json:"teardown_error,omitempty"`      // the last failed teardown attempt's error; "" = none failed
}

// Recovery is a recovering session's re-raise state.
type Recovery struct {
	Since    time.Time `json:"since"`              // when its studio died
	Next     time.Time `json:"next"`               // the next re-raise attempt
	Attempts int       `json:"attempts,omitempty"` // failed re-raises so far
	Reason   string    `json:"reason,omitempty"`   // why it is recovering ("lost", "agent exited")
	// InPlace: an upgrade's restart, re-raised only on its own manager; one
	// that would move waits (wouldMoveError) rather than drop its state.
	InPlace bool `json:"inPlace,omitempty"`
	// Held is why an in-place recovery waits rather than move (wouldMoveError's
	// reason, "m1 is not in role dev's placement"), shown on its card and in
	// attention; "" when it isn't held. Deferred is why its last re-raise was
	// put off (held, or waiting on infrastructure), logged only when it changes.
	Held     string `json:"held,omitempty"`
	Deferred string `json:"deferred,omitempty"`
}

// InstanceCounter counts live instances in a Store — the slice-1 capacity signal
// consumed by the Allocator. It counts globally (all non-Gone instances),
// preserving the Requisitioner's prior max-concurrent semantics; per-(project, role)
// counting is a deliberate later change. Its method set structurally satisfies
// allocator.Counter without importing that package.
type InstanceCounter struct{ Store Store }

func (c InstanceCounter) LiveCount(project, role string) int {
	n := 0
	for _, i := range c.Store.ListInstances() {
		if i.Phase != PhaseGone {
			n++
		}
	}
	return n
}

// LiveEphemeral counts the live ephemeral (ticket) instances across every
// project — the Jam-wide cap's count without a ledger. Standing and personal
// sessions don't count.
func (c InstanceCounter) LiveEphemeral() int {
	n := 0
	for _, i := range c.Store.ListInstances() {
		if i.Phase != PhaseGone && !IsResident(i.SessionKind) {
			n++
		}
	}
	return n
}

// IsLive reports whether a specific actor currently holds a live instance — used
// by the Allocator's reconcile sweep to tell a real session from a leaked
// (dangling) reservation. Live iff the instance exists and is not PhaseGone
// (reservationID == actorID).
func (c InstanceCounter) IsLive(actorID string) bool {
	i, ok := c.Store.GetInstance(actorID)
	return ok && i.Phase != PhaseGone
}

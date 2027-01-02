package wakeon

import (
	"fmt"
	"time"

	"github.com/aethons-tools/cove/internal/jam"
	"github.com/aethons-tools/cove/internal/jam/condition"
)

// NotWakingKind is the condition kind open for each standing session that
// has had a message waiting past its wake-on baseline (WaitSeq) for
// Config.NotWakingAfter without running a turn (COV-440): its wakes aren't
// reaching it. The key's subject is project/role/name.
const NotWakingKind = "standing.not-waking"

// DefaultNotWakingAfter is runtime.wake.not-waking-after when unset.
const DefaultNotWakingAfter = 15 * time.Minute

// notWakingEvery is how often the check runs at most: ticks come with every
// kick, and an open condition is written back on each Raise.
const notWakingEvery = time.Minute

// SetNotWaking reports standing sessions that stop waking into t (see
// NotWakingKind); off while t is nil. With Config.NotWakingAfter 0 the check
// is off and clears any open condition of the kind.
// Detection only: nothing here restarts or wakes a session.
func (e *Engine) SetNotWaking(t *condition.Tracker) { e.notWaking = t }

// checkNotWaking raises NotWakingKind for each standing session in insts
// the engine would wake (live or paused, waiting or holding) that has had a
// waking message past its WaitSeq for NotWakingAfter, and clears every other
// open one. The wait runs from the later of the message's time and when this
// engine first saw the session with a waking message, so a message that
// becomes wakeable late (after a recovery, a Resume, or a Jam restart) gets
// its full wait before it counts. A turn moves WaitSeq to the log tail, so it
// clears the session's condition; so does the session going away, ending,
// recovering, or muting its messages (its own choice). A condition already
// open (say, loaded at a restart) stays open while the session still has a
// waking message. With the check off (NotWakingAfter 0), every open one is
// cleared.
func (e *Engine) checkNotWaking(insts []jam.Instance) {
	if e.notWaking == nil {
		return
	}
	now := e.now()
	if now.Sub(e.notWakingAt) < notWakingEvery {
		return
	}
	e.notWakingAt = now
	after := e.cfg.NotWakingAfter
	open := map[string]bool{}
	seen := map[string]time.Time{}
	for _, inst := range insts {
		if after <= 0 || !notWakingCandidate(inst) {
			continue
		}
		var oldest time.Time
		for _, m := range e.replies(inst) {
			if !m.At.IsZero() && (oldest.IsZero() || m.At.Before(oldest)) {
				oldest = m.At
			}
		}
		if oldest.IsZero() {
			continue
		}
		first, ok := e.notWakingSeen[inst.ActorID]
		if !ok {
			first = now
		}
		seen[inst.ActorID] = first
		name := inst.Project + "/" + inst.Role + "/" + inst.Name
		key := condition.Key(NotWakingKind, name)
		since := oldest
		if first.After(since) {
			since = first
		}
		if now.Sub(since) < after && !e.notWaking.IsOpen(key) {
			continue
		}
		open[key] = true
		e.notWaking.Raise(condition.Condition{Key: key, Severity: condition.Warning,
			Summary: fmt.Sprintf("standing session %s has messages waiting and hasn't woken", name),
			Detail: fmt.Sprintf("session %s: oldest waiting message from %s (over %s); phase %s, activity %s",
				inst.ActorID, oldest.UTC().Format(time.RFC3339), after, inst.Phase, inst.Activity),
			Fix: "check the session's studio and its stream in Sessions; reset or upgrade the standing session if it stays stuck"})
	}
	e.notWakingSeen = seen
	for _, key := range e.notWaking.OpenKeys(NotWakingKind) {
		if !open[key] {
			e.notWaking.Clear(key)
		}
	}
}

// notWakingCandidate reports whether inst is a standing session in a state
// the engine wakes on a reply: live or paused, waiting or holding, not
// asked to end and not muted.
func notWakingCandidate(inst jam.Instance) bool {
	return inst.SessionKind == jam.SessionKindStanding &&
		(inst.Phase == jam.PhaseLive || inst.Phase == jam.PhaseIdled) &&
		(inst.Activity == jam.ActivityWaiting || inst.Activity == jam.ActivityHolding) &&
		inst.EndRequested == nil && !inst.MessagesMuted
}

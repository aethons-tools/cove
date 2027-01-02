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
// NotWakingKind); off while t is nil or Config.NotWakingAfter is 0.
// Detection only: nothing here restarts or wakes a session.
func (e *Engine) SetNotWaking(t *condition.Tracker) { e.notWaking = t }

// checkNotWaking raises NotWakingKind for each standing session in insts
// whose oldest waking message past its WaitSeq is NotWakingAfter old, and
// clears every other open one. A turn moves WaitSeq to the log tail, so it
// clears the session's condition; so does the session going away, ending,
// or muting its messages. A muted session is never flagged: its messages
// don't wake it by its own choice.
func (e *Engine) checkNotWaking(insts []jam.Instance) {
	after := e.cfg.NotWakingAfter
	if e.notWaking == nil || after <= 0 {
		return
	}
	now := e.now()
	if now.Sub(e.notWakingAt) < notWakingEvery {
		return
	}
	e.notWakingAt = now
	open := map[string]bool{}
	for _, inst := range insts {
		if inst.SessionKind != jam.SessionKindStanding || ending(inst) || inst.EndRequested != nil ||
			inst.MessagesMuted || inst.Activity == jam.ActivityRunning {
			continue
		}
		var oldest time.Time
		for _, m := range e.replies(inst) {
			if !m.At.IsZero() && (oldest.IsZero() || m.At.Before(oldest)) {
				oldest = m.At
			}
		}
		if oldest.IsZero() || now.Sub(oldest) < after {
			continue
		}
		name := inst.Project + "/" + inst.Role + "/" + inst.Name
		key := condition.Key(NotWakingKind, name)
		open[key] = true
		e.notWaking.Raise(condition.Condition{Key: key, Severity: condition.Warning,
			Summary: fmt.Sprintf("standing session %s has messages waiting and hasn't woken", name),
			Detail: fmt.Sprintf("session %s: oldest waiting message from %s (over %s); phase %s, activity %s",
				inst.ActorID, oldest.UTC().Format(time.RFC3339), after, inst.Phase, inst.Activity),
			Fix: "check the session's studio and its stream in Sessions; reset or upgrade the standing session if it stays stuck"})
	}
	for _, key := range e.notWaking.OpenKeys(NotWakingKind) {
		if !open[key] {
			e.notWaking.Clear(key)
		}
	}
}

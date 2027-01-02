package jam

import (
	"fmt"

	"github.com/aethons-tools/cove/internal/jam/condition"
)

// StandingCrashloopKind is the condition kind open for a standing session
// that keeps failing to start (standing.crashloop:<session>).
const StandingCrashloopKind = "standing.crashloop"

// StandingCrashloopAfter is how many failed starts in a row open
// standing.crashloop.
const StandingCrashloopAfter = 3

// StandingCrashloopConditions opens standing.crashloop:<session> for each
// session in the standing-session map whose starts (the standing
// reconciler's failed raises, by session id) failed StandingCrashloopAfter
// times in a row, and clears every other open one: a session that started,
// or was dismissed. It drops the streaks of sessions no longer in the map.
// Fixed texts: the session's project, role and name, never the raise error.
// The key is condition.Key's form of the session id (lowercased, '_' → '-'),
// so Detail and Fix carry the raw id, which Jam's log names.
// Every RunConfigChecks round calls it.
func StandingCrashloopConditions(store Store, starts *FailStreaks, t *condition.Tracker) {
	refs := map[string]StandingSessionRef{}
	for _, r := range store.ListStandingSessions() {
		refs[r.SessionID] = r
	}
	var open []condition.Condition
	for id, n := range starts.retain(func(id string) bool { _, ok := refs[id]; return ok }) {
		if n < StandingCrashloopAfter {
			continue
		}
		r := refs[id]
		project := string(r.ProjectID)
		if e, ok := store.Resolve(r.ProjectID); ok {
			project = e.Name
		}
		open = append(open, condition.Condition{Key: condition.Key(StandingCrashloopKind, id), Severity: condition.Warning,
			// The summary stays fixed while the session keeps failing: it is a
			// label of jam_attention_condition, so a changing count would
			// re-alert on every failure. The count goes in Detail.
			Summary: fmt.Sprintf("standing session %s/%s/%s keeps failing to start", project, r.Role, r.Name),
			Detail:  fmt.Sprintf("session %s failed to start %d times in a row; the standing reconciler backs off longer after each failed attempt", id, n),
			Fix:     fmt.Sprintf("find the cause in Jam's log (standing: raise failed, id %s), fix it, then jam standing reset --project %s --role %s %s if its state is at fault", id, project, r.Role, r.Name)})
	}
	t.Reconcile(StandingCrashloopKind, open)
}

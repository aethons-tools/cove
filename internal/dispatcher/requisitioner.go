// Package dispatcher is the Requisitioner (Jam's resident intake; the package
// keeps its pre-rename name): an always-on loop that turns a project's ready
// units into managed-cove raises (Units), admitting each raise through the
// Allocator (Jam's capacity authority) rather than counting instances
// against a cap itself. It lives outside internal/jam core and is wired from
// cmd/jam.
package dispatcher

import (
	"context"
	"time"

	"github.com/aethons-tools/cove/internal/allocator"
	"github.com/aethons-tools/cove/internal/jam"
)

// Raiser is the supervisor's raise entrypoint (satisfied by *jam.Supervisor).
type Raiser interface {
	Raise(ctx context.Context, spec jam.RaiseSpec) (jam.Instance, string, string, error)
}

// Registry reads the durable Instance registry (satisfied by jam.Store).
type Registry interface {
	GetInstance(actorID string) (jam.Instance, bool)
	ListInstances() []jam.Instance
}

// Admitter is Jam's capacity authority: the Requisitioner no longer counts
// instances against a cap itself. Satisfied by *allocator.Allocator.
type Admitter interface {
	// Grant atomically admits and reserves a slot for req's (project, role) — the
	// OCC admission gate. The Requisitioner always asks for an ephemeral session. It
	// returns true when a slot was reserved (the caller must then compensate with
	// RecordRelease on any later failure), false when at capacity, and an error on
	// store trouble.
	Grant(ctx context.Context, req allocator.Request) (bool, error)
	// RecordRelease frees a slot Grant reserved (compensation for a post-grant
	// failure); a failure is logged, never fatal.
	RecordRelease(ctx context.Context, project, role, reservationID string) error
}

const defaultPollInterval = 30 * time.Second

// turnEndProtocol tells a ticket studio how it finishes (see
// the architecture book's turn-end.md#reporting-a-ticket): it owns its branch and PR
// through merge, reports the ticket's state with `report`, and ends with
// `end` only once its work has landed; when stuck it waits for people rather
// than exiting. The cove's agent wrapper reads no result file.
const turnEndProtocol = `---
Your task is described above. Do the work in this repository: make the changes and run the project's tests.
You own this ticket through merge:
- Work on a branch, push it, and open a pull request yourself (gh pr create).
- Use the intercom ` + "`report`" + ` tool to keep the ticket's state current: in-review with the PR link once it is up, needs-input with your question when you are blocked on a person, blocked if you cannot proceed, done once it has merged.
- While the PR is open, set an alarm (` + "`alarm_set`" + `) whose gate checks the PR (new review comments, failing CI, branch behind main, merged) so you are woken only when there is something to do; address review comments and keep the branch mergeable.
- Call ` + "`end`" + ` only once your work has landed (merged, reported done). Never end with work that is not pushed.
If you need a person, ` + "`call_in`" + ` them into your channel (or ` + "`send`" + ` to them) and end your turn: their reply wakes you. If you are stuck, report needs-input or blocked and wait; escalation brings people to you.`

// logHistory tells a ticket session its unit's work log holds the ticket's
// history — an earlier session's reports, people's replies — and how to read
// it (the architecture book's work-log-history.md). %s is the unit key.
const logHistory = "If this ticket was worked before, its log `work:%[1]s` holds that history (earlier sessions' reports, people's replies): read it from the start with the intercom `read` tool and `channel: work:%[1]s`."

type discard struct{}

func (discard) Write(p []byte) (int, error) { return len(p), nil }

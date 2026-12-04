package agentrun

import (
	"fmt"
	"slices"
	"strings"
	"sync"

	"github.com/aethons-tools/cove/internal/studioagent"
)

// wakeBox holds the reasons of Wakes not yet delivered to the agent. Wakes
// coalesce (one resume prompt answers all of them), so reasons are merged —
// never dropped — and drained by the delivery that answers them. A bare Wake
// (an older Jam) is recorded as the legacy marker, so an empty take means the
// signal was already answered.
type wakeBox struct {
	mu       sync.Mutex
	pending  []studioagent.WakeReason
	inflight []studioagent.WakeReason // the last take, until restored or replaced
	sig      chan struct{}            // cap 1
}

// legacyWake stands in for a Wake that carried no reasons; it renders as the
// session kind's usual prompt.
var legacyWake = studioagent.WakeReason{}

func newWakeBox() *wakeBox { return &wakeBox{sig: make(chan struct{}, 1)} }

// post merges rs (dropping exact duplicates) and signals.
func (b *wakeBox) post(rs []studioagent.WakeReason) {
	if len(rs) == 0 {
		rs = []studioagent.WakeReason{legacyWake}
	}
	b.mu.Lock()
	b.merge(rs)
	b.mu.Unlock()
	b.repost()
}

// merge appends rs to pending, dropping exact duplicates. Caller holds mu.
func (b *wakeBox) merge(rs []studioagent.WakeReason) {
	for _, r := range rs {
		if !slices.Contains(b.pending, r) {
			b.pending = append(b.pending, r)
		}
	}
}

// repost signals without adding reasons (a coalesced wake handed to the
// post-exit wait).
func (b *wakeBox) repost() {
	select {
	case b.sig <- struct{}{}:
	default:
	}
}

func (b *wakeBox) signal() <-chan struct{} { return b.sig }

// has reports whether any reasons are pending, i.e. a signal still needs
// answering.
func (b *wakeBox) has() bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	return len(b.pending) > 0
}

// hasKind reports whether a pending reason is of kind.
func (b *wakeBox) hasKind(kind string) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	return slices.ContainsFunc(b.pending, func(r studioagent.WakeReason) bool { return r.Kind == kind })
}

// take drains the pending reasons, remembering them as in flight until the
// next take (or restore).
func (b *wakeBox) take() []studioagent.WakeReason {
	b.mu.Lock()
	defer b.mu.Unlock()
	rs := b.pending
	b.pending, b.inflight = nil, rs
	return rs
}

// restore puts the last take back ahead of anything pending: its prompt was
// written but the agent never started the turn it asked for.
func (b *wakeBox) restore() {
	b.mu.Lock()
	defer b.mu.Unlock()
	rs := b.inflight
	b.inflight = nil
	pending := b.pending
	b.pending = nil
	b.merge(rs)
	b.merge(pending)
}

// renderWake is the resume prompt for a delivery answering rs. base is the
// session kind's squawk prompt (resumeText): it is used when a squawk is among
// rs, or when rs is empty (a bare Wake from an older Jam). Every other reason
// gets a line of its own ahead of it; context-changed is skipped because the
// context notice is appended separately.
func renderWake(base string, rs []studioagent.WakeReason) string {
	if keepWarmOnly(rs) {
		return keepWarmText
	}
	rs = withoutKeepWarm(rs)
	var lines []string
	squawk := len(rs) == 0
	for _, r := range rs {
		if r.Kind == "squawk" || r.Kind == legacyWake.Kind {
			squawk = true
		}
		if l, ok := wakeLine(r); ok {
			lines = append(lines, l)
		}
	}
	if squawk {
		lines = append(lines, base)
	} else {
		lines = append(lines, "Continue.")
	}
	return strings.Join(lines, "\n")
}

// wakeLine is the line a reason gets in a prompt answering it; ok is false
// for a squawk (the base prompt answers it), a bare Wake and context-changed
// (the context notice is appended separately).
func wakeLine(r studioagent.WakeReason) (line string, ok bool) {
	switch r.Kind {
	case "squawk", legacyWake.Kind, "context-changed":
		return "", false
	case "alarm":
		l := fmt.Sprintf("Alarm %q fired: %s", r.Alarm, r.Note)
		if r.Signal != "" {
			l = fmt.Sprintf("Alarm %q fired on signal %s: %s", r.Alarm, r.Signal, r.Note)
		}
		if r.Detail != "" {
			l += "\nGate output:\n" + r.Detail
		}
		return l, true
	case "gate-failed":
		l := fmt.Sprintf("Alarm %q gate could not run: %s", r.Alarm, r.Detail)
		if r.Signal != "" {
			l = fmt.Sprintf("Alarm %q gate could not run on signal %s: %s", r.Alarm, r.Signal, r.Detail)
		}
		if r.Note != "" {
			l += "\nNote: " + r.Note
		}
		return l, true
	case "idle":
		return "Idle timeout: no other wake arrived.", true
	case "keep-warm":
		return keepWarmText, true
	case "compact-due":
		return "Compact due: the cache expires soon. Put what you need next in compact_instructions or resume, and end with turn_end next: compact.", true
	case "returned":
		return r.Detail, true
	case "compacted":
		return "Your conversation was compacted, as you asked with `turn_end`. Your note to yourself:\n" + r.Detail, true
	case "compact-failed":
		return "The compaction you asked for with `turn_end` didn't finish; your conversation is as it was. Your note to yourself:\n" + r.Detail, true
	case "process-exited":
		status, tail, _ := strings.Cut(r.Detail, "\n")
		return fmt.Sprintf("Kept process `%s` exited (%s); last lines:\n%s", r.Note, status, tail), true
	default:
		return fmt.Sprintf("Woken (%s): %s", r.Kind, r.Detail), true
	}
}

// keepWarmText is the whole prompt of a turn woken only by keep-warm
// (prompt-cache.adoc#keeping-it-warm): it only refreshes the prompt cache.
const keepWarmText = "Keep-warm: nothing to do. End the turn with no text."

// keepWarmOnly reports whether every reason in rs is keep-warm.
func keepWarmOnly(rs []studioagent.WakeReason) bool {
	return len(rs) > 0 && !slices.ContainsFunc(rs, func(r studioagent.WakeReason) bool { return r.Kind != "keep-warm" })
}

// withoutKeepWarm drops keep-warm from rs: beside another reason it adds
// nothing to the prompt.
func withoutKeepWarm(rs []studioagent.WakeReason) []studioagent.WakeReason {
	return slices.DeleteFunc(slices.Clone(rs), func(r studioagent.WakeReason) bool { return r.Kind == "keep-warm" })
}

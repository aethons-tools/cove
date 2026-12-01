package agentrun

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/aethons-tools/cove/internal/studioagent"
)

// interruptAck is the acknowledge turn's text after an Interrupt; %s is who
// pressed it.
const interruptAck = "%s pressed **Interrupt** in the session header, which stopped your turn. Don't resume what you were doing. " +
	"Acknowledge the interrupt with `send` where you were last messaged, ask what they want instead, then end your turn."

// interruptPending is appended to the acknowledge prompt when it also answers
// wakes coalesced into the interrupted turn.
const interruptPending = "New messages may be waiting. Read them, but don't act on any request until the person who interrupted you answers."

// clearedText is the notice opening the fresh conversation after a Clear; %s
// is who pressed it.
const clearedText = "Your conversation was cleared at %s's request (the Clear button in the session header). " +
	"Your workspace and memory files are as you left them."

// cmdBox holds the session-header commands (Interrupt, Compact, Clear) not yet
// taken by Run. Posting never blocks (Control runs on the Attach receive loop):
// it records the command and signals. A command posted twice before it is
// taken collapses into one; the last post wins.
type cmdBox struct {
	mu sync.Mutex

	interrupt   bool
	interruptBy string

	compact    bool
	compactReq compactReq

	clear   bool
	clearBy string

	sig chan struct{} // cap 1
}

func newCmdBox() *cmdBox { return &cmdBox{sig: make(chan struct{}, 1)} }

func (b *cmdBox) postInterrupt(by string) {
	b.mu.Lock()
	b.interrupt, b.interruptBy = true, by
	b.mu.Unlock()
	b.repost()
}

func (b *cmdBox) takeInterrupt() (by string, ok bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	by, ok = b.interruptBy, b.interrupt
	b.interrupt, b.interruptBy = false, ""
	return by, ok
}

func (b *cmdBox) postCompact(by, instructions string) {
	b.mu.Lock()
	b.compact, b.compactReq = true, compactReq{by: by, instructions: instructions}
	b.mu.Unlock()
	b.repost()
}

func (b *cmdBox) takeCompact() (c compactReq, ok bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	c, ok = b.compactReq, b.compact
	b.compact, b.compactReq = false, compactReq{}
	return c, ok
}

// restoreCompact hands back a compact that was taken but never written (its
// episode exited first), unless a newer one is already posted; that one
// keeps c's resume note when it has none.
func (b *cmdBox) restoreCompact(c compactReq) {
	b.mu.Lock()
	restored := !b.compact
	if restored {
		b.compact, b.compactReq = true, c
	} else if b.compactReq.resume == "" {
		b.compactReq.resume = c.resume
	}
	b.mu.Unlock()
	if restored {
		b.repost()
	}
}

func (b *cmdBox) postClear(by string) {
	b.mu.Lock()
	b.clear, b.clearBy = true, by
	b.mu.Unlock()
	b.repost()
}

func (b *cmdBox) takeClear() (by string, ok bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	by, ok = b.clearBy, b.clear
	b.clear, b.clearBy = false, ""
	return by, ok
}

// hasClear reports whether a Clear is posted, without taking it.
func (b *cmdBox) hasClear() bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.clear
}

func (b *cmdBox) signal() <-chan struct{} { return b.sig }

// repost signals without posting (a command handed on to a later consumer).
func (b *cmdBox) repost() {
	select {
	case b.sig <- struct{}{}:
	default:
	}
}

// compactTimeout bounds a compaction: a maintenance episode (a Compact pressed
// with no live episode), or a /compact written into a live episode. Past it
// the process is stopped and Run goes back to waiting. A var so tests can
// shrink it.
var compactTimeout = 10 * time.Minute

// compactReq is a taken Compact: who pressed it (or agentBy), the
// instructions that follow /compact, and, for one asked for with turn_end,
// the agent's resume note ("" = wait once compacted).
type compactReq struct{ by, instructions, resume string }

// compactText is the user message that runs Claude's native /compact.
func compactText(instructions string) string {
	if instructions == "" {
		return "/compact"
	}
	return "/compact " + instructions
}

// interruptPrompt is the acknowledge turn written after an interrupted turn
// ends. rs are the wakes coalesced into that turn: the prompt flags them as
// waiting (unless they are only context changes, which bring no message) and
// names each non-squawk reason as renderWake does, but never asks the agent to
// continue.
func interruptPrompt(by string, rs []studioagent.WakeReason) string {
	lines := []string{fmt.Sprintf(interruptAck, by)}
	rs = withoutKeepWarm(rs)
	if slices.ContainsFunc(rs, func(r studioagent.WakeReason) bool { return r.Kind != "context-changed" }) {
		lines = append(lines, interruptPending)
		for _, r := range rs {
			if l, ok := wakeLine(r); ok {
				lines = append(lines, l)
			}
		}
	}
	return strings.Join(lines, "\n")
}

// emitCommand records a session-header command press in the session event
// stream as a synthetic stdout-style line, so the Thinking tab and the admin
// timeline show who pressed it. ignored is why the press was dropped ("" =
// carried out). Every press is recorded exactly once.
func (w *Workload) emitCommand(h studioagent.Handle, turn uint32, command, by, ignored string) {
	line, _ := json.Marshal(struct {
		Type    string `json:"type"`
		Subtype string `json:"subtype"`
		Command string `json:"command"`
		By      string `json:"by"`
		Ignored string `json:"ignored,omitempty"`
	}{"cove", "command", command, by, ignored})
	h.Event(turn, line, 0)
}

// ignoreCommand logs and records a press dropped for why.
func (w *Workload) ignoreCommand(h studioagent.Handle, turn uint32, command, by, why string) {
	w.log.Info("agentrun: "+command+" ignored", "by", by, "why", why)
	w.emitCommand(h, turn, command, by, why)
}

// dropStaleInterrupt drops an interrupt posted before the episode starting on
// turn existed (pressed while the last one's stdin was closed): it targets a
// turn that is gone, never this one's. Run calls it before reporting Running.
func (w *Workload) dropStaleInterrupt(h studioagent.Handle, turn uint32) {
	if by, ok := w.cmds.takeInterrupt(); ok {
		w.ignoreCommand(h, turn, "interrupt", by, "before this episode")
	}
}

// clearedNotice tells the agent its conversation was cleared at by's request.
func clearedNotice(by string) string { return fmt.Sprintf(clearedText, by) }

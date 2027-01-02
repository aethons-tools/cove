package wakeon

import (
	"context"
	"errors"
	"slices"
	"strings"
	"time"
	"unicode"

	"github.com/aethons-tools/cove/internal/ident"
	"github.com/aethons-tools/cove/internal/intercom"
	"github.com/aethons-tools/cove/internal/jam"
	"github.com/aethons-tools/cove/internal/jam/triage"
)

// Triager is the session assistant's triage duty
// (session-assistant.md): jam.InboundTriage.
type Triager interface {
	// TriageTimeout is how long actorID's triage may take, and whether its
	// assistant spec turns triage on.
	TriageTimeout(actorID string) (time.Duration, bool)
	// Triage asks inst's assistant whether m wakes it. Any error wakes.
	Triage(ctx context.Context, inst jam.Instance, m intercom.Squawk) (triage.Result, error)
	// Reply posts reply in m's conversation as inst, marked as its
	// assistant's.
	Reply(ctx context.Context, inst jam.Instance, m intercom.Squawk, reply string) error
}

// SetTriage turns on the session assistant's triage duty: a delivery that
// would wake a session whose assistant has triage on is first triaged, on a
// worker, and a quiet one stays in the inbox without waking it or advancing
// WaitSeq. Call before Run.
func (e *Engine) SetTriage(t Triager) { e.triager = t }

// triageKey is a triage result's cache key: a session and a delivery's seq.
type triageKey struct {
	actor string
	seq   int64
}

// triaged is a cached triage: running until done, then its result.
type triaged struct {
	done     bool
	result   triage.Result
	deadline time.Time // running: past it, the delivery wakes
}

// triageGrace is how long past its timeout a triage that hasn't returned
// may run before its delivery wakes anyway.
const triageGrace = 2 * time.Second

// triageCacheMax bounds the triage cache; past it, finished results go.
const triageCacheMax = 10000

// replyTimeout bounds posting a triage reply.
const replyTimeout = 10 * time.Second

// holdForTriage reports whether triage keeps m, a delivery that would wake
// inst, from waking it now: m is quiet, or its triage is still running (it
// wakes or stays quiet on a later tick). The first check of a delivery
// starts its triage on a worker; a failed, timed-out or overdue one wakes.
func (e *Engine) holdForTriage(inst jam.Instance, m intercom.Squawk) bool {
	if e.triager == nil || inst.MessagesMuted || e.alwaysWakes(inst, m) {
		return false
	}
	k := triageKey{inst.ActorID, m.Seq}
	e.triageMu.Lock()
	t, ok := e.triaged[k]
	if ok && !t.done && !e.now().Before(t.deadline) {
		e.log.Warn("wakeon: triage overdue; waking", "actor", inst.ActorID, "seq", m.Seq)
		t = triaged{done: true, result: triage.Result{Wake: true}}
		e.triaged[k] = t
	}
	e.triageMu.Unlock()
	if ok {
		return !t.done || !t.result.Wake
	}
	timeout, on := e.triager.TriageTimeout(inst.ActorID)
	if !on {
		return false
	}
	e.triageMu.Lock()
	defer e.triageMu.Unlock()
	if _, ok := e.triaged[k]; ok {
		return true // started meanwhile (another tick): its result decides
	}
	if len(e.triaged) >= triageCacheMax {
		old := e.triaged
		e.triaged = map[triageKey]triaged{}
		for k, t := range old {
			if !t.done {
				e.triaged[k] = t
			}
		}
	}
	if e.triaged == nil {
		e.triaged = map[triageKey]triaged{}
	}
	e.triaged[k] = triaged{deadline: e.now().Add(timeout + triageGrace)}
	// A call that ignores its context wakes at the deadline, not the next
	// poll: the timer kicks the tick that finds it overdue.
	overdue := time.AfterFunc(timeout+triageGrace, e.Kick)
	go e.runTriage(inst, m, timeout, overdue)
	return true
}

// runTriage triages m for inst within timeout, caches the result, kicks a
// tick, then posts a quiet result's reply when it may be posted (else drops
// it). The result is cached before its reply posts, so a slow post can't
// make the delivery overdue and wake it; an overdue one posts no reply.
func (e *Engine) runTriage(inst jam.Instance, m intercom.Squawk, timeout time.Duration, overdue *time.Timer) {
	defer overdue.Stop()
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	r, err := e.triager.Triage(ctx, inst, m)
	cancel()
	if err != nil {
		r = triage.Result{Wake: true} // the client logged and recorded the failure
	}
	if !r.Wake && r.Reply != "" && !e.mayReply(m, r.Reply) {
		e.log.Info("wakeon: triage reply dropped", "actor", inst.ActorID, "seq", m.Seq)
		r.Reply = ""
	}
	k := triageKey{inst.ActorID, m.Seq}
	e.triageMu.Lock()
	t, ok := e.triaged[k]
	current := ok && !t.done // not overdue meanwhile
	if current {
		e.triaged[k] = triaged{done: true, result: r}
	}
	e.triageMu.Unlock()
	e.Kick()
	if !current || r.Wake || r.Reply == "" {
		return
	}
	ctx, cancel = context.WithTimeout(context.Background(), replyTimeout)
	err = e.triager.Reply(ctx, inst, m, r.Reply)
	cancel()
	// A duplicate id: an earlier triage of m (before a cache eviction or a
	// restart) posted it.
	if err == nil || errors.Is(err, intercom.ErrDuplicateID) {
		return
	}
	e.log.Warn("wakeon: triage reply not posted", "actor", inst.ActorID, "seq", m.Seq, "error", err.Error())
	e.triageMu.Lock()
	if t, ok := e.triaged[k]; ok && t.done && !t.result.Wake {
		t.result.Reply = ""
		e.triaged[k] = t
	}
	e.triageMu.Unlock()
}

// mayReply reports whether reply, a quiet result's, may be posted in m's
// conversation: only in a dm or a group, and only a reply triage.ReplyOK
// allows.
func (e *Engine) mayReply(m intercom.Squawk, reply string) bool {
	if e.convs == nil || m.Channel == "" || !triage.ReplyOK(reply) {
		return false
	}
	ch, ok := e.convs.GetChannel(m.Channel)
	return ok && jam.IsChat(ch.Kind)
}

// alwaysWakes reports whether m wakes inst without triage: it bypasses the
// assistant (!!); it is from a person or an account while inst asks for a
// person; it answers an ask; it is a call-in notice or has an attachment; it
// mentions inst in a room; or it is a personal session's owner's nag
// command, which Jam acts on (command).
func (e *Engine) alwaysWakes(inst jam.Instance, m intercom.Squawk) bool {
	if strings.HasPrefix(strings.TrimLeftFunc(m.Body, unicode.IsSpace), intercom.BypassPrefix) {
		return true
	}
	if !isSession(m.From) && jam.AskedForPerson(inst) {
		return true
	}
	if ev, ok := intercom.AskOf(m); ok && ev.Event == intercom.AskEventAnswer {
		return true
	}
	if jam.IsCallInNotice(m.ID) || slices.ContainsFunc(m.Parts, func(p intercom.Part) bool { return p.Ref != "" }) {
		return true
	}
	if inst.SessionKind == jam.SessionKindPersonal && jam.IsNagReply(m.ReplyTo, inst.ActorID) && commandWord(m.Body) != "" {
		return true
	}
	if e.convs != nil && m.Channel != "" {
		if ch, ok := e.convs.GetChannel(m.Channel); ok && ch.Kind == jam.SourceRoom && slices.Contains(intercom.Mentions(m), ident.ID(inst.ActorID)) {
			return true
		}
	}
	return false
}

// Quiet reports whether triage kept actorID's delivery seq from waking it,
// and the reply its assistant posted ("" for none): the wake batch's line
// (the help book's concepts/session-assistant.md#what-the-session-sees).
func (e *Engine) Quiet(actorID string, seq int64) (reply string, quiet bool) {
	e.triageMu.Lock()
	defer e.triageMu.Unlock()
	t, ok := e.triaged[triageKey{actorID, seq}]
	if !ok || !t.done || t.result.Wake {
		return "", false
	}
	return t.result.Reply, true
}

package userui

import (
	"context"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/aethons-tools/cove/internal/ident"
	"github.com/aethons-tools/cove/internal/jam"
	"github.com/aethons-tools/cove/internal/jam/appui"
	"github.com/aethons-tools/cove/internal/jam/collab"
	"github.com/aethons-tools/cove/internal/jam/sessionevents"
	"github.com/aethons-tools/cove/internal/numfmt"
)

// The session view (the architecture book's session-view.md#header): a
// session's conversation (its unit's log, or the viewer's dm with it) gains
// a header — who it is, what it's doing, what it costs, quick actions — and
// tabs for the pane beside the messages.

// SessionOps are the session actions the header offers (serve: the
// supervisor).
type SessionOps interface {
	Teardown(ctx context.Context, actorID string) error
	// Upgrade queues a session's upgrade to the current image, returning its
	// state (standing-upgrade.md).
	Upgrade(ctx context.Context, inst jam.Instance) (string, error)
	// UpgradeState is a session's pending upgrade ("" none).
	UpgradeState(inst jam.Instance) string
	// Restart restarts a session's studio, keeping the session (a standing
	// one is re-raised by its reconciler, any other recovered).
	Restart(ctx context.Context, actorID string) error
	// RestartMove is the warning a Restart of inst gives when it moves the
	// session to another manager and drops its stored state ("" it stays).
	RestartMove(inst jam.Instance) string
	// Command sends a session-control press (interrupt, compact, clear),
	// resuming a paused session first; by is who pressed it.
	Command(ctx context.Context, inst jam.Instance, c jam.SessionCommand, by string) error
}

// channelSession is the live session whose conversation chID is (see
// jam.ChannelSession).
func channelSession(d Deps, chID string) (jam.Instance, bool) {
	return jam.ChannelSession(d.Store, ident.ID(chID))
}

// mayOpen reports whether viewer p may open inst's session view
// (conversations-sessions.adoc#session-view): the Jam's operators, and for a
// personal session the person who started it. It reads nothing of the
// session's channels.
func mayOpen(r *http.Request, p jam.Participant, inst jam.Instance) bool {
	if pr, _ := appui.PrincipalFrom(r); pr.Admin {
		return true
	}
	return inst.SessionKind == jam.SessionKindPersonal && inst.OwnerID != "" && inst.OwnerID == p.UserID
}

// sessionFor is live session id, when viewer p may open its view, with its
// conversation for p ("" when it has none yet: jam.Intercom.SessionConversation).
func (h *handler) sessionFor(r *http.Request, p jam.Participant, id string) (jam.Instance, string, bool) {
	inst, ok := h.viewedSession(r, p, id)
	if !ok || inst.Phase == jam.PhaseGone || h.d.Intercom == nil {
		return jam.Instance{}, "", false
	}
	var conv string
	if ch, ok := h.d.Intercom.SessionConversation(inst, p.UserID); ok {
		conv = string(ch.ID)
	}
	return inst, conv, true
}

// viewedSession is session id, live or ended, when viewer p may open its
// view: an ended session's view keeps its activity.
func (h *handler) viewedSession(r *http.Request, p jam.Participant, id string) (jam.Instance, bool) {
	inst, ok := h.d.Store.GetInstance(id)
	if !ok {
		inst, ok = h.d.Store.EndedSession(id)
	}
	if !ok || !mayOpen(r, p, inst) {
		return jam.Instance{}, false
	}
	return inst, true
}

// headSession is the session whose header shows in conversation sel for p:
// sel's session, when p may open its view and its conversation for p is
// sel (a ticket session's is its log, not a dm with it).
func (h *handler) headSession(r *http.Request, p jam.Participant, sel string) (jam.Instance, bool) {
	inst, ok := channelSession(h.d, sel)
	if !ok {
		return jam.Instance{}, false
	}
	if _, conv, ok := h.sessionFor(r, p, inst.ActorID); ok && conv == sel {
		return inst, true
	}
	return jam.Instance{}, false
}

// sessionHead is inst's header for p; conv is its conversation for p.
func (h *handler) sessionHead(r *http.Request, p jam.Participant, inst jam.Instance, conv string) SessionHead {
	now := time.Now()
	pr, _ := appui.PrincipalFrom(r)
	op := pr.Admin
	hd := SessionHead{ID: inst.ActorID, Label: inst.Name, Channel: conv, Kind: kindLabel(inst), Role: inst.Role, Project: jam.ProjectName(h.d.Store, inst.Project),
		Ticket: inst.Unit, OpenAsks: inst.OpenAsks, Uptime: since(now, inst.RaisedAt), Mission: inst.Mission}
	hd.Label = h.sessionName(r.Context(), inst)
	if inst.OwnerID != "" {
		hd.Owner = h.d.Intercom.PartyOf(inst.OwnerID).Label
	}
	if rows := sessionRows([]string{inst.ActorID}, []jam.Instance{inst}, h.presence, h.kitPrep(), h.sessionNamer(r.Context())); len(rows) == 1 {
		hd.State = rows[0]
	}
	hd.Since = since(now, stateSince(inst))
	hd.Card, _ = h.card(inst)
	hd.Color, _ = h.d.Store.SessionColor(inst.ActorID)
	if h.d.Totals != nil {
		if t, err := h.d.Totals.Of(inst.ActorID); err == nil {
			if t.Turns > 0 {
				hd.Cost, hd.TurnCost = usd(t.CostUSD), usd(t.TurnCostUSD)
				hd.Tokens = numfmt.Int(t.InputTokens) + " in / " + numfmt.Int(t.OutputTokens) + " out tokens"
			}
			hd.Context, hd.ContextTip = contextUse(t)
		}
	}
	if _, ok := collab.Decide(h.d.Store, now, collabPrincipal(r, p), inst, collab.SSH); ok {
		hd.SSH = "jam ssh " + inst.ActorID
	}
	if h.d.Ops != nil {
		hd.Ops = true
		hd.CanRelease = mayRelease(inst, p, op)
		hd.CanRestart, hd.RestartLabel = op, "Restart"
		if op {
			hd.RestartWarning = h.d.Ops.RestartMove(inst)
		}
		hd.CanEnd = op && inst.SessionKind != jam.SessionKindPersonal // Release is how a personal session ends
		if op {
			hd.CanUpgrade = true
			hd.UpgradeState = h.d.Ops.UpgradeState(inst)
			hd.ImageStale = jam.ImageStatus(h.d.Images, inst) == "stale"
		}
		a := jam.CommandActivity(inst)
		hd.CanInterrupt = jam.CommandAllowed(jam.CmdInterrupt, a)
		hd.CanCompact = jam.CommandAllowed(jam.CmdCompact, a)
		hd.CanClear = jam.CommandAllowed(jam.CmdClear, a)
	}
	return hd
}

func mayRelease(inst jam.Instance, p jam.Participant, op bool) bool {
	return inst.SessionKind == jam.SessionKindPersonal && (op || inst.OwnerID != "" && inst.OwnerID == p.UserID)
}

func kindLabel(inst jam.Instance) string {
	switch inst.SessionKind {
	case jam.SessionKindStanding:
		return "standing"
	case jam.SessionKindPersonal:
		return "personal"
	}
	if inst.Unit != "" {
		return "ticket"
	}
	return "session"
}

// stateSince is when inst entered its current state.
func stateSince(inst jam.Instance) time.Time {
	switch {
	case inst.Activity == jam.ActivityWaiting && !inst.WaitingSince.IsZero():
		return inst.WaitingSince
	case !inst.TurnEndedAt.IsZero() && inst.Activity != jam.ActivityRunning:
		return inst.TurnEndedAt
	}
	return inst.RaisedAt
}

// since is a short duration from t to now ("" for zero).
func since(now, t time.Time) string {
	if t.IsZero() {
		return ""
	}
	d := now.Sub(t).Round(time.Minute)
	switch {
	case d < time.Minute:
		return "just now"
	case d < time.Hour:
		return fmt.Sprintf("%dm", int(d.Minutes()))
	case d < 24*time.Hour:
		return fmt.Sprintf("%dh %dm", int(d.Hours()), int(d.Minutes())%60)
	}
	return fmt.Sprintf("%dd %dh", int(d.Hours())/24, int(d.Hours())%24)
}

func usd(v float64) string { return numfmt.USD(v) }

// contextUse is how full the main thread's context is, short ("ctx 84k /
// 200k · 42%") and exact (for a tooltip); "" before the first model call.
func contextUse(t sessionevents.Totals) (short, exact string) {
	switch {
	case t.Context > 0 && t.ContextWindow > 0:
		pct := t.Context * 100 / t.ContextWindow
		return fmt.Sprintf("ctx %s / %s · %d%%", kTokens(t.Context), kTokens(t.ContextWindow), pct),
			fmt.Sprintf("context: %s of %s tokens (%s)", numfmt.Int(t.Context), numfmt.Int(t.ContextWindow), t.ContextModel)
	case t.Context > 0:
		return "ctx " + kTokens(t.Context), fmt.Sprintf("context: %s tokens (%s; window not reported yet)", numfmt.Int(t.Context), t.ContextModel)
	case !t.LastAt.IsZero() && t.ContextModel != "":
		return "ctx —", "context reset (compacted or cleared); its size shows after the next model call"
	}
	return "", ""
}

// kTokens is n tokens, rounded: 950, 84k, 1.2M.
func kTokens(n int64) string {
	switch {
	case n >= 1_000_000:
		s := strconv.FormatFloat(float64(n)/1e6, 'f', 1, 64)
		return strings.TrimSuffix(s, ".0") + "M"
	case n >= 1000:
		return fmt.Sprintf("%dk", (n+500)/1000)
	}
	return strconv.FormatInt(n, 10)
}

// sessionOutcome runs action on inst for p, re-checking who may: 204, or the
// refusal's status, API code and text. Release, restart and upgrade are
// the owner's or an operator's; interrupt, compact and clear are anyone's
// who can see the session, while its activity allows (else 409).
func (h *handler) sessionOutcome(r *http.Request, p jam.Participant, inst jam.Instance, action string) (int, string, string) {
	pr, _ := appui.PrincipalFrom(r)
	op := pr.Admin
	var err error
	switch action {
	case "release":
		if !mayRelease(inst, p, op) {
			return http.StatusForbidden, "forbidden", "only the session's owner (or an operator) may release it"
		}
		err = h.d.Ops.Teardown(r.Context(), inst.ActorID)
	case "restart":
		if !op {
			return http.StatusForbidden, "forbidden", "operators only"
		}
		err = h.d.Ops.Restart(r.Context(), inst.ActorID)
	case "end":
		if !op || inst.SessionKind == jam.SessionKindPersonal {
			return http.StatusForbidden, "forbidden", "operators only (a personal session ends by release)"
		}
		err = h.d.Ops.Teardown(r.Context(), inst.ActorID)
	case "upgrade":
		if !op {
			return http.StatusForbidden, "forbidden", "operators only"
		}
		_, err = h.d.Ops.Upgrade(r.Context(), inst)
	case string(jam.CmdInterrupt), string(jam.CmdCompact), string(jam.CmdClear):
		c := jam.SessionCommand(action)
		if a := jam.CommandActivity(inst); !jam.CommandAllowed(c, a) {
			return http.StatusConflict, "conflict", string(c) + " is not available while the session is " + string(a)
		}
		by := h.d.Intercom.PartyOf(p.UserID).Label
		if by == "" {
			by = string(p.UserID)
		}
		err = h.d.Ops.Command(r.Context(), inst, c, by)
	default:
		return http.StatusNotFound, "not_found", "no such session action"
	}
	if err != nil {
		h.lg.Error("session action failed", "session", inst.ActorID, "action", action, "error", err.Error())
		return http.StatusBadGateway, "action_failed", "the " + action + " failed; see the jam log"
	}
	h.lg.Info("session action", "session", inst.ActorID, "action", action, "by", string(p.UserID))
	return http.StatusNoContent, "", ""
}

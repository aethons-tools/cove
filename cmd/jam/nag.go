package main

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/aethons-tools/cove/internal/intercom"
	"github.com/aethons-tools/cove/internal/jam"
)

// notifier posts a notice as a session into its default channel: for a
// personal session, the chat with its owner. jam.Intercom.Notify.
type notifier interface {
	Notify(inst jam.Instance, id, body string) (intercom.Squawk, error)
}

// intercomNagger is wake-on's Nagger over the intercom: each nag, and the
// final reclaim notice, is a squawk posted AS the session into its chat with
// its owner. The relays deliver it like any squawk in that chat — so the
// owner's reply comes back to the session and wakes it — and the chat
// outlives the session, so the reclaim notice still arrives after teardown.
//
// Each nag carries the id jam.NagMessageID, so wake-on can tell an owner's
// "keep"/"release" reply to a nag from any other reply, and advertises those
// replies: the dm has only the owner and the session, so a reply there is
// the owner's, signed in to the Jam app.
type intercomNagger struct {
	log notifier
	now func() time.Time // nil = time.Now
}

func (n intercomNagger) Nag(_ context.Context, inst jam.Instance, idle time.Duration) error {
	body := fmt.Sprintf(
		`Your personal session %s (%s) has been idle for %s. Reply to this message to pick it back up, or release it with: jam session release %s. Reply "keep" to keep it, or "release" to end it.`,
		inst.ActorID, inst.Role, formatIdle(idle), inst.ActorID)
	return n.send(inst, jam.NagMessageID(inst.ActorID, n.clock()), body)
}

func (n intercomNagger) NotifyReclaimed(_ context.Context, inst jam.Instance, idle time.Duration) error {
	return n.send(inst, "", fmt.Sprintf(
		"Reclaimed your personal session %s (%s) after %s without a reply.",
		inst.ActorID, inst.Role, formatIdle(idle)))
}

// NotifyKept confirms an owner's "keep": the idle clock restarted, and the next
// nag comes after next.
func (n intercomNagger) NotifyKept(_ context.Context, inst jam.Instance, next time.Duration) error {
	return n.send(inst, "", fmt.Sprintf(
		"Keeping your personal session %s (%s). Next reminder in %s.",
		inst.ActorID, inst.Role, formatIdle(next)))
}

// NotifyReleased confirms an owner's "release": the session was torn down.
func (n intercomNagger) NotifyReleased(_ context.Context, inst jam.Instance) error {
	return n.send(inst, "", fmt.Sprintf(
		"Released your personal session %s (%s).", inst.ActorID, inst.Role))
}

// NotifyEnded tells a personal session's owner that it ended itself. A
// session with no owner (standing, ticket) gets no notice: wake-on logs it.
func (n intercomNagger) NotifyEnded(_ context.Context, inst jam.Instance, reason string) error {
	if inst.OwnerID == "" && inst.Owner == "" {
		return nil
	}
	return n.send(inst, "", fmt.Sprintf("Your personal session %s (%s) ended itself: %s", inst.ActorID, inst.Role, reason))
}

func (n intercomNagger) clock() time.Time {
	if n.now != nil {
		return n.now()
	}
	return time.Now()
}

// send posts body as the session into its dm with its owner; id "" gets a
// notice:… id (jam.Intercom.Notify).
func (n intercomNagger) send(inst jam.Instance, id, body string) error {
	if inst.OwnerID == "" && inst.Owner == "" {
		return fmt.Errorf("nag %s: no owner", inst.ActorID)
	}
	_, err := n.log.Notify(inst, id, body)
	return err
}

// formatIdle renders an idle duration for a human, rounded to the minute:
// "45m", "4h", "4h 30m", "1d", "3d 0h 30m".
func formatIdle(d time.Duration) string {
	d = d.Round(time.Minute)
	if d < time.Minute {
		d = time.Minute
	}
	days := int(d / (24 * time.Hour))
	hours := int(d % (24 * time.Hour) / time.Hour)
	mins := int(d % time.Hour / time.Minute)
	var parts []string
	if days > 0 {
		parts = append(parts, fmt.Sprintf("%dd", days))
	}
	if hours > 0 || (days > 0 && mins > 0) {
		parts = append(parts, fmt.Sprintf("%dh", hours))
	}
	if mins > 0 {
		parts = append(parts, fmt.Sprintf("%dm", mins))
	}
	return strings.Join(parts, " ")
}

// holdNotifier is wake-on's HoldNotifier over the intercom: it posts, as the
// session into its default channel (jam.Intercom.Notify), that Jam closed its
// studio's SSH and preview connections past runtime.wake.collaboration-hold-max.
type holdNotifier struct{ log notifier }

func (n holdNotifier) NotifyHoldEnded(_ context.Context, inst jam.Instance, held time.Duration) error {
	_, err := n.log.Notify(inst, "", fmt.Sprintf(
		"Closed the SSH and preview connections to %s (%s): they held its studio open for %s, past the collaboration hold limit. Its wait timers run again; a new connection doesn't hold it open until the session next runs.",
		inst.ActorID, inst.Role, formatIdle(held)))
	return err
}

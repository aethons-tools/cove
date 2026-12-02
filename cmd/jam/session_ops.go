package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/aethons-tools/cove/internal/jam"
)

// sessionCommander sends a session-control press over the session's Attach
// stream (attach.Server); false is no live stream.
type sessionCommander interface {
	Interrupt(actorID, by string) bool
	Compact(actorID, by, instructions string) bool
	Clear(actorID, by string) bool
	Connected(actorID string) bool
}

// resumer unpauses an idled session (the supervisor).
type resumer interface {
	Resume(ctx context.Context, actorID string) error
}

// statusLineSetter sets a session's mission and focus (the supervisor).
type statusLineSetter interface {
	SetMission(actorID, mission string) error
	SetFocus(actorID, focus string) error
}

// upgradeQueue is the supervisor's pending-upgrade queue, keyed by session
// id (usage/jam/standing-upgrade.adoc#passes).
type upgradeQueue interface {
	QueueUpgrade(sessionID string, force bool) error
	UpgradeState(sessionID string) string
}

// errNoStream is a command with no live Attach stream to carry it.
var errNoStream = errors.New("no live stream")

const (
	defaultConnectWait = 30 * time.Second
	defaultConnectPoll = 250 * time.Millisecond
)

// sessionOps are the /app/user session header's actions over the supervisor
// (userui.SessionOps): teardown (release / restart / end), a session's
// upgrade, and the session-control commands.
type sessionOps struct {
	sup *jam.Supervisor
	// upgrades queues and reads upgrades; images tells an upgrade whether the
	// session already runs the current image (both the supervisor).
	upgrades upgradeQueue
	images   jam.ImageResolver
	res      resumer
	cmd      sessionCommander
	// lines (mission and focus) are reset on Clear: Clear means a new task,
	// so the old lines would be stale.
	lines statusLineSetter
	// log reports a failed mission or focus reset (nil: slog.Default).
	log *slog.Logger
	// connectWait bounds waiting for a resumed session's stream (default 30s),
	// polled every connectPoll (default 250ms).
	connectWait, connectPoll time.Duration
}

func (o sessionOps) Teardown(ctx context.Context, actorID string) error {
	return o.sup.Teardown(ctx, actorID)
}

func (o sessionOps) Restart(ctx context.Context, actorID string) error {
	return o.sup.Restart(ctx, actorID)
}

// Upgrade queues inst's upgrade by its session id, any kind, returning its
// state; a session already on the current image is left alone.
func (o sessionOps) Upgrade(inst jam.Instance) (string, error) {
	if jam.ImageStatus(o.images, inst) == "ok" {
		return "already current", nil
	}
	if err := o.upgrades.QueueUpgrade(inst.ActorID, false); err != nil {
		return "", err
	}
	if st := o.upgrades.UpgradeState(inst.ActorID); st != "" {
		return st, nil
	}
	return jam.UpgradeQueued, nil
}

func (o sessionOps) UpgradeState(inst jam.Instance) string {
	return o.upgrades.UpgradeState(inst.ActorID)
}

// Command sends c, pressed by by, to inst, first resuming a paused session
// and waiting for its stream to reconnect.
func (o sessionOps) Command(ctx context.Context, inst jam.Instance, c jam.SessionCommand, by string) error {
	if inst.Phase == jam.PhaseIdled {
		if err := o.res.Resume(ctx, inst.ActorID); err != nil {
			return fmt.Errorf("resume %s: %w", inst.ActorID, err)
		}
		if err := o.awaitStream(ctx, inst.ActorID); err != nil {
			return fmt.Errorf("%s %s: %w", c, inst.ActorID, err)
		}
	}
	var sent bool
	switch c {
	case jam.CmdInterrupt:
		sent = o.cmd.Interrupt(inst.ActorID, by)
	case jam.CmdCompact:
		sent = o.cmd.Compact(inst.ActorID, by, jam.CompactInstructions)
	case jam.CmdClear:
		sent = o.cmd.Clear(inst.ActorID, by)
	default:
		return fmt.Errorf("unknown session command %q", c)
	}
	if !sent {
		return fmt.Errorf("%s %s: %w", c, inst.ActorID, errNoStream)
	}
	if c == jam.CmdClear && o.lines != nil {
		// The clear went out; a failed reset only leaves a stale line, so it
		// must not fail the command.
		l := o.log
		if l == nil {
			l = slog.Default()
		}
		if err := o.lines.SetMission(inst.ActorID, ""); err != nil {
			l.Warn("clear: reset mission", "actor", inst.ActorID, "err", err.Error())
		}
		if err := o.lines.SetFocus(inst.ActorID, ""); err != nil {
			l.Warn("clear: reset focus", "actor", inst.ActorID, "err", err.Error())
		}
	}
	return nil
}

// awaitStream polls until actorID's stream is connected, connectWait passes
// or ctx ends.
func (o sessionOps) awaitStream(ctx context.Context, actorID string) error {
	wait, poll := o.connectWait, o.connectPoll
	if wait <= 0 {
		wait = defaultConnectWait
	}
	if poll <= 0 {
		poll = defaultConnectPoll
	}
	deadline := time.NewTimer(wait)
	defer deadline.Stop()
	tick := time.NewTicker(poll)
	defer tick.Stop()
	for !o.cmd.Connected(actorID) {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-deadline.C:
			return errNoStream
		case <-tick.C:
		}
	}
	return nil
}

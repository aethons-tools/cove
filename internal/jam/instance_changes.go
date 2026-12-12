package jam

import (
	"strconv"
	"sync"
	"time"

	"github.com/aethons-tools/cove/internal/signal"
)

// InstanceChanges is a Store whose instance writes publish a `studio` signal
// (signal-hub.md#what-publishes-a-signal) when they change what a session's status card
// shows (docs/superpowers/specs/2026-10-30-session-status-card-design.md):
// lifecycle, mission, focus, open asks, alarms, exposures, kept processes.
// Heartbeats and cursor writes don't publish. Every other method passes
// through to the wrapped Store. Publishing never blocks or fails a write.
type InstanceChanges struct {
	Store
	bus  signal.Bus
	mu   sync.Mutex
	last map[string]card // actor → its card at the last write
	seq  uint64          // the last signal's sequence, for its id
}

// NewInstanceChanges wraps st, publishing on bus.
func NewInstanceChanges(st Store, bus signal.Bus) *InstanceChanges {
	return &InstanceChanges{Store: st, bus: bus, last: map[string]card{}}
}

// card is the part of an instance a status card shows, and what a studio
// signal names it by.
type card struct {
	project, role, unit string
	phase, activity     string
	name                string
	needsPerson         bool
	asks                int
	mission, focus      string
	focusBy             string
	alarms, previews    int
	kept                int
}

func cardOf(i Instance) card {
	return card{project: i.Project, role: i.Role, unit: i.Unit, phase: string(i.Phase), activity: string(i.Activity), name: i.Name,
		needsPerson: NeedsPerson(i), asks: i.OpenAsks, mission: i.Mission, focus: i.Focus, focusBy: i.FocusBy,
		alarms: len(i.Alarms), previews: len(i.Exposures), kept: i.KeptProcesses}
}

// changed lists what differs between old and c, in the studio block's terms
// (signal-format.md#the-blocks). Needing a person counts as asks.
func (c card) changed(old card) []string {
	var out []string
	add := func(diff bool, name string) {
		if diff {
			out = append(out, name)
		}
	}
	add(c.phase != old.phase, "phase")
	add(c.activity != old.activity, "activity")
	add(c.mission != old.mission, "mission")
	add(c.focus != old.focus || c.focusBy != old.focusBy, "focus")
	add(c.asks != old.asks || c.needsPerson != old.needsPerson, "asks")
	add(c.alarms != old.alarms, "alarms")
	add(c.previews != old.previews, "previews")
	add(c.kept != old.kept, "kept")
	return out
}

func (c *InstanceChanges) PutInstance(i Instance) error {
	if err := c.Store.PutInstance(i); err != nil {
		return err
	}
	c.note(i.ActorID, cardOf(i), false)
	return nil
}

func (c *InstanceChanges) RemoveInstance(actorID string) error {
	if err := c.Store.RemoveInstance(actorID); err != nil {
		return err
	}
	c.note(actorID, card{}, true)
	return nil
}

func (c *InstanceChanges) EndInstance(actorID string) error {
	if err := c.Store.EndInstance(actorID); err != nil {
		return err
	}
	c.note(actorID, card{}, true)
	return nil
}

// note records actor's card now (gone: removed or ended), publishing if it
// changed.
func (c *InstanceChanges) note(actor string, now card, gone bool) {
	c.mu.Lock()
	old, known := c.last[actor]
	var changed []string
	switch {
	case gone:
		delete(c.last, actor)
		now = old
		now.phase, now.activity = string(PhaseGone), ""
		changed = []string{"phase"}
	case known && now == old:
		c.mu.Unlock()
		return
	case !known:
		c.last[actor] = now
		changed = now.changed(card{})
	default:
		c.last[actor] = now
		changed = now.changed(old)
	}
	c.seq++
	seq := c.seq
	c.mu.Unlock()
	c.bus.Publish(signal.Signal{V: signal.Version, ID: "studio:" + actor + ":" + strconv.FormatUint(seq, 10), At: time.Now(), Source: signal.SourceStudio,
		Studio: &signal.Studio{Session: actor, Project: now.project, Role: now.role, Phase: now.phase, Activity: now.activity, Unit: now.unit, Changed: changed}})
}

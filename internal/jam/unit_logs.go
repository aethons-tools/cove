package jam

import (
	"context"
	"errors"
	"log/slog"
	"slices"
	"strings"

	"github.com/aethons-tools/cove/internal/ident"
	"github.com/aethons-tools/cove/internal/ticketkey"
)

// A unit's work log, kept in step with its unit (work-unit-stream.md#identity):
// Jam finds the log through the unit (units.log_channel_id), never by the
// log's key. An append that changes the unit's key re-keys the log, in the
// append's transaction; one that moves the unit to another
// project (unit.moved) moves the log's channel with it, its key unchanged.

// UnitLogs is the store's side of the units' work logs.
type UnitLogs interface {
	// SetUnitLog records log, a work log's channel id, as unit's work log.
	SetUnitLog(ctx context.Context, unit, log ident.ID) error
}

// changesLog reports whether evs may change a unit's work log: an
// issue.observed with a key, which may re-key it, or a unit.moved.
func changesLog(evs []UnitEvent) bool {
	return slices.ContainsFunc(evs, func(ev UnitEvent) bool {
		switch d := ev.Data.(type) {
		case IssueObservedData:
			return d.Key != nil
		case UnitMovedData:
			return true
		}
		return false
	})
}

// logWarning is a warning about a unit's work log, logged once its append
// has committed.
type logWarning struct {
	msg  string
	args []any
}

func logWarnings(log *slog.Logger, ws []logWarning) {
	for _, w := range ws {
		if log != nil {
			log.Warn(w.msg, w.args...)
		}
	}
}

// unitLogKey is the key of a unit's work log: <connection>/<key> by its
// ref's key, or jam/<id> for a unit no tracker backs; and its label, the
// unit's key (its id while it has none), which work: targets name.
func unitLogKey(u UnitState) (key, label string) {
	if u.Ref == nil {
		return "jam/" + string(u.ID), u.Key()
	}
	return u.Ref.Connection + "/" + u.Ref.Key, u.Ref.Key
}

// unitLogChanges is the channels an append that takes a unit from prev to
// next rewrites (its log, or none), and the warnings to log once it
// commits. held is every other key the unit's ref has held (its aliases,
// including prev's key). A prev with no ref is a log new to its unit
// (SetUnitLog), made perhaps from a unit read before a re-key. The caller
// holds m.mu for writing until the channels are applied.
//
//   - A move (next's project isn't the log's): the log moves to next's
//     project. When that project has a live work log with the log's key,
//     the log stays where it is.
//   - A new key: the log, keyed by a key the unit held, takes the new key,
//     unless another live work log has it.
func (m *memState) unitLogChanges(prev, next UnitState, held []string) ([]Channel, []logWarning) {
	if next.Log == "" {
		return nil, nil
	}
	ch, ok := m.channels[next.Log]
	if !ok || ch.Status != StatusLive || ch.Kind != SourceWork {
		return nil, nil
	}
	var warns []logWarning
	before := ch
	if next.Project != "" && next.Project != ch.ProjectID {
		if _, ok := m.liveProjectByID(next.Project); !ok {
			warns = append(warns, logWarning{"units: work log left in its project; the unit's new project isn't live",
				[]any{"unit", string(next.ID), "log", string(ch.ID), "project", string(next.Project)}})
		} else if o, taken := m.liveChannelByKey(next.Project, SourceWork, ch.Key); taken {
			warns = append(warns, logWarning{"units: work log left in its project; the unit's new project has a live work log with its key",
				[]any{"unit", string(next.ID), "log", string(ch.ID), "holder", string(o.ID), "key", ch.Key}})
		} else {
			ch.ProjectID = next.Project
		}
	}
	newRef := next.Ref != nil && (prev.Ref == nil || prev.Ref.Connection == next.Ref.Connection && prev.Ref.Key != next.Ref.Key)
	if newRef {
		conn := next.Ref.Connection
		old := map[string]bool{}
		for _, k := range held {
			old[k] = k != next.Ref.Key
		}
		if prev.Ref != nil {
			old[prev.Ref.Key] = true
		}
		key, label := unitLogKey(next)
		if k, ok := strings.CutPrefix(ch.Key, conn+"/"); ok && old[k] {
			if o, taken := m.liveChannelByKey(ch.ProjectID, SourceWork, key); taken && o.ID != ch.ID {
				warns = append(warns, logWarning{"units: work log keeps its old key; another live work log has its new key",
					[]any{"unit", string(next.ID), "log", string(ch.ID), "holder", string(o.ID), "key", key}})
			} else {
				ch.Key, ch.Label = key, label
			}
		}
	}
	if ch == before {
		return nil, warns
	}
	return []Channel{ch}, warns
}

// ---- the intercom's side: finding a log through its unit ----

// unitByKey is the unit of project that key names: its key, a key it held
// before, or its wrk_ id. ok=false when the intercom has no units, or none
// of project's answers to key.
func (ic *Intercom) unitByKey(project ident.ID, key string) (UnitState, bool) {
	if ic.units == nil || key == "" {
		return UnitState{}, false
	}
	if id, err := ident.Parse(key); err == nil && id.Kind() == ident.WorkUnit {
		u, ok := ic.units.Unit(id)
		return u, ok && u.Project == project
	}
	return ic.units.UnitByKey([]ident.ID{project}, key)
}

// unitsByKey is the part of UnitStore a unit of Jam's own is found by.
type unitsByKey interface {
	Unit(id ident.ID) (UnitState, bool)
	UnitByKey(projects []ident.ID, key string) (UnitState, bool)
}

// ownUnitByKey is the unit of Jam's own (UnitState.Own) in project that key
// names: its key or an alias among project's units (UnitByKey; a GitHub or GitLab key from before
// the cutover in its canonical spelling), or its wrk_ id. This is a cut-over
// project's lookup (work-unit-stream.md#identity): a tracker project has no
// unit of Jam's own, so ok=false there, and its lookups stay the tracker's.
func ownUnitByKey(units unitsByKey, project ident.ID, key string) (UnitState, bool) {
	if units == nil || key == "" || project == "" {
		return UnitState{}, false
	}
	var u UnitState
	var ok bool
	if id, err := ident.Parse(key); err == nil && id.Kind() == ident.WorkUnit {
		u, ok = units.Unit(id)
	} else {
		if c, err := ticketkey.Canonical(key); err == nil {
			key = c
		}
		u, ok = units.UnitByKey([]ident.ID{project}, key)
	}
	return u, ok && u.Own() && u.Project == project
}

// jamUnit is ownUnitByKey on the intercom's units.
func (ic *Intercom) jamUnit(project ident.ID, key string) (UnitState, bool) {
	if ic.units == nil {
		return UnitState{}, false
	}
	return ownUnitByKey(ic.units, project, key)
}

// unitLog is u's live work log (ok=false: it has none yet, or it ended).
func (ic *Intercom) unitLog(u UnitState) (Channel, bool) {
	if u.Log == "" {
		return Channel{}, false
	}
	ch, ok := ic.store.GetChannel(u.Log)
	return ch, ok && ch.Status == StatusLive
}

// logByKey is the live work log in project of the unit key names on conn:
// through the unit when the intercom has units and one answers to key,
// else by the log's key, as before units.
func (ic *Intercom) logByKey(project, conn ident.ID, key string) (Channel, bool) {
	if u, ok := ic.unitByKey(project, key); ok {
		ch, ok := ic.unitLog(u)
		return ch, ok && ch.ProjectID == project
	}
	return ic.store.ChannelByKey(project, SourceWork, string(conn)+"/"+key)
}

// isOwnKey reports whether key, on inst's project's tracker conn, names
// inst's own unit: the same unit, when inst has one (so the issue's old and
// new keys both do), else inst's ticket key as written.
func (ic *Intercom) isOwnKey(inst Instance, conn ident.ID, key string) bool {
	if own, ok := ic.unitOf(inst); ok {
		u, ok := ic.unitByKey(own.Project, key)
		return ok && u.ID == own.ID
	}
	own, ok := TicketUnit(ic.store, conn, inst.Unit)
	return ok && own == key
}

// unitTicketChannel is unit u's work log, inst's ticket's: the log the unit
// records, or, with create, a new one, keyed by the unit (unitLogKey) in its
// project (inst's for a unit with none), and recorded as the unit's. An unrecorded live log with that key (one made before
// units) becomes the unit's.
func (ic *Intercom) unitTicketChannel(inst Instance, u UnitState, create bool) (Channel, bool, error) {
	if ch, ok := ic.unitLog(u); ok || !create {
		return ch, ok, nil
	}
	project := u.Project
	if project == "" {
		p, ok := ic.store.GetProject(orDefaultProject(inst.Project))
		if !ok {
			return Channel{}, false, ErrProjectNotFound
		}
		project = p.ID
	}
	key, label := unitLogKey(u)
	ch, ok := ic.store.ChannelByKey(project, SourceWork, key)
	if !ok {
		created, err := ic.store.CreateChannel(Channel{ProjectID: project, Kind: SourceWork, Key: key, Label: label})
		switch {
		case err == nil:
			ch = created
		case errors.Is(err, ErrChannelExists): // created meanwhile
			if ch, ok = ic.store.ChannelByKey(project, SourceWork, key); !ok {
				return Channel{}, false, nil
			}
		default:
			return Channel{}, false, err
		}
	}
	if logs, ok := ic.units.(UnitLogs); ok {
		if err := logs.SetUnitLog(context.Background(), u.ID, ch.ID); err != nil {
			return Channel{}, false, err
		}
	}
	return ch, true, nil
}

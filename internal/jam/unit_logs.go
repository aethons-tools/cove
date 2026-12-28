package jam

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strings"

	"github.com/aethons-tools/cove/internal/ident"
	"github.com/aethons-tools/cove/internal/ticketkey"
)

// A unit's work log, kept in step with its unit (work-unit-stream.md#identity):
// Jam finds the log through the unit (units.log_channel_id), never by the
// log's key. An append that changes the unit's key re-keys the log and
// re-binds it to the new key, and re-binds a room that holds the old key's
// binding, in the append's transaction; one that moves the unit to another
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
// next rewrites, in the order they are written (a room before the log, so
// an issue's ingress binding is never held twice), and the warnings to log
// once it commits. held is every other key the unit's ref has held (its
// aliases, including prev's key). A prev with no ref is a log new to its
// unit (SetUnitLog), made perhaps from a unit read before a re-key. The
// caller holds m.mu for writing until the channels are applied.
//
//   - A move (next's project isn't the log's): the log moves to next's
//     project. When that project has a live work log with the log's key,
//     the log stays where it is.
//   - A new key: the log, keyed by a key the unit held, takes the new key,
//     and the new key's binding in place of every binding of a key the
//     unit held, so the log is bound to one key of its issue. A room that
//     holds a held key's binding holds the new key's instead, and a room
//     keeps posting to the new key (BindEgress) while the log gets its
//     replies, as takeRoomBinding does. When another live channel holds the
//     new key's ingress binding (only a unit of the same issue's can), the
//     unit keeps its log, keyed by the new key when that is free, and the
//     log keeps one held key's binding, prev's when it has it, so its posts
//     still reach the issue (a tracker answers to an issue's old key); the
//     issue's comments reach it through the unit, as the relay finds a log.
func (m *memState) unitLogChanges(prev, next UnitState, held []string) ([]Channel, []logWarning) {
	if next.Log == "" {
		return nil, nil
	}
	ch, ok := m.channels[next.Log]
	if !ok || ch.Status != StatusLive || ch.Kind != SourceWork {
		return nil, nil
	}
	ch = copyChannel(ch)
	var rooms []Channel
	var warns []logWarning
	before := copyChannel(ch)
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
		conn := ident.ID(next.Ref.Connection)
		newKey := next.Ref.Key
		old := map[string]bool{}
		for _, k := range held {
			old[k] = k != newKey
		}
		if prev.Ref != nil {
			old[prev.Ref.Key] = true
		}
		newB := Binding{ConnectionID: conn, Ref: newKey, Mode: BindBoth}
		holder, taken := m.ingressHolder(newB)
		conflict := taken && holder.ID != ch.ID && holder.Kind != SourceRoom
		for _, c := range m.channels {
			if c.Status != StatusLive || c.Kind != SourceRoom || c.ID == ch.ID {
				continue
			}
			bs := rebind(c.Bindings, conn, old, newKey)
			if !slices.Equal(bs, c.Bindings) {
				c = copyChannel(c)
				c.Bindings = bs
				rooms = append(rooms, c)
			}
		}
		slices.SortFunc(rooms, func(a, b Channel) int { return strings.Compare(string(a.ID), string(b.ID)) })
		keep := "" // the held key whose binding the log keeps on a conflict
		if conflict {
			for _, b := range ch.Bindings {
				if b.ConnectionID == conn && old[b.Ref] && (keep == "" || prev.Ref != nil && b.Ref == prev.Ref.Key) {
					keep = b.Ref
				}
			}
		}
		ch.Bindings = slices.DeleteFunc(ch.Bindings, func(b Binding) bool {
			return b.ConnectionID == conn && b.Ref != keep && (old[b.Ref] || !conflict && b.Ref == newKey)
		})
		if !conflict {
			ch.Bindings = append(ch.Bindings, newB)
		}
		key, label := unitLogKey(next)
		if k, ok := strings.CutPrefix(ch.Key, string(conn)+"/"); ok && old[k] {
			if o, taken := m.liveChannelByKey(ch.ProjectID, SourceWork, key); taken && o.ID != ch.ID {
				warns = append(warns, logWarning{"units: work log keeps its old key; another live work log has its new key",
					[]any{"unit", string(next.ID), "log", string(ch.ID), "holder", string(o.ID), "key", key}})
			} else {
				ch.Key, ch.Label = key, label
			}
		}
		if conflict {
			warns = append(warns, logWarning{"units: work log keeps its old key's binding; another channel holds its issue's new key's",
				[]any{"unit", string(next.ID), "log", string(ch.ID), "holder", string(holder.ID), "key", newKey}})
		}
	}
	if channelEqual(before, ch) {
		return rooms, warns
	}
	return append(rooms, ch), warns
}

// rebind is a room's bindings bs with the binding of each old key on conn
// on newKey instead, only rendering (BindEgress): the new key's ingress is
// the unit's log's, or the channel's that holds it.
func rebind(bs []Binding, conn ident.ID, old map[string]bool, newKey string) []Binding {
	out := slices.Clone(bs)
	for i := range out {
		if out[i].ConnectionID != conn {
			continue
		}
		if old[out[i].Ref] {
			out[i].Ref = newKey
		}
		if out[i].Ref == newKey {
			out[i].Mode = BindEgress
		}
	}
	// The old keys' bindings and the new key's may now be one.
	var dedup []Binding
	for _, b := range out {
		if !slices.ContainsFunc(dedup, func(x Binding) bool { return x.ConnectionID == b.ConnectionID && x.Ref == b.Ref }) {
			dedup = append(dedup, b)
		}
	}
	return dedup
}

func channelEqual(a, b Channel) bool {
	return a.ProjectID == b.ProjectID && a.Key == b.Key && a.Label == b.Label && slices.Equal(a.Bindings, b.Bindings)
}

// ---- the intercom's side: finding a log through its unit ----

// unitByKey is the unit that key names on connection conn: its ref's key,
// a key its ref held before, or its wrk_ id. ok=false when the intercom has
// no units, or none answers to key.
func (ic *Intercom) unitByKey(conn ident.ID, key string) (UnitState, bool) {
	if ic.units == nil || key == "" {
		return UnitState{}, false
	}
	if id, err := ident.Parse(key); err == nil && id.Kind() == ident.WorkUnit {
		return ic.units.Unit(id)
	}
	return ic.units.UnitByRef(string(conn), key)
}

// unitsByKey is the part of UnitStore a unit of Jam's own is found by.
type unitsByKey interface {
	Unit(id ident.ID) (UnitState, bool)
	UnitByKey(key string) (UnitState, bool)
}

// ownUnitByKey is the unit of Jam's own (UnitState.Own) in project that key
// names: its key or an alias (UnitByKey; a GitHub or GitLab key from before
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
		u, ok = units.UnitByKey(key)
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
	if u, ok := ic.unitByKey(conn, key); ok {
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
		u, ok := ic.unitByKey(conn, key)
		return ok && u.ID == own.ID
	}
	own, ok := TicketUnit(ic.store, conn, inst.Unit)
	return ok && own == key
}

// UnitWorkLog is unit u's work log, made, bound to its issue and recorded
// as the unit's when it has none (unitTicketChannel): a cutover gives each
// open unit one (work-cutover.md, step 4).
func (ic *Intercom) UnitWorkLog(u UnitState) (Channel, error) {
	ch, ok, err := ic.unitTicketChannel(Instance{}, u, true)
	if err == nil && !ok {
		err = fmt.Errorf("unit %s: no work log", u.Key())
	}
	return ch, err
}

// unitTicketChannel is unit u's work log, inst's ticket's: the log the unit
// records, or, with create, a new one, keyed by the unit (unitLogKey) in its
// project (inst's for a unit with none), bound to its issue, and recorded
// as the unit's. An unrecorded live log with that key (one made before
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
			if u.Ref != nil {
				if err := ic.takeRoomBinding(created); err != nil {
					return Channel{}, false, err
				}
			}
			ch, _ = ic.store.GetChannel(created.ID)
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

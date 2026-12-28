package jam

import (
	"cmp"
	"context"
	"fmt"
	"log/slog"
	"slices"
	"sync"
	"time"

	"github.com/aethons-tools/cove/internal/ident"
	"github.com/aethons-tools/cove/internal/signal"
)

// UnitPublisher is where a UnitStore publishes its `unit` signals: a
// signal.Bus, in jam serve.
type UnitPublisher interface {
	Publish(s signal.Signal)
}

// MemUnitStore is the in-memory UnitStore: the units' streams, their state,
// their aliases and their outbox rows, kept in one lock so each append is
// one step.
type MemUnitStore struct {
	pub    UnitPublisher // nil: no signals
	labels UnitLabels
	now    func() time.Time
	logs   *memState    // KeepLogs; nil: the units' work logs aren't kept
	log    *slog.Logger // KeepLogs; nil: no warnings

	// CheckOwners; nil: no owner is allowed.
	owners func(project ident.ID, owner string) bool
	// KeyPrefixes; nil: Create refuses every project.
	prefixes UnitKeyPrefixes

	mu      sync.Mutex
	units   map[ident.ID]*memUnit
	byRef   map[unitKey]ident.ID // the refs' current keys
	byIssue map[unitKey]ident.ID // the refs' tracker ids
	aliases map[unitKey]ident.ID // keys a ref held before (unit_aliases)
	byKey   map[string]ident.ID  // the keys of the units that are Jam's own
	outbox  []OutboxRow
	lastRow int64
}

type memUnit struct {
	n      int // its place in creation order
	state  UnitState
	events []UnitEvent
	ids    map[string]int64 // event id → its seq
}

// unitKey is a connection and a key (or an issue id) within it.
type unitKey struct{ connection, key string }

// NewMemUnitStore returns an empty store that publishes on pub (nil: none)
// and classifies labels by labels (nil: the default prefixes).
func NewMemUnitStore(pub UnitPublisher, labels UnitLabels) *MemUnitStore {
	return &MemUnitStore{
		pub: pub, labels: labels, now: time.Now,
		units: map[ident.ID]*memUnit{}, byRef: map[unitKey]ident.ID{}, byIssue: map[unitKey]ident.ID{}, aliases: map[unitKey]ident.ID{}, byKey: map[string]ident.ID{},
	}
}

var _ UnitStore = (*MemUnitStore)(nil)

// Append implements UnitStore. An event whose id the unit already holds (or
// that an earlier event of evs has) appends nothing.
func (m *MemUnitStore) Append(_ context.Context, unit ident.ID, evs ...UnitEvent) (UnitState, error) {
	return m.append(unit, -1, evs)
}

// AppendAt implements UnitStore. When every event of evs is one the unit
// already holds, it appends nothing and succeeds, wherever the stream is.
func (m *MemUnitStore) AppendAt(_ context.Context, unit ident.ID, seq int64, evs ...UnitEvent) (UnitState, error) {
	return m.append(unit, seq, evs)
}

// KeepLogs has the store keep its units' work logs, channels of store, in
// step with them (unit_logs.go): an append that changes a unit's key or
// project changes its log too, in the same step. Warnings go to log (nil:
// none). Call before using the store.
func (m *MemUnitStore) KeepLogs(store *MemStore, log *slog.Logger) {
	m.logs, m.log = store.memState, log
}

// CheckOwners has the store allow an owner of a unit of a project only when
// isOwner says it is a member or a standing session of the project. Call
// before using the store; without it, no owner is allowed.
func (m *MemUnitStore) CheckOwners(isOwner func(project ident.ID, owner string) bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.owners = isOwner
}

// checksLocked are the UnitChecks of an append to unit, whose state is st
// so far. The caller holds m.mu.
func (m *MemUnitStore) checksLocked(unit ident.ID, st UnitState) UnitChecks {
	return UnitChecks{
		Unit: func(id ident.ID) (UnitState, bool) {
			if id == unit {
				return st, true
			}
			u, ok := m.units[id]
			if !ok {
				return UnitState{}, false
			}
			return u.state, true
		},
		Owner: m.owners,
	}
}

var _ UnitLogs = (*MemUnitStore)(nil)

// SetUnitLog implements UnitLogs. With KeepLogs, it brings the log in step
// with its unit, in case it was made from the unit as it was before a
// re-key or a move.
func (m *MemUnitStore) SetUnitLog(_ context.Context, unit, log ident.ID) error {
	if m.logs != nil {
		m.logs.mu.Lock()
		defer m.logs.mu.Unlock()
	}
	m.mu.Lock()
	u, ok := m.units[unit]
	if !ok {
		m.mu.Unlock()
		return fmt.Errorf("unit %s: %w", unit, ErrNotFound)
	}
	u.state.Log = log
	var warns []logWarning
	if m.logs != nil {
		var chans []Channel
		chans, warns = m.logs.unitLogChanges(UnitState{}, u.state, m.heldKeys(unit, u.state.issueRef(), nil))
		for _, c := range chans {
			m.logs.applyPutChannel(c)
		}
	}
	m.mu.Unlock()
	logWarnings(m.log, warns)
	return nil
}

// heldKeys is the keys on ref's connection that unit's ref held before ref
// (its aliases), and oldKeys. The caller holds m.mu.
func (m *MemUnitStore) heldKeys(unit ident.ID, ref *UnitRef, oldKeys []string) []string {
	if ref == nil {
		return nil
	}
	held := slices.Clone(oldKeys)
	for k, id := range m.aliases {
		if id == unit && k.connection == ref.Connection {
			held = append(held, k.key)
		}
	}
	return held
}

// append appends evs to unit's stream, only while it is at seq when seq >= 0.
// An append that may change the unit's work log holds the channel registry's
// lock, taken before the store's, until the log's change is applied.
func (m *MemUnitStore) append(unit ident.ID, seq int64, evs []UnitEvent) (UnitState, error) {
	var logs *memState
	if m.logs != nil && changesLog(evs) {
		logs = m.logs
		logs.mu.Lock()
		defer logs.mu.Unlock()
	}
	m.mu.Lock()
	u, ok := m.units[unit]
	if !ok {
		m.mu.Unlock()
		return UnitState{}, fmt.Errorf("unit %s: %w", unit, ErrNotFound)
	}
	var fresh []UnitEvent
	seen := map[string]bool{}
	for _, ev := range evs {
		if err := ev.checkAppend(); err != nil {
			m.mu.Unlock()
			return UnitState{}, err
		}
		ev.ID = cmp.Or(ev.ID, ident.New(ident.WorkUnit).Body())
		if _, held := u.ids[ev.ID]; held || seen[ev.ID] {
			continue
		}
		seen[ev.ID] = true
		ev.Data = cloneUnitData(ev.Data)
		fresh = append(fresh, ev)
	}
	if len(fresh) == 0 {
		st := u.state.Clone()
		m.mu.Unlock()
		return st, nil
	}
	if seq >= 0 && u.state.Seq != seq {
		m.mu.Unlock()
		return UnitState{}, fmt.Errorf("unit %s at seq %d, not %d: %w", unit, u.state.Seq, seq, ErrUnitMoved)
	}
	now := m.now()
	st := u.state
	var rows []OutboxRow
	var oldKeys []string
	for i := range fresh {
		ev := &fresh[i]
		ev.Unit, ev.Seq, ev.Recorded = unit, st.Seq+1, now
		ev.Source = cmp.Or(ev.Source, UnitSourceJam)
		if ev.At.IsZero() {
			ev.At = now
		}
		if err := CheckUnitEvent(st, *ev, m.checksLocked(unit, st)); err != nil {
			m.mu.Unlock()
			return UnitState{}, err
		}
		prev := st
		st = ApplyUnitEvent(st, *ev, m.labels)
		if prev.Ref != nil && st.Ref != nil && prev.Ref.Key != st.Ref.Key {
			oldKeys = append(oldKeys, prev.Ref.Key)
		}
		for _, op := range outboxOps(st, *ev) {
			rows = append(rows, OutboxRow{Unit: unit, Seq: ev.Seq, Connection: st.Ref.Connection, Op: op, ClockFrom: now, NextAt: now})
		}
	}
	if err := m.checkRef(unit, u.state.issueRef(), st.issueRef()); err != nil {
		m.mu.Unlock()
		return UnitState{}, err
	}
	if err := m.checkKey(unit, st.UnitKey); err != nil {
		m.mu.Unlock()
		return UnitState{}, err
	}
	var warns []logWarning
	if logs != nil {
		var chans []Channel
		chans, warns = logs.unitLogChanges(u.state, st, m.heldKeys(unit, st.issueRef(), oldKeys))
		for _, c := range chans {
			logs.applyPutChannel(c)
		}
	}
	m.indexRef(unit, u.state.issueRef(), st.issueRef(), oldKeys)
	if st.UnitKey != "" {
		m.byKey[st.UnitKey] = unit
	}
	for i := range rows {
		m.lastRow++
		rows[i].ID = m.lastRow
	}
	m.outbox = append(m.outbox, rows...)
	if !u.state.Own() && st.Own() {
		m.dropOutboxLocked(unit, now)
	}
	for _, ev := range fresh {
		u.ids[ev.ID] = ev.Seq
	}
	u.events = append(u.events, fresh...)
	u.state = st
	sig := m.signalLocked(st, fresh[len(fresh)-1], now)
	m.mu.Unlock()
	logWarnings(m.log, warns)
	m.publish(sig)
	return st.Clone(), nil
}

// checkRef reports whether unit may move from ref old to ref next: no other
// unit holds next's key or its issue id. The caller holds m.mu.
func (m *MemUnitStore) checkRef(unit ident.ID, old, next *UnitRef) error {
	if next == nil {
		return nil
	}
	if holder, ok := m.byRef[unitKey{next.Connection, next.Key}]; ok && holder != unit {
		return fmt.Errorf("%s %s: %w", next.Connection, next.Key, ErrUnitRefTaken)
	}
	if next.Issue != "" {
		if holder, ok := m.byIssue[unitKey{next.Connection, next.Issue}]; ok && holder != unit {
			return fmt.Errorf("%s issue %s: %w", next.Connection, next.Issue, ErrUnitRefTaken)
		}
	}
	return nil
}

// dropOutboxLocked marks unit's open outbox rows failed at now: its
// cutover drops the moves and comments still on their way to its tracker,
// which no longer backs it (work-cutover.md, the apply's step 2). The
// caller holds m.mu.
func (m *MemUnitStore) dropOutboxLocked(unit ident.ID, now time.Time) {
	for i := range m.outbox {
		if r := &m.outbox[i]; r.Unit == unit && r.DoneAt.IsZero() && r.FailedAt.IsZero() {
			r.FailedAt, r.Error = now, "dropped at the unit's cutover"
		}
	}
}

// checkKey reports whether unit may hold key as Jam's own: no other unit
// holds it, as its key or its issue's ("" = no key). The caller holds m.mu.
func (m *MemUnitStore) checkKey(unit ident.ID, key string) error {
	if key == "" {
		return nil
	}
	if holder, ok := m.byKey[key]; ok && holder != unit {
		return fmt.Errorf("key %s: %w", key, ErrUnitRefTaken)
	}
	for _, u := range m.units {
		if r := u.state.issueRef(); u.state.ID != unit && u.state.UnitKey == "" && r != nil && r.Key == key {
			return fmt.Errorf("key %s: %w", key, ErrUnitRefTaken)
		}
	}
	for k, holder := range m.aliases {
		if k.key == key && holder != unit {
			return fmt.Errorf("key %s, an alias: %w", key, ErrUnitRefTaken)
		}
	}
	return nil
}

// indexRef re-indexes unit from ref old to ref next, keeping each key it
// held before (oldKeys) as an alias. A key is one unit's alias at most,
// the last one that held it, and a unit's current key wins over another
// unit's alias: an alias never shadows it, and taking a key drops the
// alias. The caller holds m.mu.
func (m *MemUnitStore) indexRef(unit ident.ID, old, next *UnitRef, oldKeys []string) {
	if old != nil {
		delete(m.byRef, unitKey{old.Connection, old.Key})
		if old.Issue != "" {
			delete(m.byIssue, unitKey{old.Connection, old.Issue})
		}
	}
	if next == nil {
		return
	}
	for _, k := range oldKeys {
		key := unitKey{next.Connection, k}
		if _, current := m.byRef[key]; !current && k != next.Key {
			m.aliases[key] = unit
		}
	}
	key := unitKey{next.Connection, next.Key}
	m.byRef[key] = unit
	delete(m.aliases, key)
	if next.Issue != "" {
		m.byIssue[unitKey{next.Connection, next.Issue}] = unit
	}
}

// CreateRef implements UnitStore.
func (m *MemUnitStore) CreateRef(_ context.Context, project ident.ID, ref *UnitRef, reference bool) (UnitState, error) {
	if ref != nil && (ref.Connection == "" || ref.Key == "") {
		return UnitState{}, fmt.Errorf("unit ref needs a connection and a key: %+v", *ref)
	}
	m.mu.Lock()
	if ref != nil {
		id, ok := m.byRef[unitKey{ref.Connection, ref.Key}]
		if !ok && ref.Issue != "" {
			id, ok = m.byIssue[unitKey{ref.Connection, ref.Issue}]
		}
		if ok {
			st := m.units[id].state.Clone()
			m.mu.Unlock()
			return st, nil
		}
	}
	now := m.now()
	id := ident.New(ident.WorkUnit)
	d := UnitCreatedData{Project: project, Reference: reference}
	if ref != nil {
		r := *ref
		d.Ref = &r
	}
	ev := UnitEvent{Unit: id, Seq: 1, ID: ident.New(ident.WorkUnit).Body(), Kind: KindUnitCreated, Source: UnitSourceJam, At: now, Recorded: now, Data: d}
	st := ApplyUnitEvent(UnitState{}, ev, m.labels)
	m.units[id] = &memUnit{n: len(m.units), state: st, events: []UnitEvent{ev}, ids: map[string]int64{ev.ID: 1}}
	m.indexRef(id, nil, st.Ref, nil)
	sig := m.signalLocked(st, ev, now)
	m.mu.Unlock()
	m.publish(sig)
	return st.Clone(), nil
}

// KeyPrefixes has the store mint a project's keys with the key-prefix
// prefixes gives it. Call before using the store; without it, Create
// refuses every project.
func (m *MemUnitStore) KeyPrefixes(prefixes UnitKeyPrefixes) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.prefixes = prefixes
}

// Create implements UnitStore (work-unit-stream.md#identity): it mints the
// key <prefix>-<n>, n one more than the highest number of any unit's key or
// alias with the project's prefix, and appends its unit.created, by actor,
// after CheckUnitEvent.
func (m *MemUnitStore) Create(_ context.Context, project ident.ID, f UnitFields, actor string) (UnitState, error) {
	m.mu.Lock()
	prefix, err := projectKeyPrefix(m.prefixes, project)
	if err != nil {
		m.mu.Unlock()
		return UnitState{}, err
	}
	n := m.keyPrefixUseLocked(prefix).Last
	now := m.now()
	id := ident.New(ident.WorkUnit)
	d := UnitCreatedData{Project: project, Key: fmt.Sprintf("%s-%d", prefix, n+1), UnitFields: f}
	ev := UnitEvent{Unit: id, Seq: 1, ID: ident.New(ident.WorkUnit).Body(), Kind: KindUnitCreated, Source: UnitSourceJam, Actor: actor, At: now, Recorded: now, Data: cloneUnitData(d)}
	if err := CheckUnitEvent(UnitState{ID: id, Project: project}, ev, m.checksLocked(id, UnitState{ID: id, Project: project})); err != nil {
		m.mu.Unlock()
		return UnitState{}, err
	}
	if err := m.checkKey(id, d.Key); err != nil {
		m.mu.Unlock()
		return UnitState{}, err
	}
	st := ApplyUnitEvent(UnitState{}, ev, m.labels)
	m.units[id] = &memUnit{n: len(m.units), state: st, events: []UnitEvent{ev}, ids: map[string]int64{ev.ID: 1}}
	m.byKey[st.UnitKey] = id
	sig := m.signalLocked(st, ev, now)
	m.mu.Unlock()
	m.publish(sig)
	return st.Clone(), nil
}

// KeyPrefixUse implements UnitStore.
func (m *MemUnitStore) KeyPrefixUse(prefix string) KeyPrefixUse {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.keyPrefixUseLocked(prefix)
}

// keyPrefixUseLocked is KeyPrefixUse for a caller holding m.mu.
func (m *MemUnitStore) keyPrefixUseLocked(prefix string) KeyPrefixUse {
	var use KeyPrefixUse
	add := func(u *memUnit, key string) {
		if n := unitKeyNumber(key, prefix); n > 0 {
			use.Last = max(use.Last, n)
			// A reference unit is in no project, as a NULL project_id is in PG.
			if u.state.Project != "" && !slices.Contains(use.Projects, u.state.Project) {
				use.Projects = append(use.Projects, u.state.Project)
			}
		}
	}
	for _, u := range m.units {
		add(u, u.state.Key())
		if r := u.state.issueRef(); r != nil {
			add(u, r.Key)
		}
	}
	for k, id := range m.aliases {
		if u, ok := m.units[id]; ok {
			add(u, k.key)
		}
	}
	slices.Sort(use.Projects)
	return use
}

// projectKeyPrefix is project's key-prefix by prefixes.
func projectKeyPrefix(prefixes UnitKeyPrefixes, project ident.ID) (string, error) {
	if prefixes == nil {
		return "", fmt.Errorf("project %s: no key prefix: %w", project, ErrUnitRefused)
	}
	prefix, ok := prefixes(project)
	if !ok {
		return "", fmt.Errorf("project %s: no key prefix: %w", project, ErrUnitRefused)
	}
	if !unitKeyPrefix.MatchString(prefix) {
		return "", fmt.Errorf("project %s: key prefix %q isn't 1 to 10 capital letters or digits, starting with a letter", project, prefix)
	}
	return prefix, nil
}

// UnitByKey implements UnitStore: by a unit of Jam's own's key, then by a
// tracker-backed unit's issue key (the earliest unit's, should two
// connections hold it), then by an alias (the newest unit's).
func (m *MemUnitStore) UnitByKey(key string) (UnitState, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if id, ok := m.byKey[key]; ok {
		return m.units[id].state.Clone(), true
	}
	var found *memUnit
	for k, id := range m.byRef {
		if u := m.units[id]; k.key == key && !u.state.Own() && (found == nil || u.n < found.n) {
			found = u
		}
	}
	if found == nil {
		for k, id := range m.aliases {
			if u := m.units[id]; k.key == key && (found == nil || u.n > found.n) {
				found = u
			}
		}
	}
	if found == nil {
		return UnitState{}, false
	}
	return found.state.Clone(), true
}

// Unit implements UnitStore.
func (m *MemUnitStore) Unit(id ident.ID) (UnitState, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	u, ok := m.units[id]
	if !ok {
		return UnitState{}, false
	}
	return u.state.Clone(), true
}

// UnitByRef implements UnitStore: by a unit's current key first, then by a
// key a unit's ref held before. A unit cut over from its tracker is found
// by its imported issue, as the units still on the tracker name it (its
// Ref is nil: see UnitState.Own).
func (m *MemUnitStore) UnitByRef(connection, key string) (UnitState, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	k := unitKey{connection, key}
	id, ok := m.byRef[k]
	if !ok {
		id, ok = m.aliases[k]
	}
	if !ok {
		return UnitState{}, false
	}
	return m.units[id].state.Clone(), true
}

// UnitByIssue implements UnitStore; as UnitByRef, it finds a cut-over unit
// by its imported issue.
func (m *MemUnitStore) UnitByIssue(connection, issueID string) (UnitState, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	id, ok := m.byIssue[unitKey{connection, issueID}]
	if !ok {
		return UnitState{}, false
	}
	return m.units[id].state.Clone(), true
}

// UnitByLog implements UnitStore.
func (m *MemUnitStore) UnitByLog(log ident.ID) (UnitState, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var found *memUnit
	for _, u := range m.units {
		if log != "" && u.state.Log == log && (found == nil || u.n > found.n) {
			found = u
		}
	}
	if found == nil {
		return UnitState{}, false
	}
	return found.state.Clone(), true
}

// List implements UnitStore, oldest unit first.
func (m *MemUnitStore) List(f UnitFilter) []UnitState {
	m.mu.Lock()
	defer m.mu.Unlock()
	var units []*memUnit
	for _, u := range m.units {
		if f.Match(u.state) {
			units = append(units, u)
		}
	}
	slices.SortFunc(units, func(a, b *memUnit) int { return cmp.Compare(a.n, b.n) })
	if f.Limit > 0 && len(units) > f.Limit {
		units = units[:f.Limit]
	}
	out := make([]UnitState, len(units))
	for i, u := range units {
		out[i] = u.state.Clone()
	}
	return out
}

// Events implements UnitStore: unit's events after afterSeq, oldest first,
// at most limit (<= 0: all).
func (m *MemUnitStore) Events(unit ident.ID, afterSeq int64, limit int) []UnitEvent {
	m.mu.Lock()
	defer m.mu.Unlock()
	u, ok := m.units[unit]
	if !ok {
		return nil
	}
	evs := u.events[min(max(afterSeq, 0), int64(len(u.events))):]
	if limit > 0 && len(evs) > limit {
		evs = evs[:limit]
	}
	out := slices.Clone(evs)
	for i := range out {
		out[i].Data = cloneUnitData(out[i].Data)
	}
	return out
}

// OutboxRows lists unit's outbox rows, in order.
func (m *MemUnitStore) OutboxRows(unit ident.ID) []OutboxRow {
	m.mu.Lock()
	defer m.mu.Unlock()
	var out []OutboxRow
	for _, r := range m.outbox {
		if r.Unit == unit {
			out = append(out, r)
		}
	}
	return out
}

var _ UnitOutbox = (*MemUnitStore)(nil)

// OutboxOpen implements UnitOutbox.
func (m *MemUnitStore) OutboxOpen(connection string) []OutboxRow {
	m.mu.Lock()
	defer m.mu.Unlock()
	var out []OutboxRow
	for _, r := range m.outbox {
		if r.Connection == connection && r.DoneAt.IsZero() && r.FailedAt.IsZero() {
			out = append(out, r)
		}
	}
	return out
}

// UpdateOutboxRow implements UnitOutbox. A row already done or failed,
// such as one its unit's cutover dropped while an adapter held a copy,
// stays as it is.
func (m *MemUnitStore) UpdateOutboxRow(_ context.Context, row OutboxRow) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	i := slices.IndexFunc(m.outbox, func(r OutboxRow) bool { return r.ID == row.ID })
	if i < 0 {
		return fmt.Errorf("outbox row %d: %w", row.ID, ErrNotFound)
	}
	r := &m.outbox[i]
	if !r.DoneAt.IsZero() || !r.FailedAt.IsZero() {
		return nil
	}
	r.Attempts, r.ClockFrom, r.Held, r.NextAt = row.Attempts, row.ClockFrom, row.Held, row.NextAt
	r.DoneAt, r.FailedAt, r.Error = row.DoneAt, row.FailedAt, row.Error
	return nil
}

// OutboxCounts implements UnitOutbox.
func (m *MemUnitStore) OutboxCounts(connection string) OutboxCounts {
	m.mu.Lock()
	defer m.mu.Unlock()
	var c OutboxCounts
	for _, r := range m.outbox {
		switch {
		case r.Connection != connection, !r.DoneAt.IsZero():
		case !r.FailedAt.IsZero():
			c.Failed++
		case r.Held:
			c.Held++
		default:
			c.Pending++
		}
	}
	return c
}

// signalLocked is the `unit` signal for st after ev, its last event: it
// names st's project, or, for a reference unit, each project whose units it
// blocks. The caller holds m.mu.
func (m *MemUnitStore) signalLocked(st UnitState, ev UnitEvent, now time.Time) signal.Signal {
	var projects []string
	if st.Project != "" {
		projects = []string{string(st.Project)}
	}
	if st.Reference {
		for _, u := range m.units {
			if u.state.Project != "" && slices.Contains(u.state.Blockers, st.ID) {
				projects = append(projects, string(u.state.Project))
			}
		}
		slices.Sort(projects)
		projects = slices.Compact(projects)
	}
	b := &signal.Unit{Unit: string(st.ID), Projects: projects, Kind: string(ev.Kind), Seq: ev.Seq}
	if st.UnitKey != "" || st.Ref != nil {
		b.Key = st.Key()
	}
	return signal.Signal{V: signal.Version, ID: signal.UnitID(string(st.ID), ev.Seq), At: now, Source: signal.SourceUnit, Unit: b}
}

func (m *MemUnitStore) publish(s signal.Signal) {
	if m.pub != nil {
		m.pub.Publish(s)
	}
}

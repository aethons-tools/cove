package jam

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"time"

	"github.com/aethons-tools/cove/internal/ident"
	"github.com/aethons-tools/cove/internal/signal"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
)

// PgUnitStore is the UnitStore on Postgres (work-unit-stream.md#storage):
// units, unit_events and unit_state, with unit_outbox and unit_aliases.
// An append locks the unit's units row, inserts its events and their outbox
// rows, and rewrites its unit_state row, all in one transaction.
type PgUnitStore struct {
	pool   *pgxpool.Pool
	pub    UnitPublisher // nil: no signals
	labels UnitLabels
	log    *slog.Logger
	now    func() time.Time
	logs   *PostgresStore // KeepLogs; nil: the units' work logs aren't kept

	owners   func(project ident.ID, owner string) bool // CheckOwners; nil: no owner is allowed
	prefixes UnitKeyPrefixes                           // KeyPrefixes; nil: Create refuses every project
}

var _ UnitStore = (*PgUnitStore)(nil)

// KeepLogs has the store keep its units' work logs, channels of store, in
// step with them (unit_logs.go): an append that changes a unit's key or
// project writes its log's change in the append's transaction. store must
// be on the same database. Call before using the store.
func (s *PgUnitStore) KeepLogs(store *PostgresStore) { s.logs = store }

// CheckOwners has the store allow an owner of a unit of a project only when
// isOwner says it is a member or a standing session of the project. Call
// before using the store; without it, no owner is allowed.
func (s *PgUnitStore) CheckOwners(isOwner func(project ident.ID, owner string) bool) {
	s.owners = isOwner
}

// KeyPrefixes has the store mint a project's keys with the key-prefix
// prefixes gives it. Call before using the store; without it, Create
// refuses every project.
func (s *PgUnitStore) KeyPrefixes(prefixes UnitKeyPrefixes) { s.prefixes = prefixes }

// checksTx are the UnitChecks of an append to unit, whose state is st so
// far, reading the other units in tx.
func (s *PgUnitStore) checksTx(ctx context.Context, tx pgx.Tx, unit ident.ID, st UnitState) UnitChecks {
	return UnitChecks{
		Unit: func(id ident.ID) (UnitState, bool) {
			if id == unit {
				return st, true
			}
			u, ok, err := unitWhereTx(ctx, tx, `u.id = $1`, id)
			if err != nil {
				s.log.Error("pgstore: units: read for a check failed", "unit", id, "err", err)
			}
			return u, ok
		},
		Owner: s.owners,
	}
}

var _ UnitLogs = (*PgUnitStore)(nil)

// SetUnitLog implements UnitLogs. With KeepLogs, it brings the log in step
// with its unit in the same transaction, in case it was made from the unit
// as it was before a re-key or a move.
func (s *PgUnitStore) SetUnitLog(ctx context.Context, unit, log ident.ID) error {
	logs := s.logs
	if logs != nil {
		logs.mu.Lock()
		defer logs.mu.Unlock()
	}
	var chans []Channel
	var warns []logWarning
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		chans, warns = nil, nil
		st, err := lockUnitTx(ctx, tx, unit)
		if err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `UPDATE units SET log_channel_id = $2 WHERE id = $1`, unit, log); err != nil {
			return err
		}
		if logs == nil {
			return nil
		}
		st.Log = log
		held, err := heldKeysTx(ctx, tx, st)
		if err != nil {
			return err
		}
		chans, warns = logs.unitLogChanges(UnitState{}, st, held)
		for _, c := range chans {
			if err := putChannelTx(ctx, tx, c); err != nil {
				return err
			}
		}
		return nil
	})
	if errors.Is(err, ErrNotFound) {
		return err
	}
	if err != nil {
		return fmt.Errorf("pgstore: units: set log: %w", err)
	}
	for _, c := range chans {
		logs.applyPutChannel(c)
	}
	logWarnings(s.log, warns)
	return nil
}

// heldKeysTx is the keys on the connection of st's issue (its ref, or the
// one it was imported from) that its ref held before (its aliases).
func heldKeysTx(ctx context.Context, tx pgx.Tx, st UnitState) ([]string, error) {
	ref := st.issueRef()
	if ref == nil {
		return nil, nil
	}
	rows, err := tx.Query(ctx, `SELECT key FROM unit_aliases WHERE unit_id = $1 AND connection = $2`, st.ID, ref.Connection)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowTo[string])
}

// NewPgUnitStore returns the store on pool (migrated: NewPostgresStore),
// publishing on pub (nil: none) and classifying labels by labels (nil: the
// default prefixes). It projects the state of each unit that has none, the
// units migration 0034 backfilled.
func NewPgUnitStore(ctx context.Context, pool *pgxpool.Pool, pub UnitPublisher, labels UnitLabels, log *slog.Logger) (*PgUnitStore, error) {
	if log == nil {
		log = slog.New(slog.NewTextHandler(discard{}, nil))
	}
	s := &PgUnitStore{pool: pool, pub: pub, labels: labels, log: log, now: time.Now}
	if err := s.projectMissing(ctx); err != nil {
		return nil, fmt.Errorf("pgstore: project units: %w", err)
	}
	return s, nil
}

// projectMissing writes the unit_state row of each unit that has none.
func (s *PgUnitStore) projectMissing(ctx context.Context) error {
	rows, err := s.pool.Query(ctx, `SELECT id FROM units u WHERE NOT EXISTS (SELECT 1 FROM unit_state s WHERE s.unit_id = u.id) ORDER BY n`)
	if err != nil {
		return err
	}
	ids, err := pgx.CollectRows(rows, pgx.RowTo[ident.ID])
	if err != nil {
		return err
	}
	for _, id := range ids {
		if err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
			if _, err := tx.Exec(ctx, `SELECT 1 FROM units WHERE id = $1 FOR UPDATE`, id); err != nil {
				return err
			}
			evs, err := unitEventsTx(ctx, tx, id, 0, 0)
			if err != nil {
				return err
			}
			if len(evs) == 0 {
				return fmt.Errorf("unit %s has no events", id)
			}
			st := ProjectUnit(evs, s.labels)
			var log *string
			if err := tx.QueryRow(ctx, `SELECT log_channel_id FROM units WHERE id = $1`, id).Scan(&log); err != nil {
				return err
			}
			if log != nil {
				st.Log = ident.ID(*log)
			}
			return putUnitStateTx(ctx, tx, st, `ON CONFLICT (unit_id) DO NOTHING`)
		}); err != nil {
			return fmt.Errorf("unit %s: %w", id, err)
		}
	}
	return nil
}

// Append implements UnitStore. An event whose id the unit already holds (or
// that an earlier event of evs has) appends nothing.
func (s *PgUnitStore) Append(ctx context.Context, unit ident.ID, evs ...UnitEvent) (UnitState, error) {
	return s.append(ctx, unit, -1, evs)
}

// AppendAt implements UnitStore. When every event of evs is one the unit
// already holds, it appends nothing and succeeds, wherever the stream is.
func (s *PgUnitStore) AppendAt(ctx context.Context, unit ident.ID, seq int64, evs ...UnitEvent) (UnitState, error) {
	return s.append(ctx, unit, seq, evs)
}

// append appends evs to unit's stream, only while it is at seq when seq >= 0.
// An append that may change the unit's work log holds the channel registry's
// lock, taken before the unit's row lock, until the log's change is applied
// to the registry once the transaction commits.
func (s *PgUnitStore) append(ctx context.Context, unit ident.ID, seq int64, evs []UnitEvent) (UnitState, error) {
	for _, ev := range evs {
		if err := ev.checkAppend(); err != nil {
			return UnitState{}, err
		}
	}
	var logs *PostgresStore
	if s.logs != nil && changesLog(evs) {
		logs = s.logs
		logs.mu.Lock()
		defer logs.mu.Unlock()
	}
	var st UnitState
	var sig *signal.Signal
	var chans []Channel
	var warns []logWarning
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		sig, chans, warns = nil, nil, nil
		prev, err := lockUnitTx(ctx, tx, unit)
		if err != nil {
			return err
		}
		fresh, err := freshEventsTx(ctx, tx, unit, evs)
		if err != nil {
			return err
		}
		if len(fresh) == 0 {
			st = prev
			return nil
		}
		if seq >= 0 && prev.Seq != seq {
			return fmt.Errorf("unit %s at seq %d, not %d: %w", unit, prev.Seq, seq, ErrUnitMoved)
		}
		now := s.now().UTC().Truncate(time.Microsecond)
		st = prev
		var rows []OutboxRow
		var oldKeys []string
		for i := range fresh {
			ev := &fresh[i]
			ev.Unit, ev.Seq, ev.Recorded = unit, st.Seq+1, now
			ev.Source = cmp.Or(ev.Source, UnitSourceJam)
			if ev.At.IsZero() {
				ev.At = now
			}
			ev.At = ev.At.UTC().Truncate(time.Microsecond) // as timestamptz keeps it
			if err := CheckUnitEvent(st, *ev, s.checksTx(ctx, tx, unit, st)); err != nil {
				return err
			}
			before := st
			st = ApplyUnitEvent(st, *ev, s.labels)
			if before.Ref != nil && st.Ref != nil && before.Ref.Key != st.Ref.Key {
				oldKeys = append(oldKeys, before.Ref.Key)
			}
			for _, op := range outboxOps(st, *ev) {
				rows = append(rows, OutboxRow{Unit: unit, Seq: ev.Seq, Connection: st.Ref.Connection, Op: op, ClockFrom: now, NextAt: now})
			}
		}
		if err := checkUnitRefTx(ctx, tx, unit, st.issueRef()); err != nil {
			return err
		}
		if err := checkUnitKeyTx(ctx, tx, unit, st.UnitKey); err != nil {
			return err
		}
		if err := putUnitRowTx(ctx, tx, st, oldKeys); err != nil {
			return err
		}
		if !prev.Own() && st.Own() {
			// Its cutover drops the moves and comments still on their way to
			// its tracker, which no longer backs it (work-cutover.md, step 2).
			if _, err := tx.Exec(ctx, `UPDATE unit_outbox SET failed_at = $2, error = 'dropped at the unit''s cutover'
				WHERE unit_id = $1 AND done_at IS NULL AND failed_at IS NULL`, unit, now); err != nil {
				return err
			}
		}
		if logs != nil {
			held, err := heldKeysTx(ctx, tx, st)
			if err != nil {
				return err
			}
			chans, warns = logs.unitLogChanges(prev, st, held)
			for _, c := range chans {
				if err := putChannelTx(ctx, tx, c); err != nil {
					return err
				}
			}
		}
		for _, ev := range fresh {
			if err := insertUnitEventTx(ctx, tx, ev); err != nil {
				return err
			}
		}
		for _, r := range rows {
			op, err := json.Marshal(r.Op)
			if err != nil {
				return err
			}
			if _, err := tx.Exec(ctx, `INSERT INTO unit_outbox (unit_id, seq, connection, op, clock_from, next_at) VALUES ($1, $2, $3, $4, $5, $6)`,
				r.Unit, r.Seq, r.Connection, op, r.ClockFrom, r.NextAt); err != nil {
				return err
			}
		}
		if err := putUnitStateTx(ctx, tx, st, `ON CONFLICT (unit_id) DO UPDATE SET seq = EXCLUDED.seq, state = EXCLUDED.state,
			status = EXCLUDED.status, dispatch = EXCLUDED.dispatch, gone = EXCLUDED.gone, priority = EXCLUDED.priority, updated = EXCLUDED.updated,
			lane = EXCLUDED.lane, owner = EXCLUDED.owner`); err != nil {
			return err
		}
		g, err := unitSignalTx(ctx, tx, st, fresh[len(fresh)-1], now)
		sig = &g
		return err
	})
	if err != nil {
		if isRefViolation(err) {
			// Another unit took the ref meanwhile.
			err = fmt.Errorf("unit %s: %w", unit, ErrUnitRefTaken)
		}
		return UnitState{}, unitTxErr("append", err)
	}
	for _, c := range chans {
		logs.applyPutChannel(c)
	}
	logWarnings(s.log, warns)
	s.publish(sig)
	return st, nil
}

// lockUnitTx locks unit's units row and reads its state.
func lockUnitTx(ctx context.Context, tx pgx.Tx, unit ident.ID) (UnitState, error) {
	st, ok, err := unitWhereTx(ctx, tx, `u.id = $1 FOR UPDATE OF u`, unit)
	if err == nil && !ok {
		err = fmt.Errorf("unit %s: %w", unit, ErrNotFound)
	}
	return st, err
}

// freshEventsTx is evs less those whose id unit already holds or an earlier
// event of evs has, each with an id (a fresh one when it has none) and its
// own copy of its data.
func freshEventsTx(ctx context.Context, tx pgx.Tx, unit ident.ID, evs []UnitEvent) ([]UnitEvent, error) {
	var fresh []UnitEvent
	var ids []string
	seen := map[string]bool{}
	for _, ev := range evs {
		ev.ID = cmp.Or(ev.ID, ident.New(ident.WorkUnit).Body())
		if seen[ev.ID] {
			continue
		}
		seen[ev.ID] = true
		ev.Data = cloneUnitData(ev.Data)
		fresh = append(fresh, ev)
		ids = append(ids, ev.ID)
	}
	rows, err := tx.Query(ctx, `SELECT id FROM unit_events WHERE unit_id = $1 AND id = ANY($2)`, unit, ids)
	if err != nil {
		return nil, err
	}
	held, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return nil, err
	}
	return slices.DeleteFunc(fresh, func(ev UnitEvent) bool { return slices.Contains(held, ev.ID) }), nil
}

// checkUnitRefTx reports whether unit may hold ref: no other unit holds its
// key or its issue id.
func checkUnitRefTx(ctx context.Context, tx pgx.Tx, unit ident.ID, ref *UnitRef) error {
	if ref == nil {
		return nil
	}
	var n int
	if err := tx.QueryRow(ctx, `SELECT count(*) FROM units WHERE connection = $1 AND ref_key = $2 AND id <> $3`, ref.Connection, ref.Key, unit).Scan(&n); err != nil {
		return err
	}
	if n > 0 {
		return fmt.Errorf("%s %s: %w", ref.Connection, ref.Key, ErrUnitRefTaken)
	}
	if ref.Issue == "" {
		return nil
	}
	if err := tx.QueryRow(ctx, `SELECT count(*) FROM units WHERE connection = $1 AND issue_id = $2 AND id <> $3`, ref.Connection, ref.Issue, unit).Scan(&n); err != nil {
		return err
	}
	if n > 0 {
		return fmt.Errorf("%s issue %s: %w", ref.Connection, ref.Issue, ErrUnitRefTaken)
	}
	return nil
}

// checkUnitKeyTx reports whether unit may hold key as Jam's own: no other
// unit holds it, as its key or its issue's, or as an alias ("" = no key).
func checkUnitKeyTx(ctx context.Context, tx pgx.Tx, unit ident.ID, key string) error {
	if key == "" {
		return nil
	}
	var n int
	if err := tx.QueryRow(ctx, `SELECT count(*) FROM units WHERE (key = $1 OR (key IS NULL AND ref_key = $1)) AND id <> $2`, key, unit).Scan(&n); err != nil {
		return err
	}
	if n > 0 {
		return fmt.Errorf("key %s: %w", key, ErrUnitRefTaken)
	}
	if err := tx.QueryRow(ctx, `SELECT count(*) FROM unit_aliases WHERE key = $1 AND unit_id <> $2`, key, unit).Scan(&n); err != nil {
		return err
	}
	if n > 0 {
		return fmt.Errorf("key %s, an alias: %w", key, ErrUnitRefTaken)
	}
	return nil
}

// putUnitRowTx writes st's identity to its units row, with its issue (its
// ref, or the one it was imported from), and keeps each key its ref held
// before (oldKeys) as an alias, as MemUnitStore.indexRef does: a
// key is one unit's alias at most, the last one that held it, and a unit's
// current key wins over another unit's alias.
func putUnitRowTx(ctx context.Context, tx pgx.Tx, st UnitState, oldKeys []string) error {
	var conn, refKey, issue, url *string
	ref := st.issueRef()
	if ref != nil {
		conn, refKey, issue, url = &ref.Connection, &ref.Key, nullString(ref.Issue), nullString(ref.URL)
	}
	// Its key: its own (checkUnitKeyTx kept it unique), or its issue's, unless
	// another unit holds that one (a unit of the same key on another
	// connection, or one of Jam's own).
	var key *string
	if st.UnitKey != "" || st.Ref != nil {
		k := st.Key()
		key = &k
	}
	var keyNum *int64
	if key != nil {
		if n := keyNumber(*key); n > 0 {
			keyNum = &n
		}
	}
	if _, err := tx.Exec(ctx, `UPDATE units SET project_id = $2, connection = $3, ref_key = $4, issue_id = $5, url = $6, reference = $7,
		key = CASE WHEN $10 AND EXISTS (SELECT 1 FROM units o WHERE o.key = $8 AND o.id <> $1) THEN NULL ELSE $8::text END,
		key_number = CASE WHEN $10 AND EXISTS (SELECT 1 FROM units o WHERE o.key = $8 AND o.id <> $1) THEN NULL ELSE $9::bigint END
		WHERE id = $1`,
		st.ID, nullString(string(st.Project)), conn, refKey, issue, url, st.Reference, key, keyNum, !st.Own()); err != nil {
		return err
	}
	if ref == nil {
		return nil
	}
	for _, k := range oldKeys {
		if k == ref.Key {
			continue
		}
		if _, err := tx.Exec(ctx, `INSERT INTO unit_aliases (connection, key, unit_id)
			SELECT $1, $2, $3 WHERE NOT EXISTS (SELECT 1 FROM units WHERE connection = $1 AND ref_key = $2)
			ON CONFLICT (connection, key) DO UPDATE SET unit_id = EXCLUDED.unit_id`, ref.Connection, k, st.ID); err != nil {
			return err
		}
	}
	_, err := tx.Exec(ctx, `DELETE FROM unit_aliases WHERE connection = $1 AND key = $2`, ref.Connection, ref.Key)
	return err
}

func insertUnitEventTx(ctx context.Context, tx pgx.Tx, ev UnitEvent) error {
	data, err := json.Marshal(ev.Data)
	if err != nil {
		return err
	}
	_, err = tx.Exec(ctx, `INSERT INTO unit_events (unit_id, seq, id, kind, source, actor, at, recorded_at, data) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9)`,
		ev.Unit, ev.Seq, ev.ID, string(ev.Kind), ev.Source, ev.Actor, ev.At, ev.Recorded, data)
	return err
}

// putUnitStateTx writes st's unit_state row, onConflict saying what an
// existing row does.
func putUnitStateTx(ctx context.Context, tx pgx.Tx, st UnitState, onConflict string) error {
	doc, err := json.Marshal(st)
	if err != nil {
		return err
	}
	_, err = tx.Exec(ctx, `INSERT INTO unit_state (unit_id, seq, state, status, dispatch, gone, priority, updated, lane, owner)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10) `+onConflict,
		st.ID, st.Seq, doc, string(st.Status), st.Dispatch, string(st.Gone), st.Priority, nullTime(st.Updated), string(st.Lane), st.Owner)
	return err
}

// unitSignalTx is the `unit` signal for st after ev, its last event: it
// names st's project, or, for a reference unit, each project whose units it
// blocks.
func unitSignalTx(ctx context.Context, tx pgx.Tx, st UnitState, ev UnitEvent, now time.Time) (signal.Signal, error) {
	var projects []string
	if st.Project != "" {
		projects = []string{string(st.Project)}
	}
	if st.Reference {
		rows, err := tx.Query(ctx, `SELECT DISTINCT u.project_id FROM units u JOIN unit_state s ON s.unit_id = u.id
			WHERE u.project_id IS NOT NULL AND s.state->'blockers' ? $1`, string(st.ID))
		if err != nil {
			return signal.Signal{}, err
		}
		blocked, err := pgx.CollectRows(rows, pgx.RowTo[string])
		if err != nil {
			return signal.Signal{}, err
		}
		projects = append(projects, blocked...)
		slices.Sort(projects)
		projects = slices.Compact(projects)
	}
	b := &signal.Unit{Unit: string(st.ID), Projects: projects, Kind: string(ev.Kind), Seq: ev.Seq}
	if st.UnitKey != "" || st.Ref != nil {
		b.Key = st.Key()
	}
	return signal.Signal{V: signal.Version, ID: signal.UnitID(string(st.ID), ev.Seq), At: now, Source: signal.SourceUnit, Unit: b}, nil
}

// Create implements UnitStore (work-unit-stream.md#identity): it mints the
// key <prefix>-<n>, n one more than the highest number of any unit's key,
// issue key or alias with the project's prefix, and appends its
// unit.created, by actor, after CheckUnitEvent. It holds the prefix's
// advisory lock while it reads the numbers, so two creations in projects
// sharing a prefix never mint one key; should an import take the key
// meanwhile, it mints again, once.
func (s *PgUnitStore) Create(ctx context.Context, project ident.ID, f UnitFields, actor string) (UnitState, error) {
	prefix, err := projectKeyPrefix(s.prefixes, project)
	if err != nil {
		return UnitState{}, err
	}
	st, sig, err := s.create(ctx, project, prefix, f, actor)
	if isRefViolation(err) || errors.Is(err, ErrUnitRefTaken) {
		st, sig, err = s.create(ctx, project, prefix, f, actor)
	}
	if err != nil {
		if isRefViolation(err) {
			err = fmt.Errorf("unit %s: %w", st.Key(), ErrUnitRefTaken)
		}
		return UnitState{}, unitTxErr("create", err)
	}
	s.publish(sig)
	return st, nil
}

// unitKeyLock is the first key of the advisory lock Create holds per key
// prefix, the prefix's hashtext the second.
const unitKeyLock int32 = 0x756b6579 // "ukey"

func (s *PgUnitStore) create(ctx context.Context, project ident.ID, prefix string, f UnitFields, actor string) (UnitState, *signal.Signal, error) {
	var st UnitState
	var sig *signal.Signal
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		sig = nil
		var locked int
		if err := tx.QueryRow(ctx, `SELECT count(*) FROM (SELECT 1 FROM projects WHERE id = $1 FOR NO KEY UPDATE) p`, string(project)).Scan(&locked); err != nil {
			return err
		}
		if locked == 0 {
			return fmt.Errorf("project %s: %w", project, ErrNotFound)
		}
		if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock($1, hashtext($2))`, unitKeyLock, prefix); err != nil {
			return err
		}
		var n int64
		if err := tx.QueryRow(ctx, `SELECT greatest(
			(SELECT coalesce(max(key_number), 0) FROM units WHERE key ~>=~ ($1 || '-') AND key ~<~ ($1 || '.')),
			(SELECT coalesce(max(substring(ref_key from '^' || $1 || '-([1-9][0-9]{0,17})$')::bigint), 0) FROM units
				WHERE ref_key ~>=~ ($1 || '-') AND ref_key ~<~ ($1 || '.')),
			(SELECT coalesce(max(substring(key from '^' || $1 || '-([1-9][0-9]{0,17})$')::bigint), 0) FROM unit_aliases
				WHERE key ~>=~ ($1 || '-') AND key ~<~ ($1 || '.')))`, prefix).Scan(&n); err != nil {
			return err
		}
		now := s.now().UTC().Truncate(time.Microsecond)
		id := ident.New(ident.WorkUnit)
		d := UnitCreatedData{Project: project, Key: fmt.Sprintf("%s-%d", prefix, n+1), UnitFields: f}
		ev := UnitEvent{Unit: id, Seq: 1, ID: ident.New(ident.WorkUnit).Body(), Kind: KindUnitCreated, Source: UnitSourceJam, Actor: actor, At: now, Recorded: now, Data: cloneUnitData(d)}
		empty := UnitState{ID: id, Project: project}
		if err := CheckUnitEvent(empty, ev, s.checksTx(ctx, tx, id, empty)); err != nil {
			return err
		}
		if err := checkUnitKeyTx(ctx, tx, id, d.Key); err != nil {
			return err
		}
		st = ApplyUnitEvent(UnitState{}, ev, s.labels)
		if _, err := tx.Exec(ctx, `INSERT INTO units (id) VALUES ($1)`, id); err != nil {
			return err
		}
		if err := putUnitRowTx(ctx, tx, st, nil); err != nil {
			return err
		}
		if err := insertUnitEventTx(ctx, tx, ev); err != nil {
			return err
		}
		if err := putUnitStateTx(ctx, tx, st, ""); err != nil {
			return err
		}
		g, err := unitSignalTx(ctx, tx, st, ev, now)
		sig = &g
		return err
	})
	return st, sig, err
}

// CreateRef implements UnitStore.
func (s *PgUnitStore) CreateRef(ctx context.Context, project ident.ID, ref *UnitRef, reference bool) (UnitState, error) {
	if ref != nil && (ref.Connection == "" || ref.Key == "") {
		return UnitState{}, fmt.Errorf("unit ref needs a connection and a key: %+v", *ref)
	}
	st, sig, err := s.createRef(ctx, project, ref, reference)
	if isRefViolation(err) {
		// Another Create took the ref meanwhile: return its unit.
		st, sig, err = s.createRef(ctx, project, ref, reference)
	}
	if err != nil {
		return UnitState{}, unitTxErr("create", err)
	}
	s.publish(sig)
	return st, nil
}

func (s *PgUnitStore) createRef(ctx context.Context, project ident.ID, ref *UnitRef, reference bool) (UnitState, *signal.Signal, error) {
	var st UnitState
	var sig *signal.Signal
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		sig = nil
		if ref != nil {
			if held, ok, err := unitWhereTx(ctx, tx, `u.connection = $1 AND u.ref_key = $2`, ref.Connection, ref.Key); err != nil || ok {
				st = held
				return err
			}
			if ref.Issue != "" {
				if held, ok, err := unitWhereTx(ctx, tx, `u.connection = $1 AND u.issue_id = $2`, ref.Connection, ref.Issue); err != nil || ok {
					st = held
					return err
				}
			}
		}
		now := s.now().UTC().Truncate(time.Microsecond)
		id := ident.New(ident.WorkUnit)
		d := UnitCreatedData{Project: project, Reference: reference}
		if ref != nil {
			r := *ref
			d.Ref = &r
		}
		ev := UnitEvent{Unit: id, Seq: 1, ID: ident.New(ident.WorkUnit).Body(), Kind: KindUnitCreated, Source: UnitSourceJam, At: now, Recorded: now, Data: d}
		st = ApplyUnitEvent(UnitState{}, ev, s.labels)
		if _, err := tx.Exec(ctx, `INSERT INTO units (id) VALUES ($1)`, id); err != nil {
			return err
		}
		if err := putUnitRowTx(ctx, tx, st, nil); err != nil {
			return err
		}
		if err := insertUnitEventTx(ctx, tx, ev); err != nil {
			return err
		}
		if err := putUnitStateTx(ctx, tx, st, ""); err != nil {
			return err
		}
		g, err := unitSignalTx(ctx, tx, st, ev, now)
		sig = &g
		return err
	})
	return st, sig, err
}

// unitWhereTx reads the unit where (on units u) selects (ok=false: none).
func unitWhereTx(ctx context.Context, q pgxQuerier, where string, args ...any) (UnitState, bool, error) {
	var doc []byte
	var log *string
	err := q.QueryRow(ctx, `SELECT s.state, u.log_channel_id FROM units u JOIN unit_state s ON s.unit_id = u.id WHERE `+where, args...).Scan(&doc, &log)
	if errors.Is(err, pgx.ErrNoRows) {
		return UnitState{}, false, nil
	}
	if err != nil {
		return UnitState{}, false, err
	}
	st, err := decodeUnitState(doc, log)
	return st, err == nil, err
}

// pgxQuerier is a pool or a transaction.
type pgxQuerier interface {
	Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error)
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
}

// decodeUnitState is a unit_state row's state, with its unit's work log:
// the units row's, none once that channel is deleted.
func decodeUnitState(doc []byte, log *string) (UnitState, error) {
	var st UnitState
	if err := json.Unmarshal(doc, &st); err != nil {
		return UnitState{}, err
	}
	st.Log = ""
	if log != nil {
		st.Log = ident.ID(*log)
	}
	return st, nil
}

// unitWhere is unitWhereTx on the pool; an error is logged and finds none.
func (s *PgUnitStore) unitWhere(op, where string, args ...any) (UnitState, bool) {
	st, ok, err := unitWhereTx(context.Background(), s.pool, where, args...)
	if err != nil {
		s.log.Error("pgstore: units: read failed", "op", op, "err", err)
	}
	return st, ok
}

// Unit implements UnitStore.
func (s *PgUnitStore) Unit(id ident.ID) (UnitState, bool) {
	return s.unitWhere("Unit", `u.id = $1`, id)
}

// UnitByRef implements UnitStore: by a unit's current key first, then by a
// key a unit's ref held before.
func (s *PgUnitStore) UnitByRef(connection, key string) (UnitState, bool) {
	if st, ok := s.unitWhere("UnitByRef", `u.connection = $1 AND u.ref_key = $2`, connection, key); ok {
		return st, true
	}
	return s.unitWhere("UnitByRef", `u.id = (SELECT unit_id FROM unit_aliases WHERE connection = $1 AND key = $2)`, connection, key)
}

// KeyPrefixUse implements UnitStore: by the units' keys (their key_number),
// their issue keys (ref_key, which a second unit of one issue key holds
// without its key) and their aliases.
func (s *PgUnitStore) KeyPrefixUse(prefix string) KeyPrefixUse {
	var use KeyPrefixUse
	rows, err := s.pool.Query(context.Background(), `SELECT p, max(n) FROM (
			SELECT project_id AS p, key_number AS n FROM units
			WHERE key ~>=~ ($1 || '-') AND key ~<~ ($1 || '.') AND key_number IS NOT NULL
			UNION ALL
			SELECT project_id, substring(ref_key from '^' || $1 || '-([1-9][0-9]{0,17})$')::bigint FROM units
			WHERE ref_key ~>=~ ($1 || '-') AND ref_key ~<~ ($1 || '.') AND ref_key ~ ('^' || $1 || '-[1-9][0-9]{0,17}$')
			UNION ALL
			SELECT u.project_id, substring(a.key from '^' || $1 || '-([1-9][0-9]{0,17})$')::bigint
			FROM unit_aliases a JOIN units u ON u.id = a.unit_id
			WHERE a.key ~>=~ ($1 || '-') AND a.key ~<~ ($1 || '.') AND a.key ~ ('^' || $1 || '-[1-9][0-9]{0,17}$')
		) k GROUP BY p ORDER BY p`, prefix)
	if err == nil {
		var p *string
		var n int64
		_, err = pgx.ForEachRow(rows, []any{&p, &n}, func() error {
			if p != nil {
				use.Projects = append(use.Projects, ident.ID(*p))
			}
			use.Last = max(use.Last, n)
			return nil
		})
	}
	if err != nil {
		s.log.Error("pgstore: units: read failed", "op", "KeyPrefixUse", "err", err)
	}
	return use
}

// UnitByKey implements UnitStore: by a unit's key, then by a key a unit's
// ref held before (the newest unit's, should two connections hold it).
func (s *PgUnitStore) UnitByKey(key string) (UnitState, bool) {
	if st, ok := s.unitWhere("UnitByKey", `u.key = $1`, key); ok {
		return st, true
	}
	return s.unitWhere("UnitByKey", `u.id = (SELECT a.unit_id FROM unit_aliases a JOIN units x ON x.id = a.unit_id WHERE a.key = $1 ORDER BY x.n DESC LIMIT 1)`, key)
}

// UnitByIssue implements UnitStore.
func (s *PgUnitStore) UnitByIssue(connection, issueID string) (UnitState, bool) {
	return s.unitWhere("UnitByIssue", `u.connection = $1 AND u.issue_id = $2`, connection, issueID)
}

// UnitByLog implements UnitStore.
func (s *PgUnitStore) UnitByLog(log ident.ID) (UnitState, bool) {
	return s.unitWhere("UnitByLog", `u.id = (SELECT id FROM units WHERE log_channel_id = $1 ORDER BY n DESC LIMIT 1)`, log)
}

// List implements UnitStore, oldest unit first.
func (s *PgUnitStore) List(f UnitFilter) []UnitState {
	var where []string
	var args []any
	arg := func(cond string, v any) {
		args = append(args, v)
		where = append(where, fmt.Sprintf(cond, len(args)))
	}
	if f.Project != "" {
		arg("u.project_id = $%d", f.Project)
	}
	if f.Connection != "" {
		// A cut-over unit keeps its imported issue's connection, but no
		// tracker backs it.
		arg("u.connection = $%d AND s.state ? 'ref'", f.Connection)
	}
	if len(f.Statuses) > 0 {
		statuses := make([]string, len(f.Statuses))
		for i, st := range f.Statuses {
			statuses[i] = string(st)
		}
		arg("s.status = ANY($%d)", statuses)
	}
	if f.Dispatch != nil {
		arg("s.dispatch = $%d", *f.Dispatch)
	}
	if f.Reference != nil {
		arg("u.reference = $%d", *f.Reference)
	}
	if f.Gone != nil {
		arg("(s.gone <> '') = $%d", *f.Gone)
	}
	if !f.UpdatedSince.IsZero() {
		arg("s.updated >= $%d", f.UpdatedSince)
	}
	if f.Lane != nil {
		arg("s.lane = $%d", string(*f.Lane))
	}
	if f.Parent != "" {
		arg("s.state->>'parent' = $%d", string(f.Parent))
	}
	if f.Owner != "" {
		arg("s.owner = $%d", f.Owner)
	}
	if len(f.Labels) > 0 {
		labels, err := json.Marshal(f.Labels)
		if err != nil {
			s.log.Error("pgstore: units: list failed", "err", err)
			return nil
		}
		arg("s.state->'labels' @> $%d::jsonb", string(labels))
	}
	if f.Page != "" {
		arg("s.state->'pages' ? $%d", f.Page)
	}
	if f.Busy {
		where = append(where, `(s.state ? 'claim' OR EXISTS (SELECT 1 FROM jsonb_array_elements(s.state->'workers') w WHERE NOT coalesce((w->>'stopped')::boolean, false)))`)
	}
	sql := `SELECT s.state, u.log_channel_id FROM units u JOIN unit_state s ON s.unit_id = u.id`
	if len(where) > 0 {
		sql += ` WHERE ` + strings.Join(where, ` AND `)
	}
	sql += ` ORDER BY u.n`
	if f.Limit > 0 {
		sql += fmt.Sprintf(` LIMIT %d`, f.Limit)
	}
	out, err := s.list(sql, args)
	if err != nil {
		s.log.Error("pgstore: units: list failed", "err", err)
		return nil
	}
	return out
}

func (s *PgUnitStore) list(sql string, args []any) ([]UnitState, error) {
	rows, err := s.pool.Query(context.Background(), sql, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []UnitState
	for rows.Next() {
		var doc []byte
		var log *string
		if err := rows.Scan(&doc, &log); err != nil {
			return nil, err
		}
		st, err := decodeUnitState(doc, log)
		if err != nil {
			return nil, err
		}
		out = append(out, st)
	}
	return out, rows.Err()
}

// Events implements UnitStore: unit's events after afterSeq, oldest first,
// at most limit (<= 0: all).
func (s *PgUnitStore) Events(unit ident.ID, afterSeq int64, limit int) []UnitEvent {
	evs, err := unitEventsTx(context.Background(), s.pool, unit, afterSeq, limit)
	if err != nil {
		s.log.Error("pgstore: units: events failed", "unit", unit, "err", err)
		return nil
	}
	return evs
}

func unitEventsTx(ctx context.Context, q pgxQuerier, unit ident.ID, afterSeq int64, limit int) ([]UnitEvent, error) {
	sql := `SELECT unit_id, seq, id, kind, source, actor, at, recorded_at, data FROM unit_events WHERE unit_id = $1 AND seq > $2 ORDER BY seq`
	args := []any{unit, afterSeq}
	if limit > 0 {
		sql += ` LIMIT $3`
		args = append(args, limit)
	}
	rows, err := q.Query(ctx, sql, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []UnitEvent
	for rows.Next() {
		var ev UnitEvent
		var data []byte
		if err := rows.Scan(&ev.Unit, &ev.Seq, &ev.ID, &ev.Kind, &ev.Source, &ev.Actor, &ev.At, &ev.Recorded, &data); err != nil {
			return nil, err
		}
		decode, ok := unitDataDecoders[ev.Kind]
		if !ok {
			return nil, fmt.Errorf("unit event %q: unknown kind %q", ev.ID, ev.Kind)
		}
		if ev.Data, err = decode(data); err != nil {
			return nil, fmt.Errorf("unit event %q: %s data: %w", ev.ID, ev.Kind, err)
		}
		ev.At, ev.Recorded = ev.At.UTC(), ev.Recorded.UTC()
		out = append(out, ev)
	}
	return out, rows.Err()
}

// OutboxRows lists unit's outbox rows, in order.
func (s *PgUnitStore) OutboxRows(unit ident.ID) []OutboxRow {
	out, err := s.outboxWhere(`unit_id = $1`, unit)
	if err != nil {
		s.log.Error("pgstore: units: outbox failed", "unit", unit, "err", err)
		return nil
	}
	return out
}

func (s *PgUnitStore) publish(sig *signal.Signal) {
	if s.pub != nil && sig != nil {
		s.pub.Publish(*sig)
	}
}

// nullString is s for a nullable text column: NULL when "".
func nullString(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}

// isRefViolation reports whether err is Postgres refusing a second unit
// with a ref's key or issue id, or with a key.
func isRefViolation(err error) bool {
	var pgErr *pgconn.PgError
	return errors.As(err, &pgErr) && pgErr.Code == "23505" && (pgErr.ConstraintName == "units_ref" || pgErr.ConstraintName == "units_issue" || pgErr.ConstraintName == "units_key")
}

// unitTxErr wraps a transaction's error, leaving the errors callers test for
// as they are.
func unitTxErr(op string, err error) error {
	for _, e := range []error{ErrNotFound, ErrUnitMoved, ErrUnitRefTaken, ErrUnitRefused} {
		if errors.Is(err, e) {
			return err
		}
	}
	return fmt.Errorf("pgstore: units: %s: %w", op, err)
}

// nullTime is t for a nullable timestamptz: NULL when zero.
func nullTime(t time.Time) *time.Time {
	if t.IsZero() {
		return nil
	}
	return &t
}

// utcOf is a loaded nullable timestamptz: zero for NULL, else in UTC.
func utcOf(t *time.Time) time.Time {
	if t == nil {
		return time.Time{}
	}
	return t.UTC()
}

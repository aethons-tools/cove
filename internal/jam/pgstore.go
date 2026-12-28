package jam

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"maps"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/aethons-tools/cove/internal/ident"
	"github.com/aethons-tools/cove/internal/jam/sessionctx"
	"github.com/aethons-tools/cove/internal/kittree"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// PostgresStore is a jam.Store backed by Postgres (the durable source of
// truth) with an in-memory write-through cache (the embedded *memState) serving
// all reads. The serve process is the sole writer (Phase 1). Every mutation
// writes to Postgres and updates the cache only after the write commits
// (commit-then-cache); a failed write leaves the cache untouched. Reads are
// inherited from memState and never touch the DB.
type PostgresStore struct {
	*memState
	pool *pgxpool.Pool
	log  *slog.Logger
}

// migrateAdvisoryLock is an arbitrary constant key so concurrent starts of the
// same Jam serialize their migration step (belt-and-braces; Phase 1 is
// single-writer).
//
// The value spells "harbor" (Jam's former name) and deliberately survived the
// Harbor → Jam rename: changing it would let an old and a new binary migrate
// the same database concurrently during a rollout, since each would take a
// different lock. Do not change it. See the architecture book's renamed-from-harbor.md.
const migrateAdvisoryLock = 0x686172626f72 // "harbor" — kept across the rename; see above

// NewPostgresStore connects, applies embedded migrations, loads all rows into
// the cache, and returns a ready store. It fails closed: any connect, migrate,
// or load error returns an error and no usable store.
func NewPostgresStore(ctx context.Context, dsn string, log *slog.Logger) (*PostgresStore, error) {
	if log == nil {
		log = slog.New(slog.NewTextHandler(discard{}, nil))
	}
	pool, err := pgxpool.New(ctx, dsn)
	if err != nil {
		return nil, fmt.Errorf("pgstore: connect: %w", err)
	}
	s := &PostgresStore{memState: newMemState(), pool: pool, log: log}
	if err := s.migrate(ctx); err != nil {
		pool.Close()
		return nil, err
	}
	if err := s.load(ctx); err != nil {
		pool.Close()
		return nil, err
	}
	return s, nil
}

// PostgresStore implements Store.
var _ Store = (*PostgresStore)(nil)

// Close releases the connection pool.
func (s *PostgresStore) Close() { s.pool.Close() }

// Pool returns the underlying connection pool so colocated subsystems (e.g. the
// Postgres message log) can share this store's database. The pool's lifecycle is
// owned by the store; callers must not close it.
func (s *PostgresStore) Pool() *pgxpool.Pool { return s.pool }

// migrate applies any embedded migrations not yet recorded in schema_migrations,
// under an advisory lock so concurrent starts don't race.
func (s *PostgresStore) migrate(ctx context.Context) error { return s.migrateUpTo(ctx, 0) }

// migrateUpTo applies the migrations up to version upTo (0 = all).
func (s *PostgresStore) migrateUpTo(ctx context.Context, upTo int) error {
	return pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock($1)`, int64(migrateAdvisoryLock)); err != nil {
			return fmt.Errorf("pgstore: advisory lock: %w", err)
		}
		if _, err := tx.Exec(ctx, `CREATE TABLE IF NOT EXISTS schema_migrations (version int PRIMARY KEY, applied_at timestamptz NOT NULL DEFAULT now())`); err != nil {
			return fmt.Errorf("pgstore: create schema_migrations: %w", err)
		}
		applied := map[int]bool{}
		rows, err := tx.Query(ctx, `SELECT version FROM schema_migrations`)
		if err != nil {
			return fmt.Errorf("pgstore: read schema_migrations: %w", err)
		}
		for rows.Next() {
			var v int
			if err := rows.Scan(&v); err != nil {
				rows.Close()
				return err
			}
			applied[v] = true
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return err
		}

		entries, err := fs.ReadDir(migrationFiles, "migrations")
		if err != nil {
			return fmt.Errorf("pgstore: read migrations: %w", err)
		}
		names := make([]string, 0, len(entries))
		for _, e := range entries {
			if !e.IsDir() && strings.HasSuffix(e.Name(), ".sql") {
				names = append(names, e.Name())
			}
		}
		sort.Strings(names)
		for _, name := range names {
			ver, err := migrationVersion(name)
			if err != nil {
				return err
			}
			if applied[ver] || (upTo > 0 && ver > upTo) {
				continue
			}
			sqlText, err := migrationFiles.ReadFile("migrations/" + name)
			if err != nil {
				return err
			}
			if _, err := tx.Exec(ctx, string(sqlText)); err != nil {
				return fmt.Errorf("pgstore: apply migration %s: %w", name, err)
			}
			if _, err := tx.Exec(ctx, `INSERT INTO schema_migrations (version) VALUES ($1)`, ver); err != nil {
				return fmt.Errorf("pgstore: record migration %d: %w", ver, err)
			}
			s.log.Info("pgstore: applied migration", "version", ver, "file", name)
		}
		return nil
	})
}

// migrationVersion parses the leading integer of a migration file name
// ("0001_init.sql" -> 1).
func migrationVersion(name string) (int, error) {
	i := strings.IndexByte(name, '_')
	if i <= 0 {
		return 0, fmt.Errorf("pgstore: bad migration name %q (want <number>_<desc>.sql)", name)
	}
	v, err := strconv.Atoi(name[:i])
	if err != nil {
		return 0, fmt.Errorf("pgstore: bad migration version in %q: %w", name, err)
	}
	return v, nil
}

// load reads every row into the cache. Called once at construction before the
// store is shared, so it populates the maps without locking.
func (s *PostgresStore) load(ctx context.Context) error {
	if err := s.loadDocs(ctx, "actors", func(doc []byte) error {
		var a Actor
		if err := json.Unmarshal(doc, &a); err != nil {
			return err
		}
		s.actors[a.TokenHash] = a
		return nil
	}); err != nil {
		return err
	}
	// roles carry their project's id in a column, not the doc.
	rows, err := s.pool.Query(ctx, `SELECT project_id, doc FROM roles`)
	if err != nil {
		return fmt.Errorf("pgstore: load roles: %w", err)
	}
	for rows.Next() {
		var project ident.ID
		var doc []byte
		if err := rows.Scan(&project, &doc); err != nil {
			rows.Close()
			return err
		}
		var r Role
		if err := json.Unmarshal(doc, &r); err != nil {
			rows.Close()
			return err
		}
		if s.roles[project] == nil {
			s.roles[project] = map[string]Role{}
		}
		s.roles[project][r.Name] = r
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	if err := s.loadDocs(ctx, "kits", func(doc []byte) error {
		var k Kit
		if err := json.Unmarshal(doc, &k); err != nil {
			return err
		}
		s.kits[k.Name] = k
		return nil
	}); err != nil {
		return err
	}
	if err := s.loadKitObjects(ctx); err != nil {
		return err
	}
	if err := s.loadKitDrafts(ctx); err != nil {
		return err
	}
	if err := s.loadDocs(ctx, "instances", func(doc []byte) error {
		var i Instance
		if err := json.Unmarshal(doc, &i); err != nil {
			return err
		}
		s.instances[i.ActorID] = i
		return nil
	}); err != nil {
		return err
	}
	if err := s.loadSessionRecords(ctx); err != nil {
		return err
	}
	if err := s.loadSetupSnapshots(ctx); err != nil {
		return err
	}
	if err := s.loadDocs(ctx, "destinations", func(doc []byte) error {
		var d Destination
		if err := json.Unmarshal(doc, &d); err != nil {
			return err
		}
		s.dests[d.Name] = d
		return nil
	}); err != nil {
		return err
	}
	if err := s.loadDocs(ctx, "model_specs", func(doc []byte) error {
		var ms ModelSpec
		if err := json.Unmarshal(doc, &ms); err != nil {
			return err
		}
		s.specs[ms.Name] = ms
		return nil
	}); err != nil {
		return err
	}
	if err := s.loadDocs(ctx, "assistant_specs", func(doc []byte) error {
		var a AssistantSpec
		if err := json.Unmarshal(doc, &a); err != nil {
			return err
		}
		s.aspecs[a.Name] = a
		return nil
	}); err != nil {
		return err
	}
	if err := s.loadDocs(ctx, "projects", func(doc []byte) error {
		var p Project
		if err := json.Unmarshal(doc, &p); err != nil {
			return err
		}
		if p.Status == StatusRemoved {
			s.removedProjects[p.ID] = p
			return nil
		}
		s.projects[p.Name] = p
		return nil
	}); err != nil {
		return err
	}
	if err := s.loadRegistry(ctx); err != nil {
		return err
	}
	if err := s.ensureProjectIDs(ctx); err != nil {
		return err
	}
	if err := s.migrateHumans(ctx); err != nil {
		if errors.Is(err, errHumansMigratedElsewhere) {
			// Another Jam migrated first: reload what it wrote.
			s.memState = newMemState()
			return s.load(ctx)
		}
		return err
	}
	var jc []byte
	switch err := s.pool.QueryRow(ctx, `SELECT doc FROM jam_settings WHERE key = 'context'`).Scan(&jc); {
	case errors.Is(err, pgx.ErrNoRows):
	case err != nil:
		return fmt.Errorf("pgstore: load jam_settings: %w", err)
	default:
		if err := json.Unmarshal(jc, &s.jamContext); err != nil {
			return fmt.Errorf("pgstore: decode jam_settings context: %w", err)
		}
	}
	var jn []byte
	switch err := s.pool.QueryRow(ctx, `SELECT doc FROM jam_settings WHERE key = 'operator_notes'`).Scan(&jn); {
	case errors.Is(err, pgx.ErrNoRows):
	case err != nil:
		return fmt.Errorf("pgstore: load jam_settings: %w", err)
	default:
		if err := json.Unmarshal(jn, &s.jamNotes); err != nil {
			return fmt.Errorf("pgstore: decode jam_settings operator_notes: %w", err)
		}
	}
	if err := s.loadDocs(ctx, "config_marks", func(doc []byte) error {
		var mk ConfigMark
		if err := json.Unmarshal(doc, &mk); err != nil {
			return err
		}
		s.marks[mk.Key()] = mk
		return nil
	}); err != nil {
		return err
	}
	var cs []byte
	switch err := s.pool.QueryRow(ctx, `SELECT doc FROM jam_settings WHERE key = 'config_source'`).Scan(&cs); {
	case errors.Is(err, pgx.ErrNoRows):
	case err != nil:
		return fmt.Errorf("pgstore: load jam_settings config_source: %w", err)
	default:
		var src ConfigSource
		if err := json.Unmarshal(cs, &src); err != nil {
			return fmt.Errorf("pgstore: decode jam_settings config_source: %w", err)
		}
		s.configSource = &src
	}
	var schema []byte
	switch err := s.pool.QueryRow(ctx, `SELECT doc FROM jam_settings WHERE key = 'model_spec_schema'`).Scan(&schema); {
	case errors.Is(err, pgx.ErrNoRows):
	case err != nil:
		return fmt.Errorf("pgstore: load jam_settings model_spec_schema: %w", err)
	default:
		var doc modelSpecSchemaDoc
		if err := json.Unmarshal(schema, &doc); err != nil {
			return fmt.Errorf("pgstore: decode jam_settings model_spec_schema: %w", err)
		}
		s.specSchema = doc.Version
	}
	return nil
}

// errKitObjectCorrupt refuses a store whose kit_trees or kit_blobs row does
// not match its sha256 key (or, for a blob, its size): fixed text, the row's
// short key only.
func errKitObjectCorrupt(table, sha string) error {
	return fmt.Errorf("pgstore: load %s: row %.12s does not match its sha256 (corrupt store)", table, sha)
}

// loadKitObjects reads every kit tree and blob into the cache, verifying
// that each tree's entries hash to its key and each blob's bytes (and size)
// to its own; a mismatch refuses the open.
func (s *PostgresStore) loadKitObjects(ctx context.Context) error {
	rows, err := s.pool.Query(ctx, `SELECT sha256, entries FROM kit_trees`)
	if err != nil {
		return fmt.Errorf("pgstore: load kit_trees: %w", err)
	}
	for rows.Next() {
		var sha string
		var entries []byte
		if err := rows.Scan(&sha, &entries); err != nil {
			rows.Close()
			return err
		}
		var t kittree.Tree
		if err := json.Unmarshal(entries, &t.Entries); err != nil {
			rows.Close()
			return fmt.Errorf("pgstore: decode kit_trees row: %w", err)
		}
		if t.Hash() != sha {
			rows.Close()
			return errKitObjectCorrupt("kit_trees", sha)
		}
		s.kitTrees[sha] = t
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	rows, err = s.pool.Query(ctx, `SELECT sha256, size, bytes FROM kit_blobs`)
	if err != nil {
		return fmt.Errorf("pgstore: load kit_blobs: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var sha string
		var size int64
		var b []byte
		if err := rows.Scan(&sha, &size, &b); err != nil {
			return err
		}
		sum := sha256.Sum256(b)
		if size != int64(len(b)) || hex.EncodeToString(sum[:]) != sha {
			return errKitObjectCorrupt("kit_blobs", sha)
		}
		s.kitBlobs[sha] = b
	}
	return rows.Err()
}

// insertKitObjectsTx writes objs, skipping what is already stored
// (content-addressed: an existing row with the same sha256 holds the same
// object).
func insertKitObjectsTx(ctx context.Context, tx pgx.Tx, objs KitObjects) error {
	for _, t := range objs.Trees {
		entries, err := json.Marshal(t.Entries)
		if err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `INSERT INTO kit_trees (sha256, entries) VALUES ($1,$2) ON CONFLICT (sha256) DO NOTHING`, t.Hash(), entries); err != nil {
			return err
		}
	}
	for _, sha := range slices.Sorted(maps.Keys(objs.Blobs)) {
		b := objs.Blobs[sha]
		if b == nil {
			b = []byte{} // an empty file: bytes is NOT NULL
		}
		if _, err := tx.Exec(ctx, `INSERT INTO kit_blobs (sha256, size, bytes) VALUES ($1,$2,$3) ON CONFLICT (sha256) DO NOTHING`, sha, len(b), b); err != nil {
			return err
		}
	}
	return nil
}

func (s *PostgresStore) loadDocs(ctx context.Context, table string, unmarshal func(doc []byte) error) error {
	rows, err := s.pool.Query(ctx, `SELECT doc FROM `+table)
	if err != nil {
		return fmt.Errorf("pgstore: load %s: %w", table, err)
	}
	defer rows.Close()
	for rows.Next() {
		var doc []byte
		if err := rows.Scan(&doc); err != nil {
			return err
		}
		if err := unmarshal(doc); err != nil {
			return fmt.Errorf("pgstore: decode %s row: %w", table, err)
		}
	}
	return rows.Err()
}

// exec runs a single write statement (implicitly atomic) and wraps its error.
func (s *PostgresStore) exec(op, sql string, args ...any) error {
	if _, err := s.pool.Exec(context.Background(), sql, args...); err != nil {
		return fmt.Errorf("pgstore: %s: %w", op, err)
	}
	return nil
}

// execWithProjects runs one write statement in a transaction that first inserts
// the given project rows (the DefaultProject a write materializes), so the
// project and the row referencing it commit together or not at all.
func (s *PostgresStore) execWithProjects(op string, projects []Project, sql string, args ...any) error {
	if len(projects) == 0 {
		return s.exec(op, sql, args...)
	}
	ctx := context.Background()
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		for _, p := range projects {
			if err := insertProjectTx(ctx, tx, p); err != nil {
				return err
			}
		}
		_, err := tx.Exec(ctx, sql, args...)
		return err
	})
	if err != nil {
		return fmt.Errorf("pgstore: %s: %w", op, err)
	}
	return nil
}

// createdProjects is the 0-or-1 project list a requireProject result asks the
// caller to persist.
func createdProjects(p Project, created bool) []Project {
	if created {
		return []Project{p}
	}
	return nil
}

// ImportConfig restores a config snapshot into an empty Postgres store in a
// single transaction: either every aggregate row is inserted or none is. It is
// fail-closed (checkImport) and never touches instances or unread cursors.
func (s *PostgresStore) ImportConfig(snap ConfigSnapshot) error {
	// Imported kits are kit writes: kitMu first, as every kit writer takes it
	// before the store lock.
	kitMu.Lock()
	defer kitMu.Unlock()
	s.mu.Lock()
	defer s.mu.Unlock()
	snap, plan, err := importPlan(s.memState, snap)
	if err != nil {
		return err
	}
	ctx := context.Background()
	err = pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		// Projects first: roles.project references projects.name.
		for _, p := range snap.Projects {
			if err := insertProjectTx(ctx, tx, p); err != nil {
				return err
			}
		}
		for _, a := range snap.Actors {
			doc, err := json.Marshal(a)
			if err != nil {
				return err
			}
			if _, err := tx.Exec(ctx, `INSERT INTO actors (token_hash, id, doc) VALUES ($1,$2,$3)`, a.TokenHash, a.ID, doc); err != nil {
				return err
			}
		}
		for project, rs := range snap.Roles {
			for _, r := range rs {
				doc, err := json.Marshal(r)
				if err != nil {
					return err
				}
				if _, err := tx.Exec(ctx, `INSERT INTO roles (project_id, name, doc) VALUES ($1,$2,$3)`, project, r.Name, doc); err != nil {
					return err
				}
			}
		}
		// The cache's objects are replaced (applyImport); so are the rows.
		if _, err := tx.Exec(ctx, `DELETE FROM kit_trees`); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `DELETE FROM kit_blobs`); err != nil {
			return err
		}
		if err := insertKitObjectsTx(ctx, tx, importedKitObjects(snap)); err != nil {
			return err
		}
		for _, k := range snap.Kits {
			doc, err := json.Marshal(k)
			if err != nil {
				return err
			}
			if _, err := tx.Exec(ctx, `INSERT INTO kits (name, doc) VALUES ($1,$2)`, k.Name, doc); err != nil {
				return err
			}
		}
		for _, d := range snap.Destinations {
			doc, err := json.Marshal(d)
			if err != nil {
				return err
			}
			if _, err := tx.Exec(ctx, `INSERT INTO destinations (name, doc) VALUES ($1,$2)`, d.Name, doc); err != nil {
				return err
			}
		}
		for _, ms := range snap.ModelSpecs {
			doc, err := json.Marshal(ms)
			if err != nil {
				return err
			}
			if _, err := tx.Exec(ctx, `INSERT INTO model_specs (name, doc) VALUES ($1,$2)`, ms.Name, doc); err != nil {
				return err
			}
		}
		for _, a := range snap.AssistantSpecs {
			doc, err := json.Marshal(a)
			if err != nil {
				return err
			}
			if _, err := tx.Exec(ctx, `INSERT INTO assistant_specs (name, doc) VALUES ($1,$2)`, a.Name, doc); err != nil {
				return err
			}
		}
		if snap.JamContext != nil && !snap.JamContext.Empty() {
			doc, err := json.Marshal(snap.JamContext)
			if err != nil {
				return err
			}
			if _, err := tx.Exec(ctx, `INSERT INTO jam_settings (key, doc) VALUES ('context', $1)`, doc); err != nil {
				return err
			}
		}
		if err := pgSetJamSetting(ctx, tx, "operator_notes", snap.JamNotes); err != nil {
			return err
		}
		// The marker is replaced, not merged: serve startup records one on an
		// empty store before any import (MigrateModelSpecs).
		if _, err := tx.Exec(ctx, `DELETE FROM jam_settings WHERE key = 'model_spec_schema'`); err != nil {
			return err
		}
		if snap.ModelSpecSchema != 0 {
			doc, err := json.Marshal(modelSpecSchemaDoc{Version: snap.ModelSpecSchema})
			if err != nil {
				return err
			}
			if _, err := tx.Exec(ctx, `INSERT INTO jam_settings (key, doc) VALUES ('model_spec_schema', $1)`, doc); err != nil {
				return err
			}
		}
		return writeHumanPlanTx(ctx, tx, plan)
	})
	if err != nil {
		return fmt.Errorf("pgstore: ImportConfig: %w", err)
	}
	applyImport(s.memState, snap)
	s.applyHumanPlan(plan)
	return nil
}

// ---- mutators: Lock; validate/compute (from memState); write; apply cache ----

func (s *PostgresStore) AddActor(a Actor) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.actorIDExists(a.ID) {
		return fmt.Errorf("actor %q already exists", a.ID)
	}
	created, err := s.grantProjects(&a)
	if err != nil {
		return err
	}
	doc, err := json.Marshal(a)
	if err != nil {
		return err
	}
	if err := s.execWithProjects("AddActor", created, `INSERT INTO actors (token_hash, id, doc) VALUES ($1,$2,$3)`, a.TokenHash, a.ID, doc); err != nil {
		return err
	}
	for _, p := range created {
		s.applyPutProject(p)
	}
	s.applyPutActor(a)
	return nil
}

func (s *PostgresStore) RemoveActor(id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	h, _, ok := s.actorByID(id)
	if !ok {
		return actorNotFoundErr(id)
	}
	if err := s.exec("RemoveActor", `DELETE FROM actors WHERE token_hash = $1`, h); err != nil {
		return err
	}
	s.applyRemoveActorByID(id)
	return nil
}

func (s *PostgresStore) AddGrant(actorID string, g Grant) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	h, a, ok := s.actorByID(actorID)
	if !ok {
		return actorNotFoundErr(actorID)
	}
	p, created, err := s.requireProject(g.Project)
	if err != nil {
		return err
	}
	g.Project = string(p.ID)
	updated := upsertGrant(a, g)
	if err := s.putActorDoc(h, updated, createdProjects(p, created)...); err != nil {
		return err
	}
	if created {
		s.applyPutProject(p)
	}
	s.applyPutActor(updated)
	return nil
}

func (s *PostgresStore) RemoveGrant(actorID, project, role string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	h, a, ok := s.actorByID(actorID)
	if !ok {
		return actorNotFoundErr(actorID)
	}
	updated, found := removeGrantFrom(a, s.canonicalProject(project), role)
	if !found {
		return fmt.Errorf("actor %q has no grant %s/%s", actorID, project, role)
	}
	if err := s.putActorDoc(h, updated); err != nil {
		return err
	}
	s.applyPutActor(updated)
	return nil
}

// putActorDoc writes the actor's row (grants live in the doc); the token_hash
// key is immutable, so this is always an UPDATE of the existing row. Any
// projects given are inserted in the same transaction.
func (s *PostgresStore) putActorDoc(tokenHash string, a Actor, projects ...Project) error {
	doc, err := json.Marshal(a)
	if err != nil {
		return err
	}
	return s.execWithProjects("putActor", projects, `UPDATE actors SET doc = $2, version = version + 1, updated_at = now() WHERE token_hash = $1`, tokenHash, doc)
}

func (s *PostgresStore) PutRole(project string, r Role) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if r.Kit != "" && !s.kitExists(r.Kit) {
		return fmt.Errorf("kit %q not found", r.Kit)
	}
	p, created, err := s.requireProject(project)
	if err != nil {
		return err
	}
	doc, err := json.Marshal(r)
	if err != nil {
		return err
	}
	if err := s.execWithProjects("PutRole", createdProjects(p, created),
		`INSERT INTO roles (project_id, name, doc) VALUES ($1,$2,$3)
		 ON CONFLICT (project_id, name) DO UPDATE SET doc = EXCLUDED.doc, version = roles.version + 1, updated_at = now()`,
		p.ID, r.Name, doc); err != nil {
		return err
	}
	if created {
		s.applyPutProject(p)
	}
	s.applyPutRole(p.ID, r)
	return nil
}

func (s *PostgresStore) CreateProject(name string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.checkCreateProject(name); err != nil {
		return err
	}
	p := newProject(name)
	if err := s.registryTx("CreateProject", func(ctx context.Context, tx pgx.Tx) error {
		return insertProjectTx(ctx, tx, p)
	}); err != nil {
		return err
	}
	s.applyPutProject(p)
	return nil
}

func (s *PostgresStore) RemoveProject(name string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	name, err := s.checkRemoveProject(name)
	if err == nil {
		err = s.checkNotListedByRepo(s.projects[name])
	}
	if err != nil {
		return err
	}
	p := s.projects[name]
	tomb := p
	tomb.Status = StatusRemoved
	channels := s.projectChannels(p.ID)
	if err := s.registryTx("RemoveProject", func(ctx context.Context, tx pgx.Tx) error {
		if err := putProjectRowTx(ctx, tx, tomb); err != nil {
			return err
		}
		for _, c := range channels {
			c.Status = StatusArchived
			if err := putChannelTx(ctx, tx, c); err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		return err
	}
	s.applyRemoveProject(name)
	return nil
}

func (s *PostgresStore) RenameProject(ref, name string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	p, err := s.checkRenameProject(ref, name)
	if err != nil {
		return err
	}
	renamed := p
	renamed.Name = name
	if err := s.registryTx("RenameProject", func(ctx context.Context, tx pgx.Tx) error {
		return putProjectRowTx(ctx, tx, renamed)
	}); err != nil {
		return err
	}
	s.applyRenameProject(p, name)
	return nil
}

func (s *PostgresStore) RemoveRole(project, name string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	p, ok := s.resolveProject(project)
	if _, has := s.roles[p.ID][name]; !ok || !has {
		return fmt.Errorf("role %q not found in project %q", name, orDefaultProject(project))
	}
	if err := s.exec("RemoveRole", `DELETE FROM roles WHERE project_id = $1 AND name = $2`, p.ID, name); err != nil {
		return err
	}
	s.applyRemoveRole(p.ID, name)
	return nil
}

// PushKit stores config as a one-file tree (kit.yml) version.
func (s *PostgresStore) PushKit(name, config string) (int, error) {
	if name == "" || config == "" {
		return 0, fmt.Errorf("kit name and config are required")
	}
	t, objs, err := oneFileKit(config)
	if err != nil {
		return 0, fmt.Errorf("kit %s: %w", name, err)
	}
	return s.PushKitVersion(name, t.Hash(), objs, KitVersionMeta{PushedAt: time.Now().UTC()}, nil)
}

// PushKitVersion writes objs and the kit's new doc in one transaction; the
// cache changes only after commit.
func (s *PostgresStore) PushKitVersion(name, tree string, objs KitObjects, meta KitVersionMeta, track *KitSource) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if name == "" || tree == "" {
		return 0, fmt.Errorf("kit name and tree are required")
	}
	k := copyKit(s.kits[name]) // don't mutate the cached kit before commit
	k.Name = name
	ver := nextKitVersion(k)
	if err := checkKitObjects(s.memState, []Kit{{Name: name, Trees: map[int]string{ver: tree}}}, objs); err != nil {
		return 0, err
	}
	setKitTree(&k, ver, tree, meta, track)
	doc, err := json.Marshal(k)
	if err != nil {
		return 0, err
	}
	if err := s.registryTx("PushKitVersion", func(ctx context.Context, tx pgx.Tx) error {
		if err := insertKitObjectsTx(ctx, tx, objs); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, `INSERT INTO kits (name, doc) VALUES ($1,$2)
			 ON CONFLICT (name) DO UPDATE SET doc = EXCLUDED.doc, version = kits.version + 1, updated_at = now()`, name, doc)
		return err
	}); err != nil {
		return 0, err
	}
	s.applyKitObjects(objs)
	s.kits[name] = k
	return ver, nil
}

// GCKitObjects deletes the unreferenced trees and blobs in one transaction;
// the cache changes only after commit.
func (s *PostgresStore) GCKitObjects() (KitGC, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	trees, blobs := s.deadKitObjects()
	if len(trees)+len(blobs) == 0 {
		return KitGC{}, nil
	}
	if err := s.registryTx("GCKitObjects", func(ctx context.Context, tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `DELETE FROM kit_trees WHERE sha256 = ANY($1)`, trees); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, `DELETE FROM kit_blobs WHERE sha256 = ANY($1)`, blobs)
		return err
	}); err != nil {
		return KitGC{}, err
	}
	s.applyDropKitObjects(trees, blobs)
	return KitGC{Trees: len(trees), Blobs: len(blobs)}, nil
}

func (s *PostgresStore) SetKitSource(name string, src *KitSource) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	k, ok := s.kits[name]
	if !ok {
		return fmt.Errorf("kit %q: %w", name, ErrNotFound)
	}
	k = copyKit(k) // don't mutate the cached kit before commit
	k.Source = copyKitSource(src)
	doc, err := json.Marshal(k)
	if err != nil {
		return err
	}
	if err := s.exec("SetKitSource", `UPDATE kits SET doc = $2, version = version + 1, updated_at = now() WHERE name = $1`, name, doc); err != nil {
		return err
	}
	s.applySetKitSource(name, src)
	return nil
}

// PutKitDocs upserts every doc in one transaction; the cache changes only
// after commit.
func (s *PostgresStore) PutKitDocs(kits []Kit, objs KitObjects) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := checkKitDocs(kits); err != nil {
		return err
	}
	if err := checkKitObjects(s.memState, kits, objs); err != nil {
		return err
	}
	if len(kits) == 0 && objs.empty() {
		return nil
	}
	cp := make([]Kit, len(kits))
	docs := make([][]byte, len(kits))
	for i, k := range kits {
		cp[i] = copyKit(k)
		doc, err := json.Marshal(cp[i])
		if err != nil {
			return err
		}
		docs[i] = doc
	}
	if err := s.registryTx("PutKitDocs", func(ctx context.Context, tx pgx.Tx) error {
		if err := insertKitObjectsTx(ctx, tx, objs); err != nil {
			return err
		}
		for i, k := range cp {
			if _, err := tx.Exec(ctx,
				`INSERT INTO kits (name, doc) VALUES ($1,$2)
				 ON CONFLICT (name) DO UPDATE SET doc = EXCLUDED.doc, version = kits.version + 1, updated_at = now()`,
				k.Name, docs[i]); err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		return err
	}
	s.applyKitObjects(objs)
	for _, k := range cp {
		s.kits[k.Name] = k
	}
	return nil
}

func (s *PostgresStore) PinKit(name string, version int) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	k, ok := s.kits[name]
	if !ok {
		return fmt.Errorf("kit %q not found", name)
	}
	if !k.HasVersion(version) {
		return fmt.Errorf("kit %q has no version %d", name, version)
	}
	k = copyKit(k)
	k.Current = version
	doc, err := json.Marshal(k)
	if err != nil {
		return err
	}
	if err := s.exec("PinKit", `UPDATE kits SET doc = $2, version = version + 1, updated_at = now() WHERE name = $1`, name, doc); err != nil {
		return err
	}
	s.applyPinKit(name, version)
	return nil
}

func (s *PostgresStore) RemoveKit(name string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.kitExists(name) {
		return fmt.Errorf("kit %q not found", name)
	}
	if err := s.exec("RemoveKit", `DELETE FROM kits WHERE name = $1`, name); err != nil {
		return err
	}
	s.applyRemoveKit(name)
	return nil
}

func (s *PostgresStore) PutInstance(i Instance) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if i.ActorID == "" {
		return fmt.Errorf("instance actor id is required")
	}
	i.Project = s.canonicalProject(i.Project)
	doc, err := json.Marshal(i)
	if err != nil {
		return err
	}
	const put = `INSERT INTO instances (actor_id, doc) VALUES ($1,$2)
		 ON CONFLICT (actor_id) DO UPDATE SET doc = EXCLUDED.doc, version = instances.version + 1, updated_at = now()`
	if _, ok := s.instances[i.ActorID]; ok {
		if err := s.exec("PutInstance", put, i.ActorID, doc); err != nil {
			return err
		}
	} else if err := s.registryTx("PutInstance", func(ctx context.Context, tx pgx.Tx) error {
		// A new instance is a session's first, or a standing session's
		// re-raise: its participants row holds its short id.
		if err := insertParticipantAsTx(ctx, tx, ident.ID(i.ActorID), ident.Session); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, put, i.ActorID, doc)
		return err
	}); err != nil {
		return err
	}
	s.applyPutInstance(i)
	return nil
}

func (s *PostgresStore) RemoveInstance(actorID string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.instances[actorID]; !ok {
		return fmt.Errorf("instance %q not found", actorID)
	}
	if err := s.exec("RemoveInstance", `DELETE FROM instances WHERE actor_id = $1`, actorID); err != nil {
		return err
	}
	s.applyRemoveInstance(actorID)
	return nil
}

func (s *PostgresStore) PutSetupSnapshot(p SetupSnapshot) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.prepareSetupSnapshot(p); err != nil {
		return err
	}
	if err := s.exec("PutSetupSnapshot",
		`INSERT INTO instance_setup (actor_id, part, at, fingerprint, body) VALUES ($1,$2,$3,$4,$5)
		 ON CONFLICT (actor_id, part) DO UPDATE SET at = EXCLUDED.at, fingerprint = EXCLUDED.fingerprint, body = EXCLUDED.body`,
		p.ActorID, p.Part, p.At, p.Fingerprint, p.Body); err != nil {
		return err
	}
	s.applyPutSetupSnapshot(p)
	return nil
}

// loadSetupSnapshots fills the setup-snapshot map. load's part, after the
// instances; no lock.
func (s *PostgresStore) loadSetupSnapshots(ctx context.Context) error {
	rows, err := s.pool.Query(ctx, `SELECT actor_id, part, at, fingerprint, body FROM instance_setup`)
	if err != nil {
		return fmt.Errorf("pgstore: load instance_setup: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var p SetupSnapshot
		if err := rows.Scan(&p.ActorID, &p.Part, &p.At, &p.Fingerprint, &p.Body); err != nil {
			return err
		}
		p.At = p.At.UTC()
		s.applyPutSetupSnapshot(p)
	}
	return rows.Err()
}

func (s *PostgresStore) AdvanceCommitCursor(actorID, upToID string, upToSeq int64) (Instance, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.instances[actorID]; !ok {
		return Instance{}, fmt.Errorf("instance %q not found", actorID)
	}
	// Advance only when forward on Seq (the ordering key, numeric — no locale
	// collation concern); jsonb_set both fields (the id echo travels with its
	// Seq). No-op UPDATE (0 rows) when upToSeq <= current CommitSeq is fine —
	// the cache helper below is the source of truth for the returned value and
	// also no-ops on a non-forward upToSeq.
	if err := s.exec("AdvanceCommitCursor",
		`UPDATE instances SET doc = jsonb_set(jsonb_set(doc, '{commit_cursor}', to_jsonb($2::text)), '{commit_seq}', to_jsonb($3::bigint)), version = version + 1, updated_at = now()
		 WHERE actor_id = $1 AND coalesce((doc->>'commit_seq')::bigint, 0) < $3`,
		actorID, upToID, upToSeq); err != nil {
		return Instance{}, err
	}
	i, _ := s.applyAdvanceCommitCursor(actorID, upToID, upToSeq)
	return i, nil
}

func (s *PostgresStore) AddDestination(d Destination) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	doc, err := json.Marshal(d)
	if err != nil {
		return err
	}
	if err := s.exec("AddDestination",
		`INSERT INTO destinations (name, doc) VALUES ($1,$2)
		 ON CONFLICT (name) DO UPDATE SET doc = EXCLUDED.doc, version = destinations.version + 1, updated_at = now()`,
		d.Name, doc); err != nil {
		return err
	}
	s.applyPutDestination(d)
	return nil
}

func (s *PostgresStore) RemoveDestination(name string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.dests[name]; !ok {
		return fmt.Errorf("destination %q not found", name)
	}
	if err := s.exec("RemoveDestination", `DELETE FROM destinations WHERE name = $1`, name); err != nil {
		return err
	}
	s.applyRemoveDestination(name)
	return nil
}

func (s *PostgresStore) PutModelSpec(ms ModelSpec) error {
	c, err := prepareModelSpec(ms)
	if err != nil {
		return err
	}
	doc, err := json.Marshal(c)
	if err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.exec("PutModelSpec",
		`INSERT INTO model_specs (name, doc) VALUES ($1,$2)
		 ON CONFLICT (name) DO UPDATE SET doc = EXCLUDED.doc, version = model_specs.version + 1, updated_at = now()`,
		c.Name, doc); err != nil {
		return err
	}
	s.applyPutModelSpec(c)
	return nil
}

func (s *PostgresStore) RemoveModelSpec(name string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.checkRemoveModelSpec(name); err != nil {
		return err
	}
	if err := s.exec("RemoveModelSpec", `DELETE FROM model_specs WHERE name = $1`, name); err != nil {
		return err
	}
	s.applyRemoveModelSpec(name)
	return nil
}

func (s *PostgresStore) PutAssistantSpec(a AssistantSpec) error {
	c, err := prepareAssistantSpec(a)
	if err != nil {
		return err
	}
	doc, err := json.Marshal(c)
	if err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.exec("PutAssistantSpec",
		`INSERT INTO assistant_specs (name, doc) VALUES ($1,$2)
		 ON CONFLICT (name) DO UPDATE SET doc = EXCLUDED.doc, version = assistant_specs.version + 1, updated_at = now()`,
		c.Name, doc); err != nil {
		return err
	}
	s.applyPutAssistantSpec(c)
	return nil
}

func (s *PostgresStore) RemoveAssistantSpec(name string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.checkRemoveAssistantSpec(name); err != nil {
		return err
	}
	if err := s.exec("RemoveAssistantSpec", `DELETE FROM assistant_specs WHERE name = $1`, name); err != nil {
		return err
	}
	s.applyRemoveAssistantSpec(name)
	return nil
}

func (s *PostgresStore) SetEscalationPolicy(project, category string, tiers []EscalationTier) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	p, _, err := s.requireProject(project)
	if err != nil {
		return err
	}
	return s.putProject(setEscalation(copyProject(p), category, tiers))
}

func (s *PostgresStore) SetProjectRequisitioner(project string, r *ProjectRequisitioner) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	p, _, err := s.requireProject(project)
	if err != nil {
		return err
	}
	p = copyProject(p)
	p.Requisitioner = copyRequisitioner(r)
	return s.putProject(p)
}

func (s *PostgresStore) SetProjectContext(project string, l sessionctx.Layer, rs []sessionctx.Resource) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	p, _, err := s.requireProject(project)
	if err != nil {
		return err
	}
	return s.putProject(setProjectContext(copyProject(p), l, rs))
}

// modelSpecSchemaDoc is the jam_settings 'model_spec_schema' row.
type modelSpecSchemaDoc struct {
	Version int `json:"version"`
}

// SetModelSpecSchema upserts the model-spec schema marker and updates the cache.
func (s *PostgresStore) SetModelSpecSchema(v int) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	doc, err := json.Marshal(modelSpecSchemaDoc{Version: v})
	if err != nil {
		return err
	}
	if err := s.exec("setModelSpecSchema",
		`INSERT INTO jam_settings (key, doc) VALUES ('model_spec_schema', $1)
		 ON CONFLICT (key) DO UPDATE SET doc = EXCLUDED.doc, updated_at = now()`, doc); err != nil {
		return err
	}
	s.specSchema = v
	return nil
}

// SetJamContext upserts (or, for an empty layer, deletes) the Jam-wide context
// row and updates the cache.
func (s *PostgresStore) SetJamContext(l sessionctx.Layer) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if l.Empty() {
		if err := s.exec("clearJamContext", `DELETE FROM jam_settings WHERE key = 'context'`); err != nil {
			return err
		}
	} else {
		doc, err := json.Marshal(l)
		if err != nil {
			return err
		}
		if err := s.exec("setJamContext",
			`INSERT INTO jam_settings (key, doc) VALUES ('context', $1)
			 ON CONFLICT (key) DO UPDATE SET doc = EXCLUDED.doc, updated_at = now()`, doc); err != nil {
			return err
		}
	}
	s.applySetJamContext(l)
	return nil
}

func (s *PostgresStore) SetConfigSource(src *ConfigSource) error {
	if err := checkConfigSource(src); err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if src == nil {
		if err := s.exec("clearConfigSource", `DELETE FROM jam_settings WHERE key = 'config_source'`); err != nil {
			return err
		}
	} else {
		doc, err := json.Marshal(src)
		if err != nil {
			return err
		}
		if err := s.exec("setConfigSource", upsertConfigSourceSQL, doc); err != nil {
			return err
		}
	}
	s.applySetConfigSource(src)
	return nil
}

func (s *PostgresStore) SetAcceptSessionsFrom(project string, from []string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	p, err := s.prepareSetAcceptSessionsFrom(project, from)
	if err != nil {
		return err
	}
	return s.putProject(p)
}

func (s *PostgresStore) SetProjectWork(project string, w ProjectWork) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	p, err := s.prepareSetProjectWork(project, w)
	if err != nil {
		return err
	}
	return s.putProject(p)
}

func (s *PostgresStore) SetProjectBooks(project string, b ProjectBooks) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	p, err := s.prepareSetProjectBooks(project, b)
	if err != nil {
		return err
	}
	return s.putProject(p)
}

func (s *PostgresStore) SetChatService(project, ref string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	p, created, err := s.prepareSetChatService(project, ref)
	if err != nil {
		return err
	}
	if err := s.registryTx("SetChatService", func(ctx context.Context, tx pgx.Tx) error {
		for _, c := range created {
			if err := putConnectionTx(ctx, tx, c); err != nil {
				return err
			}
		}
		return upsertProjectTx(ctx, tx, p)
	}); err != nil {
		return err
	}
	for _, c := range created {
		s.applyPutConnection(c)
	}
	s.applyPutProject(p)
	return nil
}

// putProject upserts a project's row and, on success, updates the cache.
func (s *PostgresStore) putProject(p Project) error {
	if err := s.registryTx("putProject", func(ctx context.Context, tx pgx.Tx) error {
		return upsertProjectTx(ctx, tx, p)
	}); err != nil {
		return err
	}
	s.applyPutProject(p)
	return nil
}

// discard is an io.Writer that drops everything, for the nil-logger default.
type discard struct{}

func (discard) Write(p []byte) (int, error) { return len(p), nil }

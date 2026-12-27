package jam

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/aethons-tools/cove/internal/books"
	"github.com/aethons-tools/cove/internal/metafore/status"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
)

// PgBookStore is the books.Store on Postgres (books.md, "The records"):
// book_sets, books, book_files, book_revisions, book_requests, and
// book_request_files. Each write locks the project's book_sets row and
// writes only the rows that change, all in one transaction.
type PgBookStore struct {
	pgBookReader
	asIs books.AsIs
	now  func() time.Time
}

var _ books.Store = (*PgBookStore)(nil)

// NewPgBookStore returns the store on pool (migrated: NewPostgresStore),
// taking a page's as-is text from asIs.
func NewPgBookStore(pool *pgxpool.Pool, asIs books.AsIs) *PgBookStore {
	return &PgBookStore{pgBookReader: pgBookReader{pool: pool}, asIs: asIs, now: time.Now}
}

// pgBookReader is the books.Reader on Postgres: on the pool, where a read
// of several statements runs in a snapshot of its own, or in a View's
// snapshot.
type pgBookReader struct {
	pool *pgxpool.Pool
	tx   pgx.Tx // the View's; nil on the pool
}

var _ books.Reader = pgBookReader{}

// pgSnapshot is the transaction a read of several statements runs in: it
// reads one snapshot, taken at its first statement, and writes nothing.
var pgSnapshot = pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly}

// View implements books.Store.
func (s *PgBookStore) View(ctx context.Context, _ string, read func(books.Reader) error) error {
	return pgx.BeginTxFunc(ctx, s.pool, pgSnapshot, func(tx pgx.Tx) error {
		return read(pgBookReader{tx: tx})
	})
}

// q is where a read of one statement runs.
func (r pgBookReader) q() pgQuerier {
	if r.tx != nil {
		return r.tx
	}
	return r.pool
}

// snapshot runs fn, a read of several statements, in the View's snapshot,
// or in a pgSnapshot of its own.
func (r pgBookReader) snapshot(ctx context.Context, fn func(tx pgx.Tx) error) error {
	if r.tx != nil {
		return fn(r.tx)
	}
	return pgx.BeginTxFunc(ctx, r.pool, pgSnapshot, fn)
}

// pgHeldFile is a file as Replace compares it: its hash, and its latest
// revision's number and hash.
type pgHeldFile struct {
	hash    string
	rev     int
	revHash string
}

type pgFileKey struct{ folder, path string }

// Replace implements books.Store.
func (s *PgBookStore) Replace(ctx context.Context, project string, set books.Set) (bool, error) {
	return s.replace(ctx, project, set)
}

// replace replaces the project's set with set, in one transaction.
func (s *PgBookStore) replace(ctx context.Context, project string, set books.Set) (bool, error) {
	if err := books.Validate(set); err != nil {
		return false, err
	}
	if set.Map == nil {
		set.MapYAML = nil
	}
	var changed bool
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		var err error
		changed, err = s.replaceTx(ctx, tx, project, set)
		return err
	})
	if err != nil {
		return false, fmt.Errorf("pgstore: books: replace: %w", err)
	}
	return changed, nil
}

// replaceTx is Replace in tx, of a valid set.
func (s *PgBookStore) replaceTx(ctx context.Context, tx pgx.Tx, project string, set books.Set) (bool, error) {
	at := s.now().UTC()
	if _, err := tx.Exec(ctx, `INSERT INTO book_sets (project_id, commit, imported_at) VALUES ($1, $2, $3) ON CONFLICT (project_id) DO NOTHING`, project, set.Commit, at); err != nil {
		return false, err
	}
	var oldMap, oldYAML []byte
	var model string
	if err := tx.QueryRow(ctx, `SELECT map, map_yaml, model FROM book_sets WHERE project_id = $1 FOR UPDATE`, project).Scan(&oldMap, &oldYAML, &model); err != nil {
		return false, err
	}
	if model != books.ModelMarks {
		return false, books.ErrModel
	}
	var m *status.Map
	if oldMap != nil {
		m = &status.Map{}
		if err := json.Unmarshal(oldMap, m); err != nil {
			return false, fmt.Errorf("map: %w", err)
		}
	}
	// A map stored before migration 0040 has no YAML, so the first
	// Replace after it counts as a change.
	mapChanged := !books.SameJSON(m, set.Map) || !bytes.Equal(oldYAML, set.MapYAML)
	var newMap, newYAML []byte
	if set.Map != nil {
		j, err := json.Marshal(set.Map)
		if err != nil {
			return false, err
		}
		newMap, newYAML = j, nonNilBytes(set.MapYAML)
	}
	if _, err := tx.Exec(ctx, `UPDATE book_sets SET commit = $2, imported_at = $3, map = $4, map_yaml = $5,
		map_version = map_version + CASE WHEN $6 THEN 1 ELSE 0 END WHERE project_id = $1`,
		project, set.Commit, at, newMap, newYAML, mapChanged); err != nil {
		return false, err
	}
	booksChanged, err := s.replaceBooksTx(ctx, tx, project, set, at)
	if err != nil {
		return false, err
	}
	requestsChanged, err := replaceRequestsTx(ctx, tx, project, set.Requests)
	if err != nil {
		return false, err
	}
	return mapChanged || booksChanged || requestsChanged, nil
}

// replaceBooksTx brings the project's books and files in step with set's,
// adding a revision for each file whose revision data changed.
func (s *PgBookStore) replaceBooksTx(ctx context.Context, tx pgx.Tx, project string, set books.Set, at time.Time) (bool, error) {
	rows, err := tx.Query(ctx, `SELECT folder, name, label, config FROM books WHERE project_id = $1`, project)
	if err != nil {
		return false, err
	}
	held := map[string]books.Book{}
	bs, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (books.Book, error) {
		var b books.Book
		err := r.Scan(&b.Folder, &b.Name, &b.Label, &b.Config)
		return b, err
	})
	if err != nil {
		return false, err
	}
	for _, b := range bs {
		held[b.Folder] = b
	}
	rows, err = tx.Query(ctx, `SELECT f.folder, f.path, f.hash, r.n, r.hash FROM book_files f
		JOIN LATERAL (SELECT n, hash FROM book_revisions r WHERE r.project_id = f.project_id AND r.folder = f.folder AND r.path = f.path ORDER BY n DESC LIMIT 1) r ON true
		WHERE f.project_id = $1`, project)
	if err != nil {
		return false, err
	}
	files := map[pgFileKey]pgHeldFile{}
	var k pgFileKey
	var h pgHeldFile
	if _, err := pgx.ForEachRow(rows, []any{&k.folder, &k.path, &h.hash, &h.rev, &h.revHash}, func() error {
		files[k] = h
		return nil
	}); err != nil {
		return false, err
	}

	changed := false
	keep := map[pgFileKey]bool{}
	for _, b := range set.Books {
		old, ok := held[b.Folder]
		if !ok || !books.SameBook(old, b.Book) {
			changed = true
			if _, err := tx.Exec(ctx, `INSERT INTO books (project_id, folder, name, label, config) VALUES ($1, $2, $3, $4, $5)
				ON CONFLICT (project_id, folder) DO UPDATE SET name = EXCLUDED.name, label = EXCLUDED.label, config = EXCLUDED.config`,
				project, b.Folder, b.Name, b.Label, nonNilBytes(b.Config)); err != nil {
				return false, err
			}
		}
		delete(held, b.Folder)
		for _, f := range b.Files {
			key := pgFileKey{b.Folder, f.Path}
			keep[key] = true
			old, ok := files[key]
			hash := books.Hash(f.Data)
			if !ok || old.hash != hash {
				changed = true
				if _, err := tx.Exec(ctx, `INSERT INTO book_files (project_id, folder, path, data, hash) VALUES ($1, $2, $3, $4, $5)
					ON CONFLICT (project_id, folder, path) DO UPDATE SET data = EXCLUDED.data, hash = EXCLUDED.hash`,
					project, b.Folder, f.Path, nonNilBytes(f.Data), hash); err != nil {
					return false, err
				}
			}
			rev := books.RevisionData(s.asIs, f.Path, f.Data)
			if revHash := books.Hash(rev); !ok || old.revHash != revHash {
				if _, err := tx.Exec(ctx, `INSERT INTO book_revisions (project_id, folder, path, n, commit, imported_at, data, hash) VALUES ($1, $2, $3, $4, $5, $6, $7, $8)`,
					project, b.Folder, f.Path, old.rev+1, set.Commit, at, nonNilBytes(rev), revHash); err != nil {
					return false, err
				}
			}
		}
	}
	for folder := range held {
		changed = true
		if _, err := tx.Exec(ctx, `DELETE FROM books WHERE project_id = $1 AND folder = $2`, project, folder); err != nil {
			return false, err
		}
	}
	for key := range files {
		if keep[key] {
			continue
		}
		changed = true
		if _, err := tx.Exec(ctx, `DELETE FROM book_files WHERE project_id = $1 AND folder = $2 AND path = $3`, project, key.folder, key.path); err != nil {
			return false, err
		}
	}
	return changed, nil
}

// replaceRequestsTx brings the project's requests in step with reqs,
// rewriting each that changed.
func replaceRequestsTx(ctx context.Context, tx pgx.Tx, project string, reqs []books.Request) (bool, error) {
	held, err := requestsQ(ctx, tx, project, "")
	if err != nil {
		return false, err
	}
	old := map[string]books.Request{}
	for _, r := range held {
		old[r.ID] = r
	}
	changed := false
	for _, r := range reqs {
		r = books.Imported(r)
		o, ok := old[r.ID]
		r.Unit = o.Unit
		delete(old, r.ID)
		if ok && books.SameRequest(o, r) {
			continue
		}
		changed = true
		if _, err := tx.Exec(ctx, `DELETE FROM book_requests WHERE project_id = $1 AND id = $2`, project, r.ID); err != nil {
			return false, err
		}
		if err := insertRequestTx(ctx, tx, project, r); err != nil {
			return false, err
		}
	}
	for id := range old {
		changed = true
		if _, err := tx.Exec(ctx, `DELETE FROM book_requests WHERE project_id = $1 AND id = $2`, project, id); err != nil {
			return false, err
		}
	}
	return changed, nil
}

// insertRequestTx writes r's row and its files' rows.
func insertRequestTx(ctx context.Context, tx pgx.Tx, project string, r books.Request) error {
	var check []byte
	if r.Check != nil {
		var err error
		if check, err = json.Marshal(r.Check); err != nil {
			return err
		}
	}
	if _, err := tx.Exec(ctx, `INSERT INTO book_requests (project_id, id, unit_id, config, check_state, state, version, author) VALUES ($1, $2, $3, $4, $5, $6, $7, $8)`,
		project, r.ID, r.Unit, nonNilBytes(r.Config), check, string(r.State), r.Version, r.Author); err != nil {
		return err
	}
	return insertRequestFilesTx(ctx, tx, project, r.ID, r.Files)
}

func insertRequestFilesTx(ctx context.Context, tx pgx.Tx, project, id string, files []books.File) error {
	for _, f := range files {
		if _, err := tx.Exec(ctx, `INSERT INTO book_request_files (project_id, request_id, path, data) VALUES ($1, $2, $3, $4)`, project, id, f.Path, nonNilBytes(f.Data)); err != nil {
			return err
		}
	}
	return nil
}

// Commit implements books.Store.
func (r pgBookReader) Commit(ctx context.Context, project string) (string, error) {
	var c string
	err := r.q().QueryRow(ctx, `SELECT commit FROM book_sets WHERE project_id = $1`, project).Scan(&c)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", books.ErrNotFound
	}
	if err != nil {
		return "", fmt.Errorf("pgstore: books: commit: %w", err)
	}
	return c, nil
}

// Books implements books.Store.
func (r pgBookReader) Books(ctx context.Context, project string) ([]books.Book, error) {
	rows, err := r.q().Query(ctx, `SELECT name, folder, config, label FROM books WHERE project_id = $1 ORDER BY folder COLLATE "C"`, project)
	if err != nil {
		return nil, fmt.Errorf("pgstore: books: %w", err)
	}
	out, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (books.Book, error) {
		var b books.Book
		err := r.Scan(&b.Name, &b.Folder, &b.Config, &b.Label)
		b.Config = nilIfEmpty(b.Config)
		return b, err
	})
	if err != nil {
		return nil, fmt.Errorf("pgstore: books: %w", err)
	}
	return out, nil
}

// Files implements books.Store.
func (r pgBookReader) Files(ctx context.Context, project, folder string) ([]books.File, error) {
	out, err := r.files(ctx, project, folder, `data`)
	if err != nil {
		return nil, fmt.Errorf("pgstore: books: files: %w", err)
	}
	return out, nil
}

// Pages implements books.Store. A page is a .md file (books.IsPage).
func (r pgBookReader) Pages(ctx context.Context, project, folder string) ([]books.File, error) {
	out, err := r.files(ctx, project, folder, `CASE WHEN path LIKE '%.md' THEN data END`)
	if err != nil {
		return nil, fmt.Errorf("pgstore: books: pages: %w", err)
	}
	return out, nil
}

// files lists a book's files in path order, selecting data as the column
// expression data.
func (r pgBookReader) files(ctx context.Context, project, folder, data string) ([]books.File, error) {
	var out []books.File
	err := r.snapshot(ctx, func(q pgx.Tx) error {
		var one int
		err := q.QueryRow(ctx, `SELECT 1 FROM books WHERE project_id = $1 AND folder = $2`, project, folder).Scan(&one)
		if errors.Is(err, pgx.ErrNoRows) {
			return books.ErrNotFound
		}
		if err != nil {
			return err
		}
		rows, err := q.Query(ctx, `SELECT path, `+data+` FROM book_files WHERE project_id = $1 AND folder = $2 ORDER BY path COLLATE "C"`, project, folder)
		if err != nil {
			return err
		}
		out, err = pgx.CollectRows(rows, scanFile)
		return err
	})
	return out, err
}

// File implements books.Store.
func (r pgBookReader) File(ctx context.Context, project, folder, path string) (books.File, error) {
	f := books.File{Path: path}
	err := r.q().QueryRow(ctx, `SELECT data FROM book_files WHERE project_id = $1 AND folder = $2 AND path = $3`, project, folder, path).Scan(&f.Data)
	if errors.Is(err, pgx.ErrNoRows) {
		return books.File{}, books.ErrNotFound
	}
	if err != nil {
		return books.File{}, fmt.Errorf("pgstore: books: file: %w", err)
	}
	f.Data = nilIfEmpty(f.Data)
	return f, nil
}

// Revisions implements books.Store.
func (r pgBookReader) Revisions(ctx context.Context, project, folder, path string) ([]books.Revision, error) {
	rows, err := r.q().Query(ctx, `SELECT n, request, commit, imported_at, data FROM book_revisions WHERE project_id = $1 AND folder = $2 AND path = $3 ORDER BY n`, project, folder, path)
	if err != nil {
		return nil, fmt.Errorf("pgstore: books: revisions: %w", err)
	}
	out, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (books.Revision, error) {
		var v books.Revision
		err := r.Scan(&v.N, &v.Request, &v.Commit, &v.At, &v.Data)
		v.At, v.Data = v.At.UTC(), nilIfEmpty(v.Data)
		return v, err
	})
	if err != nil {
		return nil, fmt.Errorf("pgstore: books: revisions: %w", err)
	}
	if len(out) == 0 {
		// A file has at least one revision: none is a file the project
		// doesn't have.
		return nil, books.ErrNotFound
	}
	return out, nil
}

// Requests implements books.Store.
func (r pgBookReader) Requests(ctx context.Context, project string) ([]books.Request, error) {
	var out []books.Request
	err := r.snapshot(ctx, func(q pgx.Tx) error {
		var err error
		out, err = requestsQ(ctx, q, project, "")
		return err
	})
	if err != nil {
		return nil, fmt.Errorf("pgstore: books: requests: %w", err)
	}
	return out, nil
}

// Request implements books.Store.
func (r pgBookReader) Request(ctx context.Context, project, id string) (books.Request, error) {
	if id == "" {
		return books.Request{}, books.ErrNotFound
	}
	var out []books.Request
	err := r.snapshot(ctx, func(q pgx.Tx) error {
		var err error
		out, err = requestsQ(ctx, q, project, id)
		return err
	})
	if err != nil {
		return books.Request{}, fmt.Errorf("pgstore: books: request: %w", err)
	}
	if len(out) == 0 {
		return books.Request{}, books.ErrNotFound
	}
	return out[0], nil
}

// Spec implements books.Store.
func (r pgBookReader) Spec(ctx context.Context, project, unit string) (books.Request, error) {
	if unit == "" {
		return books.Request{}, books.ErrNotFound
	}
	var out []books.Request
	err := r.snapshot(ctx, func(q pgx.Tx) error {
		var id string
		err := q.QueryRow(ctx, `SELECT id FROM book_requests WHERE project_id = $1 AND unit_id = $2`, project, unit).Scan(&id)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil
		}
		if err != nil {
			return err
		}
		out, err = requestsQ(ctx, q, project, id)
		return err
	})
	if err != nil {
		return books.Request{}, fmt.Errorf("pgstore: books: spec: %w", err)
	}
	if len(out) == 0 {
		return books.Request{}, books.ErrNotFound
	}
	return out[0], nil
}

// Map implements books.Store.
func (r pgBookReader) Map(ctx context.Context, project string) (books.Map, error) {
	var j []byte
	var m books.Map
	err := r.q().QueryRow(ctx, `SELECT commit, map, map_yaml, map_version FROM book_sets WHERE project_id = $1`, project).Scan(&m.Commit, &j, &m.YAML, &m.Version)
	if errors.Is(err, pgx.ErrNoRows) || err == nil && j == nil {
		return books.Map{}, books.ErrNotFound
	}
	if err != nil {
		return books.Map{}, fmt.Errorf("pgstore: books: map: %w", err)
	}
	if err := json.Unmarshal(j, &m.Map); err != nil {
		return books.Map{}, fmt.Errorf("pgstore: books: map: %w", err)
	}
	m.YAML = nilIfEmpty(m.YAML)
	return m, nil
}

// MapVersion implements books.Store.
func (r pgBookReader) MapVersion(ctx context.Context, project string) (int, error) {
	var v int
	err := r.q().QueryRow(ctx, `SELECT map_version FROM book_sets WHERE project_id = $1`, project).Scan(&v)
	if errors.Is(err, pgx.ErrNoRows) {
		return 0, books.ErrNotFound
	}
	if err != nil {
		return 0, fmt.Errorf("pgstore: books: map version: %w", err)
	}
	return v, nil
}

// pgQuerier is a pool or a transaction.
type pgQuerier interface {
	Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error)
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
}

// requestsQ is the project's requests in id order, with their files; only
// the one of id when id isn't "". It reads in several statements, so it
// reads in a transaction: a snapshot (pgBookReader.snapshot) or a write's.
func requestsQ(ctx context.Context, q pgx.Tx, project, id string) ([]books.Request, error) {
	rows, err := q.Query(ctx, `SELECT id, unit_id, config, check_state, state, version, author FROM book_requests WHERE project_id = $1 AND ($2 = '' OR id = $2) ORDER BY id COLLATE "C"`, project, id)
	if err != nil {
		return nil, err
	}
	out, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (books.Request, error) {
		var req books.Request
		var check []byte
		var state string
		if err := r.Scan(&req.ID, &req.Unit, &req.Config, &check, &state, &req.Version, &req.Author); err != nil {
			return req, err
		}
		req.State, req.Config = books.State(state), nilIfEmpty(req.Config)
		if check != nil {
			req.Check = &status.Request{}
			if err := json.Unmarshal(check, req.Check); err != nil {
				return req, fmt.Errorf("request %s: check state: %w", req.ID, err)
			}
		}
		return req, nil
	})
	if err != nil || len(out) == 0 {
		return out, err
	}
	findings, err := findingsQ(ctx, q, project)
	if err != nil {
		return nil, err
	}
	for i := range out {
		out[i].Findings = books.FindingsOf(findings, out[i].ID)
	}
	rows, err = q.Query(ctx, `SELECT request_id, path, data FROM book_request_files WHERE project_id = $1 AND ($2 = '' OR request_id = $2) ORDER BY request_id COLLATE "C", path COLLATE "C"`, project, id)
	if err != nil {
		return nil, err
	}
	byID := make(map[string]int, len(out))
	for i, r := range out {
		byID[r.ID] = i
		out[i].Files = []books.File{}
	}
	var reqID string
	var f books.File
	if _, err := pgx.ForEachRow(rows, []any{&reqID, &f.Path, &f.Data}, func() error {
		if i, ok := byID[reqID]; ok {
			out[i].Files = append(out[i].Files, books.File{Path: f.Path, Data: nilIfEmpty(bytes.Clone(f.Data))})
		}
		return nil
	}); err != nil {
		return nil, err
	}
	return out, nil
}

func scanFile(r pgx.CollectableRow) (books.File, error) {
	var f books.File
	err := r.Scan(&f.Path, &f.Data)
	f.Data = nilIfEmpty(f.Data)
	return f, err
}

// nonNilBytes is data, or an empty slice for nil, for a NOT NULL bytea column.
func nonNilBytes(data []byte) []byte {
	if data == nil {
		return []byte{}
	}
	return data
}

// nilIfEmpty is data, or nil when it is empty: what a bytea column holds,
// read back as books.Mem returns it (nonNilBytes's inverse).
func nilIfEmpty(data []byte) []byte {
	if len(data) == 0 {
		return nil
	}
	return data
}

// findingsQ is the last Check's findings for the project (none before it
// has a book_sets row).
func findingsQ(ctx context.Context, q pgQuerier, project string) ([]books.Finding, error) {
	var j []byte
	err := q.QueryRow(ctx, `SELECT findings FROM book_sets WHERE project_id = $1`, project).Scan(&j)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var out []books.Finding
	if err := json.Unmarshal(j, &out); err != nil {
		return nil, fmt.Errorf("findings: %w", err)
	}
	return out, nil
}

// Findings implements books.Store.
func (r pgBookReader) Findings(ctx context.Context, project string) ([]books.Finding, error) {
	out, err := findingsQ(ctx, r.q(), project)
	if err != nil {
		return nil, fmt.Errorf("pgstore: books: findings: %w", err)
	}
	return out, nil
}

// writeTx runs fn in a transaction that holds the project's book_sets row
// (books.ErrNotFound when the project has none, books.ErrModel when its
// books are on the block model), so a project's writes happen one at a time.
func (s *PgBookStore) writeTx(ctx context.Context, what, project string, fn func(tx pgx.Tx) error) error {
	return s.lockTx(ctx, what, project, func(model string) bool { return model == books.ModelMarks }, fn)
}

// anyWriteTx is writeTx for a write both models share (SetMap).
func (s *PgBookStore) anyWriteTx(ctx context.Context, what, project string, fn func(tx pgx.Tx) error) error {
	return s.lockTx(ctx, what, project, func(string) bool { return true }, fn)
}

// lockTx runs fn in a transaction that holds the project's book_sets row,
// when its model is one accept takes (otherwise books.ErrModel).
func (s *PgBookStore) lockTx(ctx context.Context, what, project string, accept func(model string) bool, fn func(tx pgx.Tx) error) error {
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		var model string
		err := tx.QueryRow(ctx, `SELECT model FROM book_sets WHERE project_id = $1 FOR UPDATE`, project).Scan(&model)
		if errors.Is(err, pgx.ErrNoRows) {
			return books.ErrNotFound
		}
		if err != nil {
			return err
		}
		if !accept(model) {
			return books.ErrModel
		}
		return fn(tx)
	})
	if err != nil {
		return fmt.Errorf("pgstore: books: %s: %w", what, err)
	}
	return nil
}

// uniqueViolation reports whether err is Postgres refusing a duplicate on
// one of the named unique constraints.
func uniqueViolation(err error, names ...string) bool {
	var pgErr *pgconn.PgError
	return errors.As(err, &pgErr) && pgErr.Code == "23505" && slices.Contains(names, pgErr.ConstraintName)
}

// SetMap implements books.Store.
func (s *PgBookStore) SetMap(ctx context.Context, project string, yaml []byte, version int) (books.Map, error) {
	m, err := books.ParseValidMap(yaml)
	if err != nil {
		return books.Map{}, err
	}
	j, err := json.Marshal(m)
	if err != nil {
		return books.Map{}, err
	}
	// The map as Map reads it back from its JSON.
	out := books.Map{YAML: bytes.Clone(yaml)}
	if err := json.Unmarshal(j, &out.Map); err != nil {
		return books.Map{}, err
	}
	err = s.anyWriteTx(ctx, "set map", project, func(tx pgx.Tx) error {
		var held int
		if err := tx.QueryRow(ctx, `SELECT map_version FROM book_sets WHERE project_id = $1`, project).Scan(&held); err != nil {
			return err
		}
		if held != version {
			return books.ErrVersion
		}
		return tx.QueryRow(ctx, `UPDATE book_sets SET map = $2, map_yaml = $3, map_version = map_version + 1 WHERE project_id = $1 RETURNING map_version, commit`,
			project, j, nonNilBytes(yaml)).Scan(&out.Version, &out.Commit)
	})
	if err != nil {
		return books.Map{}, err
	}
	return out, nil
}

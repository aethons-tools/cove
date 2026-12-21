package jam

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/aethons-tools/cove/internal/books"
	"github.com/aethons-tools/cove/internal/metafore/status"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// PgBookStore is the books.Store on Postgres (books.md, "The records"):
// book_sets, books, book_files, book_revisions, book_requests, and
// book_request_files. A Replace locks the project's book_sets row and
// writes only the rows that change, all in one transaction.
type PgBookStore struct {
	pool *pgxpool.Pool
	asIs books.AsIs
	now  func() time.Time
}

var _ books.Store = (*PgBookStore)(nil)

// NewPgBookStore returns the store on pool (migrated: NewPostgresStore),
// taking a page's as-is text from asIs.
func NewPgBookStore(pool *pgxpool.Pool, asIs books.AsIs) *PgBookStore {
	return &PgBookStore{pool: pool, asIs: asIs, now: time.Now}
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
	if err := books.Check(set); err != nil {
		return false, err
	}
	at := s.now().UTC()
	var changed bool
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		changed = false
		if _, err := tx.Exec(ctx, `INSERT INTO book_sets (project_id, commit, imported_at) VALUES ($1, $2, $3) ON CONFLICT (project_id) DO NOTHING`, project, set.Commit, at); err != nil {
			return err
		}
		var oldMap []byte
		if err := tx.QueryRow(ctx, `SELECT map FROM book_sets WHERE project_id = $1 FOR UPDATE`, project).Scan(&oldMap); err != nil {
			return err
		}
		var m *status.Map
		if oldMap != nil {
			m = &status.Map{}
			if err := json.Unmarshal(oldMap, m); err != nil {
				return fmt.Errorf("map: %w", err)
			}
		}
		if !books.SameJSON(m, set.Map) {
			changed = true
		}
		var newMap []byte
		if set.Map != nil {
			j, err := json.Marshal(set.Map)
			if err != nil {
				return err
			}
			newMap = j
		}
		if _, err := tx.Exec(ctx, `UPDATE book_sets SET commit = $2, imported_at = $3, map = $4 WHERE project_id = $1`, project, set.Commit, at, newMap); err != nil {
			return err
		}
		c, err := s.replaceBooksTx(ctx, tx, project, set, at)
		if err != nil {
			return err
		}
		changed = changed || c
		c, err = replaceRequestsTx(ctx, tx, project, set.Requests)
		if err != nil {
			return err
		}
		changed = changed || c
		return nil
	})
	if err != nil {
		return false, fmt.Errorf("pgstore: books: replace: %w", err)
	}
	return changed, nil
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
		o, ok := old[r.ID]
		delete(old, r.ID)
		if ok && books.SameRequest(o, r) {
			continue
		}
		changed = true
		var state []byte
		if r.State != nil {
			if state, err = json.Marshal(r.State); err != nil {
				return false, err
			}
		}
		if _, err := tx.Exec(ctx, `DELETE FROM book_requests WHERE project_id = $1 AND id = $2`, project, r.ID); err != nil {
			return false, err
		}
		if _, err := tx.Exec(ctx, `INSERT INTO book_requests (project_id, id, config, state) VALUES ($1, $2, $3, $4)`, project, r.ID, nonNilBytes(r.Config), state); err != nil {
			return false, err
		}
		for _, f := range r.Files {
			if _, err := tx.Exec(ctx, `INSERT INTO book_request_files (project_id, request_id, path, data) VALUES ($1, $2, $3, $4)`, project, r.ID, f.Path, nonNilBytes(f.Data)); err != nil {
				return false, err
			}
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

// Commit implements books.Store.
func (s *PgBookStore) Commit(ctx context.Context, project string) (string, error) {
	var c string
	err := s.pool.QueryRow(ctx, `SELECT commit FROM book_sets WHERE project_id = $1`, project).Scan(&c)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", books.ErrNotFound
	}
	if err != nil {
		return "", fmt.Errorf("pgstore: books: commit: %w", err)
	}
	return c, nil
}

// Books implements books.Store.
func (s *PgBookStore) Books(ctx context.Context, project string) ([]books.Book, error) {
	rows, err := s.pool.Query(ctx, `SELECT name, folder, config, label FROM books WHERE project_id = $1 ORDER BY folder`, project)
	if err != nil {
		return nil, fmt.Errorf("pgstore: books: %w", err)
	}
	out, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (books.Book, error) {
		var b books.Book
		err := r.Scan(&b.Name, &b.Folder, &b.Config, &b.Label)
		return b, err
	})
	if err != nil {
		return nil, fmt.Errorf("pgstore: books: %w", err)
	}
	return out, nil
}

// Files implements books.Store.
func (s *PgBookStore) Files(ctx context.Context, project, folder string) ([]books.File, error) {
	var one int
	err := s.pool.QueryRow(ctx, `SELECT 1 FROM books WHERE project_id = $1 AND folder = $2`, project, folder).Scan(&one)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, books.ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("pgstore: books: files: %w", err)
	}
	rows, err := s.pool.Query(ctx, `SELECT path, data FROM book_files WHERE project_id = $1 AND folder = $2 ORDER BY path`, project, folder)
	if err != nil {
		return nil, fmt.Errorf("pgstore: books: files: %w", err)
	}
	out, err := pgx.CollectRows(rows, scanFile)
	if err != nil {
		return nil, fmt.Errorf("pgstore: books: files: %w", err)
	}
	return out, nil
}

// File implements books.Store.
func (s *PgBookStore) File(ctx context.Context, project, folder, path string) (books.File, error) {
	f := books.File{Path: path}
	err := s.pool.QueryRow(ctx, `SELECT data FROM book_files WHERE project_id = $1 AND folder = $2 AND path = $3`, project, folder, path).Scan(&f.Data)
	if errors.Is(err, pgx.ErrNoRows) {
		return books.File{}, books.ErrNotFound
	}
	if err != nil {
		return books.File{}, fmt.Errorf("pgstore: books: file: %w", err)
	}
	return f, nil
}

// Revisions implements books.Store.
func (s *PgBookStore) Revisions(ctx context.Context, project, folder, path string) ([]books.Revision, error) {
	rows, err := s.pool.Query(ctx, `SELECT n, commit, imported_at, data FROM book_revisions WHERE project_id = $1 AND folder = $2 AND path = $3 ORDER BY n`, project, folder, path)
	if err != nil {
		return nil, fmt.Errorf("pgstore: books: revisions: %w", err)
	}
	out, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (books.Revision, error) {
		var v books.Revision
		err := r.Scan(&v.N, &v.Commit, &v.At, &v.Data)
		v.At = v.At.UTC()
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
func (s *PgBookStore) Requests(ctx context.Context, project string) ([]books.Request, error) {
	out, err := requestsQ(ctx, s.pool, project, "")
	if err != nil {
		return nil, fmt.Errorf("pgstore: books: requests: %w", err)
	}
	return out, nil
}

// Request implements books.Store.
func (s *PgBookStore) Request(ctx context.Context, project, id string) (books.Request, error) {
	if id == "" {
		return books.Request{}, books.ErrNotFound
	}
	out, err := requestsQ(ctx, s.pool, project, id)
	if err != nil {
		return books.Request{}, fmt.Errorf("pgstore: books: request: %w", err)
	}
	if len(out) == 0 {
		return books.Request{}, books.ErrNotFound
	}
	return out[0], nil
}

// Map implements books.Store.
func (s *PgBookStore) Map(ctx context.Context, project string) (books.Map, error) {
	var j []byte
	var m books.Map
	err := s.pool.QueryRow(ctx, `SELECT commit, map FROM book_sets WHERE project_id = $1`, project).Scan(&m.Commit, &j)
	if errors.Is(err, pgx.ErrNoRows) || err == nil && j == nil {
		return books.Map{}, books.ErrNotFound
	}
	if err != nil {
		return books.Map{}, fmt.Errorf("pgstore: books: map: %w", err)
	}
	if err := json.Unmarshal(j, &m.Map); err != nil {
		return books.Map{}, fmt.Errorf("pgstore: books: map: %w", err)
	}
	return m, nil
}

// pgQuerier is a pool or a transaction.
type pgQuerier interface {
	Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error)
}

// requestsQ is the project's requests in id order, with their files; only
// the one of id when id isn't "".
func requestsQ(ctx context.Context, q pgQuerier, project, id string) ([]books.Request, error) {
	rows, err := q.Query(ctx, `SELECT id, config, state FROM book_requests WHERE project_id = $1 AND ($2 = '' OR id = $2) ORDER BY id`, project, id)
	if err != nil {
		return nil, err
	}
	out, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (books.Request, error) {
		var req books.Request
		var state []byte
		if err := r.Scan(&req.ID, &req.Config, &state); err != nil {
			return req, err
		}
		if state != nil {
			req.State = &status.Request{}
			if err := json.Unmarshal(state, req.State); err != nil {
				return req, fmt.Errorf("request %s: state: %w", req.ID, err)
			}
		}
		return req, nil
	})
	if err != nil || len(out) == 0 {
		return out, err
	}
	rows, err = q.Query(ctx, `SELECT request_id, path, data FROM book_request_files WHERE project_id = $1 AND ($2 = '' OR request_id = $2) ORDER BY request_id, path`, project, id)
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
			out[i].Files = append(out[i].Files, books.File{Path: f.Path, Data: bytes.Clone(f.Data)})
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
	return f, err
}

// nonNilBytes is data, or an empty slice for nil, for a NOT NULL bytea column.
func nonNilBytes(data []byte) []byte {
	if data == nil {
		return []byte{}
	}
	return data
}

package jam

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/aethons-tools/cove/internal/books"
	"github.com/aethons-tools/cove/internal/books/tree"
	"github.com/aethons-tools/cove/internal/metafore/status"
)

// PgBookStore holds a project on the block model in book_tree_books,
// book_tree_pages, book_tree_page_revisions, book_tree_files and
// book_tree_requests, with book_sets.model, next_id, tree_revision and
// tree_findings (books.md, "The records"). Its writes lock the book_sets
// row, as the marks writes do.
var _ books.TreeStore = (*PgBookStore)(nil)
var _ books.TreeReader = pgBookReader{}

// treeModelQ is a project's model; books.ErrNotFound when it has no book set.
const treeModelQ = `SELECT model FROM book_sets WHERE project_id = $1`

// treeRead runs fn, a tree read, in the View's snapshot or one of its own,
// after checking that the project's books are on the block model.
func (r pgBookReader) treeRead(ctx context.Context, what, project string, fn func(tx pgx.Tx) error) error {
	err := r.snapshot(ctx, func(tx pgx.Tx) error {
		var model string
		err := tx.QueryRow(ctx, treeModelQ, project).Scan(&model)
		if errors.Is(err, pgx.ErrNoRows) {
			return books.ErrNotFound
		}
		if err != nil {
			return err
		}
		if model != books.ModelTree {
			return books.ErrModel
		}
		return fn(tx)
	})
	if err != nil {
		return fmt.Errorf("pgstore: books: %s: %w", what, err)
	}
	return nil
}

// treeWriteTx is writeTx for a project on the block model: books.ErrNotFound
// with no book set, books.ErrModel on marks.
func (s *PgBookStore) treeWriteTx(ctx context.Context, what, project string, fn func(tx pgx.Tx) error) error {
	return s.lockTx(ctx, what, project, func(model string) bool { return model == books.ModelTree }, fn)
}

// ViewTree implements books.TreeStore.
func (s *PgBookStore) ViewTree(ctx context.Context, _ string, read func(books.TreeReader) error) error {
	return pgx.BeginTxFunc(ctx, s.pool, pgSnapshot, func(tx pgx.Tx) error {
		// REPEATABLE READ takes its snapshot at the first statement, not at
		// BEGIN; run one now so the view is pinned when it opens.
		if _, err := tx.Exec(ctx, `SELECT txid_current_snapshot()`); err != nil {
			return fmt.Errorf("pgstore: books: pin view snapshot: %w", err)
		}
		return read(pgBookReader{tx: tx})
	})
}

// Model implements books.TreeReader.
func (r pgBookReader) Model(ctx context.Context, project string) (string, error) {
	var model string
	err := r.q().QueryRow(ctx, treeModelQ, project).Scan(&model)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", books.ErrNotFound
	}
	if err != nil {
		return "", fmt.Errorf("pgstore: books: model: %w", err)
	}
	return model, nil
}

// treeBooksQ is the project's books in folder order.
func treeBooksQ(ctx context.Context, q pgQuerier, project string) ([]books.TreeBook, error) {
	rows, err := q.Query(ctx, `SELECT folder, name, title, nav, public FROM book_tree_books
		WHERE project_id = $1 ORDER BY folder COLLATE "C"`, project)
	if err != nil {
		return nil, err
	}
	return orNil(pgx.CollectRows(rows, func(r pgx.CollectableRow) (books.TreeBook, error) {
		var b books.TreeBook
		var nav []byte
		if err := r.Scan(&b.Folder, &b.Name, &b.Title, &nav, &b.Public); err != nil {
			return b, err
		}
		if err := readJSONList(nav, &b.Nav); err != nil {
			return b, fmt.Errorf("nav: %w", err)
		}
		return b, nil
	}))
}

// orNil is CollectRows' result with an empty list as nil, as the TreeReader
// contract reads it back (pgx collects into an empty, non-nil slice).
func orNil[T any](out []T, err error) ([]T, error) {
	if len(out) == 0 {
		return nil, err
	}
	return out, err
}

// TreeBooks implements books.TreeReader.
func (r pgBookReader) TreeBooks(ctx context.Context, project string) ([]books.TreeBook, error) {
	var out []books.TreeBook
	err := r.treeRead(ctx, "tree books", project, func(tx pgx.Tx) (err error) {
		out, err = treeBooksQ(ctx, tx, project)
		return err
	})
	return out, err
}

// treePagesQ is the project's pages that match where (a condition on
// book_tree_pages, using $2 and up for args), by folder then id.
func treePagesQ(ctx context.Context, q pgQuerier, project, where string, args ...any) ([]tree.Page, error) {
	rows, err := q.Query(ctx, `SELECT page_id, folder, title, front, doc FROM book_tree_pages
		WHERE project_id = $1 AND `+where+` ORDER BY folder COLLATE "C", page_id COLLATE "C"`, append([]any{project}, args...)...)
	if err != nil {
		return nil, err
	}
	return orNil(pgx.CollectRows(rows, func(r pgx.CollectableRow) (tree.Page, error) {
		var p tree.Page
		var front, doc []byte
		if err := r.Scan(&p.ID, &p.Book, &p.Title, &front, &doc); err != nil {
			return p, err
		}
		return unmarshalPage(p, front, doc)
	}))
}

// unmarshalPage fills in p's front matter and doc from their JSON.
func unmarshalPage(p tree.Page, front, doc []byte) (tree.Page, error) {
	if err := json.Unmarshal(front, &p.Front); err != nil {
		return p, fmt.Errorf("page %s front: %w", p.ID, err)
	}
	if len(p.Front) == 0 {
		p.Front = nil
	}
	if err := json.Unmarshal(doc, &p.Doc); err != nil {
		return p, fmt.Errorf("page %s doc: %w", p.ID, err)
	}
	return p, nil
}

// TreePages implements books.TreeReader.
func (r pgBookReader) TreePages(ctx context.Context, project, folder string) ([]tree.Page, error) {
	var out []tree.Page
	err := r.treeRead(ctx, "tree pages", project, func(tx pgx.Tx) error {
		if err := treeHasBook(ctx, tx, project, folder); err != nil {
			return err
		}
		var err error
		out, err = treePagesQ(ctx, tx, project, "folder = $2", folder)
		return err
	})
	return out, err
}

// treeHasBook is books.ErrNotFound when the project has no book in folder.
func treeHasBook(ctx context.Context, q pgQuerier, project, folder string) error {
	var one int
	err := q.QueryRow(ctx, `SELECT 1 FROM book_tree_books WHERE project_id = $1 AND folder = $2`, project, folder).Scan(&one)
	if errors.Is(err, pgx.ErrNoRows) {
		return books.ErrNotFound
	}
	return err
}

// TreePage implements books.TreeReader.
func (r pgBookReader) TreePage(ctx context.Context, project, pageID string) (tree.Page, error) {
	var out tree.Page
	err := r.treeRead(ctx, "tree page", project, func(tx pgx.Tx) error {
		ps, err := treePagesQ(ctx, tx, project, "page_id = $2", pageID)
		if err != nil {
			return err
		}
		if len(ps) == 0 {
			return books.ErrNotFound
		}
		out = ps[0]
		return nil
	})
	return out, err
}

// TreePagesAt implements books.TreeReader: each page as its latest revision
// at or before revision had it, and none that revision removed.
func (r pgBookReader) TreePagesAt(ctx context.Context, project string, revision int) ([]tree.Page, error) {
	var out []tree.Page
	err := r.treeRead(ctx, "tree pages at", project, func(tx pgx.Tx) error {
		var held int
		if err := tx.QueryRow(ctx, `SELECT tree_revision FROM book_sets WHERE project_id = $1`, project).Scan(&held); err != nil {
			return err
		}
		if revision < 1 || revision > held {
			return books.ErrNotFound
		}
		rows, err := tx.Query(ctx, `SELECT page FROM (
				SELECT DISTINCT ON (page_id) page_id, page FROM book_tree_page_revisions
				WHERE project_id = $1 AND revision <= $2 ORDER BY page_id, revision DESC) latest
			WHERE page IS NOT NULL ORDER BY page_id COLLATE "C"`, project, revision)
		if err != nil {
			return err
		}
		out, err = orNil(pgx.CollectRows(rows, func(r pgx.CollectableRow) (tree.Page, error) {
			var j []byte
			var p tree.Page
			if err := r.Scan(&j); err != nil {
				return p, err
			}
			if err := json.Unmarshal(j, &p); err != nil {
				return p, err
			}
			if len(p.Front) == 0 {
				p.Front = nil
			}
			return p, nil
		}))
		return err
	})
	return out, err
}

// AsIsRevision implements books.TreeReader.
func (r pgBookReader) AsIsRevision(ctx context.Context, project string) (int, error) {
	var rev int
	err := r.treeRead(ctx, "as-is revision", project, func(tx pgx.Tx) error {
		return tx.QueryRow(ctx, `SELECT tree_revision FROM book_sets WHERE project_id = $1`, project).Scan(&rev)
	})
	return rev, err
}

// TreeFiles implements books.TreeReader.
func (r pgBookReader) TreeFiles(ctx context.Context, project, folder string) ([]books.File, error) {
	var out []books.File
	err := r.treeRead(ctx, "tree files", project, func(tx pgx.Tx) error {
		if err := treeHasBook(ctx, tx, project, folder); err != nil {
			return err
		}
		rows, err := tx.Query(ctx, `SELECT path, data FROM book_tree_files WHERE project_id = $1 AND folder = $2 ORDER BY path COLLATE "C"`, project, folder)
		if err != nil {
			return err
		}
		out, err = orNil(pgx.CollectRows(rows, func(r pgx.CollectableRow) (books.File, error) {
			var f books.File
			err := r.Scan(&f.Path, &f.Data)
			if len(f.Data) == 0 {
				f.Data = nil
			}
			return f, err
		}))
		return err
	})
	return out, err
}

// treeFindingsQ is the project's tree findings as stored.
func treeFindingsQ(ctx context.Context, q pgQuerier, project string) ([]books.Finding, error) {
	var j []byte
	if err := q.QueryRow(ctx, `SELECT tree_findings FROM book_sets WHERE project_id = $1`, project).Scan(&j); err != nil {
		return nil, err
	}
	var out []books.Finding
	if err := json.Unmarshal(j, &out); err != nil {
		return nil, fmt.Errorf("tree findings: %w", err)
	}
	if len(out) == 0 {
		return nil, nil
	}
	return out, nil
}

// treeRequestsQ is the project's requests in id order, each with the
// findings that name it; only the one of id when id isn't "", and only the
// one on unit when unit isn't "".
func treeRequestsQ(ctx context.Context, q pgQuerier, project, id, unit string) ([]books.TreeRequest, error) {
	rows, err := q.Query(ctx, `SELECT id, unit_id, title, changelog, after, standing, base, edits, state, version, author, check_state, applied_at
		FROM book_tree_requests WHERE project_id = $1 AND ($2::text = '' OR id = $2) AND ($3::text = '' OR unit_id = $3) ORDER BY id COLLATE "C"`,
		project, id, unit)
	if err != nil {
		return nil, err
	}
	out, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (books.TreeRequest, error) {
		var t books.TreeRequest
		var state string
		var after, edits, check []byte
		var applied *time.Time
		if err := r.Scan(&t.ID, &t.Unit, &t.Title, &t.Changelog, &after, &t.Standing, &t.Base, &edits, &state, &t.Version, &t.Author, &check, &applied); err != nil {
			return t, err
		}
		if applied != nil {
			t.Applied = applied.UTC()
		}
		t.State = books.State(state)
		if err := readJSONList(after, &t.After); err != nil {
			return t, fmt.Errorf("request %s after: %w", t.ID, err)
		}
		if err := readJSONList(edits, &t.Edits); err != nil {
			return t, fmt.Errorf("request %s edits: %w", t.ID, err)
		}
		if check != nil {
			t.Check = &status.Request{}
			if err := json.Unmarshal(check, t.Check); err != nil {
				return t, fmt.Errorf("request %s check: %w", t.ID, err)
			}
		}
		return t, nil
	})
	if err != nil || len(out) == 0 {
		return nil, err
	}
	findings, err := treeFindingsQ(ctx, q, project)
	if err != nil {
		return nil, err
	}
	for i := range out {
		out[i].Findings = books.FindingsOf(findings, out[i].ID)
	}
	return out, nil
}

// treeRequestTx is one request, read in tx (books.ErrNotFound when the
// project doesn't have it).
func treeRequestTx(ctx context.Context, q pgQuerier, project, id string) (books.TreeRequest, error) {
	if id == "" {
		return books.TreeRequest{}, books.ErrNotFound
	}
	out, err := treeRequestsQ(ctx, q, project, id, "")
	if err != nil {
		return books.TreeRequest{}, err
	}
	if len(out) == 0 {
		return books.TreeRequest{}, books.ErrNotFound
	}
	return out[0], nil
}

// TreeRequests implements books.TreeReader.
func (r pgBookReader) TreeRequests(ctx context.Context, project string) ([]books.TreeRequest, error) {
	var out []books.TreeRequest
	err := r.treeRead(ctx, "tree requests", project, func(tx pgx.Tx) (err error) {
		out, err = treeRequestsQ(ctx, tx, project, "", "")
		return err
	})
	return out, err
}

// TreeRequest implements books.TreeReader.
func (r pgBookReader) TreeRequest(ctx context.Context, project, id string) (books.TreeRequest, error) {
	var out books.TreeRequest
	err := r.treeRead(ctx, "tree request", project, func(tx pgx.Tx) (err error) {
		out, err = treeRequestTx(ctx, tx, project, id)
		return err
	})
	return out, err
}

// TreeSpec implements books.TreeReader.
func (r pgBookReader) TreeSpec(ctx context.Context, project, unit string) (books.TreeRequest, error) {
	var out books.TreeRequest
	err := r.treeRead(ctx, "tree spec", project, func(tx pgx.Tx) error {
		if unit == "" {
			return books.ErrNotFound
		}
		rs, err := treeRequestsQ(ctx, tx, project, "", unit)
		if err != nil {
			return err
		}
		if len(rs) == 0 {
			return books.ErrNotFound
		}
		out = rs[0]
		return nil
	})
	return out, err
}

// TreeFindings implements books.TreeReader.
func (r pgBookReader) TreeFindings(ctx context.Context, project string) ([]books.Finding, error) {
	var out []books.Finding
	err := r.treeRead(ctx, "tree findings", project, func(tx pgx.Tx) (err error) {
		out, err = treeFindingsQ(ctx, tx, project)
		return err
	})
	slices.SortStableFunc(out, func(a, b books.Finding) int {
		return cmp.Or(cmp.Compare(a.Request, b.Request), cmp.Compare(a.Page, b.Page), cmp.Compare(a.Node, b.Node))
	})
	return out, err
}

// CreateBookSet implements books.TreeStore.
func (s *PgBookStore) CreateBookSet(ctx context.Context, project string) error {
	tag, err := s.pool.Exec(ctx, `INSERT INTO book_sets (project_id, commit, imported_at, model) VALUES ($1, '', $2, 'tree') ON CONFLICT (project_id) DO NOTHING`,
		project, s.now().UTC())
	if err != nil {
		return fmt.Errorf("pgstore: books: create book set: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return books.ErrExists
	}
	return nil
}

// jsonList is list as JSON, [] when it is empty: json.Marshal writes a nil
// slice as null, which SQL reading the column as an array can't take.
func jsonList[T any](list []T) ([]byte, error) {
	if list == nil {
		list = []T{}
	}
	return json.Marshal(list)
}

// readJSONList reads a list jsonList wrote into list, an empty one as nil, as
// the TreeReader answers it.
func readJSONList[T any](data []byte, list *[]T) error {
	if err := json.Unmarshal(data, list); err != nil {
		return err
	}
	if len(*list) == 0 {
		*list = nil
	}
	return nil
}

// putBookTx is the book's settings and nav written in tx.
func putBookTx(ctx context.Context, tx pgx.Tx, project string, b books.TreeBook) error {
	nav, err := jsonList(b.Nav)
	if err != nil {
		return err
	}
	_, err = tx.Exec(ctx, `INSERT INTO book_tree_books (project_id, folder, name, title, nav, public)
		VALUES ($1, $2, $3, $4, $5, $6)
		ON CONFLICT (project_id, folder) DO UPDATE SET name = EXCLUDED.name, title = EXCLUDED.title,
			nav = EXCLUDED.nav, public = EXCLUDED.public`,
		project, b.Folder, b.Name, b.Title, nav, b.Public)
	return err
}

// PutBook implements books.TreeStore.
func (s *PgBookStore) PutBook(ctx context.Context, project string, b books.TreeBook) error {
	return s.treeWriteTx(ctx, "put book", project, func(tx pgx.Tx) error {
		pages, err := treePagesQ(ctx, tx, project, "folder = $2", b.Folder)
		if err != nil {
			return err
		}
		if err := books.ValidateTree([]books.TreeBook{b}, pages, nil, nil); err != nil {
			return err
		}
		return putBookTx(ctx, tx, project, b)
	})
}

// NextIDs implements books.TreeStore.
func (s *PgBookStore) NextIDs(ctx context.Context, project string, n int) ([]string, error) {
	var ids []string
	err := s.treeWriteTx(ctx, "next ids", project, func(tx pgx.Tx) error {
		if n < 1 || n > books.MaxNextIDs {
			return fmt.Errorf("%w: %d ids asked for, want 1 to %d", books.ErrInvalid, n, books.MaxNextIDs)
		}
		var first int64
		if err := tx.QueryRow(ctx, `UPDATE book_sets SET next_id = next_id + $2 WHERE project_id = $1 RETURNING next_id - $2`, project, n).Scan(&first); err != nil {
			return err
		}
		ids = make([]string, n)
		for i := range ids {
			ids[i] = "n" + strconv.FormatInt(first+int64(i), 36)
		}
		return nil
	})
	return ids, err
}

// treeUniqueViolation is Postgres refusing a second request on a unit, or a second with an id.
func treeUniqueViolation(err error) bool {
	return uniqueViolation(err, "book_tree_requests_unit", "book_tree_requests_pkey")
}

// CreateTreeRequest implements books.TreeStore.
func (s *PgBookStore) CreateTreeRequest(ctx context.Context, project string, r books.TreeRequest) (books.TreeRequest, error) {
	var out books.TreeRequest
	err := s.treeWriteTx(ctx, "create tree request", project, func(tx pgx.Tx) error {
		if err := books.ValidateTree(nil, nil, nil, []books.TreeRequest{r}); err != nil {
			return err
		}
		r.State, r.Version, r.Standing, r.Applied, r.Check, r.Findings = books.Draft, 1, false, time.Time{}, nil, nil
		if err := insertTreeRequestTx(ctx, tx, project, r); err != nil {
			if treeUniqueViolation(err) {
				return books.ErrExists
			}
			return err
		}
		var err error
		out, err = treeRequestTx(ctx, tx, project, r.ID)
		return err
	})
	return out, err
}

// insertTreeRequestTx writes r's row (not its findings).
func insertTreeRequestTx(ctx context.Context, tx pgx.Tx, project string, r books.TreeRequest) error {
	after, err := jsonList(r.After)
	if err != nil {
		return err
	}
	edits, err := jsonList(r.Edits)
	if err != nil {
		return err
	}
	var check []byte
	if r.Check != nil {
		if check, err = json.Marshal(r.Check); err != nil {
			return err
		}
	}
	var applied *time.Time
	if !r.Applied.IsZero() {
		applied = &r.Applied
	}
	_, err = tx.Exec(ctx, `INSERT INTO book_tree_requests (project_id, id, unit_id, title, changelog, after, standing, base, edits, state, version, author, check_state, applied_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14)`,
		project, r.ID, r.Unit, r.Title, r.Changelog, after, r.Standing, r.Base, edits, string(r.State), r.Version, r.Author, check, applied)
	return err
}

// UpdateTreeRequest implements books.TreeStore.
func (s *PgBookStore) UpdateTreeRequest(ctx context.Context, project, id string, version int, edit func(*books.TreeRequest) error) (books.TreeRequest, error) {
	var out books.TreeRequest
	err := s.treeWriteTx(ctx, "update tree request", project, func(tx pgx.Tx) error {
		r, err := treeRequestTx(ctx, tx, project, id)
		if err != nil {
			return err
		}
		if !r.State.Open() {
			return books.ErrState
		}
		if r.Version != version {
			return books.ErrVersion
		}
		e := r
		if err := edit(&e); err != nil {
			return err
		}
		if e.State != r.State && !books.CanSet(r.State, e.State) {
			return books.ErrState
		}
		after, err := jsonList(e.After)
		if err != nil {
			return err
		}
		edits, err := jsonList(e.Edits)
		if err != nil {
			return err
		}
		// What the store owns (ID, Unit, Version, Author, Standing, Check, Findings) stays as it was.
		if _, err := tx.Exec(ctx, `UPDATE book_tree_requests SET title = $3, changelog = $4, after = $5, base = $6, edits = $7, state = $8, version = version + 1
			WHERE project_id = $1 AND id = $2`,
			project, id, e.Title, e.Changelog, after, e.Base, edits, string(e.State)); err != nil {
			return err
		}
		out, err = treeRequestTx(ctx, tx, project, id)
		return err
	})
	return out, err
}

// SetTreeRequestState implements books.TreeStore.
func (s *PgBookStore) SetTreeRequestState(ctx context.Context, project, id string, state books.State) (books.TreeRequest, error) {
	var out books.TreeRequest
	err := s.treeWriteTx(ctx, "set tree request state", project, func(tx pgx.Tx) error {
		r, err := treeRequestTx(ctx, tx, project, id)
		if err != nil {
			return err
		}
		if !books.CanSet(r.State, state) && !(state == books.Removed && books.CanMove(r.State, state)) {
			return books.ErrState
		}
		if _, err := tx.Exec(ctx, `UPDATE book_tree_requests SET state = $3 WHERE project_id = $1 AND id = $2`, project, id, string(state)); err != nil {
			return err
		}
		out, err = treeRequestTx(ctx, tx, project, id)
		return err
	})
	return out, err
}

// insertTreePageTx writes p's row at revision, replacing any it had.
func insertTreePageTx(ctx context.Context, tx pgx.Tx, project string, p tree.Page, revision int) error {
	front, err := json.Marshal(p.Front)
	if err != nil {
		return err
	}
	doc, err := json.Marshal(p.Doc)
	if err != nil {
		return err
	}
	_, err = tx.Exec(ctx, `INSERT INTO book_tree_pages (project_id, page_id, folder, title, front, doc, revision)
		VALUES ($1, $2, $3, $4, $5, $6, $7)
		ON CONFLICT (project_id, page_id) DO UPDATE SET folder = EXCLUDED.folder, title = EXCLUDED.title,
			front = EXCLUDED.front, doc = EXCLUDED.doc, revision = EXCLUDED.revision`,
		project, p.ID, p.Book, p.Title, front, doc, revision)
	return err
}

// insertTreeRevisionTx writes the page's history row at revision; a nil
// page is its removal.
func insertTreeRevisionTx(ctx context.Context, tx pgx.Tx, project, pageID string, revision int, p *tree.Page) error {
	var j []byte // NULL: removed
	if p != nil {
		var err error
		if j, err = json.Marshal(p); err != nil {
			return err
		}
	}
	_, err := tx.Exec(ctx, `INSERT INTO book_tree_page_revisions (project_id, page_id, revision, page) VALUES ($1, $2, $3, $4)`, project, pageID, revision, j)
	return err
}

// putTreeFilesTx writes files, whose paths are <folder>/<path>.
func putTreeFilesTx(ctx context.Context, tx pgx.Tx, project string, files []books.File) error {
	for _, f := range files {
		folder, path, _ := strings.Cut(f.Path, "/")
		if _, err := tx.Exec(ctx, `INSERT INTO book_tree_files (project_id, folder, path, data) VALUES ($1, $2, $3, $4)
			ON CONFLICT (project_id, folder, path) DO UPDATE SET data = EXCLUDED.data`,
			project, folder, path, nonNilBytes(f.Data)); err != nil {
			return err
		}
	}
	return nil
}

// ApplyTree implements books.TreeStore.
func (s *PgBookStore) ApplyTree(ctx context.Context, project, id string, pages []tree.Page, removed []string, files []books.File) (books.TreeRequest, error) {
	var out books.TreeRequest
	err := s.treeWriteTx(ctx, "apply tree", project, func(tx pgx.Tx) error {
		r, err := treeRequestTx(ctx, tx, project, id)
		if err != nil {
			return err
		}
		if !books.CanMove(r.State, books.Applied) {
			return books.ErrState
		}
		held, err := treeBooksQ(ctx, tx, project)
		if err != nil {
			return err
		}
		if err := books.CheckLanding(held, pages, files); err != nil {
			return err
		}
		var revision int
		if err := tx.QueryRow(ctx, `UPDATE book_sets SET tree_revision = tree_revision + 1 WHERE project_id = $1 RETURNING tree_revision`, project).Scan(&revision); err != nil {
			return err
		}
		written := map[string]bool{}
		for _, p := range pages {
			written[p.ID] = true
		}
		var gone []string
		for _, pid := range removed {
			if !written[pid] {
				gone = append(gone, pid)
			}
		}
		rows, err := tx.Query(ctx, `DELETE FROM book_tree_pages WHERE project_id = $1 AND page_id = ANY($2) RETURNING page_id`, project, gone)
		if err != nil {
			return err
		}
		had, err := pgx.CollectRows(rows, pgx.RowTo[string])
		if err != nil {
			return err
		}
		for _, pid := range had {
			if err := insertTreeRevisionTx(ctx, tx, project, pid, revision, nil); err != nil {
				return err
			}
		}
		for _, p := range pages {
			if err := insertTreePageTx(ctx, tx, project, p, revision); err != nil {
				return err
			}
			if err := insertTreeRevisionTx(ctx, tx, project, p.ID, revision, &p); err != nil {
				return err
			}
		}
		if err := putTreeFilesTx(ctx, tx, project, files); err != nil {
			return err
		}
		if !r.Standing {
			if _, err := tx.Exec(ctx, `UPDATE book_tree_requests SET state = 'applied', applied_at = $3 WHERE project_id = $1 AND id = $2`,
				project, id, s.now().UTC().Truncate(time.Microsecond)); err != nil {
				return err
			}
		}
		out, err = treeRequestTx(ctx, tx, project, id)
		return err
	})
	return out, err
}

// SetTreeCheck implements books.TreeStore.
func (s *PgBookStore) SetTreeCheck(ctx context.Context, project string, findings []books.Finding, states map[string]status.Request) error {
	return s.treeWriteTx(ctx, "set tree check", project, func(tx pgx.Tx) error {
		j, err := json.Marshal(findings)
		if err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `UPDATE book_sets SET tree_findings = $2 WHERE project_id = $1`, project, j); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `UPDATE book_tree_requests SET check_state = NULL WHERE project_id = $1`, project); err != nil {
			return err
		}
		for id, st := range states {
			j, err := json.Marshal(st)
			if err != nil {
				return err
			}
			if _, err := tx.Exec(ctx, `UPDATE book_tree_requests SET check_state = $3 WHERE project_id = $1 AND id = $2`, project, id, j); err != nil {
				return err
			}
		}
		return nil
	})
}

// SwitchToTree implements books.TreeStore.
func (s *PgBookStore) SwitchToTree(ctx context.Context, project string, bs []books.TreeBook, pages []tree.Page, files []books.File, requests []books.TreeRequest, aliases []books.PageAlias) error {
	if err := books.ValidateTree(bs, pages, files, requests); err != nil {
		return err
	}
	return s.writeTx(ctx, "switch to tree", project, func(tx pgx.Tx) error {
		for _, b := range bs {
			if err := putBookTx(ctx, tx, project, b); err != nil {
				return err
			}
		}
		for _, p := range pages {
			if err := insertTreePageTx(ctx, tx, project, p, 1); err != nil {
				return err
			}
			if err := insertTreeRevisionTx(ctx, tx, project, p.ID, 1, &p); err != nil {
				return err
			}
		}
		if err := putTreeFilesTx(ctx, tx, project, files); err != nil {
			return err
		}
		for _, a := range aliases {
			if _, err := tx.Exec(ctx, `INSERT INTO book_page_aliases (project_id, folder, path, label, page_id) VALUES ($1, $2, $3, $4, $5)
				ON CONFLICT DO NOTHING`, project, a.Folder, a.Path, a.Label, a.Page); err != nil {
				return err
			}
		}
		var findings []books.Finding
		for _, r := range requests {
			findings = append(findings, r.Findings...)
			if err := insertTreeRequestTx(ctx, tx, project, r); err != nil {
				return err
			}
		}
		j, err := json.Marshal(findings)
		if err != nil {
			return err
		}
		_, err = tx.Exec(ctx, `UPDATE book_sets SET model = 'tree', tree_revision = 1, tree_findings = $2, next_id = GREATEST(next_id, $3::bigint)
			WHERE project_id = $1`, project, j, books.MaxTreeID(pages, requests)+1)
		return err
	})
}

// PageAlias implements books.TreeStore: book_page_aliases, which only its
// migration and SwitchToTree fill.
func (s *PgBookStore) PageAlias(ctx context.Context, project, folder, path string) (string, error) {
	return s.pageAlias(ctx, `folder = $2 AND path = $3`, project, folder, path)
}

// PageAliasByLabel implements books.TreeStore.
func (s *PgBookStore) PageAliasByLabel(ctx context.Context, project, label string) (string, error) {
	return s.pageAlias(ctx, `label = $2`, project, label)
}

// PageAliases implements books.TreeStore.
func (s *PgBookStore) PageAliases(ctx context.Context, project string) ([]books.PageAlias, error) {
	rows, err := s.pool.Query(ctx, `SELECT folder, path, label, page_id FROM book_page_aliases WHERE project_id = $1
		ORDER BY page_id COLLATE "C", folder COLLATE "C", path COLLATE "C"`, project)
	if err != nil {
		return nil, fmt.Errorf("pgstore: books: page aliases: %w", err)
	}
	out, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (books.PageAlias, error) {
		var a books.PageAlias
		err := r.Scan(&a.Folder, &a.Path, &a.Label, &a.Page)
		return a, err
	})
	if err != nil {
		return nil, fmt.Errorf("pgstore: books: page aliases: %w", err)
	}
	return out, nil
}

// pageAlias is the first page id, by byte, of the project's aliases that
// match where (a condition using $2 and up).
func (s *PgBookStore) pageAlias(ctx context.Context, where, project string, args ...any) (string, error) {
	var id string
	err := s.pool.QueryRow(ctx, `SELECT page_id FROM book_page_aliases WHERE project_id = $1 AND `+where+`
		ORDER BY page_id COLLATE "C" LIMIT 1`, append([]any{project}, args...)...).Scan(&id)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", fmt.Errorf("pgstore: books: page alias: %w", books.ErrNotFound)
	}
	if err != nil {
		return "", fmt.Errorf("pgstore: books: page alias: %w", err)
	}
	return id, nil
}

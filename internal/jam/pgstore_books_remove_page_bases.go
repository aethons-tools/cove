package jam

import (
	"context"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"
)

// MoveRemovePageBases moves the bases of the open requests' remove-page
// edits to PageHash (removePageBases) in each project that
// book_page_old_paths, which 0053_books_pages_without_paths.sql filled, still
// holds paths for, and deletes those paths, in one transaction that holds
// its book_sets row. A project that fails keeps its paths, for the next
// call; the others still move. It answers the projects whose requests
// changed.
func (s *PgBookStore) MoveRemovePageBases(ctx context.Context) ([]string, error) {
	rows, err := s.pool.Query(ctx, `SELECT project_id FROM book_page_old_paths GROUP BY project_id ORDER BY project_id COLLATE "C"`)
	if err != nil {
		return nil, fmt.Errorf("pgstore: books: projects to move remove-page bases in: %w", err)
	}
	projects, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return nil, fmt.Errorf("pgstore: books: projects to move remove-page bases in: %w", err)
	}
	var moved []string
	var errs []error
	for _, project := range projects {
		changed := false
		err := s.treeWriteTx(ctx, "move remove-page bases", project, func(tx pgx.Tx) error {
			var err error
			changed, err = moveRemovePageBasesTx(ctx, tx, project)
			return err
		})
		if err != nil {
			errs = append(errs, &RemovePageBasesError{Project: project, Err: err})
			continue
		}
		if changed {
			moved = append(moved, project)
		}
	}
	return moved, errors.Join(errs...)
}

// RemovePageBasesError is one project's failure in MoveRemovePageBases,
// which joins them.
type RemovePageBasesError struct {
	Project string
	Err     error
}

func (e *RemovePageBasesError) Error() string { return fmt.Sprintf("project %s: %v", e.Project, e.Err) }

func (e *RemovePageBasesError) Unwrap() error { return e.Err }

// moveRemovePageBasesTx reads project's tree and old paths in tx, moves its
// requests' remove-page bases, writes back the requests that changed, and
// deletes its old paths. It reports whether any request changed.
func moveRemovePageBasesTx(ctx context.Context, tx pgx.Tx, project string) (bool, error) {
	rows, err := tx.Query(ctx, `SELECT page_id, path FROM book_page_old_paths WHERE project_id = $1`, project)
	if err != nil {
		return false, err
	}
	paths := map[string]string{}
	var id, path string
	if _, err := pgx.ForEachRow(rows, []any{&id, &path}, func() error {
		paths[id] = path
		return nil
	}); err != nil {
		return false, err
	}
	snap, err := ReadTree(ctx, pgBookReader{tx: tx}, project)
	if err != nil {
		return false, err
	}
	changed := removePageBases(snap, paths)
	for _, r := range changed {
		edits, err := jsonList(r.Edits)
		if err != nil {
			return false, err
		}
		if _, err := tx.Exec(ctx, `UPDATE book_tree_requests SET edits = $3 WHERE project_id = $1 AND id = $2`, project, r.ID, edits); err != nil {
			return false, err
		}
	}
	_, err = tx.Exec(ctx, `DELETE FROM book_page_old_paths WHERE project_id = $1`, project)
	return len(changed) > 0, err
}

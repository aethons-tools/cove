package jam

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"

	"github.com/aethons-tools/cove/internal/books"
	"github.com/aethons-tools/cove/internal/books/tree"
)

var _ books.FileLinksMigrator = (*PgBookStore)(nil)

// MoveFileLinksToRoot implements books.FileLinksMigrator: each project that
// book_sets.page_relative_file_links marks has its pages, revisions and
// requests rewritten by books.FileLinksFromRoot, and the mark cleared, in
// one transaction that holds its book_sets row. A project that fails keeps
// its mark, for the next call; the others still move.
func (s *PgBookStore) MoveFileLinksToRoot(ctx context.Context) ([]string, error) {
	rows, err := s.pool.Query(ctx, `SELECT project_id FROM book_sets WHERE page_relative_file_links ORDER BY project_id COLLATE "C"`)
	if err != nil {
		return nil, fmt.Errorf("pgstore: books: projects to move file links in: %w", err)
	}
	projects, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return nil, fmt.Errorf("pgstore: books: projects to move file links in: %w", err)
	}
	var moved []string
	var errs []error
	for _, project := range projects {
		changed := false
		err := s.treeWriteTx(ctx, "move file links to the root", project, func(tx pgx.Tx) error {
			var pending bool
			if err := tx.QueryRow(ctx, `SELECT page_relative_file_links FROM book_sets WHERE project_id = $1`, project).Scan(&pending); err != nil || !pending {
				return err
			}
			got, err := moveFileLinksTx(ctx, tx, project)
			changed = !got.Empty()
			return err
		})
		if err != nil {
			errs = append(errs, fmt.Errorf("project %s: %w", project, err))
			continue
		}
		if changed {
			moved = append(moved, project)
		}
	}
	return moved, errors.Join(errs...)
}

// moveFileLinksTx reads project's tree in tx, moves its file links, writes
// back what changed, and clears its mark.
func moveFileLinksTx(ctx context.Context, tx pgx.Tx, project string) (books.FileLinksMoved, error) {
	pages, err := treePagesQ(ctx, tx, project, "true")
	if err != nil {
		return books.FileLinksMoved{}, err
	}
	rows, err := tx.Query(ctx, `SELECT page_id, revision, page FROM book_tree_page_revisions
		WHERE project_id = $1 AND page IS NOT NULL ORDER BY revision, page_id COLLATE "C"`, project)
	if err != nil {
		return books.FileLinksMoved{}, err
	}
	revs, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (books.PageRevision, error) {
		var rv books.PageRevision
		var j []byte
		if err := r.Scan(&rv.PageID, &rv.Revision, &j); err != nil {
			return rv, err
		}
		rv.Page = &tree.Page{}
		if err := json.Unmarshal(j, rv.Page); err != nil {
			return rv, fmt.Errorf("page %s at revision %d: %w", rv.PageID, rv.Revision, err)
		}
		return rv, nil
	})
	if err != nil {
		return books.FileLinksMoved{}, err
	}
	reqs, err := treeRequestsQ(ctx, tx, project, "", "")
	if err != nil {
		return books.FileLinksMoved{}, err
	}
	got := books.FileLinksFromRoot(pages, revs, reqs)
	for _, p := range got.Pages {
		doc, err := json.Marshal(p.Doc)
		if err != nil {
			return got, err
		}
		if _, err := tx.Exec(ctx, `UPDATE book_tree_pages SET doc = $3 WHERE project_id = $1 AND page_id = $2`, project, p.ID, doc); err != nil {
			return got, err
		}
	}
	for _, rv := range got.Revisions {
		j, err := json.Marshal(rv.Page)
		if err != nil {
			return got, err
		}
		if _, err := tx.Exec(ctx, `UPDATE book_tree_page_revisions SET page = $4 WHERE project_id = $1 AND page_id = $2 AND revision = $3`,
			project, rv.PageID, rv.Revision, j); err != nil {
			return got, err
		}
	}
	for _, r := range got.Requests {
		edits, err := json.Marshal(r.Edits)
		if err != nil {
			return got, err
		}
		if _, err := tx.Exec(ctx, `UPDATE book_tree_requests SET edits = $3 WHERE project_id = $1 AND id = $2`, project, r.ID, edits); err != nil {
			return got, err
		}
	}
	_, err = tx.Exec(ctx, `UPDATE book_sets SET page_relative_file_links = false WHERE project_id = $1`, project)
	return got, err
}

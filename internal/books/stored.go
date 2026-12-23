package books

import (
	"context"
	"errors"
)

// StoredSet is the project's whole set as s holds it now, read in one
// View, for Check to run on after a change (books-requests.md, "Check in
// Go"): its commit, every book with its files, its open requests, and its
// map. A project s holds nothing for is ErrNotFound.
func StoredSet(ctx context.Context, s Store, project string) (Set, error) {
	var set Set
	err := s.View(ctx, project, func(r Reader) error {
		var err error
		set, err = storedSet(ctx, r, project)
		return err
	})
	return set, err
}

func storedSet(ctx context.Context, r Reader, project string) (Set, error) {
	var set Set
	var err error
	if set.Commit, err = r.Commit(ctx, project); err != nil {
		return Set{}, err
	}
	all, err := r.Books(ctx, project)
	if err != nil {
		return Set{}, err
	}
	for _, b := range all {
		files, err := r.Files(ctx, project, b.Folder)
		if err != nil {
			return Set{}, err
		}
		set.Books = append(set.Books, BookFiles{Book: b, Files: files})
	}
	reqs, err := r.Requests(ctx, project)
	if err != nil {
		return Set{}, err
	}
	for _, rq := range reqs {
		if rq.State.Open() {
			set.Requests = append(set.Requests, rq)
		}
	}
	m, err := r.Map(ctx, project)
	switch {
	case errors.Is(err, ErrNotFound):
	case err != nil:
		return Set{}, err
	default:
		set.Map, set.MapYAML = &m.Map, m.YAML
	}
	return set, nil
}

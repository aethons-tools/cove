package jam

import (
	"context"
	"errors"
	"fmt"
	"sync"
)

// errLockWait is a writer that stopped waiting for its project's books
// lock, as its context ended.
var errLockWait = errors.New("waiting for the project's books lock")

// BooksLocks is one lock per project over its books' writes: the import,
// map_edit, the requests' moves, and a build moving its request to
// building take turns on a project, so each one's store write and the
// Check that follows it see no other's in between. A writer holds its
// project's lock only around those: never across a GitHub call or an
// intercom post. Projects don't wait on each other. The zero value is
// ready; a nil *BooksLocks locks nothing.
type BooksLocks struct {
	mu       sync.Mutex
	projects map[string]chan struct{} // each a one-slot semaphore: full while held
}

// Lock waits for project's lock and holds it until the func it returns is
// called (a second call does nothing), or, when ctx ends first, answers errLockWait with ctx's error,
// holding nothing.
func (l *BooksLocks) Lock(ctx context.Context, project string) (func(), error) {
	if l == nil {
		return func() {}, nil
	}
	l.mu.Lock()
	if l.projects == nil {
		l.projects = map[string]chan struct{}{}
	}
	sem := l.projects[project]
	if sem == nil {
		sem = make(chan struct{}, 1)
		l.projects[project] = sem
	}
	l.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return nil, fmt.Errorf("%w: %w", errLockWait, err)
	}
	select {
	case sem <- struct{}{}:
		var once sync.Once
		return func() { once.Do(func() { <-sem }) }, nil
	case <-ctx.Done():
		return nil, fmt.Errorf("%w: %w", errLockWait, ctx.Err())
	}
}

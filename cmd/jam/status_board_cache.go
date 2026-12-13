package main

import (
	"context"
	"sync"
	"time"

	"golang.org/x/sync/singleflight"

	"github.com/aethons-tools/cove/internal/metafore/site"
	"github.com/aethons-tools/cove/internal/tracker"
)

// boardTimeout bounds one ListBoard call, which runs on after the viewer
// that started it goes away, for the others waiting on it.
const boardTimeout = 30 * time.Second

// boardCache caches each project's board answer, a failure included, for
// site.CacheTTL, as site.Fetcher caches the team site's files, so the
// status page's refetches on `changed` events don't each read the whole
// board from the tracker. The zero value is ready to use.
type boardCache struct {
	Now func() time.Time // nil = time.Now

	mu     sync.Mutex
	cache  map[string]boardEntry // by project
	flight singleflight.Group    // by project and window
}

type boardEntry struct {
	since  time.Time // the window it was listed for
	issues []tracker.BoardIssue
	err    error
	at     time.Time
}

// lister is board for project, read through c.
func (c *boardCache) lister(project string, board tracker.BoardLister) tracker.BoardLister {
	return cachedBoard{c: c, project: project, board: board}
}

func (c *boardCache) now() time.Time {
	if c.Now != nil {
		return c.Now()
	}
	return time.Now()
}

// cachedBoard is a project's BoardLister read through its boardCache.
type cachedBoard struct {
	c       *boardCache
	project string
	board   tracker.BoardLister
}

// ListBoard is the board done since doneSince, rounded down to
// site.CacheTTL so consecutive requests share a window, from the cache
// when an answer no older than site.CacheTTL covers that window. On a
// miss, one ListBoard call runs at a time: concurrent callers wait for it
// and share its answer.
func (b cachedBoard) ListBoard(ctx context.Context, doneSince time.Time) ([]tracker.BoardIssue, error) {
	c := b.c
	since := doneSince.Truncate(site.CacheTTL)
	c.mu.Lock()
	if e, ok := c.cache[b.project]; ok && c.now().Sub(e.at) < site.CacheTTL && !e.since.After(since) {
		c.mu.Unlock()
		return e.issues, e.err
	}
	c.mu.Unlock()

	ch := c.flight.DoChan(b.project+" "+since.UTC().Format(time.RFC3339), func() (any, error) {
		lctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), boardTimeout)
		defer cancel()
		now := c.now()
		issues, err := b.board.ListBoard(lctx, since)
		c.mu.Lock()
		defer c.mu.Unlock()
		if c.cache == nil {
			c.cache = map[string]boardEntry{}
		}
		for p, e := range c.cache { // drop what has expired
			if now.Sub(e.at) >= site.CacheTTL {
				delete(c.cache, p)
			}
		}
		c.cache[b.project] = boardEntry{since: since, issues: issues, err: err, at: now}
		return issues, err
	})
	select {
	case r := <-ch:
		issues, _ := r.Val.([]tracker.BoardIssue)
		return issues, r.Err
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

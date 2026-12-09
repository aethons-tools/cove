package gitlabissues_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/aethons-tools/cove/internal/tracker"
	"github.com/aethons-tools/cove/internal/tracker/trackertest"
)

func bodies(fs []tracker.FeedComment) []string {
	var out []string
	for _, f := range fs {
		out = append(out, f.Body)
	}
	return out
}

// The feed reads every issue updated since, keeps its notes created at or
// after since in creation order across issues, and skips system notes.
func TestCommentFeedMapsAndFilters(t *testing.T) {
	gl := trackertest.NewGitLab(t, "acme/sub/board", "jam-bot")
	gl.PerPage = 1 // every issue and note on its own page
	since := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	at := func(m int) time.Time { return since.Add(time.Duration(m) * time.Minute) }
	gl.AddIssue(trackertest.GLIssue{IID: 1})
	gl.AddIssue(trackertest.GLIssue{IID: 2})
	gl.AddIssue(trackertest.GLIssue{IID: 3, UpdatedAt: at(-60)}) // not updated since: never read
	gl.AddNote(trackertest.GLNote{Issue: 1, Body: "old", Username: "brent", CreatedAt: at(-5)})
	gl.AddNote(trackertest.GLNote{Issue: 1, Body: "first", Username: "brent", UserID: 7, CreatedAt: at(1)})
	gl.AddNote(trackertest.GLNote{Issue: 2, Body: "changed the label", Username: "brent", System: true, CreatedAt: at(2)})
	gl.AddNote(trackertest.GLNote{Issue: 2, Body: "second", Username: "renovate", Bot: true, CreatedAt: at(3)})
	gl.AddNote(trackertest.GLNote{Issue: 1, Body: "for members only", Username: "brent", Internal: true, CreatedAt: at(4)})
	gl.AddNote(trackertest.GLNote{Issue: 1, Body: "third", Username: "brent", UserID: 7, CreatedAt: at(4)})
	got, next, err := gl.Client(t).CommentFeedCursor(context.Background(), since, 100)
	if err != nil {
		t.Fatalf("CommentFeedCursor: %v", err)
	}
	if b := bodies(got); len(b) != 3 || b[0] != "first" || b[1] != "second" || b[2] != "third" {
		t.Fatalf("feed = %q; want first, second, third", b)
	}
	want := tracker.FeedComment{ID: got[0].ID, Body: "first", CreatedAt: at(1), Author: "brent", AuthorID: "7", IssueIdentifier: "acme/sub/board#1"}
	if got[0] != want || got[0].ID == "" {
		t.Fatalf("first = %+v; want %+v", got[0], want)
	}
	if !got[1].AuthorBot || got[0].AuthorBot || got[1].IssueIdentifier != "acme/sub/board#2" {
		t.Fatalf("second = %+v; want a bot's on #2", got[1])
	}
	if !next.Equal(at(4)) {
		t.Fatalf("next = %v; want %v", next, at(4))
	}
	if gl.UserLookups != 2 {
		t.Fatalf("user lookups = %d; want 2 (one per author: brent's kept)", gl.UserLookups)
	}
}

// A note's author carries no bot flag: it is looked up once per author and
// kept, and an access token's bot user is known by its username alone.
func TestCommentFeedBotAuthors(t *testing.T) {
	gl := trackertest.NewGitLab(t, "acme/board", "jam-bot")
	since := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	gl.AddIssue(trackertest.GLIssue{IID: 1})
	gl.AddNote(trackertest.GLNote{Issue: 1, Body: "token bot", Username: "project_42_bot_3f2a", CreatedAt: since.Add(time.Minute)})
	gl.AddNote(trackertest.GLNote{Issue: 1, Body: "renovate", Username: "renovate", Bot: true, CreatedAt: since.Add(2 * time.Minute)})
	gl.AddNote(trackertest.GLNote{Issue: 1, Body: "person", Username: "brent", CreatedAt: since.Add(3 * time.Minute)})
	c := gl.Client(t)
	for range 2 {
		got, err := c.CommentFeed(context.Background(), since, 100)
		if err != nil || len(got) != 3 || !got[0].AuthorBot || !got[1].AuthorBot || got[2].AuthorBot {
			t.Fatalf("feed = %+v, %v; want two bots, then a person", got, err)
		}
	}
	if gl.UserLookups != 2 {
		t.Fatalf("user lookups = %d; want 2 (renovate and brent, once each; none for the token bot)", gl.UserLookups)
	}
}

// A limit cuts the feed in creation order and the cursor stops at the last
// note returned; a system note before the cut moves it too. The cursor
// never moves before since.
func TestCommentFeedCursorLimit(t *testing.T) {
	gl := trackertest.NewGitLab(t, "acme/board", "jam-bot")
	since := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	at := func(m int) time.Time { return since.Add(time.Duration(m) * time.Minute) }
	gl.AddIssue(trackertest.GLIssue{IID: 1})
	gl.AddIssue(trackertest.GLIssue{IID: 2})
	gl.AddNote(trackertest.GLNote{Issue: 2, Body: "one", Username: "a", CreatedAt: at(1)})
	gl.AddNote(trackertest.GLNote{Issue: 1, Body: "two", Username: "a", CreatedAt: at(2)})
	gl.AddNote(trackertest.GLNote{Issue: 1, Body: "label", Username: "a", System: true, CreatedAt: at(3)})
	gl.AddNote(trackertest.GLNote{Issue: 2, Body: "three", Username: "a", CreatedAt: at(4)})
	c := gl.Client(t)
	ctx := context.Background()
	got, next, err := c.CommentFeedCursor(ctx, since, 2)
	if b := bodies(got); err != nil || len(b) != 2 || b[0] != "one" || b[1] != "two" || !next.Equal(at(2)) {
		t.Fatalf("limit 2 = %q, next %v, %v; want one, two, next %v", b, next, err, at(2))
	}
	got, next, err = c.CommentFeedCursor(ctx, next, 2)
	if b := bodies(got); err != nil || len(b) != 2 || b[0] != "two" || b[1] != "three" || !next.Equal(at(4)) {
		t.Fatalf("from two = %q, next %v, %v; want two (again, at since), three, next %v", b, next, err, at(4))
	}
	late := at(60)
	if got, next, err := c.CommentFeedCursor(ctx, late, 100); err != nil || len(got) != 0 || !next.Equal(late) {
		t.Fatalf("nothing since = %+v, %v, %v; want none, cursor held", got, next, err)
	}
	if got, err := c.CommentFeed(ctx, since, 1); err != nil || len(got) != 1 || got[0].Body != "one" {
		t.Fatalf("CommentFeed limit 1 = %+v, %v", got, err)
	}
}

// A rate limit is a RateLimitError, and the cursor holds at since.
func TestCommentFeedRateLimited(t *testing.T) {
	gl := trackertest.NewGitLab(t, "acme/board", "jam-bot")
	gl.Limited = time.Now().Add(time.Hour)
	since := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	_, next, err := gl.Client(t).CommentFeedCursor(context.Background(), since, 100)
	var rl *tracker.RateLimitError
	if !errors.As(err, &rl) || rl.Service != tracker.KindGitLab || !next.Equal(since) {
		t.Fatalf("err = %v, next %v; want a gitlab RateLimitError, cursor at since", err, next)
	}
}

package gitlabissues

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/aethons-tools/cove/internal/dispatch/scheduler"
	"github.com/aethons-tools/cove/internal/logging"
	"github.com/aethons-tools/cove/internal/metafore/status"
	"github.com/aethons-tools/cove/internal/ticketkey"
	"github.com/aethons-tools/cove/internal/tracker"
)

// Adapter is the client as its connection's tracker adapter
// (tracker-adapters.md): it reads the project's issues as tracker.Issues
// and pushes Jam's moves and comments, every call through the connection's
// rate-limit gate. It is a type of its own because the adapter's Comments
// takes a ticket key where tracker.Tracker's takes an iid.
//
// GitLab has no archive and no trash: Issues ignores archived and never
// sets Trashed, and a deleted issue (404) is one it doesn't return. A moved
// issue is closed and points at its copy in another project (moved_to_id),
// which the token may not be able to name; Changes, Snapshot and Issues
// leave it out, as an issue that left the project.
type Adapter struct {
	c    *Client
	gate *tracker.Gate
}

// Adapter returns c as a tracker adapter whose calls go through gate, the
// gate every caller on the connection shares; nil is a gate of its own.
func (c *Client) Adapter(gate *tracker.Gate) *Adapter {
	if gate == nil {
		gate = tracker.NewGate()
	}
	return &Adapter{c: c, gate: gate}
}

// adapterIssue is the projection of an issue the adapter reads.
type adapterIssue struct {
	boardIssue
	ID        int64     `json:"id"` // the issue's global id, unique across projects, which tracker.Issue.ID carries
	CreatedAt time.Time `json:"created_at"`
	MovedToID int64     `json:"moved_to_id"`
}

// issue is n, in project, as a tracker.Issue: its id the global id, its
// status mapped as the board maps it, its blockers its description's markers.
func (c *Client) issue(project string, n adapterIssue) tracker.Issue {
	role, state := c.boardState(n.glIssue)
	is := tracker.Issue{
		Key: ticketkey.GitLab(project, n.IID), Team: project,
		Title: n.Title, Body: n.Description, URL: n.WebURL, State: state, Status: role,
		Labels: slices.Clone(n.Labels), Blockers: blockerKeys(project, n.Description, n.IID),
		Created: n.CreatedAt, Updated: n.UpdatedAt,
	}
	if n.ID != 0 {
		is.ID = strconv.FormatInt(n.ID, 10)
	}
	if role == status.RoleDone {
		is.DoneAt = n.ClosedAt
	}
	return is
}

// blockerKeys is the keys of the blockers body's markers name (blockerRef),
// in order and each once: a bare #N is project's, a path#N that path's.
// Unlike parseBlockers it keeps another project's blocker, which the
// adapter reads as a reference unit.
func blockerKeys(project, body string, self int) []string {
	var keys []string
	for _, m := range blockerRef.FindAllStringSubmatch(body, -1) {
		n, err := strconv.Atoi(m[2])
		if err != nil || n < 1 {
			continue
		}
		p := project
		if m[1] != "" && !strings.EqualFold(m[1], project) {
			if ticketkey.ValidProject(m[1]) != nil {
				continue
			}
			p = m[1]
		} else if n == self {
			continue
		}
		if k := ticketkey.GitLab(p, n); !slices.Contains(keys, k) {
			keys = append(keys, k)
		}
	}
	return keys
}

// list reads the project's issues matching q, 100 a page and at most
// maxPages pages, and returns them as tracker.Issues, all but the moved
// ones; later is that it read an updated_at after after, firstPage the last
// updated_at on the first page, and more that the page cap left pages unread.
func (a *Adapter) list(ctx context.Context, q url.Values, after time.Time) (out []tracker.Issue, later bool, firstPage time.Time, more bool, err error) {
	q.Set("per_page", "100")
	pages := 0
	more, err = a.c.getPages(ctx, a.c.projectURL("/issues?"+q.Encode()), func(raw []byte) error {
		var page []adapterIssue
		if err := json.Unmarshal(raw, &page); err != nil {
			return err
		}
		pages++
		for _, n := range page {
			if n.UpdatedAt.After(after) {
				later = true
			}
			if n.MovedToID == 0 {
				out = append(out, a.c.issue(a.c.project, n))
			}
		}
		if pages == 1 && len(page) > 0 {
			firstPage = page[len(page)-1].UpdatedAt
		}
		return nil
	})
	return out, later, firstPage, more, err
}

// Changes reads the project's issues updated at or after since
// (updated_after, oldest update first), 100 a page; a quiet poll is one
// call. The cursor it returns is the first page's last updated_at, or since
// when it read none. When the page cap leaves pages unread, the next call
// goes on from there.
//
// GitLab pages by offset, so an issue on the first page updated during the
// read moves to the end and shifts the later pages by one, skipping an
// issue. So the cursor goes no further than the first page's last
// updated_at, and the next call reads the later pages again. When that
// would leave the cursor at since (the whole first page shares since's
// updated_at) while it read a later one, it moves to since + 1ms instead
// (GitLab's updated_at is in milliseconds), so the cursor can't stick and
// the next call reads every issue updated after since again.
//
// If every issue the page cap reads shares since's updated_at, that
// cursor wouldn't move, and each poll would read the same pages again; so
// it reads on past the cap (readPast) until an issue updated later turns
// up or the pages run out, returning every issue it read, and moves the
// cursor to since + 1ms. The offset shift above applies to that read too,
// over more pages: an issue updated during it can skip one at since,
// which the cursor then moves past.
func (a *Adapter) Changes(ctx context.Context, since tracker.Cursor) (out []tracker.Issue, next tracker.Cursor, err error) {
	next = since
	err = a.gate.Do(ctx, tracker.PriorityImport, func(ctx context.Context) error {
		q := url.Values{"order_by": {"updated_at"}, "sort": {"asc"}}
		if !since.Updated.IsZero() {
			q.Set("updated_after", since.Updated.UTC().Format(time.RFC3339Nano))
		}
		issues, later, firstPage, more, err := a.list(ctx, q, since.Updated)
		if err != nil {
			return err
		}
		out = issues
		if more && !later {
			logging.From(ctx).Warn("gitlab changes: every issue the page cap reads shares the cursor's update; reading on past the cap",
				slog.String("project", a.c.project), slog.String("updated", since.Updated.UTC().Format(time.RFC3339Nano)))
			past, err := a.readPast(ctx, q, since.Updated)
			if err != nil {
				return err
			}
			out = append(out, past...)
			later = true
		}
		switch {
		case firstPage.After(since.Updated):
			next.Updated = firstPage
		case later:
			next.Updated = since.Updated.Add(time.Millisecond)
		}
		return nil
	})
	if err != nil {
		return nil, since, err
	}
	return out, next, nil
}

// readPast reads the pages of the listing q (as list left it, per_page
// set) after the first maxPages, maxPages at a time, until a page holds an
// updated_at after after or the pages run out, and returns their issues,
// all but the moved ones.
func (a *Adapter) readPast(ctx context.Context, q url.Values, after time.Time) ([]tracker.Issue, error) {
	var out []tracker.Issue
	base := a.c.projectURL("/issues?" + q.Encode())
	for start := maxPages + 1; ; start += maxPages {
		u, err := withPage(base, start)
		if err != nil {
			return nil, err
		}
		later := false
		more, err := a.c.getPages(ctx, u, func(raw []byte) error {
			var page []adapterIssue
			if err := json.Unmarshal(raw, &page); err != nil {
				return err
			}
			for _, n := range page {
				if n.UpdatedAt.After(after) {
					later = true
				}
				if n.MovedToID == 0 {
					out = append(out, a.c.issue(a.c.project, n))
				}
			}
			if later {
				return errStop
			}
			return nil
		})
		if err != nil {
			return nil, err
		}
		if later || !more {
			return out, nil
		}
	}
}

// Snapshot reads the project's open issues and those closed at or after
// doneSince. Each listing reads at most maxPages pages; one cut short is
// logged, and the resync reads the units it left out with Issues.
func (a *Adapter) Snapshot(ctx context.Context, doneSince time.Time) ([]tracker.Issue, error) {
	var out []tracker.Issue
	err := a.gate.Do(ctx, tracker.PriorityImport, func(ctx context.Context) error {
		out = nil
		for _, q := range []url.Values{
			{"state": {"opened"}},
			{"state": {"closed"}, "updated_after": {doneSince.UTC().Format(time.RFC3339Nano)}},
		} {
			issues, _, _, more, err := a.list(ctx, q, time.Time{})
			if err != nil {
				return err
			}
			if more {
				logging.From(ctx).Warn("gitlab snapshot: more issues than the page cap reads; the resync reads the rest one by one",
					slog.String("project", a.c.project), slog.String("state", q.Get("state")), slog.Int("pages", maxPages))
			}
			for _, is := range issues {
				if is.Status != status.RoleDone || !is.DoneAt.Before(doneSince) {
					out = append(out, is)
				}
			}
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

// Issues reads each issue named by keys, in this project or another the
// token can read, one call each. One GitLab doesn't have (404), the token
// can't read (403), or that was moved, is left out. GitLab archives no issues, so archived changes nothing.
func (a *Adapter) Issues(ctx context.Context, keys []string, archived bool) ([]tracker.Issue, error) {
	var out []tracker.Issue
	err := a.gate.Do(ctx, tracker.PriorityImport, func(ctx context.Context) error {
		out = nil
		var seen []string
		for _, key := range keys {
			project, iid, err := ticketkey.ParseGitLab(key)
			if err != nil {
				return fmt.Errorf("gitlabissues: issue %q: %w", key, err)
			}
			if strings.EqualFold(project, a.c.project) {
				project = a.c.project
			}
			k := ticketkey.GitLab(project, iid)
			if slices.Contains(seen, k) {
				continue
			}
			seen = append(seen, k)
			u := a.c.api + "/projects/" + url.PathEscape(project) + "/issues/" + strconv.Itoa(iid)
			code, raw, err := a.c.do(ctx, http.MethodGet, u, nil)
			if err != nil {
				return err
			}
			if code == http.StatusNotFound || code == http.StatusForbidden {
				continue
			}
			if code != http.StatusOK {
				return fmt.Errorf("gitlabissues: GET %s: http %d: %s", u, code, a.c.bodyText(raw))
			}
			var n adapterIssue
			if err := json.Unmarshal(raw, &n); err != nil {
				return err
			}
			if n.MovedToID == 0 {
				out = append(out, a.c.issue(project, n))
			}
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

// iid is key's iid, when key is an issue of this project; else an error
// (ticketkey.ErrOtherRepo for another project's).
func (a *Adapter) iid(key string) (string, error) {
	project, iid, err := ticketkey.ParseGitLab(key)
	if err != nil {
		return "", fmt.Errorf("gitlabissues: issue %q: %w", key, err)
	}
	if !strings.EqualFold(project, a.c.project) {
		return "", fmt.Errorf("gitlabissues: ticket %s: %w (%s)", key, ticketkey.ErrOtherRepo, a.c.project)
	}
	return strconv.Itoa(iid), nil
}

// Comments lists the notes on the issue key names, as Client.Comments does.
// The key must be this project's.
func (a *Adapter) Comments(ctx context.Context, key string) ([]scheduler.Comment, error) {
	iid, err := a.iid(key)
	if err != nil {
		return nil, err
	}
	var out []scheduler.Comment
	err = a.gate.Do(ctx, tracker.PriorityImport, func(ctx context.Context) error {
		cs, err := a.c.Comments(ctx, iid)
		out = cs
		return err
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

// IssueComments implements tracker.IssueCommentReader: the notes on the
// issue key names (in the adapter's project), oldest first, as CommentFeed
// gives them (no system or internal note), through the gate as an import
// call.
func (a *Adapter) IssueComments(ctx context.Context, key string) ([]tracker.FeedComment, error) {
	s, err := a.iid(key)
	if err != nil {
		return nil, err
	}
	iid, err := strconv.Atoi(s)
	if err != nil {
		return nil, fmt.Errorf("gitlabissues: issue %q: %w", key, err)
	}
	var out []tracker.FeedComment
	err = a.gate.Do(ctx, tracker.PriorityImport, func(ctx context.Context) error {
		notes, err := a.c.notesSince(ctx, iid, time.Time{})
		if err != nil {
			return err
		}
		out = nil
		for _, f := range notes {
			if f.n.System || f.n.Internal {
				continue
			}
			bot, err := a.c.isBot(ctx, f.n.Author.ID, f.n.Author.Username)
			if err != nil {
				return err
			}
			out = append(out, tracker.FeedComment{
				ID: strconv.FormatInt(f.n.ID, 10), Body: f.n.Body, CreatedAt: f.at,
				Author: f.n.Author.Username, AuthorID: strconv.FormatInt(f.n.Author.ID, 10), AuthorBot: bot,
				IssueIdentifier: a.c.key(iid),
			})
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	slices.SortStableFunc(out, func(x, y tracker.FeedComment) int { return x.CreatedAt.Compare(y.CreatedAt) })
	return out, nil
}

// pushRoles maps each status a push moves an issue to onto its role.
var pushRoles = map[status.BoardRole]scheduler.Role{
	status.RoleReady:      scheduler.RoleReady,
	status.RoleInProgress: scheduler.RoleInProgress,
	status.RoleInReview:   scheduler.RoleInReview,
	status.RoleNeedsInput: scheduler.RoleNeedsInput,
	status.RoleBlocked:    scheduler.RoleBlocked,
	status.RoleDone:       scheduler.RoleDone,
}

// Push makes op's one change to the issue its key names, which must be this
// project's: a move, in one edit (Transition: done closes the issue, any
// other status swaps the status labels), or a note (PostComment).
func (a *Adapter) Push(ctx context.Context, op tracker.Op) error {
	if op.IsMove() == (op.Comment != "") {
		return errors.New("gitlabissues: a push is a move or a comment, exactly one")
	}
	iid, err := a.iid(op.Key)
	if err != nil {
		return err
	}
	if !op.IsMove() {
		return a.gate.Do(ctx, tracker.PriorityPush, func(ctx context.Context) error {
			return a.c.PostComment(ctx, iid, op.Comment)
		})
	}
	role, ok := pushRoles[op.Status]
	if !ok {
		return fmt.Errorf("gitlabissues: no move to status %q", op.Status)
	}
	return a.gate.Do(ctx, tracker.PriorityPush, func(ctx context.Context) error {
		return a.c.Transition(ctx, iid, role)
	})
}

// The client's tracker adapter.
var _ tracker.Adapter = (*Adapter)(nil)

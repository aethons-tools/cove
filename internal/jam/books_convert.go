package jam

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"maps"
	"strings"
	"time"

	"github.com/aethons-tools/cove/internal/books"
	"github.com/aethons-tools/cove/internal/ident"
	"github.com/aethons-tools/cove/internal/signal"
)

// ConvertBooks moves each project's books in the store from protophor's
// format to self-contained marks, once (books-requests.md, "From
// protophor's format"): a project whose set is in protophor's format
// (books.NeedsConversion) is converted (books.ConvertSet) and stored with
// its Check in one step (books.Store.Convert), and each open request that
// didn't convert as written, a stale slot that converted with the text its
// anchor encloses, or a slot's text that was lost, hears why in its
// conversation. A project whose conversion fails is logged and left as it
// was, to convert at the next start.
func (s *BookRequests) ConvertBooks(ctx context.Context) {
	for _, name := range s.Store.ListProjects() {
		p, ok := s.Store.GetProject(name)
		if !ok {
			continue
		}
		if err := s.convertProject(ctx, p); err != nil {
			s.log().Error("books: moving the requests to marks failed: it runs again at the next start", "project", p.Name, "error", err.Error())
		}
	}
}

// convertProject is ConvertBooks for project p.
func (s *BookRequests) convertProject(ctx context.Context, p Project) error {
	unlock, err := s.lock(ctx, p.ID)
	if err != nil {
		return err
	}
	set, err := books.StoredSet(ctx, s.Books, string(p.ID))
	if errors.Is(err, books.ErrNotFound) || err == nil && !books.NeedsConversion(set) {
		unlock()
		return nil
	}
	if err != nil {
		unlock()
		return err
	}
	converted, problems := books.ConvertSet(set)
	findings, states := books.Check(converted)
	var pages []books.File
	for i, b := range converted.Books {
		for j, f := range b.Files {
			if books.IsPage(f.Path) && !bytes.Equal(f.Data, set.Books[i].Files[j].Data) {
				pages = append(pages, books.File{Path: b.Folder + "/" + f.Path, Data: f.Data})
			}
		}
	}
	var reqs []books.Request
	for i, r := range converted.Requests {
		if was := set.Requests[i]; !bytes.Equal(r.Config, was.Config) || !sameFiles(r.Files, was.Files) {
			reqs = append(reqs, r)
		}
	}
	err = s.Books.Convert(ctx, string(p.ID), pages, reqs, findings, states)
	unlock()
	if err != nil {
		return err
	}
	s.log().Info("books: moved the requests to marks", "project", p.Name, "pages", len(pages), "requests", len(reqs), "problems", len(problems))
	if s.Bus != nil {
		now := time.Now()
		s.Bus.Publish(signal.Signal{V: signal.Version, ID: fmt.Sprintf("books:%s:%d", p.ID, now.UnixNano()), At: now, Source: signal.SourceBooks,
			Books: &signal.Books{Project: string(p.ID)}})
	}
	notes := map[string][]string{}
	for _, pr := range problems {
		notes[pr.Req] = append(notes[pr.Req], pr.Message)
	}
	for _, r := range set.Requests {
		if len(notes[r.ID]) == 0 {
			continue
		}
		// Jam speaks as the repository's connection, as it does for a
		// merge, or else as the tracker's that the parent unit is from.
		var from ident.ID
		if len(p.Repos) > 0 {
			from = p.Repos[0].Connection
		} else if u, ok := s.unit(p, r.ID); ok && u.Ref != nil {
			from = ident.ID(u.Ref.Connection)
		}
		body := "Jam moved request " + r.ID + " to self-contained marks: each mark in a page now holds the text it removes and the text it adds, " +
			"and the request has no slots. Some of it didn't convert as written; check each of these, and edit the request where it's wrong:\n\n- " +
			strings.Join(notes[r.ID], "\n- ")
		s.postAs(p, r.ID, "books:"+r.ID+":convert-to-marks", from, body)
	}
	return nil
}

// sameFiles reports whether two lists of files hold the same paths and
// data.
func sameFiles(a, b []books.File) bool {
	data := func(fs []books.File) map[string]string {
		m := map[string]string{}
		for _, f := range fs {
			m[f.Path] = string(f.Data)
		}
		return m
	}
	return maps.Equal(data(a), data(b)) && len(a) == len(b)
}

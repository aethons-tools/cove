package jam

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/aethons-tools/cove/internal/books"
	"github.com/aethons-tools/cove/internal/books/anchors"
	"github.com/aethons-tools/cove/internal/ident"
	"github.com/aethons-tools/cove/internal/signal"
)

// ConvertBooks moves each project's books in the store from protophor's
// format to self-contained marks, once (books-requests.md, "From
// protophor's format"): a project whose set is in protophor's format
// (books.NeedsConversion) is converted (books.ConvertSet), each open request
// that didn't convert as written, a stale slot that converted with the text
// its anchor encloses, or a slot's text that was lost, hears why in its
// conversation (TellConverted), and the set is stored with its Check in one
// step (books.Store.Convert). It returns the projects that failed, which
// stay as they were: Jam reads its books as marks only, so the caller stops
// rather than serve them.
func (s *BookRequests) ConvertBooks(ctx context.Context) error {
	var errs []error
	for _, name := range s.Store.ListProjects() {
		p, ok := s.Store.GetProject(name)
		if !ok {
			continue
		}
		if err := s.convertProject(ctx, p); err != nil {
			errs = append(errs, fmt.Errorf("project %s: %w", p.Name, err))
		}
	}
	return errors.Join(errs...)
}

// convertProject is ConvertBooks for project p.
func (s *BookRequests) convertProject(ctx context.Context, p Project) error {
	unlock, err := s.lock(ctx, p.ID)
	if err != nil {
		return err
	}
	defer unlock()
	set, err := books.StoredSet(ctx, s.Books, string(p.ID))
	if errors.Is(err, books.ErrNotFound) || err == nil && !books.NeedsConversion(set) {
		return nil
	}
	if err != nil {
		return err
	}
	converted, problems := books.ConvertSet(set)
	if books.NeedsConversion(converted) {
		return errors.New("protophor's format is left after the conversion")
	}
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
	// The notes go first: once stored, the set needs no conversion, and
	// nothing would say them again. A second post of one is refused.
	s.TellConverted(p, set, problems)
	if err := s.Books.Convert(ctx, string(p.ID), pages, reqs, findings, states); err != nil {
		return err
	}
	s.log().Info("books: moved the requests to marks", "project", p.Name, "pages", len(pages), "requests", len(reqs), "problems", len(problems))
	if s.Bus != nil {
		now := time.Now()
		s.Bus.Publish(signal.Signal{V: signal.Version, ID: fmt.Sprintf("books:%s:%d", p.ID, now.UnixNano()), At: now, Source: signal.SourceBooks,
			Books: &signal.Books{Project: string(p.ID)}})
	}
	return nil
}

// ConversionNotes is what didn't convert as written in a conversion's
// problems, by the request each is about ("" for none).
func ConversionNotes(problems []anchors.Problem) map[string][]string {
	notes := map[string][]string{}
	for _, pr := range problems {
		notes[pr.Req] = append(notes[pr.Req], pr.Message)
	}
	return notes
}

// TellConverted posts to each request of set that didn't convert as written
// (problems) what to check, in its conversation, once. A note that no
// conversation takes (no request, no parent unit, or a failed post) is
// logged as a warning, so it isn't lost.
func (s *BookRequests) TellConverted(p Project, set books.Set, problems []anchors.Problem) {
	notes := ConversionNotes(problems)
	open := map[string]bool{}
	for _, r := range set.Requests {
		open[r.ID] = true
	}
	for _, id := range slices.Sorted(maps.Keys(notes)) {
		body := "Jam moved request " + id + " to self-contained marks: each mark in a page now holds the text it removes and the text it adds, " +
			"and the request has no slots. Some of it didn't convert as written; check each of these, and edit the request where it's wrong:\n\n- " +
			strings.Join(notes[id], "\n- ")
		// Jam speaks as the repository's connection, as it does for a
		// merge, or else as the tracker's that the parent unit is from.
		var from ident.ID
		if len(p.Repos) > 0 {
			from = p.Repos[0].Connection
		} else if u, ok := s.unit(p, id); ok && u.Ref != nil {
			from = ident.ID(u.Ref.Connection)
		}
		// The same notes are said once, at the store's conversion and at an
		// import that converts the same text again.
		if open[id] && s.postAs(p, id, "books:"+id+":convert-to-marks:"+books.Hash([]byte(body))[:16], from, body) {
			continue
		}
		s.log().Warn("books: a conversion note no conversation took", "project", p.Name, "request", id, "notes", strings.Join(notes[id], "; "))
	}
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

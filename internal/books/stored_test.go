package books_test

import (
	"context"
	"errors"
	"testing"

	"github.com/aethons-tools/cove/internal/books"
	"github.com/aethons-tools/cove/internal/books/bookstest"
)

// StoredSet is the set as the store holds it, without the requests that
// are closed.
func TestStoredSet(t *testing.T) {
	ctx := context.Background()
	s := books.NewMem(bookstest.AsIs)
	if _, err := books.StoredSet(ctx, s, "prj"); !errors.Is(err, books.ErrNotFound) {
		t.Fatalf("no import: err = %v; want ErrNotFound", err)
	}
	set := books.Set{
		Commit: "c1",
		Books: []books.BookFiles{{Book: books.Book{Name: "help", Folder: "help", Config: []byte("name: help\n")},
			Files: []books.File{{Path: "a.md", Data: []byte("# A\n")}}}},
		Requests: []books.Request{{ID: "COV-1", Config: []byte("title: One\n")}, {ID: "COV-2", Config: []byte("title: Two\n")}},
	}
	if _, err := s.Replace(ctx, "prj", set); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Remove(ctx, "prj", "COV-2", nil, nil); err != nil {
		t.Fatal(err)
	}
	got, err := books.StoredSet(ctx, s, "prj")
	if err != nil {
		t.Fatal(err)
	}
	if got.Commit != "c1" || len(got.Books) != 1 || len(got.Books[0].Files) != 1 || string(got.Books[0].Files[0].Data) != "# A\n" {
		t.Errorf("books = %+v", got)
	}
	if len(got.Requests) != 1 || got.Requests[0].ID != "COV-1" {
		t.Errorf("requests = %+v; want only the open COV-1", got.Requests)
	}
	if got.Map != nil {
		t.Errorf("map = %+v; want none", got.Map)
	}
	yml := "title: T\ndistricts: []\n"
	if _, err := s.SetMap(ctx, "prj", []byte(yml), 0); err != nil {
		t.Fatal(err)
	}
	got, err = books.StoredSet(ctx, s, "prj")
	if err != nil || got.Map == nil || got.Map.Title != "T" || string(got.MapYAML) != yml {
		t.Errorf("map = %+v %q (%v)", got.Map, got.MapYAML, err)
	}
}

// StoredSetAll keeps the closed requests StoredSet drops.
func TestStoredSetAll(t *testing.T) {
	ctx := context.Background()
	s := books.NewMem(bookstest.AsIs)
	set := books.Set{
		Commit: "c1",
		Books: []books.BookFiles{{Book: books.Book{Name: "help", Folder: "help", Config: []byte("name: help\n")},
			Files: []books.File{{Path: "a.md", Data: []byte("# A\n")}}}},
		Requests: []books.Request{{ID: "COV-1", Config: []byte("title: One\n")}, {ID: "COV-2", Config: []byte("title: Two\n")}},
	}
	if _, err := s.Replace(ctx, "prj", set); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Remove(ctx, "prj", "COV-2", nil, nil); err != nil {
		t.Fatal(err)
	}
	got, err := books.StoredSetAll(ctx, s, "prj")
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Requests) != 2 {
		t.Errorf("requests = %+v; want both", got.Requests)
	}
	if _, err := books.StoredSetAll(ctx, s, "none"); !errors.Is(err, books.ErrNotFound) {
		t.Errorf("no import: err = %v; want ErrNotFound", err)
	}
}

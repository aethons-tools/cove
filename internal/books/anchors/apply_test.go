package anchors

import (
	"encoding/json"
	"errors"
	"reflect"
	"slices"
	"sort"
	"strings"
	"testing"
	"testing/fstest"
)

// applyCase is one of testdata/apply/golden.json's cases: what protophor's
// Apply or Remove did to a tree (testdata/apply.mjs).
type applyCase struct {
	Name    string            `json:"name"`
	Files   map[string]string `json:"files"`
	Command string            `json:"command"`
	ID      string            `json:"id"`
	Written map[string]string `json:"written"`
	Deleted []string          `json:"deleted"`
	Refused []string          `json:"refused"`
}

// loadTree loads Books from files, by their path in a repository.
func loadTree(t *testing.T, files map[string]string) Books {
	t.Helper()
	fsys := fstest.MapFS{}
	for p, text := range files {
		fsys[p] = &fstest.MapFile{Data: []byte(text)}
	}
	b, _, err := Load(fsys)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func TestApplyAndRemoveMatchProtophor(t *testing.T) {
	var cases []applyCase
	if err := json.Unmarshal([]byte(readFile(t, "testdata/apply/golden.json")), &cases); err != nil {
		t.Fatal(err)
	}
	for _, c := range cases {
		t.Run(c.Command+" "+c.Name, func(t *testing.T) {
			b := loadTree(t, c.Files)
			command := Apply
			if c.Command == "remove" {
				command = Remove
			}
			res, err := command(b, c.ID)
			var refused *Refusal
			if c.Refused != nil {
				if !errors.As(err, &refused) || !slices.Equal(refused.Reasons, c.Refused) {
					t.Fatalf("got %v, want refused %q", err, c.Refused)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			// What protophor wrote and deleted, as a Result says it.
			want := Result{Written: map[string]string{}, Requests: map[string]*Request{}}
			for p, text := range c.Written {
				if page, ok := strings.CutPrefix(p, BooksDir+"/"); ok {
					want.Written[page] = text
					continue
				}
				id := strings.Split(strings.TrimPrefix(p, RequestsDir+"/"), "/")[0]
				r, problems := ParseRequest(id, text)
				if len(problems) > 0 {
					t.Fatalf("%s: %v", p, problems)
				}
				r.Files = b.Requests[id].Files
				want.Requests[id] = r
			}
			for _, p := range c.Deleted {
				if page, ok := strings.CutPrefix(p, BooksDir+"/"); ok {
					want.Deleted = append(want.Deleted, page)
					continue
				}
				rest := strings.TrimPrefix(p, RequestsDir+"/")
				id, file, ok := strings.Cut(rest, "/")
				if !ok {
					want.Dropped = id
					continue
				}
				r := want.Requests[id]
				files := map[string]string{}
				for f, content := range r.Files {
					if f != file {
						files[f] = content
					}
				}
				r.Files = files
			}
			sort.Strings(want.Deleted)
			sort.Strings(res.Deleted)
			if !reflect.DeepEqual(res.Written, want.Written) {
				for p := range want.Written {
					if res.Written[p] != want.Written[p] {
						t.Errorf("%s:\n%s", p, firstDiff(want.Written[p], res.Written[p]))
					}
				}
				t.Errorf("written %v, want %v", sortedKeys(res.Written), sortedKeys(want.Written))
			}
			if !slices.Equal(res.Deleted, want.Deleted) || res.Dropped != want.Dropped {
				t.Errorf("deleted %v and dropped %q, want %v and %q", res.Deleted, res.Dropped, want.Deleted, want.Dropped)
			}
			if !slices.Equal(sortedKeys(res.Requests), sortedKeys(want.Requests)) {
				t.Fatalf("requests %v, want %v", sortedKeys(res.Requests), sortedKeys(want.Requests))
			}
			for id, w := range want.Requests {
				if got := requestOf(res.Requests[id]); !reflect.DeepEqual(got, requestOf(w)) {
					t.Errorf("request %s:\n%+v\nwant\n%+v", id, got, requestOf(w))
				}
			}
		})
	}
}

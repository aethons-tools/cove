package intercom

import (
	"errors"
	"slices"
	"testing"

	"github.com/aethons-tools/cove/internal/ident"
)

// A mentions part names the participants a message mentions: at most one,
// with a list of ids.
func TestValidatePartsMentions(t *testing.T) {
	ids := []ident.ID{"ses_01j9q3aaaaaaaaaaaaaaaaaaaa", "usr_01j9q3bbbbbbbbbbbbbbbbbbbb"}
	p := MentionsPart(ids)
	if err := validateParts([]Part{p}); err != nil {
		t.Fatalf("one mentions part: %v", err)
	}
	if err := validateParts([]Part{p, p}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("two mentions parts: %v, want ErrInvalid", err)
	}
	if err := validateParts([]Part{{Type: MentionsPartType, Data: []byte(`"x"`)}}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("a malformed mentions part: %v, want ErrInvalid", err)
	}
	if got := Mentions(Squawk{Parts: []Part{p}}); !slices.Equal(got, ids) {
		t.Fatalf("Mentions = %v, want %v", got, ids)
	}
	if got := Mentions(Squawk{Body: "x"}); got != nil {
		t.Fatalf("no part: Mentions = %v", got)
	}
}

// A links part records the links the session assistant added: at most one,
// with a list of links; Unlinked is the body as its author wrote it.
func TestValidatePartsLinks(t *testing.T) {
	ls := []Link{{Start: 4, End: 9, Kind: "ticket", Key: "COV-1", URL: "https://l/COV-1"}, {Start: 14, End: 18, Kind: "code", Key: "a.go", URL: "https://g/a.go"}}
	p := LinksPart(ls)
	if err := validateParts([]Part{p}); err != nil {
		t.Fatalf("one links part: %v", err)
	}
	if err := validateParts([]Part{p, p}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("two links parts: %v, want ErrInvalid", err)
	}
	if err := validateParts([]Part{{Type: LinksPartType, Data: []byte(`"x"`)}}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("a malformed links part: %v, want ErrInvalid", err)
	}
	m := Squawk{Body: "See [COV-1](https://l/COV-1) in [`a.go`](https://g/a.go).", Parts: []Part{p}}
	if got := Links(m); !slices.Equal(got, ls) {
		t.Fatalf("Links = %v", got)
	}
	if got := Unlinked(m); got != "See COV-1 in `a.go`." {
		t.Fatalf("Unlinked = %q", got)
	}
}

// Unlinked undoes each link at its recorded offsets: a padded or
// double-backtick code span comes back whole, and the author's own link to
// the same URL stays.
func TestUnlinkedFromOffsets(t *testing.T) {
	for _, c := range []struct {
		name, text, body string
		links            []Link
	}{
		{"padded span", "See ` COV-1 ` now.", "See [` COV-1 `](https://l/COV-1) now.",
			[]Link{{Start: 6, End: 11, WrapStart: 4, WrapEnd: 13, Key: "COV-1", URL: "https://l/COV-1"}}},
		{"double backticks", "See ``COV-1`` now.", "See [``COV-1``](https://l/COV-1) now.",
			[]Link{{Start: 6, End: 11, WrapStart: 4, WrapEnd: 13, Key: "COV-1", URL: "https://l/COV-1"}}},
		{"author link first", "[COV-1](https://l/COV-1) then COV-1.", "[COV-1](https://l/COV-1) then [COV-1](https://l/COV-1).",
			[]Link{{Start: 30, End: 35, WrapStart: 30, WrapEnd: 35, Key: "COV-1", URL: "https://l/COV-1"}}},
		{"two links", "`a.go` and COV-1", "[`a.go`](https://g/a.go) and [COV-1](https://l/COV-1)",
			[]Link{{Start: 11, End: 16, WrapStart: 11, WrapEnd: 16, Key: "COV-1", URL: "https://l/COV-1"}, {Start: 1, End: 5, WrapStart: 0, WrapEnd: 6, Key: "a.go", URL: "https://g/a.go"}}},
		{"recorded without the wrap", "See `` COV-1 `` now.", "See [`` COV-1 ``](https://l/COV-1) now.",
			[]Link{{Start: 7, End: 12, Key: "COV-1", URL: "https://l/COV-1"}}},
	} {
		m := Squawk{Body: c.body, Parts: []Part{LinksPart(c.links)}}
		if got := Unlinked(m); got != c.text {
			t.Errorf("%s: Unlinked = %q, want %q", c.name, got, c.text)
		}
	}
}

// A links part that doesn't match the body leaves the body as it is.
func TestUnlinkedMismatchKeepsTheBody(t *testing.T) {
	for _, l := range []Link{
		{Start: 5, End: 10, WrapStart: 5, WrapEnd: 10, Key: "COV-1", URL: "https://l/COV-1"},  // off by one
		{Start: 4, End: 9, WrapStart: 4, WrapEnd: 9, Key: "COV-1", URL: "https://l/COV-2"},    // another URL
		{Start: 4, End: 9, WrapStart: 4, WrapEnd: 9, Key: "COV-1", URL: "https://l/COV-1))"},  // past the end
		{Start: 4, End: 9, WrapStart: 4, WrapEnd: 1000, Key: "COV-1", URL: "https://l/COV-1"}, // wrap past the end
		{Start: -1, End: 4, WrapStart: 0, WrapEnd: 4, Key: "COV-", URL: "https://l/COV-1"},    // negative
	} {
		body := "See [COV-1](https://l/COV-1)."
		if got := Unlinked(Squawk{Body: body, Parts: []Part{LinksPart([]Link{l})}}); got != body {
			t.Errorf("%+v: Unlinked = %q", l, got)
		}
	}
}

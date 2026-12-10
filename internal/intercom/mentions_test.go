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

package anchors

import (
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"slices"
	"testing"
)

// editGolden is testdata/edit/golden.json.gz: protophor's writer's results
// (testdata/edit.mjs).
type editGolden struct {
	Texts  []string `json:"texts"`
	Places []struct {
		Text    int      `json:"text"`
		Req     string   `json:"req"`
		Slot    string   `json:"slot"`
		Kind    Kind     `json:"kind"`
		Start   int      `json:"start"`
		End     int      `json:"end"`
		Refused []string `json:"refused"`
		Placed  *struct {
			Text     string `json:"text"`
			Anchored string `json:"anchored"`
			Form     Form   `json:"form"`
		} `json:"placed"`
		Dropped *struct {
			Text    string   `json:"text"`
			Refused []string `json:"refused"`
		} `json:"dropped"`
		Reanchor *struct {
			Hash    string   `json:"hash"`
			Refused []string `json:"refused"`
		} `json:"reanchor"`
	} `json:"places"`
	Writes []struct {
		Request struct {
			ID        string               `json:"id"`
			Title     string               `json:"title"`
			Changelog string               `json:"changelog"`
			Standing  bool                 `json:"standing"`
			After     []string             `json:"after"`
			Removes   [][2]string          `json:"removes"`
			Slots     [][2]json.RawMessage `json:"slots"`
		} `json:"request"`
		Text    string   `json:"text"`
		Refused []string `json:"refused"`
	} `json:"writes"`
}

func readEditGolden(t *testing.T) editGolden {
	t.Helper()
	f, err := os.Open("testdata/edit/golden.json.gz")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	z, err := gzip.NewReader(f)
	if err != nil {
		t.Fatal(err)
	}
	var g editGolden
	if err := json.NewDecoder(z).Decode(&g); err != nil {
		t.Fatal(err)
	}
	return g
}

// refusedFor returns err's reasons, or nil when it is nil; it fails on an
// error that isn't a refusal.
func refusedFor(t *testing.T, err error) []string {
	t.Helper()
	if err == nil {
		return nil
	}
	var r *Refusal
	if !errors.As(err, &r) {
		t.Fatalf("not a refusal: %v", err)
	}
	return r.Reasons
}

func TestWriterMatchesProtophor(t *testing.T) {
	g := readEditGolden(t)
	// A sweep's texts are kept as short digests.
	match := func(want, got string) bool {
		sum := sha256.Sum256([]byte(got))
		return got == want || hex.EncodeToString(sum[:])[:16] == want
	}
	bad := 0
	for i, c := range g.Places {
		text := g.Texts[c.Text]
		placed, err := PlaceAnchor(text, Placement{Req: c.Req, Slot: c.Slot, Kind: c.Kind, Start: c.Start, End: c.End})
		fail := func(format string, args ...any) {
			bad++
			if bad <= 20 {
				for j, a := range args {
					if s, ok := a.(string); ok && len(s) > 400 {
						args[j] = clip(s, c.Start)
					}
				}
				t.Errorf("place %d (%s %d-%d in %q): "+format, append([]any{i, c.Kind, c.Start, c.End, clip(text, c.Start)}, args...)...)
			}
		}
		if got := refusedFor(t, err); !slices.Equal(got, c.Refused) {
			fail("refused %q, want %q", got, c.Refused)
			continue
		}
		if c.Placed == nil {
			continue
		}
		if !match(c.Placed.Text, placed.Text) || placed.Anchored != c.Placed.Anchored || placed.Form != c.Placed.Form {
			fail("placed %q %s %s, want %q %s %s", placed.Text, placed.Anchored, placed.Form, c.Placed.Text, c.Placed.Anchored, c.Placed.Form)
			continue
		}
		dropped, err := DropAnchor(placed.Text, c.Req, c.Slot)
		if got := refusedFor(t, err); !slices.Equal(got, c.Dropped.Refused) || (err == nil && !match(c.Dropped.Text, dropped)) {
			fail("dropped %q (%q), want %q (%q)", dropped, got, c.Dropped.Text, c.Dropped.Refused)
		}
		hash, err := Reanchor(placed.Text, c.Req, c.Slot)
		if got := refusedFor(t, err); !slices.Equal(got, c.Reanchor.Refused) || hash != c.Reanchor.Hash {
			fail("reanchor %s (%q), want %s (%q)", hash, got, c.Reanchor.Hash, c.Reanchor.Refused)
		}
	}
	if bad > 0 {
		t.Errorf("%d of %d placements differ", bad, len(g.Places))
	}
}

func clip(text string, at int) string {
	from, to := max(0, at-20), min(len(text), at+20)
	return text[from:to]
}

func TestWriteRequestMatchesProtophor(t *testing.T) {
	g := readEditGolden(t)
	for _, c := range g.Writes {
		r := &Request{ID: c.Request.ID, Title: c.Request.Title, Changelog: c.Request.Changelog, Standing: c.Request.Standing, After: c.Request.After}
		for _, rm := range c.Request.Removes {
			r.Removes = append(r.Removes, Removal{Page: rm[0], Hash: rm[1]})
		}
		for _, s := range c.Request.Slots {
			var id string
			var fields struct {
				Anchored *string `json:"anchored"`
				Text     *string `json:"text"`
			}
			if err := json.Unmarshal(s[0], &id); err != nil {
				t.Fatal(err)
			}
			if err := json.Unmarshal(s[1], &fields); err != nil {
				t.Fatal(err)
			}
			r.Slots = append(r.Slots, Slot{ID: id, Anchored: fields.Anchored, Text: fields.Text})
		}
		t.Run(r.ID, func(t *testing.T) {
			text, err := WriteRequest(r)
			if got := refusedFor(t, err); !slices.Equal(got, c.Refused) {
				t.Fatalf("refused %q, want %q", got, c.Refused)
			}
			if text == c.Text {
				return
			}
			// Where Go's YAML reader can't read what protophor wrote, such
			// as a literal block line that starts with a tab, the Go writer
			// writes something else that reads back as the request.
			if _, problems := ParseRequest(r.ID, c.Text); len(problems) == 0 {
				t.Fatalf("wrote:\n%s\nwant:\n%s\n%s", text, c.Text, firstDiff(c.Text, text))
			}
			back, problems := ParseRequest(r.ID, text)
			if len(problems) > 0 || len(requestDifferences(r, r.Slots, back)) > 0 {
				t.Errorf("wrote %s, which doesn't read back: %v", text, problems)
			}
		})
	}
}

func TestNextSlot(t *testing.T) {
	text := func(s string) *string { return &s }
	for _, c := range []struct {
		slots []string
		want  string
	}{
		{nil, "1"},
		{[]string{"1", "3", "12", "x"}, "13"},
		{[]string{"x"}, "1"},
	} {
		r := &Request{}
		for _, id := range c.slots {
			r.Slots = append(r.Slots, Slot{ID: id, Text: text("a")})
		}
		if got := NextSlot(r); got != c.want {
			t.Errorf("NextSlot(%v) = %s, want %s", c.slots, got, c.want)
		}
	}
}

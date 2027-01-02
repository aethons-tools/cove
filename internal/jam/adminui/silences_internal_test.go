package adminui

import (
	"encoding/json"
	"testing"
)

// TestSilenceFor pins the rules that decide "silenced": only active
// silences, only positive key matchers, regexes anchored, latest endsAt wins.
func TestSilenceFor(t *testing.T) {
	cases := []struct {
		name, silences, key string
		want                string // the winning silence's createdBy, "" for none
	}{
		{"exact", `[{"status":{"state":"active"},"createdBy":"a","matchers":[{"name":"key","value":"kit:web","isEqual":true}]}]`, "kit:web", "a"},
		{"regex is anchored", `[{"status":{"state":"active"},"createdBy":"a","matchers":[{"name":"key","value":"kit","isRegex":true,"isEqual":true}]}]`, "kit:web", ""},
		{"regex matches whole key", `[{"status":{"state":"active"},"createdBy":"a","matchers":[{"name":"key","value":"kit:.*","isRegex":true,"isEqual":true}]}]`, "kit:web", "a"},
		{"bad regex", `[{"status":{"state":"active"},"createdBy":"a","matchers":[{"name":"key","value":"(","isRegex":true,"isEqual":true}]}]`, "(", ""},
		{"negative matcher", `[{"status":{"state":"active"},"createdBy":"a","matchers":[{"name":"key","value":"kit:web","isEqual":false}]}]`, "kit:web", ""},
		{"isEqual omitted means equal", `[{"status":{"state":"active"},"createdBy":"a","matchers":[{"name":"key","value":"kit:web"}]}]`, "kit:web", "a"},
		{"other label", `[{"status":{"state":"active"},"createdBy":"a","matchers":[{"name":"instance","value":"kit:web","isEqual":true}]}]`, "kit:web", ""},
		{"pending", `[{"status":{"state":"pending"},"createdBy":"a","matchers":[{"name":"key","value":"kit:web","isEqual":true}]}]`, "kit:web", ""},
		{"expired", `[{"status":{"state":"expired"},"createdBy":"a","matchers":[{"name":"key","value":"kit:web","isEqual":true}]}]`, "kit:web", ""},
		{"latest endsAt wins", `[
			{"status":{"state":"active"},"createdBy":"early","endsAt":"2027-01-02T04:00:00Z","matchers":[{"name":"key","value":"kit:web","isEqual":true}]},
			{"status":{"state":"active"},"createdBy":"late","endsAt":"2027-01-03T04:00:00Z","matchers":[{"name":"key","value":"kit:web","isEqual":true}]},
			{"status":{"state":"active"},"createdBy":"middle","endsAt":"2027-01-02T12:00:00Z","matchers":[{"name":"key","value":"kit:web","isEqual":true}]}]`, "kit:web", "late"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			var ss []amSilence
			if err := json.Unmarshal([]byte(c.silences), &ss); err != nil {
				t.Fatal(err)
			}
			got := ""
			if s := silenceFor(ss, c.key); s != nil {
				got = s.CreatedBy
			}
			if got != c.want {
				t.Errorf("silenceFor(%q) = %q, want %q", c.key, got, c.want)
			}
		})
	}
}

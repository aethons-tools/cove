package triage

import (
	"encoding/json"
	"testing"
)

func TestParse(t *testing.T) {
	for answer, want := range map[string]Result{
		`{"wake": true}`:                {Wake: true},
		`{"wake": true, "reply": "hi"}`: {Wake: true},
		`{"wake": false}`:               {},
		"```json\n{\"wake\": false, \"reply\": \" You're welcome! \"}\n```": {Reply: "You're welcome!"},
	} {
		if got, err := Parse(answer); err != nil || got != want {
			t.Errorf("Parse(%q) = %+v, %v; want %+v", answer, got, err, want)
		}
	}
	for _, answer := range []string{"", "wake", `{"reply": "hi"}`, `{"wake": "no"}`} {
		if _, err := Parse(answer); err == nil {
			t.Errorf("Parse(%q): want an error", answer)
		}
	}
}

// The assistant event records "wake" or "quiet", never the reply.
func TestResultRecorded(t *testing.T) {
	for r, want := range map[Result]string{{Wake: true}: `"wake"`, {Reply: "You're welcome!"}: `"quiet"`} {
		if got, _ := json.Marshal(r); string(got) != want {
			t.Errorf("%+v records %s, want %s", r, got, want)
		}
	}
}

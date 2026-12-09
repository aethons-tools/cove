package userui

import (
	"encoding/json"
	"testing"

	"github.com/aethons-tools/cove/internal/intercom"
)

// A message with a by part naming the assistant carries by: "assistant" to
// the app; no part, another value, or a malformed one carries "".
func TestMessageRowBy(t *testing.T) {
	part := func(data string) intercom.Part {
		return intercom.Part{Type: intercom.ByPartType, Data: json.RawMessage(data)}
	}
	for _, tc := range []struct {
		name  string
		parts []intercom.Part
		want  string
	}{
		{"assistant", []intercom.Part{part(`{"by":"assistant"}`)}, "assistant"},
		{"none", nil, ""},
		{"other value", []intercom.Part{part(`{"by":"someone"}`)}, ""},
		{"malformed", []intercom.Part{part(`"assistant"`)}, ""},
		{"a ref", []intercom.Part{{Type: intercom.ByPartType, Ref: "blb_1"}}, ""},
	} {
		row := messageRow("j.editor", intercom.Squawk{Body: "thanks!", Parts: tc.parts}, false)
		if row.By != tc.want {
			t.Errorf("%s: by = %q, want %q", tc.name, row.By, tc.want)
		}
	}
}

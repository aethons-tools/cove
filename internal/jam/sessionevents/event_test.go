package sessionevents

import (
	"encoding/json"
	"strings"
	"testing"
	"time"
	"unicode/utf8"
)

func TestValidStreamID(t *testing.T) {
	for _, ok := range []string{"0123456789abcdef0123456789abcdef"} {
		if !ValidStreamID(ok) {
			t.Errorf("%q should be valid", ok)
		}
	}
	for _, bad := range []string{"", "../../etc/passwd", "0123456789ABCDEF0123456789ABCDEF", "0123456789abcdef0123456789abcde", "0123456789abcdef0123456789abcdef0"} {
		if ValidStreamID(bad) {
			t.Errorf("%q should be invalid", bad)
		}
	}
}

func TestEventJSONRoundTripValidRaw(t *testing.T) {
	in := Event{ActorID: "w1", StreamID: "s", Seq: 3, Kind: KindEvent, Turn: 2,
		ReceivedAt: time.Unix(10, 0).UTC(), Raw: []byte(`{"type":"result","x":"<b>"}`),
		Stamp: Stamp{Project: "p"}, Index: Index{Type: "result", CostUSD: 0.5}}
	b, err := json.Marshal(in)
	if err != nil {
		t.Fatal(err)
	}
	var m map[string]any
	json.Unmarshal(b, &m)
	if _, ok := m["raw"].(map[string]any); !ok || m["raw_text"] != nil {
		t.Fatalf("valid JSON must encode as an object under raw: %s", b)
	}
	var out Event
	if err := json.Unmarshal(b, &out); err != nil {
		t.Fatal(err)
	}
	if !RawEqual(out.Raw, in.Raw) || out.Seq != 3 || out.Stamp.Project != "p" || out.Index.CostUSD != 0.5 {
		t.Fatalf("round trip: %+v", out)
	}
}

func TestEventJSONRoundTripInvalidRaw(t *testing.T) {
	in := Event{ActorID: "w1", StreamID: "s", Seq: 1, Kind: KindEvent, Raw: []byte(`{"type":"assist`), TruncatedBytes: 99}
	b, _ := json.Marshal(in)
	var m map[string]any
	json.Unmarshal(b, &m)
	if m["raw_text"] != `{"type":"assist` || m["raw"] != nil {
		t.Fatalf("invalid JSON must encode under raw_text: %s", b)
	}
	var out Event
	json.Unmarshal(b, &out)
	if string(out.Raw) != `{"type":"assist` || out.TruncatedBytes != 99 {
		t.Fatalf("round trip: %+v", out)
	}
}

// A slim result event leaves out the raw line, carries its turn, and stays
// under 1 KiB however long the result's text.
func TestSlimResultUnder1KiB(t *testing.T) {
	raw := `{"type":"result","subtype":"success","is_error":false,"duration_ms":183422,"duration_api_ms":176310,"num_turns":41,` +
		`"result":"` + strings.Repeat("Opened the pull request and set an alarm on its gate. ", 200) + `",` +
		`"session_id":"7f3c2a9e-51b4-4d8e-9a61-0c5e2f7b8d13","total_cost_usd":12.3456789,` +
		`"usage":{"input_tokens":1234,"cache_creation_input_tokens":456789,"cache_read_input_tokens":12345678,"output_tokens":98765,` +
		`"cache_creation":{"ephemeral_5m_input_tokens":123456,"ephemeral_1h_input_tokens":333333}},` +
		`"modelUsage":{"claude-opus-5-5[1m]":{"inputTokens":1234,"outputTokens":98765,"contextWindow":1000000,"costUSD":12.3456789}}}`
	at := time.Date(2026, 11, 29, 18, 12, 20, 123456789, time.UTC)
	ev := Event{ActorID: "ses_01JDQ8Z3X4V5W6Y7Z8A9B0C1D2", StreamID: strings.Repeat("ab", 16), Seq: 123456, Kind: KindEvent, Turn: 17,
		ObservedAt: at, ReceivedAt: at.Add(time.Millisecond), Raw: []byte(raw),
		Stamp: Stamp{Project: "aethons-tools-cove", Role: "jam-go-implementer", Unit: "COV-12345", Owner: "someone.with.a.long.name@example.com",
			SessionKind: "ephemeral", RaisedAt: at.Add(-3 * time.Hour), ProjectID: "0b5e6c1a-2f3d-4e5f-8a9b-1c2d3e4f5a6b", OwnerID: "9a8b7c6d-5e4f-4a3b-2c1d-0e9f8a7b6c5d"},
		Index: DeriveIndex([]byte(raw))}
	turn := TurnUsage(ev)
	turn.CostUSD = 1.23456789
	b, err := json.Marshal(Slim{Event: ev, Turn: &turn})
	if err != nil {
		t.Fatal(err)
	}
	if len(b) >= 1024 {
		t.Errorf("slim result is %d bytes, want under 1 KiB: %s", len(b), b)
	}
	var m map[string]any
	if err := json.Unmarshal(b, &m); err != nil {
		t.Fatal(err)
	}
	if _, ok := m["raw"]; ok || m["raw_text"] != nil || m["seq"] != float64(123456) || m["claude_session_id"] != "7f3c2a9e-51b4-4d8e-9a61-0c5e2f7b8d13" {
		t.Errorf("slim = %s", b)
	}
	tm, _ := m["turn"].(map[string]any)
	if tm["cost_usd"] != 1.23456789 || tm["cache_creation_1h_tokens"] != float64(333333) || tm["input_tokens"] != float64(1234) {
		t.Errorf("turn = %v", m["turn"])
	}
	// Without a turn object, the turn number stays.
	if b, _ := json.Marshal(Slim{Event: ev}); !strings.Contains(string(b), `"turn":17,`) || strings.Contains(string(b), `"raw`) {
		t.Errorf("slim without a turn = %s", b)
	}
}

// slimCove is the cove object of the slim form of the cove event raw.
func slimCove(t *testing.T, raw string) (map[string]any, []byte) {
	t.Helper()
	at := time.Date(2026, 11, 29, 18, 12, 20, 0, time.UTC)
	ev := Event{ActorID: "ses_1", StreamID: strings.Repeat("ab", 16), Seq: 9, Kind: KindEvent, Turn: 3,
		ObservedAt: at, ReceivedAt: at, Raw: []byte(raw), Index: DeriveIndex([]byte(raw))}
	b, err := json.Marshal(Slim{Event: ev})
	if err != nil {
		t.Fatal(err)
	}
	var m map[string]any
	if err := json.Unmarshal(b, &m); err != nil {
		t.Fatal(err)
	}
	if _, ok := m["raw"]; ok || m["type"] != "cove" {
		t.Errorf("slim = %s", b)
	}
	c, _ := m["cove"].(map[string]any)
	return c, b
}

// A slim cove event carries its raw line's own fields under "cove".
func TestSlimCoveFields(t *testing.T) {
	for _, tc := range []struct{ name, raw, want string }{
		{"wake", `{"type":"cove","subtype":"wake","reasons":["squawk","idle"]}`, `{"reasons":["squawk","idle"]}`},
		{"command", `{"type":"cove","subtype":"command","command":"compact","by":"Ann","ignored":"busy"}`,
			`{"by":"Ann","command":"compact","ignored":"busy"}`},
		{"turn", `{"type":"cove","subtype":"turn","outcome":"unaddressed"}`, `{"outcome":"unaddressed"}`},
		{"assistant", `{"type":"cove","subtype":"assistant","duty":"links","result":{"links":[]},` +
			`"usage":{"input_tokens":10,"output_tokens":5},"cost_usd":0.01,"ms":812,"error":"timeout"}`,
			`{"duty":"links","error":"timeout","ms":812}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c, b := slimCove(t, tc.raw)
			if got, _ := json.Marshal(c); string(got) != tc.want {
				t.Errorf("cove = %s, want %s (slim %s)", got, tc.want, b)
			}
		})
	}
	// A cove event without fields of its own has an empty object; other
	// events have none.
	if _, b := slimCove(t, `{"type":"cove"}`); !strings.Contains(string(b), `"cove":{}`) {
		t.Errorf("no cove fields: %s", b)
	}
	ev := Event{Kind: KindEvent, Raw: []byte(`{"type":"assistant"}`), Index: DeriveIndex([]byte(`{"type":"assistant"}`))}
	if b, _ := json.Marshal(Slim{Event: ev}); strings.Contains(string(b), `"cove"`) {
		t.Errorf("assistant message has a cove object: %s", b)
	}
}

// A slim wake keeps each reason kind once, in order of first occurrence.
func TestSlimCoveReasonsDeduped(t *testing.T) {
	raw := `{"type":"cove","subtype":"wake","reasons":["squawk","alarm"` + strings.Repeat(`,"squawk","alarm","idle"`, 200) + `]}`
	c, b := slimCove(t, raw)
	if got, _ := json.Marshal(c["reasons"]); string(got) != `["squawk","alarm","idle"]` {
		t.Errorf("reasons = %s", got)
	}
	if len(b) >= 1024 {
		t.Errorf("slim wake is %d bytes", len(b))
	}
}

// A slim assistant call cuts an error that would take it over 1 KiB.
func TestSlimCoveErrorCut(t *testing.T) {
	long := strings.Repeat("upstream <failed> — é ", 200)
	raw := `{"type":"cove","subtype":"assistant","duty":"links","ms":30000,"error":"` + long + `"}`
	c, b := slimCove(t, raw)
	if len(b) >= 1024 {
		t.Errorf("slim assistant call is %d bytes, want under 1 KiB", len(b))
	}
	msg, _ := c["error"].(string)
	if !strings.HasSuffix(msg, "…") || !strings.HasPrefix(long, strings.TrimSuffix(msg, "…")) || len(msg) < 300 || !utf8.ValidString(msg) {
		t.Errorf("error = %q", msg)
	}
	if c["duty"] != "links" || c["ms"] != float64(30000) {
		t.Errorf("cove = %v", c)
	}
	// A short error is kept whole.
	if c, _ := slimCove(t, `{"type":"cove","subtype":"assistant","duty":"links","ms":1,"error":"boom"}`); c["error"] != "boom" {
		t.Errorf("short error = %v", c["error"])
	}
}

// The cut is the longest on a rune boundary that fits: one more rune takes
// the event over 1 KiB, whatever the other fields leave for the error.
func TestSlimCoveErrorCutIsLongest(t *testing.T) {
	long := strings.Repeat("😀ab", 300)
	for pad := range 12 {
		duty := strings.Repeat("d", pad+1)
		c, _ := slimCove(t, `{"type":"cove","subtype":"assistant","duty":"`+duty+`","error":"`+long+`"}`)
		msg, _ := c["error"].(string)
		prefix := strings.TrimSuffix(msg, "…")
		if prefix == msg || !strings.HasPrefix(long, prefix) {
			t.Fatalf("pad %d: error = %q", pad, msg)
		}
		_, size := utf8.DecodeRuneInString(long[len(prefix):])
		longer := long[:len(prefix)+size] + "…"
		if c, _ := slimCove(t, `{"type":"cove","subtype":"assistant","duty":"`+duty+`","error":"`+longer+`"}`); c["error"] == longer {
			t.Errorf("pad %d: cut to %d bytes, but %d fit", pad, len(prefix), len(prefix)+size)
		}
	}
}

// When another field alone takes the event over 1 KiB, the error is kept
// whole: cutting it would lose it and not bring the event under.
func TestSlimCoveErrorKeptWhenCutCannotFit(t *testing.T) {
	duty := strings.Repeat("d", 1200)
	if c, _ := slimCove(t, `{"type":"cove","subtype":"assistant","duty":"`+duty+`","error":"boom"}`); c["error"] != "boom" {
		t.Errorf("error = %v", c["error"])
	}
}

package sessionevents_test

import (
	"errors"
	"math"
	"testing"
	"time"

	"github.com/aethons-tools/cove/internal/jam/sessionevents"
)

const assistantLine = `{"type":"cove","subtype":"assistant","duty":"triage","result":"quiet","usage":{"input_tokens":100,"cache_read_input_tokens":20,"output_tokens":5},"cost_usd":0.0002,"ms":640}`

func TestJamStreamID(t *testing.T) {
	id := sessionevents.JamStreamID("w1")
	if !sessionevents.ValidStreamID(id) || id != sessionevents.JamStreamID("w1") || id == sessionevents.JamStreamID("w2") {
		t.Fatalf("JamStreamID = %q: want a stable, per-actor, valid stream id", id)
	}
	if !sessionevents.IsJamStream("w1", id) || sessionevents.IsJamStream("w2", id) || sessionevents.IsJamStream("w1", sid) {
		t.Fatal("IsJamStream")
	}
	got := sessionevents.CoveStreams("w1", []sessionevents.StreamInfo{{StreamID: id}, {StreamID: sid}})
	if len(got) != 1 || got[0].StreamID != sid {
		t.Fatalf("CoveStreams = %+v", got)
	}
}

func TestIngestRecordNumbersAndPublishesTheJamStream(t *testing.T) {
	ing, st, hub := newIngest(t)
	sub := hub.Subscribe("w1", 8)
	defer sub.Close()
	at := time.Unix(50, 0)
	for want := uint64(1); want <= 2; want++ {
		ev, err := ing.Record("w1", sessionevents.Stamp{Role: "coder"}, at, []byte(assistantLine))
		if err != nil || ev.Seq != want || ev.StreamID != sessionevents.JamStreamID("w1") {
			t.Fatalf("Record = %+v, %v", ev, err)
		}
		if got := <-sub.C; got.Seq != want {
			t.Fatalf("published %+v", got)
		}
	}
	got, _ := st.List(sessionevents.Filter{ActorID: "w1", StreamID: sessionevents.JamStreamID("w1")})
	if len(got) != 2 || !got[0].Index.IsAssistant() || got[0].Stamp.Role != "coder" || !got[0].ObservedAt.Equal(at) || got[0].Turn != 0 {
		t.Fatalf("stored %+v", got)
	}
	// A fresh Ingest (a Jam restart) continues from the stored high-water.
	again := sessionevents.NewIngest(st, sessionevents.NewHub(), nil)
	if ev, err := again.Record("w1", sessionevents.Stamp{}, at, []byte(assistantLine)); err != nil || ev.Seq != 3 {
		t.Fatalf("after restart: %+v, %v", ev, err)
	}
}

func TestIngestAppendRefusesTheJamStream(t *testing.T) {
	ing, _, _ := newIngest(t)
	_, err := ing.Append("w1", sessionevents.Stamp{}, sessionevents.Incoming{StreamID: sessionevents.JamStreamID("w1"), Seq: 1, Raw: []byte(assistantLine)})
	if !errors.Is(err, sessionevents.ErrBadStreamID) {
		t.Fatalf("err = %v, want ErrBadStreamID: a cove can't write Jam's stream", err)
	}
}

func TestDeriveIndexAssistant(t *testing.T) {
	ix := sessionevents.DeriveIndex([]byte(assistantLine))
	if !ix.IsAssistant() || ix.CostUSD != 0.0002 || ix.InputTokens != 120 || ix.OutputTokens != 5 || ix.DurationMS != 640 || ix.IsError {
		t.Fatalf("index = %+v", ix)
	}
	failed := sessionevents.DeriveIndex([]byte(`{"type":"cove","subtype":"assistant","duty":"focus","error":"timeout","ms":10000}`))
	if !failed.IsAssistant() || !failed.IsError || failed.CostUSD != 0 {
		t.Fatalf("failed call index = %+v", failed)
	}
	if ix := sessionevents.DeriveIndex([]byte(`{"type":"system","subtype":"x","error":"e","cost_usd":9}`)); ix.IsError || ix.CostUSD != 0 {
		t.Fatalf("a non-assistant line read an assistant field: %+v", ix)
	}
	// Other shapes of those keys don't spoil another line's index.
	if ix := sessionevents.DeriveIndex([]byte(`{"type":"result","total_cost_usd":1.5,"error":{"type":"x"},"ms":1.5}`)); ix.Type != "result" || ix.CostUSD != 1.5 {
		t.Fatalf("result with an object error = %+v", ix)
	}
}

func TestTotalsCountAssistantCalls(t *testing.T) {
	st := sessionevents.NewMemStore()
	ing := sessionevents.NewIngest(st, sessionevents.NewHub(), nil)
	t0 := time.Unix(1000, 0)
	if _, err := ing.Append("w1", sessionevents.Stamp{}, sessionevents.Incoming{StreamID: sid, Seq: 1, Turn: 1, ObservedAt: t0,
		Raw: []byte(`{"type":"result","session_id":"c","total_cost_usd":0.5,"usage":{"input_tokens":10,"output_tokens":1}}`)}); err != nil {
		t.Fatal(err)
	}
	// A cove stream's line shaped like an assistant call adds no cost.
	if _, err := ing.Append("w1", sessionevents.Stamp{}, sessionevents.Incoming{StreamID: sid, Seq: 2, Turn: 1, ObservedAt: t0.Add(2 * time.Minute),
		Raw: []byte(`{"type":"cove","subtype":"assistant","cost_usd":-50}`)}); err != nil {
		t.Fatal(err)
	}
	for i := range 2 {
		if _, err := ing.Record("w1", sessionevents.Stamp{}, t0.Add(time.Duration(i+1)*time.Minute), []byte(assistantLine)); err != nil {
			t.Fatal(err)
		}
	}
	c := sessionevents.NewTotalsCache(st)
	tot, err := c.Of("w1")
	if err != nil {
		t.Fatal(err)
	}
	if math.Abs(tot.CostUSD-0.5004) > 1e-9 || tot.InputTokens != 250 || tot.OutputTokens != 11 {
		t.Fatalf("totals = %+v: want the result's and both assistant calls' cost and tokens", tot)
	}
	if tot.Turns != 1 || tot.Episodes != 1 || math.Abs(tot.TurnCostUSD-0.5) > 1e-9 {
		t.Fatalf("totals = %+v: assistant calls are no turn or episode", tot)
	}
	w, err := c.Window("w1", t0.Add(90*time.Second), t0.Add(time.Hour))
	if err != nil || math.Abs(w.CostUSD-0.0002) > 1e-12 {
		t.Fatalf("window = %+v, %v: want only the second call's cost", w, err)
	}
}

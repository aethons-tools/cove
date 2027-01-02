package adminui_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/aethons-tools/cove/internal/jam/adminui"
	"github.com/aethons-tools/cove/internal/jam/condition"
)

// fakeAM is a fake Alertmanager's silences API (/api/v2/silences).
type fakeAM struct {
	mu       sync.Mutex
	silences []map[string]any
}

func (f *fakeAM) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path != "/api/v2/silences" && r.URL.Path != "/api/v2/silences/" {
		http.NotFound(w, r)
		return
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	switch r.Method {
	case http.MethodGet:
		_ = json.NewEncoder(w).Encode(f.silences)
	case http.MethodPost:
		var s map[string]any
		if err := json.NewDecoder(r.Body).Decode(&s); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		s["id"] = "new"
		s["status"] = map[string]any{"state": "active"}
		f.silences = append(f.silences, s)
		_ = json.NewEncoder(w).Encode(map[string]string{"silenceID": "new"})
	default:
		w.WriteHeader(http.StatusMethodNotAllowed)
	}
}

func silence(key, state, by string, until time.Time, regex bool) map[string]any {
	return map[string]any{
		"id": key + state, "status": map[string]any{"state": state}, "createdBy": by, "comment": "c",
		"startsAt": until.Add(-time.Hour).Format(time.RFC3339), "endsAt": until.Format(time.RFC3339),
		"matchers": []map[string]any{{"name": "alertname", "value": "JamAttention", "isRegex": false, "isEqual": true}, {"name": "key", "value": key, "isRegex": regex, "isEqual": true}},
	}
}

func TestHealthAPIShowsSilences(t *testing.T) {
	until := time.Now().Add(3 * time.Hour)
	am := &fakeAM{silences: []map[string]any{
		silence("mgr:m1", "active", "alice", until, false),
		silence("kit:.*", "active", "bob", until, true),
		silence("pool:p", "expired", "carol", until, false),
	}}
	srv := httptest.NewServer(am)
	defer srv.Close()
	conds := condition.New(condition.Options{})
	for _, k := range []string{"mgr:m1", "kit:k", "pool:p", "other"} {
		conds.Raise(condition.Condition{Key: k, Severity: condition.Warning, Summary: k})
	}
	h := adminui.Handler(newStore(t), testLogger(), nil, nil, anyCred, nil, adminui.WithConditions(conds, srv.URL))
	var d adminui.Health
	if rec := apiDo(t, h, "GET", "/app/admin/api/health", nil, &d); rec.Code != 200 {
		t.Fatalf("health = %d %s", rec.Code, rec.Body)
	}
	if !d.CanSilence || d.SilenceNote != "" {
		t.Errorf("canSilence = %v, note = %q", d.CanSilence, d.SilenceNote)
	}
	got := map[string]*adminui.HealthSilence{}
	for _, c := range d.Open {
		got[c.Key] = c.Silence
	}
	if s := got["mgr:m1"]; s == nil || s.By != "alice" || s.Until != until.Local().Format("Jan 2 15:04") || s.Left == "" {
		t.Errorf("mgr:m1 silence = %+v", s)
	}
	if s := got["kit:k"]; s == nil || s.By != "bob" {
		t.Errorf("kit:k silence (regex matcher) = %+v", s)
	}
	if got["pool:p"] != nil || got["other"] != nil {
		t.Errorf("expired or unmatched silenced: %+v %+v", got["pool:p"], got["other"])
	}
}

func TestHealthAPISilenceCreatesOne(t *testing.T) {
	am := &fakeAM{}
	srv := httptest.NewServer(am)
	defer srv.Close()
	conds := condition.New(condition.Options{})
	conds.Raise(condition.Condition{Key: "mgr:m1", Severity: condition.Critical, Summary: "m1 down"})
	h := adminui.Handler(newStore(t), testLogger(), nil, nil, anyCred, nil, adminui.WithConditions(conds, srv.URL+"/"))
	var d adminui.Health
	if rec := apiDo(t, h, "POST", "/app/admin/api/health/silence", adminui.SilenceRequest{Key: "mgr:m1", Hours: 4}, &d); rec.Code != 200 {
		t.Fatalf("silence = %d %s", rec.Code, rec.Body)
	}
	if len(am.silences) != 1 {
		t.Fatalf("silences = %+v", am.silences)
	}
	s := am.silences[0]
	if s["createdBy"] != "Local admin" {
		t.Errorf("createdBy = %v", s["createdBy"])
	}
	start, _ := time.Parse(time.RFC3339, s["startsAt"].(string))
	end, _ := time.Parse(time.RFC3339, s["endsAt"].(string))
	if d := end.Sub(start); d < 4*time.Hour-time.Second || d > 4*time.Hour+time.Second {
		t.Errorf("silence lasts %v", d)
	}
	ms, _ := json.Marshal(s["matchers"])
	if string(ms) != `[{"isEqual":true,"isRegex":false,"name":"key","value":"mgr:m1"}]` {
		t.Errorf("matchers = %s", ms)
	}
	if len(d.Open) != 1 || d.Open[0].Silence == nil || d.Open[0].Silence.By != "Local admin" {
		t.Errorf("health after = %+v", d.Open)
	}

	wantErr(t, apiDo(t, h, "POST", "/app/admin/api/health/silence", adminui.SilenceRequest{Key: "mgr:m1", Hours: 5}, nil), 400, "bad_request")
	wantErr(t, apiDo(t, h, "POST", "/app/admin/api/health/silence", adminui.SilenceRequest{Key: "nope", Hours: 24}, nil), 404, "not_found")
}

func TestHealthAPIWithoutAlertmanager(t *testing.T) {
	conds := condition.New(condition.Options{})
	conds.Raise(condition.Condition{Key: "mgr:m1", Severity: condition.Critical, Summary: "m1 down"})
	h := adminui.Handler(newStore(t), testLogger(), nil, nil, anyCred, nil, adminui.WithConditions(conds, ""))
	var d adminui.Health
	apiDo(t, h, "GET", "/app/admin/api/health", nil, &d)
	if d.CanSilence || !strings.Contains(d.SilenceNote, "metrics.alertmanager-url") {
		t.Errorf("not configured: canSilence = %v, note = %q", d.CanSilence, d.SilenceNote)
	}
	wantErr(t, apiDo(t, h, "POST", "/app/admin/api/health/silence", adminui.SilenceRequest{Key: "mgr:m1", Hours: 4}, nil), 409, "conflict")

	srv := httptest.NewServer(http.NotFoundHandler())
	srv.Close() // unreachable
	h = adminui.Handler(newStore(t), testLogger(), nil, nil, anyCred, nil, adminui.WithConditions(conds, srv.URL))
	apiDo(t, h, "GET", "/app/admin/api/health", nil, &d)
	if d.CanSilence || !strings.Contains(d.SilenceNote, "unreachable") || d.Open[0].Silence != nil {
		t.Errorf("unreachable: canSilence = %v, note = %q", d.CanSilence, d.SilenceNote)
	}
	wantErr(t, apiDo(t, h, "POST", "/app/admin/api/health/silence", adminui.SilenceRequest{Key: "mgr:m1", Hours: 4}, nil), 502, "bad_gateway")
}

func TestHealthSilenceRefusesCrossOrigin(t *testing.T) {
	conds := condition.New(condition.Options{})
	conds.Raise(condition.Condition{Key: "mgr:m1", Severity: condition.Critical, Summary: "m1 down"})
	h := adminui.Handler(newStore(t), testLogger(), nil, nil, anyCred, nil, adminui.WithConditions(conds, "http://am.invalid"))
	rec := apiDoWith(t, h, func(r *http.Request) { r.Header.Set("Origin", "http://evil.example") }, "POST", "/app/admin/api/health/silence", adminui.SilenceRequest{Key: "mgr:m1", Hours: 4}, nil)
	wantErr(t, rec, 403, "forbidden")
}

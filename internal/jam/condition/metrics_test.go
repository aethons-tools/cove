package condition

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func scrape(h http.Handler, auth string) *httptest.ResponseRecorder {
	req := httptest.NewRequest("GET", "/metrics", nil)
	if auth != "" {
		req.Header.Set("Authorization", auth)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func TestMetricsAuth(t *testing.T) {
	h := MetricsHandler(New(Options{}), "scrape-tok", nil)
	for name, auth := range map[string]string{"none": "", "wrong": "Bearer nope", "cove identity": "Bearer jam-identity-abc", "basic": "Basic c2NyYXBlLXRvaw=="} {
		if rec := scrape(h, auth); rec.Code != http.StatusUnauthorized {
			t.Errorf("%s: status %d, want 401", name, rec.Code)
		}
	}
	if rec := scrape(h, "Bearer scrape-tok"); rec.Code != http.StatusOK {
		t.Fatalf("right token: %d", rec.Code)
	}
	req := httptest.NewRequest("POST", "/metrics", nil)
	req.Header.Set("Authorization", "Bearer scrape-tok")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusMethodNotAllowed {
		t.Errorf("POST: %d, want 405", rec.Code)
	}
}

// An empty token disables the endpoint: no Authorization header matches it,
// not even an empty bearer.
func TestMetricsAuthEmptyToken(t *testing.T) {
	h := MetricsHandler(New(Options{}), "", nil)
	for _, auth := range []string{"", "Bearer", "Bearer ", "Bearer x"} {
		if rec := scrape(h, auth); rec.Code != http.StatusUnauthorized {
			t.Errorf("auth %q: status %d, want 401", auth, rec.Code)
		}
	}
}

func TestMetricsExposition(t *testing.T) {
	c := &clock{t: time.Unix(1000, 0)}
	tr := New(Options{Now: c.now})
	tr.Raise(Condition{Key: "cred.unavailable:vertex-gcp", Severity: Critical, Summary: "credential vertex-gcp unavailable", Fix: "gcloud auth application-default login"})
	tr.Raise(Condition{Key: "pool.account.refresh:a", Severity: Warning, Summary: "pool a"})
	tr.Raise(Condition{Key: "k:gone", Severity: Warning, Summary: "gone"})
	tr.Clear("k:gone")
	rec := scrape(MetricsHandler(tr, "t", func() []Gauge { return []Gauge{{Name: "jam_studios", Help: "Studios Jam knows of.", Value: 3}} }), "Bearer t")
	body := rec.Body.String()
	if ct := rec.Header().Get("Content-Type"); !strings.HasPrefix(ct, "text/plain; version=0.0.4") {
		t.Errorf("content-type %q", ct)
	}
	for _, want := range []string{
		"# TYPE jam_up gauge\njam_up 1\n",
		`jam_attention_condition{key="cred.unavailable:vertex-gcp",kind="cred.unavailable",severity="critical",summary="credential vertex-gcp unavailable",fix="gcloud auth application-default login"} 1`,
		`jam_attention_condition{key="pool.account.refresh:a",kind="pool.account.refresh",severity="warning",summary="pool a",fix=""} 1`,
		`jam_attention_open{severity="critical"} 1`,
		`jam_attention_open{severity="warning"} 1`,
		`jam_attention_open{severity="info"} 0`,
		"# HELP jam_studios Studios Jam knows of.\n# TYPE jam_studios gauge\njam_studios 3\n",
	} {
		if !strings.Contains(body, want) {
			t.Errorf("missing %q in:\n%s", want, body)
		}
	}
	if strings.Contains(body, "k:gone") {
		t.Error("resolved condition exported")
	}
}

func TestMetricsEscapesLabelValues(t *testing.T) {
	tr := New(Options{})
	tr.Raise(Condition{Key: "k:x", Severity: Warning, Summary: "a \"quoted\" back\\slash\nnewline", Fix: "run \"x\""})
	body := scrape(MetricsHandler(tr, "t", nil), "Bearer t").Body.String()
	want := `summary="a \"quoted\" back\\slash\nnewline",fix="run \"x\""`
	if !strings.Contains(body, want) {
		t.Fatalf("label values not escaped; want %s in:\n%s", want, body)
	}
	for _, line := range strings.Split(strings.TrimSpace(body), "\n") {
		if !strings.HasPrefix(line, "#") && !strings.HasPrefix(line, "jam_") {
			t.Fatalf("broken exposition line %q", line)
		}
	}
}

// Labelled series of one gauge share a single HELP/TYPE header.
func TestMetricsLabelledGauges(t *testing.T) {
	gauges := func() []Gauge {
		return []Gauge{
			{Name: "jam_manager_disk_bytes", Help: "Disk.", Labels: []Label{{"manager", "m1"}, {"kind", "used"}}, Value: 5e9},
			{Name: "jam_manager_disk_bytes", Help: "Disk.", Labels: []Label{{"manager", `m"1`}, {"kind", "total"}}, Value: 1e10},
			{Name: "jam_studios", Help: "Studios.", Value: 2},
		}
	}
	body := scrape(MetricsHandler(New(Options{}), "t", gauges), "Bearer t").Body.String()
	want := "# HELP jam_manager_disk_bytes Disk.\n# TYPE jam_manager_disk_bytes gauge\n" +
		"jam_manager_disk_bytes{manager=\"m1\",kind=\"used\"} 5e+09\n" +
		"jam_manager_disk_bytes{manager=\"m\\\"1\",kind=\"total\"} 1e+10\n" +
		"# HELP jam_studios Studios.\n# TYPE jam_studios gauge\njam_studios 2\n"
	if !strings.Contains(body, want) {
		t.Fatalf("want\n%s\nin:\n%s", want, body)
	}
}

// Invalid UTF-8 in a label value becomes U+FFFD; Go-style \x escapes would
// break the exposition.
func TestMetricsSanitizesInvalidUTF8(t *testing.T) {
	tr := New(Options{})
	tr.Raise(Condition{Key: "k:x", Severity: Warning, Summary: "bad \xff byte"})
	gauges := func() []Gauge {
		return []Gauge{{Name: "jam_g", Help: "G.", Labels: []Label{{"l", "v\xfe"}}, Value: 1}}
	}
	body := scrape(MetricsHandler(tr, "t", gauges), "Bearer t").Body.String()
	for _, want := range []string{`summary="bad ` + "�" + ` byte"`, `jam_g{l="v` + "�" + `"} 1`} {
		if !strings.Contains(body, want) {
			t.Errorf("missing %q in:\n%s", want, body)
		}
	}
	if strings.Contains(body, `\x`) {
		t.Errorf("Go-style escape in:\n%s", body)
	}
}

// Series of one gauge are grouped under one header even when the caller
// interleaves them; invalid or reserved series are dropped.
func TestMetricsGaugeContract(t *testing.T) {
	gauges := func() []Gauge {
		return []Gauge{
			{Name: "jam_a", Help: "A.", Labels: []Label{{"k", "1"}}, Value: 1},
			{Name: "jam_b", Help: "B.", Value: 2},
			{Name: "jam_a", Help: "ignored", Labels: []Label{{"k", "2"}}, Value: 3},
			{Name: "jam-bad", Help: "bad name", Value: 4},
			{Name: "jam_c", Help: "bad label", Labels: []Label{{"bad-label", "x"}}, Value: 5},
			{Name: "jam_c", Help: "dup label", Labels: []Label{{"k", "x"}, {"k", "y"}}, Value: 6},
			{Name: "jam_up", Help: "reserved", Value: 0},
			{Name: "jam_attention_open", Help: "reserved", Value: 0},
		}
	}
	body := scrape(MetricsHandler(New(Options{}), "t", gauges), "Bearer t").Body.String()
	want := "# HELP jam_a A.\n# TYPE jam_a gauge\njam_a{k=\"1\"} 1\njam_a{k=\"2\"} 3\n" +
		"# HELP jam_b B.\n# TYPE jam_b gauge\njam_b 2\n"
	if !strings.HasSuffix(body, want) {
		t.Fatalf("want suffix\n%s\nin:\n%s", want, body)
	}
	if strings.Count(body, "# TYPE jam_up ") != 1 || strings.Count(body, "# TYPE jam_attention_open ") != 1 {
		t.Fatalf("reserved gauge written:\n%s", body)
	}
}

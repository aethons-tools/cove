package jam

import (
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/aethons-tools/cove/internal/jam/condition"
)

// A 400 from the token endpoint must surface the OAuth error code +
// description (neither is a secret) in the log so the failure is diagnosable,
// the pool condition's Detail must keep only the status and code (not the
// upstream free-text description), and the stored token must be left unchanged.
func TestRefreshDueSurfacesOAuthErrorCode(t *testing.T) {
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusBadRequest)
		_ = json.NewEncoder(w).Encode(map[string]string{
			"error":             "invalid_grant",
			"error_description": "refresh token is expired or revoked",
		})
	}))
	defer ts.Close()

	st, err := NewFilePoolStore(filepath.Join(t.TempDir(), "pool.json"))
	if err != nil {
		t.Fatal(err)
	}
	if err := st.SetAccount(PoolAccount{Name: "pool-a", AccessToken: "old", RefreshToken: "stale", ExpiresAt: now.Add(5 * time.Minute)}); err != nil {
		t.Fatal(err)
	}
	var buf bytes.Buffer
	log := slog.New(slog.NewTextHandler(&buf, nil))
	conds := condition.New(condition.Options{})
	r := NewRefresher(st, RefresherOptions{
		HTTPClient: ts.Client(), TokenURL: ts.URL,
		Now: func() time.Time { return now }, Margin: 15 * time.Minute, Log: log,
		Conditions: conds,
	})
	for range PoolFailThreshold {
		if err := r.RefreshDue(context.Background()); err != nil {
			t.Fatalf("RefreshDue: %v", err)
		}
	}
	c, ok := conds.Get(condition.Key("pool.account.refresh", "pool-a"))
	if !ok {
		t.Fatal("no pool.account.refresh condition raised")
	}
	if c.Detail != "token endpoint 400: invalid_grant" {
		t.Fatalf("Detail = %q, want only the status and OAuth error code", c.Detail)
	}
	logged := buf.String()
	if !strings.Contains(logged, "invalid_grant") || !strings.Contains(logged, "expired or revoked") {
		t.Fatalf("log did not surface the OAuth error code/description:\n%s", logged)
	}
	// The stored token must be untouched on failure.
	accts, _ := st.Accounts()
	if accts[0].AccessToken != "old" {
		t.Fatalf("token changed on a failed refresh: %+v", accts[0])
	}
}

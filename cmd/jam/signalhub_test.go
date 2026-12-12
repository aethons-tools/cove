package main

import (
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/aethons-tools/cove/internal/jam"
	"github.com/aethons-tools/cove/internal/jam/condition"
	"github.com/aethons-tools/cove/internal/runner"
	"github.com/aethons-tools/cove/internal/secret"
	"github.com/aethons-tools/cove/internal/signal"
)

const (
	hubTopic = "gcppubsub://projects/acme-jam/topics/jam-signals"
	hubSub   = "gcppubsub://projects/acme-jam/subscriptions/jam-main"
)

func hubCfg(h *signalHubConfig) serveConfig {
	c := serveConfig{Credentials: map[string]credSpec{"jam-hub-reader": {}}}
	c.Runtime.SignalHub = h
	return c
}

func TestValidateSignalHub(t *testing.T) {
	for _, cfg := range []serveConfig{
		{},
		hubCfg(&signalHubConfig{}),
		hubCfg(&signalHubConfig{Topic: hubTopic, Subscription: hubSub}),
		hubCfg(&signalHubConfig{Topic: hubTopic, Subscription: hubSub, Cred: "jam-hub-reader"}),
	} {
		if err := cfg.validateSignalHub(); err != nil {
			t.Errorf("%+v: %v", cfg.Runtime.SignalHub, err)
		}
	}
	for _, tc := range []struct {
		name string
		h    signalHubConfig
		want string
	}{
		{"topic only", signalHubConfig{Topic: hubTopic}, "runtime.signal-hub: set topic and subscription"},
		{"subscription only", signalHubConfig{Subscription: hubSub}, "runtime.signal-hub: set topic and subscription"},
		{"not gcppubsub", signalHubConfig{Topic: "mem://signals", Subscription: hubSub}, "gcppubsub://"},
		{"cred without hub", signalHubConfig{Cred: "jam-hub-reader"}, "cred"},
		{"undemanded cred", signalHubConfig{Topic: hubTopic, Subscription: hubSub, Cred: "nope"}, `"nope" is not a demanded credential`},
	} {
		h := tc.h
		err := hubCfg(&h).validateSignalHub()
		if err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: err = %v, want %q", tc.name, err, tc.want)
		}
	}
}

func TestParseServeConfigSignalHub(t *testing.T) {
	cfg, err := parseServeConfig([]byte("runtime:\n  signal-hub:\n    topic: " + hubTopic + "\n    subscription: " + hubSub + "\n    cred: jam-hub-reader\n"))
	if err != nil {
		t.Fatal(err)
	}
	h := cfg.Runtime.SignalHub
	if h == nil || h.Topic != hubTopic || h.Subscription != hubSub || h.Cred != "jam-hub-reader" {
		t.Fatalf("runtime.signal-hub = %+v", h)
	}
}

// The key resolves through the credential specs, in memory; no cred is
// Application Default Credentials; an unresolvable one refuses to start.
func TestSignalHubConfigFor(t *testing.T) {
	hc, err := signalHubConfigFor(serveConfig{}, jam.NewSecretResolver(&runner.Fake{}, nil))
	if err != nil || hc.Topic != "" || hc.Key != nil {
		t.Fatalf("no hub: %+v, %v", hc, err)
	}
	cfg := hubCfg(&signalHubConfig{Topic: hubTopic, Subscription: hubSub})
	if hc, err := signalHubConfigFor(cfg, jam.NewSecretResolver(&runner.Fake{}, nil)); err != nil || hc.Key != nil || hc.Origin() != "jam-main" {
		t.Fatalf("ADC: %+v, %v", hc, err)
	}
	cfg.Runtime.SignalHub.Cred = "jam-hub-reader"
	specs := map[string]secret.Spec{"jam-hub-reader": {Name: "jam-hub-reader", Literal: true, Value: `{"type":"service_account"}`}}
	hc, err = signalHubConfigFor(cfg, jam.NewSecretResolver(&runner.Fake{}, specs))
	if err != nil || string(hc.Key) != `{"type":"service_account"}` {
		t.Fatalf("key: err = %v", err)
	}
	f := &runner.Fake{Outputs: []runner.FakeResult{{Err: &runner.ExitError{Code: 1}}}}
	_, err = signalHubConfigFor(cfg, jam.NewSecretResolver(f, map[string]secret.Spec{"jam-hub-reader": {Name: "jam-hub-reader", Command: []string{"pass", "jam-hub"}}}))
	if err == nil || !strings.Contains(err.Error(), "runtime.signal-hub.cred") {
		t.Fatalf("unresolvable cred: err = %v", err)
	}
}

func TestOpenSignalHubWithoutHubIsMemory(t *testing.T) {
	hub, err := openSignalHub(serveConfig{}, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer hub.Close()
	rec := httptest.NewRecorder()
	signalHubStatusHandler(hub).ServeHTTP(rec, httptest.NewRequest("GET", "/admin/signal-hub", nil))
	if got := strings.TrimSpace(rec.Body.String()); got != `{"state":"memory"}` {
		t.Errorf("status = %s", got)
	}
}

func TestCheckSignalHub(t *testing.T) {
	conds := condition.New(condition.Options{})
	now := time.Date(2026, 12, 3, 12, 0, 0, 0, time.UTC)
	since := now.Add(-30 * time.Second)
	failing := signal.BusStatus{State: signal.BusFailing, Error: "publish: permission denied", Since: &since}

	checkSignalHub(conds, failing, now)
	if conds.IsOpen(signalHubCondition) {
		t.Fatal("raised before a minute of failing")
	}
	checkSignalHub(conds, failing, now.Add(time.Minute))
	c, ok := conds.Get(signalHubCondition)
	if !ok || c.Severity != condition.Warning || c.Detail != "publish: permission denied" {
		t.Fatalf("condition = %+v, %v", c, ok)
	}
	// Still failing, now under a minute since a new streak: stays open.
	checkSignalHub(conds, failing, now)
	if !conds.IsOpen(signalHubCondition) {
		t.Fatal("cleared while failing")
	}
	checkSignalHub(conds, signal.BusStatus{State: signal.BusHealthy}, now.Add(2*time.Minute))
	if conds.IsOpen(signalHubCondition) {
		t.Fatal("not cleared once healthy")
	}
	// A Jam whose hub was removed clears a stale one at start.
	checkSignalHub(conds, failing, now.Add(time.Minute))
	checkSignalHub(conds, signal.BusStatus{State: signal.BusMemory}, now)
	if conds.IsOpen(signalHubCondition) {
		t.Fatal("not cleared on the in-memory bus")
	}
}

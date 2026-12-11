package main

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"time"

	"github.com/aethons-tools/cove/internal/jam/condition"
	"github.com/aethons-tools/cove/internal/runner"
	"github.com/aethons-tools/cove/internal/secret"
	"github.com/aethons-tools/cove/internal/signal"
)

// signalHubConfig is runtime.signal-hub (signal-hub.md#config-runtimesignal-hub): the Google
// Cloud Pub/Sub topic and this Jam's subscription. Unset: the in-memory bus.
type signalHubConfig struct {
	Topic        string `yaml:"topic"`
	Subscription string `yaml:"subscription"`
	// Cred names a demanded credential holding a Google service account key
	// (JSON). Unset: Application Default Credentials.
	Cred string `yaml:"cred"`
}

// signalHubCheckEvery is how often serve checks the bus's status for the
// condition.
const signalHubCheckEvery = 10 * time.Second

// signalHubCondition is raised while the hub has been failing for over
// signal.FailingFor.
var signalHubCondition = condition.Key("signal-hub", "bus")

// validateSignalHub checks runtime.signal-hub when present.
func (c serveConfig) validateSignalHub() error {
	h := c.Runtime.SignalHub
	if h == nil {
		return nil
	}
	if err := (signal.HubConfig{Topic: h.Topic, Subscription: h.Subscription}).Validate(); err != nil {
		return fmt.Errorf("runtime.signal-hub: %w", err)
	}
	if h.Cred != "" {
		if h.Topic == "" {
			return fmt.Errorf("runtime.signal-hub: cred is set without topic and subscription")
		}
		if _, ok := c.Credentials[h.Cred]; !ok {
			return fmt.Errorf("runtime.signal-hub.cred %q is not a demanded credential", h.Cred)
		}
	}
	return nil
}

// signalHubConfigFor resolves runtime.signal-hub into the bus's config,
// resolving cred through the credential specs (in memory only). Errors name
// the credential, never its value.
func signalHubConfigFor(r runner.Runner, cfg serveConfig, specs map[string]secret.Spec) (signal.HubConfig, error) {
	h := cfg.Runtime.SignalHub
	if h == nil {
		return signal.HubConfig{}, nil
	}
	hc := signal.HubConfig{Topic: h.Topic, Subscription: h.Subscription}
	if h.Cred != "" {
		v, err := secret.Resolve(r, nil, []secret.Spec{specs[h.Cred]})
		if err != nil {
			return signal.HubConfig{}, fmt.Errorf("runtime.signal-hub.cred: %w", err)
		}
		hc.Key = []byte(v[h.Cred])
	}
	return hc, nil
}

// openSignalHub opens the bus serve runs. A set hub whose credential can't be
// resolved or used refuses to start.
func openSignalHub(cfg serveConfig, specs map[string]secret.Spec, log *slog.Logger) (*signal.Hub, error) {
	hc, err := signalHubConfigFor(runner.OS{}, cfg, specs)
	if err != nil {
		return nil, err
	}
	hub, err := signal.OpenHub(context.Background(), hc, log)
	if err != nil {
		if cfg.Runtime.SignalHub != nil && cfg.Runtime.SignalHub.Cred != "" {
			return nil, fmt.Errorf("runtime.signal-hub (cred %q): %w", cfg.Runtime.SignalHub.Cred, err)
		}
		return nil, fmt.Errorf("runtime.signal-hub: %w", err)
	}
	return hub, nil
}

// checkSignalHub raises signal-hub:bus while st has been failing for over
// signal.FailingFor, and clears it once the bus is healthy (or memory).
func checkSignalHub(conds *condition.Tracker, st signal.BusStatus, now time.Time) {
	switch {
	case st.Down(now):
		conds.Raise(condition.Condition{
			Key:      signalHubCondition,
			Severity: condition.Warning,
			Summary:  "the signal hub is failing to publish or receive",
			Detail:   st.Error,
			Fix:      "check the subscription, the cred service account's roles (roles/pubsub.publisher on the topic, roles/pubsub.subscriber on the subscription), and egress to pubsub.googleapis.com and, with a key, oauth2.googleapis.com; consumers fall back to their backstops meanwhile",
		})
	case st.State != signal.BusFailing:
		conds.Ok(signalHubCondition)
	}
}

// watchSignalHub runs checkSignalHub every interval until ctx ends.
func watchSignalHub(ctx context.Context, hub *signal.Hub, conds *condition.Tracker, every time.Duration) {
	t := time.NewTicker(every)
	defer t.Stop()
	for {
		checkSignalHub(conds, hub.Status(), time.Now())
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

// signalHubStatusHandler serves GET /admin/signal-hub: the bus's status.
func signalHubStatusHandler(hub *signal.Hub) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(hub.Status())
	})
}

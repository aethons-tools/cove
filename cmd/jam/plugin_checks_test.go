package main

import (
	"context"
	"io"
	"log/slog"
	"testing"
	"time"

	"github.com/aethons-tools/cove/internal/jam"
)

// TestStartPluginChecksWiresSupervisor pins that startPluginChecks, which
// `jam serve` calls before the supervisor runs, gives the supervisor the
// plugin resolver, so an upgrade request resolves its session's plugins first
// (COV-828).
func TestStartPluginChecksWiresSupervisor(t *testing.T) {
	store := jam.NewMemStore()
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	sup := jam.NewSupervisor(store, aliveLauncher{}, "holder-test", time.Minute, 30*time.Second, nil, log)
	ctx, cancel := context.WithCancel(context.Background())
	cancel() // the check loop returns after its first pass
	startPluginChecks(ctx, sup, store, time.Hour, log)
	if _, ok := sup.PluginResolver().(*jam.GitPluginResolver); !ok {
		t.Fatalf("supervisor plugin resolver = %T, want *jam.GitPluginResolver", sup.PluginResolver())
	}
}
